package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/protocol"
)

const cardConfirm = `{"kind":"confirm","title":"Continue?","expiresInSeconds":120}`
const cardChoice = `{"kind":"choice","title":"Report format?","options":[{"id":"short","label":"Summary"},{"id":"long","label":"Details","actionRef":"action:continue"},{"id":"hold","label":"Pause","actionRef":"action:pause"}]}`

func TestCardStrictDisplayAndActions(t *testing.T) {
	for _, raw := range []string{cardConfirm, cardChoice, `{"kind":"confirm","title":"继续？","confirmLabel":"好","cancelLabel":"否","actionRef":"action:pause","expiresInSeconds":60}`} {
		p, err := parseCard(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if p.Kind == "choice" {
			if action, err := p.selectedAction("hold"); err != nil || action != "action:pause" {
				t.Fatal(action, err)
			}
			if _, err := p.selectedAction("confirm"); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invented action: %v", err)
			}
		}
	}
	for _, raw := range []string{
		`{"kind":"html","title":"x"}`, `{"kind":"confirm","title":" "}`, `{"kind":"confirm","title":"x","Title":"y"}`,
		`{"kind":"confirm","title":"x","title":"y"}`, `{"kind":"confirm","title":"x","actionRef":"action:approve-routine"}`,
		`{"kind":"confirm","title":"x","expiresInSeconds":0}`, `{"kind":"confirm","title":"x","expiresInSeconds":604801}`,
		`{"kind":"confirm","title":"x","options":[]}`, `{"kind":"confirm","title":"x","message":null}`,
		`{"kind":"confirm","title":"x","permissions":["bash"]}`, `{"kind":"confirm","title":"x","message":"<script>"}`,
		`{"kind":"confirm","title":"file:///tmp/action"}`, `{"kind":"confirm","title":"x","message":"\u0070assword=not-for-display"}`,
		`{"kind":"confirm","title":"` + strings.Repeat("好", 121) + `"}`, `{"kind":"confirm","title":"x","message":"` + strings.Repeat("x", 4097) + `"}`,
		`{"kind":"choice","title":"x","options":[{"id":"one","label":"x"}]}`,
		strings.Replace(cardChoice, `"long"`, `"short"`, 1), strings.Replace(cardChoice, `"short"`, `"cancel"`, 1),
		strings.Replace(cardChoice, `"long"`, `"bad id"`, 1), strings.Replace(cardChoice, `"long"`, `"long","id":"swap"`, 1),
		strings.Replace(cardChoice, `"options"`, `"actionRef":"","options"`, 1), strings.Replace(cardChoice, `"action:pause"`, `"shell:run"`, 1),
		cardChoice + `{}`, strings.Repeat(" ", 16<<10) + cardConfirm,
	} {
		if _, err := parseCard(json.RawMessage(raw)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid card %.80s: %v", raw, err)
		}
	}
}

func cardToolCommit(t *testing.T, ctx context.Context, s *Store, o RunOwner, raw string) ToolCommit {
	t.Helper()
	stage, err := PrepareSentinel("show_card", json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	call := protocol.ToolCall{ID: "call_" + stage.ID, Name: stage.Tool, Arguments: stage.Args}
	request := mainAdmission(o.SessionID, "request_"+stage.ID)
	request.RunID = o.RunID
	request.LastSeq = i64(int64(count(t, s, `SELECT max(seq) FROM session_messages WHERE session_id=?`, o.SessionID)))
	if _, err = s.AdmitRequest(ctx, request); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendAnsweredForRun(ctx, o, request.RequestID, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}, "", nil); err != nil {
		t.Fatal(err)
	}
	id := "exec_" + stage.ID
	if err = s.AdmitExecution(ctx, ExecutionAdmission{ExecutionID: id, RequestID: request.RequestID, SessionID: o.SessionID, RunID: o.RunID, ToolCallID: call.ID, ToolName: stage.Tool, ArgsDigest: "sha256:" + sha256SumHex(raw)}); err != nil {
		t.Fatal(err)
	}
	ok := true
	return ToolCommit{SessionID: o.SessionID, RunID: o.RunID, Owner: o, OK: &ok, Sentinel: stage, Execution: &ExecutionResult{ExecutionID: id, Outcome: OutcomeComplete, Coverage: CoverageComplete},
		Message: protocol.Message{Role: "tool", Name: stage.Tool, ToolCallID: call.ID, Content: `{"cardId":"` + stage.ID + `","state":"staged","requiresHumanDecision":true}`}}
}

