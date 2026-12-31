package session

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func botIntent(t *testing.T, s *Store) BotTurn {
	t.Helper()
	a, err := s.EnableBot(t.Context(), "muse", "owner", 1, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return BotTurn{ID: "turn", BotID: a.BotID, AuthorityRevision: a.Revision, OperationID: "op",
		IntentDigest: "hmac-" + sha("a"), LeaseUntil: time.Now().Add(time.Minute)}
}

func claimBot(t *testing.T, s *Store, intent BotTurn) BotTurn {
	t.Helper()
	claim, err := s.ClaimBotTurn(t.Context(), intent)
	if err != nil {
		t.Fatal(err)
	}
	return claim
}

func startBot(t *testing.T, s *Store, claim BotTurn) RunOwner {
	t.Helper()
	gapSession(t, s, "private", "created", "")
	row, _, err := s.BeginRun(t.Context(), "private", RunStart{RunID: "run1", BotTurn: &claim,
		Input: &protocol.Message{Role: "user", Content: "PRIVATE-PROMPT"}})
	if err != nil {
		t.Fatal(err)
	}
	return RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
}

func TestBotChatAdmissionAndPrivacy(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	intent := botIntent(t, s)
	main, err := s.CreateBotChat(ctx, BotChat{ID: "main", BotID: intent.BotID, AuthorityRevision: intent.AuthorityRevision, Title: "Muse"})
	if err != nil || main.SessionID == "main" || main.SessionID == "" {
		t.Fatal(main, err)
	}
	if _, err := s.SetBotChatArchived(ctx, main, true); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("archived main", err)
	}
	if err := s.CheckBotChatDelete(ctx, main); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("deleted main", err)
	}
	side, err := s.CreateBotChat(ctx, BotChat{ID: "side", BotID: intent.BotID, AuthorityRevision: intent.AuthorityRevision, Title: "private title"})
	if err != nil || side.SessionID != side.ID || side.Revision != 1 {
		t.Fatal(side, err)
	}
	if page, err := s.BotChats(ctx, intent.BotID, intent.AuthorityRevision, "main", 101, nil); err != nil || page.Busy || len(page.Chats) != 1 || page.Chats[0] != side {
		t.Fatal("wrong cursor page", page, err)
	}
	if err := s.CheckBotChatDelete(ctx, side); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("deleted live side", err)
	}
	input := &protocol.Message{Role: "user", Content: "private input"}
	if _, _, err := s.BeginRun(ctx, side.SessionID, RunStart{RunID: "ordinary", Input: input}); !errors.Is(err, ErrRunAdmission) {
		t.Fatal("ordinary Run entered new chat", err)
	}
	if _, err := s.AdmitRequest(ctx, mainAdmission(side.SessionID, "ordinary")); !errors.Is(err, ErrRunAdmission) {
		t.Fatal("ordinary request entered new chat", err)
	}
	intent.ChatID = side.ID
	claim := claimBot(t, s, intent)
	if page, err := s.BotChats(ctx, intent.BotID, intent.AuthorityRevision, side.ID, 1, nil); err != nil || !page.Busy || page.TurnID != "" || page.Running.ID != "" || len(page.Chats) != 0 {
		t.Fatal("pending claim must hold the slot without an admitted chat", page, err)
	}
	if _, err := s.SetBotChatArchived(ctx, side, true); !errors.Is(err, ErrBotBusy) {
		t.Fatal("archived a pending claim", err)
	}
	forged := claim
	forged.ChatID = main.ID
	start := RunStart{RunID: "swapped", BotTurn: &forged, BotChat: &main, Input: input, BotRequestLimit: 2, BotToolLimit: 1}
	if _, _, err := s.BeginRun(ctx, main.SessionID, start); !errors.Is(err, ErrBotConflict) || newest(t, s, main.SessionID) != -1 {
		t.Fatal("retargeted a claim", err)
	}
	start.BotChat, start.BotTurn = &side, &claim
	start.CommitGuard = func(context.Context, func() error) error { return ErrBotAuthority }
	if _, _, err := s.BeginRun(ctx, side.SessionID, start); !errors.Is(err, ErrBotAuthority) || newest(t, s, side.SessionID) != -1 {
		t.Fatal("retained rejected input", err)
	}
	if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, "admission_failed"); err != nil {
		t.Fatal(err)
	}
	archived, err := s.SetBotChatArchived(ctx, side, true)
	if err != nil || !archived.Archived || archived.Revision != 2 {
		t.Fatal(archived, err)
	}
	if _, err := s.SetBotChatArchived(ctx, side, false); !errors.Is(err, ErrBotConflict) {
		t.Fatal("stale revision", err)
	}
	intent.ID, intent.OperationID = "another", "another-op"
	if _, err := s.ClaimBotTurn(ctx, intent); !errors.Is(err, ErrBotConflict) {
		t.Fatal("claimed archived chat", err)
	}
	if err := s.CheckBotChatDelete(ctx, archived); err != nil {
		t.Fatal(err)
	}
	wrong := archived
	wrong.SessionID = main.SessionID
	if err := s.CheckBotChatDelete(ctx, wrong); !errors.Is(err, ErrBotConflict) {
		t.Fatal("retargeted deletion", err)
	}
	if _, _, err := s.BeginPrivacyDeletion(ctx, []string{side.SessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BotChat(ctx, side.BotID, side.AuthorityRevision, side.ID); !errors.Is(err, ErrFenced) || count(t, s, `SELECT count(*) FROM bot_chats WHERE title='private title'`) != 0 {
		t.Fatal("title visible during pending purge", err)
	}
	if page, err := s.BotChats(ctx, intent.BotID, intent.AuthorityRevision, "", 2, nil); err != nil || page.Busy || len(page.Chats) != 1 || page.Chats[0] != main {
		t.Fatal("private title leaked in list", page, err)
	}
}

func TestBotChatFencesBeforeLimitAndRunnerDisclosure(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	intent := botIntent(t, s)
	create := func(id string) BotChat {
		t.Helper()
		chat, err := s.CreateBotChat(ctx, BotChat{ID: id, BotID: intent.BotID, AuthorityRevision: intent.AuthorityRevision, Title: id})
		if err != nil {
			t.Fatal(err)
		}
		return chat
	}
	a, b, c := create("side_a"), create("side_b"), create("side_c")
	intent.ChatID = a.ID
	claim := claimBot(t, s, intent)
	if _, _, err := s.BeginRun(ctx, a.SessionID, RunStart{RunID: "run", BotTurn: &claim, BotChat: &a,
		Input: &protocol.Message{Role: "user", Content: "private"}, BotRequestLimit: 1}); err != nil {
		t.Fatal(err)
	}
	addFence(t, s, "session", a.SessionID)
	// The fence itself must suffice even if a non-null title survives cleanup.
	if _, err := s.db.ExecContext(ctx, `UPDATE bot_chats SET title='stale' WHERE session_id=?`, a.SessionID); err != nil {
		t.Fatal(err)
	}
	page, err := s.BotChats(ctx, intent.BotID, intent.AuthorityRevision, "main", 2, nil)
	if err != nil || !page.Busy || page.Running.ID != "" || page.TurnID != "" || len(page.Chats) != 2 || page.Chats[0] != b || page.Chats[1] != c {
		t.Fatal("withdrawn chat disclosed or counted against page size", page, err)
	}
}

func TestBotChatAuthorityAndBinding(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	intent := botIntent(t, s)
	binding := BotBinding{ID: "binding", BotID: intent.BotID, WorkspaceID: "workspace", DBIncarnation: "db", CanonicalPath: t.TempDir(), AuthorityRevision: intent.AuthorityRevision}
	if err := s.PutBotBinding(ctx, binding); err != nil {
		t.Fatal(err)
	}
	chat, err := s.CreateBotChat(ctx, BotChat{ID: "side", BotID: intent.BotID, BindingID: binding.ID, AuthorityRevision: intent.AuthorityRevision, Title: "workspace"})
	if err != nil {
		t.Fatal(err)
	}
	intent.ChatID = chat.ID
	if _, err := s.ClaimBotTurn(ctx, intent); !errors.Is(err, ErrBotConflict) {
		t.Fatal("ignored binding", err)
	}
	intent.BindingID = binding.ID
	claim := claimBot(t, s, intent)
	if err := s.BlockBotBinding(ctx, binding.ID, binding.AuthorityRevision, "lost"); err != nil {
		t.Fatal(err)
	}
	start := RunStart{RunID: "revoked", Input: &protocol.Message{Role: "user", Content: "secret"}, BotChat: &chat, BotTurn: &claim, BotRequestLimit: 2}
	if _, _, err := s.BeginRun(ctx, chat.SessionID, start); !errors.Is(err, ErrBotAuthority) || newest(t, s, chat.SessionID) != -1 {
		t.Fatal("binding changed after claim", err)
	}
	if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, "authority_lost"); err != nil {
		t.Fatal(err)
	}
	main := BotChat{ID: "main", BotID: intent.BotID, AuthorityRevision: intent.AuthorityRevision, Title: "main"}
	old, err := s.CreateBotChat(ctx, main)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.EnableBot(ctx, main.BotID, "another", 2, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range []int64{a.Revision, old.AuthorityRevision} {
		if page, err := s.BotChats(ctx, main.BotID, rev, "", 2, nil); err != nil || len(page.Chats) != 0 {
			t.Fatal("authority replacement disclosed old titles", page, err)
		}
	}
	main.AuthorityRevision = a.Revision
	if fresh, err := s.CreateBotChat(ctx, main); err != nil || fresh.SessionID == old.SessionID {
		t.Fatal("main inherited its previous owner", fresh, err)
	}
}

func TestBotChatContinuationBudgetAcrossRestart(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	intent := botIntent(t, s)
	chat, err := s.CreateBotChat(ctx, BotChat{ID: "side", BotID: intent.BotID, AuthorityRevision: intent.AuthorityRevision, Title: "side"})
	if err != nil {
		t.Fatal(err)
	}
	intent.ChatID = chat.ID
	for i, choice := range []string{"cancel", "short"} {
		intent.ID, intent.OperationID = fmt.Sprintf("turn%d", i), fmt.Sprintf("op%d", i)
		claim := claimBot(t, s, intent)
		start := RunStart{RunID: fmt.Sprintf("run%d", i), BotTurn: &claim, BotChat: &chat, BotRequestLimit: 2, BotToolLimit: 1,
			Input: &protocol.Message{Role: "user", Content: "choose"}}
		row, _, err := s.BeginRun(ctx, chat.SessionID, start)
		if err != nil {
			t.Fatal(err)
		}
		o := RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
		commit := cardToolCommit(t, WithBotTurn(ctx, claim, o), s, o, cardChoice)
		commitCardForTest(t, s, commit)
		finishCardRun(t, s, o)
		if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetBotChatArchived(ctx, chat, true); !errors.Is(err, ErrBotBusy) {
			t.Fatal("archived pending card", err)
		}
		card := mustReadCard(t, s, commit.Sentinel.ID)
		if _, err := answerForTest(s, ctx, card, choice, "answer-"+choice); err != nil {
			t.Fatal(err)
		}
	}
	intent.ID, intent.OperationID = "overwrite", "overwrite-op"
	if _, err := s.ClaimBotTurn(ctx, intent); !errors.Is(err, ErrBotBusy) {
		t.Fatal("overwrote a ready decision", err)
	}
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	next, err := db.NextDirectContinuation(ctx)
	if err != nil || next.SessionID != chat.SessionID {
		t.Fatal(next, err)
	}
	claimed, left, err := db.ClaimDirectContinuation(ctx, next, true)
	if err != nil || left != 1 {
		t.Fatal("incorrect chain allowance", left, err)
	}
	if page, err := db.BotChats(ctx, chat.BotID, chat.AuthorityRevision, "", 1, nil); err != nil || !page.Busy || page.TurnID != "" {
		t.Fatal("admitting continuation did not hold the slot", page, err)
	}
	if _, err := db.SetBotChatArchived(ctx, chat, true); !errors.Is(err, ErrBotBusy) {
		t.Fatal("archived admitting decision", err)
	}
	if _, _, err := db.BeginRun(ctx, chat.SessionID, RunStart{RunID: "resume", BotTurn: &claimed, BotRequestLimit: 8, BotToolLimit: 8}); err != nil {
		t.Fatal(err)
	}
	if page, err := db.BotChats(ctx, chat.BotID, chat.AuthorityRevision, chat.ID, 1, nil); err != nil || !page.Busy || page.TurnID != claimed.ID || page.Running != chat || len(page.Chats) != 0 {
		t.Fatal("resumed chat was not located by admitted session", page, err)
	}
	if spent, tools, left, toolLeft, err := db.BotTurnRemainder(ctx, chat.SessionID); err != nil || spent != 1 || tools != 1 || left != 1 || toolLeft != 0 {
		t.Fatal("card or restart replenished the budget", spent, tools, left, toolLeft, err)
	}
}

func TestBotChatSentinelCardsResetAcrossExplicitUserTurns(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	intent := botIntent(t, s)
	chat, err := s.CreateBotChat(ctx, BotChat{ID: "main", BotID: intent.BotID, AuthorityRevision: intent.AuthorityRevision, Title: "Muse"})
	if err != nil {
		t.Fatal(err)
	}
	intent.ChatID = chat.ID
	begin := func(previous Card) (BotTurn, RunOwner) {
		t.Helper()
		var claim BotTurn
		start := RunStart{BotRequestLimit: 4, BotToolLimit: 3}
		if previous.ID == "" {
			intent.ID, intent.OperationID = newGoalID("turn_"), newGoalID("op_")
			claim = claimBot(t, s, intent)
			start.BotChat, start.Input = &chat, &protocol.Message{Role: "user", Content: "Review"}
		} else {
			next, err := s.NextDirectContinuation(ctx)
			if err != nil || next.ID == "" || next.ID != previous.ContinuationID || next.SessionID != chat.SessionID {
				t.Fatal("wrong continuation", next, err)
			}
			claim, _, err = s.ClaimDirectContinuation(ctx, next, true)
			if err != nil {
				t.Fatal(err)
			}
		}
		start.RunID, start.BotTurn = newGoalID("run_"), &claim
		row, _, err := s.BeginRun(ctx, chat.SessionID, start)
		if err != nil {
			t.Fatal(err)
		}
		return claim, RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
	}
	ask := func(previous Card, choice string) Card {
		t.Helper()
		claim, owner := begin(previous)
		commit := cardToolCommit(t, WithBotTurn(ctx, claim, owner), s, owner, cardConfirm)
		commitCardForTest(t, s, commit)
		finishCardRun(t, s, owner)
		if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, ""); err != nil {
			t.Fatal(err)
		}
		if choice == "" {
			if got, err := s.BotTurn(ctx, claim.ID); err != nil || got.State != "blocked" || got.Reason != "repeated_decision_request" {
				t.Fatal("third question", got, err)
			}
			if _, err := s.Card(ctx, commit.Sentinel.ID); !errors.Is(err, ErrNotFound) {
				t.Fatal("blocked question visible", err)
			}
			return Card{}
		}
		card := mustReadCard(t, s, commit.Sentinel.ID)
		answer, err := answerForTest(s, ctx, card, choice, newGoalID("answer_"))
		if err != nil || answer.SessionID != chat.SessionID {
			t.Fatal(answer, err)
		}
		return answer
	}

	rejected := ask(Card{}, "reject")
	if rejected.State != "rejected" || rejected.ContinuationID != "" {
		t.Fatal(rejected)
	}
	// Rejection creates no continuation. Check the breaker against the
	// persisted decision before an explicit input can replace its root.
	checkRejectedCardLimit(t, s, rejected)
	for range 10 {
		answer := ask(Card{}, "confirm")
		claim, owner := begin(answer)
		finish(t, s, owner.SessionID, "completed")
		if _, err := s.RecordRunOutcome(ctx, owner, "completed", verify.Report{}, "", true, 0); err != nil {
			t.Fatal(err)
		}
		if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, ""); err != nil {
			t.Fatal(err)
		}
	}
	first := ask(Card{}, "confirm")
	second := ask(first, "confirm")
	ask(second, "")
}

func checkRejectedCardLimit(t *testing.T, s *Store, rejected Card) {
	t.Helper()
	r, err := readCard(t.Context(), s.db, `WHERE s.card_id=?`, rejected.ID)
	if err != nil {
		t.Fatal(err)
	}
	if allowed, err := r.withinCardLimit(t.Context(), s.db); err != nil || allowed {
		t.Fatal("allowed a repeat after rejection", err)
	}
}

func TestCardDirectMissingRoot(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	card := directCardForTest(t, s, false, 4)
	r, err := readCard(ctx, s.db, `WHERE s.card_id=?`, card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if allowed, err := r.withinCardLimit(ctx, s.db); err != nil || !allowed {
		t.Fatal("second one-shot question denied", err)
	}
	recSQL(t, s, `DELETE FROM bot_turn_limits WHERE session_id=?`, card.SessionID)
	if allowed, err := r.withinCardLimit(ctx, s.db); err != nil || allowed {
		t.Fatal("missing root granted a fresh chain", err)
	}
}

func TestCardGoalSessionPublicationLimit(t *testing.T) {
	ctx := t.Context()
	t.Run("rejection", func(t *testing.T) {
		s, p := goalFixture(t)
		_, id := settleCardGoal(t, s, readyGoal(t, s, p), cardConfirm)
		answer, err := answerForTest(s, ctx, mustReadCard(t, s, id), "reject", "decline")
		if err != nil || answer.State != "rejected" {
			t.Fatal(answer, err)
		}
		checkRejectedCardLimit(t, s, answer)
	})
	s, p := goalFixture(t)
	p.Limits.Attempts, p.Limits.Tools = 10, 10
	g := readyGoal(t, s, p)
	for i := 0; i <= 8; i++ {
		// Advance the evidence watermark after every pair, including the
		// eighth question, so only the Session cap can block the ninth.
		if i > 0 && i%2 == 0 {
			recSQL(t, s, `UPDATE goal_episodes SET high_water=? WHERE episode_id=?`, (1<<(i/2))-1, g.EpisodeID)
		}
		next, id := settleCardGoal(t, s, g, cardConfirm)
		if i == 8 {
			if next.State != "blocked" || next.Reason != "repeated_decision_request" {
				t.Fatal("ninth Goal question", next)
			}
			break
		}
		answer, err := answerForTest(s, ctx, mustReadCard(t, s, id), "confirm", fmt.Sprintf("answer%d", i))
		if err != nil || answer.ContinuationState != "ready" {
			t.Fatal(answer, err)
		}
		g, err = s.Goal(ctx, g.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestBotBindingAuthorityAndIncarnation(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.BotAuthority(ctx, "muse"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordinary workspace acquired authority: %v", err)
	}
	intent := botIntent(t, s)
	if _, err := s.EnableBot(ctx, "another", "other", 1, time.Time{}); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("retargeted Home: %v", err)
	}
	b := BotBinding{ID: "binding", BotID: intent.BotID, WorkspaceID: "work", CanonicalPath: t.TempDir(), DBIncarnation: "db1", AuthorityRevision: intent.AuthorityRevision}
	intent.BindingID = b.ID
	if _, err := s.ClaimBotTurn(ctx, intent); !errors.Is(err, ErrBotAuthority) {
		t.Fatalf("claim without binding: %v", err)
	}
	for range 2 {
		if err := s.PutBotBinding(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	changed := b
	changed.DBIncarnation = "db2"
	if err := s.PutBotBinding(ctx, changed); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("retargeted binding: %v", err)
	}
	changed.ID = "replacement"
	if err := s.PutBotBinding(ctx, changed); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("two active bindings for a workspace: %v", err)
	}
	if err := s.BlockBotBinding(ctx, b.ID, b.AuthorityRevision+1, "trust_lost"); !errors.Is(err, ErrBotAuthority) {
		t.Fatalf("wrong revision revoked binding: %v", err)
	}
	claim := claimBot(t, s, intent)
	if err := s.BlockBotBinding(ctx, b.ID, b.AuthorityRevision, "trust_lost"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutBotBinding(ctx, b); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("revived revoked binding: %v", err)
	}
	if err := s.PutBotBinding(ctx, changed); err != nil {
		t.Fatal(err)
	}
	gapSession(t, s, "s", "created", "")
	if _, _, err := s.BeginRun(ctx, "s", RunStart{RunID: "run1", BotTurn: &claim, Input: &protocol.Message{Role: "user", Content: "work"}}); !errors.Is(err, ErrBotAuthority) {
		t.Fatalf("binding replacement authorized old intent: %v", err)
	}
	if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, "admission_failed"); err != nil {
		t.Fatal(err)
	}
	a, err := s.EnableBot(ctx, intent.BotID, "new-owner", math.MaxUint64, time.Time{})
	if err != nil || a.Revision <= b.AuthorityRevision {
		t.Fatalf("replacement authority: %+v %v", a, err)
	}
	if err := s.RevokeBot(ctx, a.BotID, b.AuthorityRevision, "revoked"); !errors.Is(err, ErrBotAuthority) {
		t.Fatalf("stale revoke: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.BotAuthority(ctx, a.BotID); err != nil || got != a || got.Generation != math.MaxUint64 || got.Revoked {
		t.Fatalf("reopened authority: %+v %v", got, err)
	}
	bindings, err := s.BotBindings(ctx, a.BotID)
	if err != nil || len(bindings) != 2 || bindings[0].Reason != "trust_lost" || bindings[1].Reason != "authority_replaced" ||
		bindings[0].State != "blocked" || bindings[1].State != "blocked" || bindings[1].DBIncarnation != "db2" {
		t.Fatalf("reopened bindings: %+v %v", bindings, err)
	}
	intent.AuthorityRevision, intent.BindingID = a.Revision, changed.ID
	if _, err := s.ClaimBotTurn(ctx, intent); !errors.Is(err, ErrBotAuthority) {
		t.Fatalf("grant implicitly transferred binding: %v", err)
	}
}

func TestBotTurnConcurrentClaimAndReplay(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	one := botIntent(t, s)
	peer, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	two := one
	two.OperationID, two.ID = "other", "second"
	type result struct {
		claim BotTurn
		err   error
	}
	results := make(chan result, 2)
	gate := make(chan struct{})
	for store, intent := range map[*Store]BotTurn{s: one, peer: two} {
		go func() {
			<-gate
			claim, err := store.ClaimBotTurn(ctx, intent)
			results <- result{claim, err}
		}()
	}
	close(gate)
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || !errors.Is(loser.err, ErrBotBusy) || winner.claim.Fence <= 0 || winner.claim.State != "pending" {
		t.Fatalf("concurrent runners: %+v %+v", winner, loser)
	}
	if winner.claim.ID != one.ID {
		one, two = two, one
	}
	one.ID, one.LeaseUntil = "fresh-id", time.Now().Add(time.Hour)
	if replay := claimBot(t, peer, one); replay != winner.claim {
		t.Fatalf("duplicate operation renewed lease or changed identity: %+v", replay)
	}
	one.IntentDigest = "hmac-" + sha("b")
	if _, err := s.ClaimBotTurn(ctx, one); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("accepted different intent: %v", err)
	}
	if err := s.SettleBotTurn(ctx, winner.claim.ID, winner.claim.Fence, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if got, err := peer.BotTurnByOperation(ctx, winner.claim.OperationID); err != nil || got.State != "cancelled" || got.SessionID != "" {
		t.Fatalf("pending cancellation: %+v %v", got, err)
	}
	next := claimBot(t, peer, two)
	if next.Fence <= winner.claim.Fence {
		t.Fatal("fence reused")
	}
	if err := s.SettleBotTurn(ctx, next.ID, winner.claim.Fence, "cancelled"); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("stale runner changed next turn: %v", err)
	}
	if got, err := s.BotTurn(ctx, next.ID); err != nil || got != next {
		t.Fatalf("successor changed: %+v %v", got, err)
	}
}

func TestBotTurnBeginRunAtomicity(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	claim := claimBot(t, s, botIntent(t, s))
	gapSession(t, s, "s", "created", "")
	start := RunStart{RunID: "run1", BotTurn: &claim, Input: &protocol.Message{Role: "user", Content: "never visible"}}
	refused := func(want error) {
		t.Helper()
		if _, _, err := s.BeginRun(ctx, "s", start); err == nil || (want != nil && !errors.Is(err, want)) {
			t.Fatalf("BeginRun err=%v, want %v", err, want)
		}
		row, err := s.Get(ctx, "s")
		if err != nil || row.Status != "created" || row.RunEpoch != 0 || row.CurrentRunID != "" || newest(t, s, "s") != -1 ||
			qInt(t, s.db, `SELECT count(*) FROM session_checkpoints WHERE session_id='s'`) != 0 {
			t.Fatalf("partial Run: %+v %v", row, err)
		}
		if got, err := s.BotTurn(ctx, claim.ID); err != nil || got.State != "pending" || got.SessionID != "" || got.Epoch != 0 || got.RunID != "" {
			t.Fatalf("partial link: %+v %v", got, err)
		}
	}
	start.CommitGuard = func(context.Context, func() error) error { return ErrBotAuthority }
	refused(ErrBotAuthority)
	start.CommitGuard = nil
	claim.Fence++
	refused(ErrBotConflict)
	claim.Fence--
	claim.SessionID = "elsewhere"
	refused(ErrBotConflict)
	claim.SessionID = ""
	recSQL(t, s, `CREATE TRIGGER refuse_turn_link AFTER UPDATE ON bot_turns BEGIN SELECT RAISE(ABORT,'refused link'); END`)
	refused(nil)
	recSQL(t, s, `DROP TRIGGER refuse_turn_link`)
	if err := s.RevokeBot(ctx, claim.BotID, claim.AuthorityRevision, "lost"); err != nil {
		t.Fatal(err)
	}
	refused(ErrBotAuthority)
}

func TestBotTurnRequestRechecksClaimAfterBeginRun(t *testing.T) {
	for _, mode := range []string{"missing", "stale", "epoch", "run", "expired", "revoked", "live"} {
		t.Run(mode, func(t *testing.T) {
			s := provStore(t)
			ctx := t.Context()
			claim := claimBot(t, s, botIntent(t, s))
			o := startBot(t, s, claim)
			a := mainAdmission(o.SessionID, "ask")
			switch mode {
			case "stale":
				claim.Fence++
			case "epoch":
				o.Epoch++
			case "run":
				o.RunID = "another"
			case "expired":
				recSQL(t, s, "UPDATE bot_turns SET lease_until=? WHERE turn_id=?", time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), claim.ID)
			case "revoked":
				if err := s.RevokeBot(ctx, claim.BotID, claim.AuthorityRevision, "revoked"); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "missing" {
				ctx = WithBotTurn(ctx, claim, o)
			}
			_, err := s.AdmitRequest(ctx, a)
			if mode == "live" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || count(t, s, `SELECT count(*) FROM request_envelopes`) != 0 {
				t.Fatal("request admitted without the live owner", err)
			}
		})
	}
}

func TestBotTurnSettleExactOwner(t *testing.T) {
	for _, want := range []string{"completed", "blocked", "cancelled"} {
		t.Run(want, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			intent := botIntent(t, s)
			b := BotBinding{ID: "target", BotID: intent.BotID, WorkspaceID: "work", CanonicalPath: t.TempDir(), DBIncarnation: "db1", AuthorityRevision: intent.AuthorityRevision}
			if err := s.PutBotBinding(ctx, b); err != nil {
				t.Fatal(err)
			}
			intent.BindingID = b.ID
			claim := claimBot(t, s, intent)
			owner := startBot(t, s, claim)
			if want != "completed" {
				if err := s.BlockBotBinding(ctx, b.ID, b.AuthorityRevision, "trust_lost"); err != nil {
					t.Fatal(err)
				}
			}
			if want == "cancelled" {
				recSQL(t, s, `UPDATE sessions SET status='interrupted',error_json='{"kind":"cancelled"}'`)
			} else {
				finish(t, s, owner.SessionID, "completed")
				if _, err := s.RecordRunOutcome(ctx, owner, "completed", verify.Report{}, "", true, 0); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence+1, ""); !errors.Is(err, ErrBotConflict) {
				t.Fatalf("wrong fence accepted: %v", err)
			}
			for _, reason := range []string{"", "late_failure"} {
				if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, reason); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := s.BotTurn(ctx, claim.ID); err != nil || got.State != want {
				t.Fatalf("settled %+v %v; want %s", got, err, want)
			}
		})
	}
}

func TestBotTurnRecoveryAndIsolation(t *testing.T) {
	for _, tc := range []struct{ crash, want string }{
		{"intent", "blocked"}, {"admitted", "interrupted"}, {"cancelled", "cancelled"}, {"failed", "failed"},
		{"waiting_gate", "blocked"}, {"missing_receipt", "blocked"}, {"unclean", "blocked"}, {"completed", "completed"},
		{"superseded", "blocked"}, {"revoked", "blocked"}, {"source_fenced", "blocked"}, {"expired_grant", "blocked"}, {"expired_lease", "blocked"},
	} {
		t.Run(tc.crash, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			intent := botIntent(t, s)
			claim := claimBot(t, s, intent)
			if tc.crash != "intent" {
				owner := startBot(t, s, claim)
				linked, err := s.BotTurnByOperation(ctx, claim.OperationID)
				if err != nil || linked.State != "running" || linked.SessionID != owner.SessionID || linked.Epoch != owner.Epoch || linked.RunID != owner.RunID {
					t.Fatalf("admission lost: %+v %v", linked, err)
				}
				if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, "cancelled"); !errors.Is(err, ErrBotBusy) {
					t.Fatalf("released live runner on unconfirmed stop: %v", err)
				}
				a := mainAdmission(owner.SessionID, "request")
				a.LastSeq = i64(0)
				if _, err := s.AdmitRequest(WithBotTurn(ctx, claim, owner), a); err != nil {
					t.Fatal(err)
				}
				if tc.crash != "admitted" {
					if _, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, assistant("PRIVATE-ANSWER"), "PRIVATE-THOUGHT", nil); err != nil {
						t.Fatal(err)
					}
				}
				switch tc.crash {
				case "admitted": // leave the request and Run unsettled
				case "cancelled":
					recSQL(t, s, `UPDATE sessions SET status='interrupted',error_json='{"kind":"cancelled","message":"PRIVATE-ERROR"}'`)
				case "failed", "waiting_gate":
					finish(t, s, owner.SessionID, tc.crash)
				default:
					finish(t, s, owner.SessionID, "completed")
					if tc.crash != "missing_receipt" {
						if _, err := s.RecordRunOutcome(ctx, owner, "completed", verify.Report{}, "", tc.crash != "unclean", 0); err != nil {
							t.Fatal(err)
						}
					}
				}
				switch tc.crash {
				case "superseded":
					recSQL(t, s, `UPDATE sessions SET run_epoch=2,current_run_id='newer'`)
				case "revoked":
					if err := s.RevokeBot(ctx, claim.BotID, claim.AuthorityRevision, "revoked"); err != nil {
						t.Fatal(err)
					}
				case "source_fenced":
					addFence(t, s, "session", owner.SessionID)
				case "expired_grant":
					recSQL(t, s, `UPDATE bot_authority SET expires_at='2000-01-01T00:00:00Z'`)
				case "expired_lease":
					recSQL(t, s, `UPDATE bot_turns SET lease_until='2000-01-01T00:00:00Z'`)
					if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, ""); !errors.Is(err, ErrBotAuthority) {
						t.Fatalf("expired worker settled: %v", err)
					}
					next := intent
					next.ID, next.OperationID = "next", "next-op"
					if _, err := s.ClaimBotTurn(ctx, next); !errors.Is(err, ErrBotBusy) {
						t.Fatalf("took over expired lease: %v", err)
					}
				}
			}
			dir := filepath.Dir(s.Path())
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if tc.crash != "intent" {
				if err := reopened.ReconcileOnOpen(ctx, "private"); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := reopened.RecoverBotTurns(ctx, claim.BotID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := reopened.BotTurnByOperation(ctx, intent.OperationID)
			if err != nil || got.ID != claim.ID || got.State != tc.want || got.Fence != claim.Fence {
				t.Fatalf("recovered Turn: %+v %v; want %s", got, err, tc.want)
			}
			if tc.crash == "intent" && qInt(t, reopened.db, `SELECT count(*) FROM sessions`) != 0 {
				t.Fatal("recovery dispatched an unadmitted intent")
			}
			if tc.crash == "admitted" && qInt(t, reopened.db, `SELECT count(*) FROM request_envelopes WHERE state='unknown'`) != 1 {
				t.Fatal("abandoned request was retried or considered settled")
			}
			if tc.crash == "completed" || tc.crash == "intent" {
				if replay := claimBot(t, reopened, intent); replay != got {
					t.Fatalf("replayed operation changed after crash: %+v", replay)
				}
			}
			if strings.Contains(fmt.Sprint(got), "PRIVATE-") {
				t.Fatal("private text escaped into recovery")
			}
			if tc.crash == "completed" {
				if display, err := reopened.DisplayThoughts(ctx, "private", 0, 1); err != nil || display[1] != "PRIVATE-THOUGHT" {
					t.Fatalf("display column changed: %v %v", display, err)
				}
				if err := reopened.EachMessageFrom(ctx, "private", 0, func(m Message) error {
					if strings.Contains(string(m.JSON), "PRIVATE-THOUGHT") {
						t.Fatal("display thought copied into model input")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