func commitCardForTest(t *testing.T, s *Store, commit ToolCommit) {
	t.Helper()
	ctx := t.Context()
	if _, _, err := s.CommitToolResult(ctx, commit); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Card(ctx, commit.Sentinel.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("staged body visible", err)
	}
	if _, _, err := s.CommitToolResult(ctx, commit); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("duplicated execution", err)
	}
}

func finishCardRun(t *testing.T, s *Store, o RunOwner) {
	t.Helper()
	ctx := t.Context()
	status := "interrupted"
	stop := json.RawMessage(`{"kind":"sentinel:card_pending"}`)
	if err := s.Update(ctx, o.SessionID, Patch{Owner: &o, Status: &status, Error: &stop}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRunOutcome(ctx, o, status, verify.Report{}, "", true, -1); err != nil {
		t.Fatal(err)
	}
}

func mustReadCard(t *testing.T, s *Store, id string) Card {
	t.Helper()
	r, err := s.Card(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func directCardForTest(t *testing.T, s *Store, bound bool, requests int) Card {
	t.Helper()
	ctx := t.Context()
	intent := botIntent(t, s)
	if bound {
		intent.BindingID = "binding"
		if err := s.PutBotBinding(ctx, BotBinding{ID: intent.BindingID, BotID: intent.BotID, WorkspaceID: "workspace", CanonicalPath: t.TempDir(), DBIncarnation: "db1", AuthorityRevision: intent.AuthorityRevision}); err != nil {
			t.Fatal(err)
		}
	}
	claim := claimBot(t, s, intent)
	gapSession(t, s, "private", "created", "")
	deadline := claim.LeaseUntil.Add(-10 * time.Second)
	row, _, err := s.BeginRun(ctx, "private", RunStart{RunID: "run1", BotTurn: &claim, BotRequestLimit: requests, BotToolLimit: 8, BotDeadline: deadline, Input: &protocol.Message{Role: "user", Content: "Review"}})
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
	r := mustReadCard(t, s, commit.Sentinel.ID)
	if r.State != "pending" || r.TurnID != claim.ID || r.GoalID != "" || r.ExpiresMS != deadline.UnixMilli() {
		t.Fatal(r)
	}
	return r
}

func answerForTest(s *Store, ctx context.Context, r Card, choice, op string) (Card, error) {
	return s.AnswerCard(ctx, r.ID, r.Revision, r.Digest, choice, "owner", op, "hmac-"+sha("c"))
}

func TestCardDirectConcurrentReplayAndAuthority(t *testing.T) {
	ctx := t.Context()
	s := provStore(t)
	r := directCardForTest(t, s, true, 8)
	if _, err := answerForTest(s, ctx, r, "unknown", "bad"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	stale := r
	stale.Revision--
	if _, err := answerForTest(s, ctx, stale, "short", "bad"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	stale = r
	stale.Digest = sha("d")
	if _, err := answerForTest(s, ctx, stale, "short", "bad"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	winners := make(chan Card, 2)
	for _, choice := range []string{"short", "long"} {
		wg.Go(func() {
			answer, err := answerForTest(s, ctx, r, choice, choice)
			if err == nil {
				winners <- answer
			} else if !errors.Is(err, ErrBotConflict) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatalf("winners=%d", len(winners))
	}
	win := <-winners
	if win.DecisionID == "" || win.ContinuationID == "" || win.ContinuationState != "ready" || win.State != "answered" {
		t.Fatal(win)
	}
	replay, err := answerForTest(s, ctx, r, win.ChoiceID, win.ChoiceID)
	if err != nil || replay.DecisionID != win.DecisionID || replay.ContinuationID != win.ContinuationID {
		t.Fatal(replay, err)
	}
	if _, err = answerForTest(s, ctx, r, "hold", win.ChoiceID); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	if _, err = s.AnswerCard(ctx, r.ID, r.Revision, r.Digest, win.ChoiceID, "other", win.ChoiceID, "hmac-"+sha("c")); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	if _, err = s.AnswerCard(ctx, r.ID, r.Revision, r.Digest, win.ChoiceID, "owner", win.ChoiceID, "hmac-"+sha("a")); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM sentinel_decisions`) != 1 || count(t, s, `SELECT count(*) FROM sentinel_continuations`) != 1 || count(t, s, `SELECT count(*) FROM goals`) != 0 {
		t.Fatal("duplicate or fabricated owner")
	}
	if err = s.BlockBotBinding(ctx, r.BindingID, r.AuthorityRevision, "trust_lost"); err != nil {
		t.Fatal(err)
	}
	if got := mustReadCard(t, s, r.ID); got.State != "answered" || got.ContinuationState != "invalidated" {
		t.Fatal(got)
	}
	if _, err = answerForTest(s, ctx, r, win.ChoiceID, win.ChoiceID); !errors.Is(err, ErrBotAuthority) {
		t.Fatal(err)
	}
}

func TestCardTurnExhaustionAndIsolation(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	r := directCardForTest(t, s, false, 1)
	other := provStore(t)
	if _, err := other.Card(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("cross-home display", err)
	}
	if _, err := answerForTest(other, ctx, r, "short", "foreign"); !errors.Is(err, ErrNotFound) {
		t.Fatal("cross-home answer", err)
	}
	answer, err := answerForTest(s, ctx, r, "short", "mine")
	if err != nil || answer.State != "answered" || answer.DecisionID == "" || answer.ContinuationState != "invalidated" {
		t.Fatal(answer, err)
	}
	if turn, err := s.BotTurn(ctx, r.TurnID); err != nil || turn.State != "blocked" || turn.Reason != "budget_exhausted" {
		t.Fatal(turn, err)
	}
	if due, err := s.NextCardDue(ctx); err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
	addFence(t, s, "privacy", r.SessionID)
	if count(t, s, `SELECT count(*) FROM sentinel_decisions WHERE choice_id!=''`) != 0 || count(t, s, `SELECT count(*) FROM sentinel_cards WHERE presentation_json IS NOT NULL`) != 0 {
		t.Fatal("retained choice after private deletion")
	}
}

func TestCardTurnExpiryRevocationAndPrivacy(t *testing.T) {
	for _, mode := range []string{"expiry", "revoked", "retracted", "privacy", "changed_display", "late_answer"} {
		t.Run(mode, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			r := directCardForTest(t, s, false, 8)
			due, err := s.NextCardDue(ctx)
			if err != nil || due.UnixMilli() != r.ExpiresMS {
				t.Fatal(due, err)
			}
			switch mode {
			case "expiry":
				if err = s.ExpireCards(ctx, due.Add(-time.Millisecond)); err != nil || mustReadCard(t, s, r.ID).State != "pending" {
					t.Fatal(err)
				}
				if err = s.ExpireCards(ctx, due); err != nil || mustReadCard(t, s, r.ID).State != "expired" {
					t.Fatal(err)
				}
			case "revoked":
				if err = s.RevokeBot(ctx, r.BotID, r.AuthorityRevision, "revoked"); err != nil {
					t.Fatal(err)
				}
				if got := mustReadCard(t, s, r.ID); got.State != "invalidated" {
					t.Fatal(got)
				}
			case "retracted", "privacy":
				if mode == "privacy" {
					addFence(t, s, "privacy", r.SessionID)
				} else if _, err = s.RevokeSession(ctx, r.SessionID, "withdrawn"); err != nil {
					t.Fatal(err)
				}
				if ids, err := s.CardIDs(ctx, "", 10); err != nil || len(ids) != 0 {
					t.Fatal(ids, err)
				}
				if _, err := s.Card(ctx, r.ID); !errors.Is(err, ErrNotFound) || count(t, s, `SELECT count(*) FROM sentinel_cards WHERE presentation_json IS NOT NULL`) != 0 {
					t.Fatal(err)
				}
			case "changed_display":
				recSQL(t, s, `UPDATE sentinel_cards SET presentation_json=json_set(presentation_json,'$.options[0].label','Changed')`)
			case "late_answer":
				// Move an otherwise valid signed question into the past, without running the scheduler.
				row, err := readCard(ctx, s.db, `WHERE s.card_id=?`, r.ID)
				if err != nil {
					t.Fatal(err)
				}
				row.ExpiresMS = time.Now().UnixMilli() - 1
				r.Digest = row.decisionDigest()
				recSQL(t, s, `UPDATE sentinel_cards SET expires_ms=?,decision_digest=? WHERE card_id=?`, row.ExpiresMS, r.Digest, r.ID)
			}
			if _, err := answerForTest(s, ctx, r, "short", "respond"); err == nil || count(t, s, `SELECT count(*) FROM sentinel_decisions`) != 0 {
				t.Fatal("late decision", err)
			}
			if mode != "changed_display" {
				if turn, err := s.BotTurn(ctx, r.TurnID); err != nil || turn.State != "blocked" {
					t.Fatal(turn, err)
				}
			}
		})
	}
}

func cardGoalRun(t *testing.T, s *Store, g Goal, raw string) (GoalAttempt, ToolCommit) {
	t.Helper()
	ctx := t.Context()
	a, err := s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
	if err != nil {
		t.Fatal(err)
	}
	lease := a.Lease()
	start := RunStart{RunID: fmt.Sprintf("run%d", a.Ordinal), GoalLease: &lease}
	if a.Ordinal == 1 {
		start.Input = &protocol.Message{Role: "user", Content: g.Objective}
	}
	row, _, err := s.BeginRun(ctx, a.SessionID, start)
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
	commit := cardToolCommit(t, WithGoalLease(ctx, lease), s, owner, raw)
	commitCardForTest(t, s, commit)
	return a, commit
}

func settleCardGoal(t *testing.T, s *Store, g Goal, raw string) (Goal, string) {
	t.Helper()
	a, commit := cardGoalRun(t, s, g, raw)
	finishCardRun(t, s, commit.Owner)
	if err := s.SettleGoal(t.Context(), a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.Goal(t.Context(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got, commit.Sentinel.ID
}

func TestCardGoalRecoveryAndNoProgress(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	g := readyGoal(t, s, p)
	recSQL(t, s, `UPDATE goal_episodes SET stall_count=1 WHERE episode_id=?`, g.EpisodeID)
	a, commit := cardGoalRun(t, s, g, cardConfirm)
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.Reconcile(ctx, a.SessionID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = reopened.RecoverGoals(ctx, p.BotID); err != nil {
			t.Fatal(err)
		}
	}
	first := mustReadCard(t, reopened, commit.Sentinel.ID)
	if first.State != "pending" || first.GoalID != g.ID || first.TurnID != "" || first.SessionID != a.SessionID {
		t.Fatal(first)
	}
	if ids, err := reopened.CardIDs(ctx, "", 10); err != nil || len(ids) != 1 || ids[0] != first.ID {
		t.Fatal(ids, err)
	}
	for i := 1; i <= 2; i++ {
		answer, err := answerForTest(reopened, ctx, first, "confirm", fmt.Sprintf("answer%d", i))
		if err != nil || answer.ContinuationState != "ready" {
			t.Fatal(answer, err)
		}
		current, err := reopened.Goal(ctx, g.ID)
		if err != nil || current.State != "ready" || current.EpisodeID != g.EpisodeID || current.Budget.Attempts != int64(i) || current.Budget.Requests != int64(i) || current.Budget.Tools != int64(i) {
			t.Fatal(current, err)
		}
		if count(t, reopened, `SELECT stall_count FROM goal_episodes WHERE episode_id=?`, g.EpisodeID) != 1 {
			t.Fatal("waiting reset stall counter")
		}
		next, id := settleCardGoal(t, reopened, current, fmt.Sprintf(`{"kind":"confirm","title":"Continue step %d?"}`, i+1))
		if got := mustReadCard(t, reopened, first.ID); got.ContinuationState != "consumed" {
			t.Fatal(got)
		}
		if i == 1 {
			first = mustReadCard(t, reopened, id)
			continue
		}
		if next.State != "blocked" || next.Reason != "repeated_decision_request" || count(t, reopened, `SELECT count(*) FROM sentinel_cards WHERE state='pending'`) != 0 {
			t.Fatal(next)
		}
	}
}

func TestSentinelManualToolStopsOnUnknownEffectOrEmptyBudget(t *testing.T) {
	for _, mode := range []string{"unknown", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			claim := claimBot(t, s, botIntent(t, s))
			gapSession(t, s, "private", "created", "")
			tools := 2
			if mode == "exhausted" {
				tools = 1
			}
			row, _, err := s.BeginRun(ctx, "private", RunStart{BotTurn: &claim, RunID: "run1", BotRequestLimit: 2, BotToolLimit: tools, Input: &protocol.Message{Role: "user", Content: "Review"}})
			if err != nil {
				t.Fatal(err)
			}
			o := RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
			ctx = WithBotTurn(ctx, claim, o)
			first := cardToolCommit(t, ctx, s, o, cardConfirm)
			first.Sentinel = nil
			*first.OK = false
			first.Execution.Outcome = OutcomeFailed
			first.Message.Content = "failed"
			if mode == "unknown" {
				first.Execution.Outcome = OutcomeUnknown
				first.Execution.Coverage = CoverageUnavailable
			}
			if _, _, err = s.CommitToolResult(ctx, first); err != nil {
				t.Fatal(err)
			}
			req := mainAdmission(o.SessionID, "another")
			req.LastSeq = i64(int64(count(t, s, `SELECT max(seq) FROM session_messages WHERE session_id=?`, o.SessionID)))
			if _, err = s.AdmitRequest(ctx, req); err != nil {
				t.Fatal(err)
			}
			call := protocol.ToolCall{ID: "next", Name: "show_card", Arguments: json.RawMessage(cardConfirm)}
			if _, err = s.AppendAnsweredForRun(ctx, o, req.RequestID, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}, "", nil); err != nil {
				t.Fatal(err)
			}
			err = s.AdmitExecution(ctx, ExecutionAdmission{SessionID: o.SessionID, RunID: o.RunID, RequestID: req.RequestID, ExecutionID: "denied", ToolCallID: call.ID, ToolName: call.Name, ArgsDigest: "sha256:" + sha256SumHex(cardConfirm)})
			if !errors.Is(err, ErrGoalBudget) || count(t, s, `SELECT count(*) FROM derived_origins WHERE kind='execution'`) != 1 {
				t.Fatal("second execution admitted", err)
			}
		})
	}
}

func TestCardToolCommitRollbackAndIncompleteCleanup(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	g := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	commit := cardToolCommit(t, WithGoalLease(ctx, a.Lease()), s, owner, cardConfirm)
	original := commit.Sentinel.Args
	commit.Sentinel.Args = json.RawMessage(cardChoice)
	if _, _, err := s.CommitToolResult(ctx, commit); !errors.Is(err, ErrRunAdmission) {
		t.Fatal("admission mismatch", err)
	}
	commit.Sentinel.Args = original
	recSQL(t, s, `CREATE TRIGGER fail_card_tool BEFORE INSERT ON session_messages WHEN NEW.role='tool' BEGIN SELECT RAISE(ABORT,'tool failure'); END`)
	if _, _, err := s.CommitToolResult(ctx, commit); err == nil {
		t.Fatal("failed tool committed")
	}
	if x, err := s.Execution(ctx, commit.Execution.ExecutionID); err != nil || x.Outcome != OutcomeAdmitted || count(t, s, `SELECT count(*) FROM sentinel_cards`) != 0 {
		t.Fatal("partial card transaction", x, err)
	}
	recSQL(t, s, `DROP TRIGGER fail_card_tool`)
	commitCardForTest(t, s, commit)
	status := "interrupted"
	stop := json.RawMessage(`{"kind":"sentinel:card_pending"}`)
	if err := s.Update(ctx, owner.SessionID, Patch{Owner: &owner, Status: &status, Error: &stop}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRunOutcome(ctx, owner, status, verify.Report{}, "", false, -1); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Goal(ctx, g.ID); err != nil || got.State != "blocked" || count(t, s, `SELECT count(*) FROM sentinel_cards WHERE state IN ('pending','staged')`) != 0 {
		t.Fatal("published without cleanup", got, err)
	}
}

func TestCardWatchKeepsAssignedEpisode(t *testing.T) {
	ctx := t.Context()
	s, g := newTestWatch(t)
	w := watchOne(t, s)
	if _, err := s.AppendRuntimeEvent(ctx, pluginapi.Event{SessionID: g.Source, ID: "review", Type: g.EventType}); err != nil {
		t.Fatal(err)
	}
	page, err := s.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: g.Source, After: w.After, Type: g.EventType})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.IngestWatchPage(ctx, w, g.Incarnation, page, time.Now()); err != nil {
		t.Fatal(err)
	}
	ready, err := s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	waiting, id := settleCardGoal(t, s, ready, cardConfirm)
	r := mustReadCard(t, s, id)
	if waiting.EpisodeID != ready.EpisodeID || r.SessionID == g.ControlSessionID {
		t.Fatal(waiting, r)
	}
	if _, err = answerForTest(s, ctx, r, "confirm", "watch_answer"); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM goal_events WHERE episode_id=? AND state='assigned'`, ready.EpisodeID) != 1 {
		t.Fatal("answer detached the watch event before source withdrawal")
	}
	if _, err = s.RevokeSession(ctx, g.Source, "withdrawn"); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.Goal(ctx, g.ID)
	if err != nil || blocked.State != "blocked" || blocked.Reason != "session_fenced" || blocked.EpisodeID != ready.EpisodeID || count(t, s, `SELECT count(*) FROM goal_events WHERE episode_id=? AND state='cancelled'`, ready.EpisodeID) != 1 || count(t, s, `SELECT count(*) FROM sentinel_continuations WHERE state='invalidated'`) != 1 {
		t.Fatal("source withdrawal did not cancel the assigned event and invalidate permission", blocked, err)
	}
	if _, err := s.Card(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatal("exposed retracted source", err)
	}
}

func TestCardGoalDecisionBoundaries(t *testing.T) {
	for _, mode := range []string{"pause", "reject", "cancel", "owner_cancel", "deadline", "expired_after_answer", "budget", "revoke_after_answer"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s, p := goalFixture(t)
			if mode == "budget" {
				p.Limits.Requests = 1
			}
			if mode == "deadline" {
				p.Limits.DeadlineMS = time.Now().Add(90 * time.Second).UnixMilli()
			}
			raw := cardConfirm
			if mode == "pause" {
				raw = cardChoice
			}
			g, id := settleCardGoal(t, s, readyGoal(t, s, p), raw)
			r := mustReadCard(t, s, id)
			if g.State != "awaiting_card" || g.ActiveAttempt != "" || r.State != "pending" {
				t.Fatal(g, r)
			}
			if _, err := s.GoalControl(ctx, g.ID, g.Revision, "resume"); !errors.Is(err, ErrInvalidTransition) {
				t.Fatal("bypassed decision", err)
			}
			var wantState, wantReason string
			switch mode {
			case "owner_cancel":
				controlGoal(t, s, g, "cancel")
				if _, err := answerForTest(s, ctx, r, "confirm", "late"); err == nil || mustReadCard(t, s, r.ID).State != "cancelled" {
					t.Fatal(err)
				}
				return
			case "deadline":
				if err := s.ExpireCards(ctx, time.UnixMilli(p.Limits.DeadlineMS)); err != nil || mustReadCard(t, s, r.ID).State != "expired" {
					t.Fatal(err)
				}
				wantState, wantReason = "budget_exhausted", "budget_deadline"
			default:
				choice := "confirm"
				switch mode {
				case "pause":
					choice, wantState, wantReason = "hold", "paused", "owner_paused"
				case "reject":
					choice, wantState, wantReason = "reject", "blocked", "owner_declined"
				case "cancel":
					choice, wantState, wantReason = "cancel", "blocked", "card_cancelled"
				case "budget":
					wantState, wantReason = "budget_exhausted", "budget_requests"
				case "expired_after_answer":
					wantState, wantReason = "blocked", "card_expired"
				case "revoke_after_answer":
					wantState, wantReason = "blocked", "authority_revoked"
				}
				answer, err := answerForTest(s, ctx, r, choice, "respond")
				if err != nil || answer.DecisionID == "" {
					t.Fatal(answer, err)
				}
				if mode == "expired_after_answer" {
					err = s.ExpireCards(ctx, time.UnixMilli(r.ExpiresMS))
				}
				if mode == "revoke_after_answer" {
					err = s.RevokeBot(ctx, r.BotID, r.AuthorityRevision, "authority_revoked")
				}
				if err != nil {
					t.Fatal(err)
				}
				got := mustReadCard(t, s, r.ID)
				if choice == "confirm" {
					if got.State != "answered" || got.ContinuationState != "invalidated" {
						t.Fatal(got)
					}
				} else if got.ContinuationID != "" {
					t.Fatal("unexpected continuation", got)
				}
			}
			final, err := s.Goal(ctx, g.ID)
			if err != nil || final.State != wantState || final.Reason != wantReason || final.DueMS != 0 || final.Budget != g.Budget {
				t.Fatal(final, err)
			}
			if mode == "deadline" || mode == "budget" {
				more := g.Limits
				more.DeadlineMS += 3600000
				more.Requests++
				if _, err := s.IncreaseGoalBudget(ctx, g.ID, final.Revision, more); !errors.Is(err, ErrInvalidTransition) {
					t.Fatal("increased past a missing human decision", err)
				}
				if _, err := s.GoalControl(ctx, g.ID, final.Revision, "resume"); !errors.Is(err, ErrInvalidTransition) {
					t.Fatal("resumed without a continuation", err)
				}
				if _, err := s.ClaimGoal(ctx, g.ID, final.Revision, "worker"); !errors.Is(err, ErrInvalidTransition) {
					t.Fatal("second attempt without a decision", err)
				}
				if count(t, s, `SELECT count(*) FROM goal_attempts`) != 1 || count(t, s, `SELECT count(*) FROM goal_episodes WHERE state='blocked'`) != 1 {
					t.Fatal("expired decision did not fence the Episode")
				}
			}
		})
	}
}
