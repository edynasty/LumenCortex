//go:build darwin || linux

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

func newBotHome(t *testing.T) *bot.Home {
	t.Helper()
	h, err := bot.Create(t.TempDir(), "muse", "Muse")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func openBotRuntime(t *testing.T, h *bot.Home, p protocol.Provider) (*Engine, *RunSupervisor) {
	t.Helper()
	e, err := OpenBotHome(t.Context(), h, Options{ProviderFactory: func(m config.ResolvedModel) (protocol.Provider, error) {
		if m.Ref != "test/b0" {
			return nil, fmt.Errorf("unexpected route %s", m.Ref)
		}
		return p, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	if !h.Profile.Enabled {
		if _, err := e.BotStore().EnableBot(t.Context(), h.Profile.ID, "owner", 1, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if err := h.SetEnabled(true, e.StateInfo().DBIncarnation); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.BotStore().RecoverBotTurns(t.Context(), h.Profile.ID); err != nil {
		t.Fatal(err)
	}
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	return e, s
}

func claimManualTurn(t *testing.T, e *Engine, n int, lease time.Duration) session.BotTurn {
	t.Helper()
	return claimManualTurnForChat(t, e, n, lease, "")
}

func claimManualTurnForChat(t *testing.T, e *Engine, n int, lease time.Duration, chatID string) session.BotTurn {
	t.Helper()
	a, err := e.BotStore().BotAuthority(t.Context(), "muse")
	if err != nil {
		t.Fatal(err)
	}
	turn, err := e.BotStore().ClaimBotTurn(t.Context(), session.BotTurn{
		ID: fmt.Sprintf("turn-%d", n), BotID: a.BotID, AuthorityRevision: a.Revision, ChatID: chatID,
		OperationID: fmt.Sprintf("%064x", n), IntentDigest: fmt.Sprintf("hmac-sha256:%064x", n),
		LeaseUntil: time.Now().Add(lease),
	})
	if err != nil {
		t.Fatal(err)
	}
	return turn
}

func allowManualTurn(_ context.Context, commit func() error) error { return commit() }

func awaitBot[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for native Turn")
		var zero T
		return zero
	}
}

func writeBotInput(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func replaceBotDocument(t *testing.T, h *bot.Home, name, text string) {
	t.Helper()
	before, err := h.ReadDocument(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WriteDocument(name, before.Digest, text); err != nil {
		t.Fatal(err)
	}
}

func TestBotHomePrivateNativeTurn(t *testing.T) {
	ctx, h := t.Context(), newBotHome(t)
	useGlobalConfig(t, fmt.Sprintf(`{"model":"test/b0","providers":{"test":{"package":"openai-responses","settings":{"baseURL":"http://127.0.0.1:9/v1","promptCache":"24h"},"models":{"b0":{}}}},"agents":{"agent":{"instructions":"OUTSIDE-PERSONA"}},"trustedWorkspaces":[%q],"effort":{"default":"auto","auto":{"model":"test/b0"}}}`, h.WorkDir))
	global, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{global, h.WorkDir} {
		writeBotInput(t, filepath.Join(dir, "AGENTS.md"), "OUTSIDE-INSTRUCTIONS")
		writeBotInput(t, filepath.Join(dir, "skills", "another", "SKILL.md"), "OUTSIDE-SKILL")
		writeBotInput(t, filepath.Join(dir, config.MCPFileName), "not a valid MCP configuration")
	}
	writeBotInput(t, filepath.Join(h.WorkDir, config.FileName), "not a valid project configuration")
	writeBotInput(t, filepath.Join(h.WorkDir, "private.txt"), "OUTSIDE-WORK")
	replaceBotDocument(t, h, bot.Soul, "Muse speaks softly")
	replaceBotDocument(t, h, bot.Memory, "Preference: short replies")
	file := filepath.Join(h.SkillsDir, "verse", "SKILL.md")
	writeBotInput(t, file, "---\ndescription: Write a sonnet\n---\nPRIVATE-VERSE-BODY")
	writeBotInput(t, filepath.Join(h.SkillsDir, "verse", "extra.txt"), "OUTSIDE-EXTRA")
	if err := os.Symlink(filepath.Join(global, "skills", "another"), filepath.Join(h.SkillsDir, "linked")); err != nil {
		t.Fatal(err)
	}
	started, proceed := make(chan struct{}), make(chan struct{})
	var affinity string
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if d, ok := ctx.Deadline(); !ok || time.Until(d) > 2*time.Minute {
			t.Error("unbounded provider call")
		}
		if len(req.Tools) != 1 || req.Tools[0].Name != "read_skill" || req.Tools[0].Permission != "read" {
			t.Errorf("unexpected authority: %v", req.Tools)
		}
		var text strings.Builder
		for _, m := range req.Messages {
			text.WriteString(m.Content)
		}
		body := text.String()
		for _, denied := range []string{"OUTSIDE-", "PRIVATE-THOUGHT", "PRIVATE-ECHO", "lcx-bot-v1"} {
			if strings.Contains(body, denied) {
				t.Errorf("unexpected prompt content %q", denied)
			}
		}
		if n <= 4 {
			for _, want := range []string{"Muse speaks softly", "Preference: short replies", "Write a sonnet", "first question"} {
				if !strings.Contains(body, want) {
					t.Errorf("step %d lost snapshot of %q", n, want)
				}
			}
			if strings.Contains(body, "long replies") || strings.Contains(body, "NEW-VERSE") {
				t.Error("a mid-run edit changed a captured prompt")
			}
			if n == 1 {
				affinity = req.CacheAffinity
			}
			if affinity == "" || req.CacheAffinity != affinity || req.DisablePromptCache {
				t.Error("cache policy or session affinity lost")
			}
		}
		switch n {
		case 1:
			if strings.Contains(body, "PRIVATE-VERSE-BODY") {
				t.Error("skill body sent before requested")
			}
			close(started)
			select {
			case <-ctx.Done():
				return protocol.ProviderResponse{}, ctx.Err()
			case <-proceed:
			}
			return toolCallResponse("read", "read_skill", `{"id":"verse"}`), nil
		case 2:
			if !strings.Contains(body, "PRIVATE-VERSE-BODY") {
				t.Error("private skill snapshot not served")
			}
			return toolCallResponse("resource", "read_skill", `{"id":"verse","path":"extra.txt"}`), nil
		case 3:
			return toolCallResponse("forged", "read_file", `{"path":"private.txt"}`), nil
		case 4:
			if req.OnDelta != nil {
				req.OnDelta(protocol.StreamDelta{Thought: "PRIVATE-THOUGHT"})
			}
			r := finalResponse("first answer")
			r.Echo = protocol.NewEcho("private", []byte("PRIVATE-ECHO"), 1)
			return r, nil
		case 5:
			for _, echo := range req.Echo {
				if !echo.IsZero() {
					t.Error("prior provider echo crossed the Turn boundary")
				}
			}
			if req.CacheAffinity == "" || req.CacheAffinity == affinity || !strings.Contains(body, "long replies") || !strings.Contains(body, "Muse speaks clearly") || !strings.Contains(body, "second question") || strings.Contains(body, "first question") || strings.Contains(body, "first answer") || strings.Contains(body, "short replies") {
				t.Error("next Turn did not get an independent session and refreshed prefix")
			}
			return finalResponse("second answer"), nil
		default:
			return protocol.ProviderResponse{}, errors.New("unexpected auxiliary call")
		}
	}}
	e, s := openBotRuntime(t, h, p)
	if e.StartScheduler(ctx) == nil || e.jobs != nil || e.mcpRegistry != nil {
		t.Fatal("Home acquired workspace services")
	}
	var last string
	for i, prefix := range []string{"first", "second"} {
		turn := claimManualTurn(t, e, i+1, 5*time.Minute)
		done := make(chan HostRunSettlement, 1)
		rpc, cancel := context.WithCancel(ctx)
		id, admission, err := s.StartBotTurn(rpc, turn, prefix+" question", allowManualTurn, func(end HostRunSettlement) { done <- end })
		cancel()
		if err != nil || id == "" || last == id || admission.Epoch != 1 || admission.RunID == "" {
			t.Fatalf("admission %q %+v: %v", id, admission, err)
		}
		last = id
		if i == 0 {
			awaitBot(t, started)
			writeBotInput(t, file, "NEW-VERSE")
			replaceBotDocument(t, h, bot.Memory, "Preference: long replies")
			replaceBotDocument(t, h, bot.Soul, "Muse speaks clearly")
			close(proceed)
		}
		if end := awaitBot(t, done); end.Status != "completed" {
			t.Fatalf("terminal status: %+v", end)
		}
		if err := e.BotStore().SettleBotTurn(ctx, turn.ID, turn.Fence, ""); err != nil {
			t.Fatal(err)
		}
		stored, err := e.BotStore().BotTurn(ctx, turn.ID)
		if err != nil || stored.SessionID != id || stored.RunID != admission.RunID || stored.Epoch != admission.Epoch || stored.State != "completed" {
			t.Fatalf("wrong durable identity %+v: %v", stored, err)
		}
		handle, info, err := e.Session(ctx, id)
		if err != nil || info.Final == nil || *info.Final != prefix+" answer" {
			t.Fatalf("final %+v: %v", info, err)
		}
		if _, err := handle.RunShell(ctx, "true"); !errors.Is(err, ErrHostIntentUnsupported) {
			t.Errorf("shell not refused: %v", err)
		}
		if thoughts, err := e.BotStore().DisplayThoughts(ctx, id, 0, 100); err != nil || len(thoughts) != 0 {
			t.Errorf("private thoughts persisted: %v", err)
		}
		for _, m := range transcript(t, handle) {
			if strings.Contains(m.Content, "PRIVATE-ECHO") || strings.Contains(m.Content, "PRIVATE-THOUGHT") || strings.Contains(m.Content, "OUTSIDE-") {
				t.Error("unexpected durable content")
			}
		}
	}
	if _, err := s.Start(ctx, last, AgentOptions{Policy: "full"}); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatalf("workspace Start admitted in Home: %v", err)
	}
	if err := e.Close(); err != nil || p.n != 5 {
		t.Fatalf("detached model calls: %d total, close: %v", p.n, err)
	}
}

func TestBotChatNativeContextAndDeletion(t *testing.T) {
	ctx, h := t.Context(), newBotHome(t)
	useGlobalConfig(t, strings.Replace(boundCatalog("test/b0"), "{", `{"execution":{"budget":{"maxModelRequests":1,"maxToolCalls":1}},`, 1))
	entered := make(chan struct{})
	var affinity string
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		var text strings.Builder
		for _, m := range req.Messages {
			text.WriteString(m.Content)
		}
		body := text.String()
		for _, denied := range []string{"PRIVATE-THOUGHT", "PRIVATE-ECHO", "PRIVATE-TITLE", "REFUSED-INPUT"} {
			if strings.Contains(body, denied) {
				t.Errorf("model received %q", denied)
			}
		}
		for _, echo := range req.Echo {
			if !echo.IsZero() {
				t.Error("echo crossed the Run boundary")
			}
		}
		switch n {
		case 1:
			affinity = req.CacheAffinity
			if affinity == "" || !strings.Contains(body, "SIDE-QUESTION") {
				t.Error("missing first input or cache affinity")
			}
			if req.OnDelta != nil {
				req.OnDelta(protocol.StreamDelta{Thought: "PRIVATE-THOUGHT"})
			}
			response := finalResponse("SIDE-ANSWER")
			response.Echo = protocol.NewEcho("private", []byte("PRIVATE-ECHO"), 1)
			return response, nil
		case 2, 3:
			if req.CacheAffinity != affinity || !strings.Contains(body, "SIDE-QUESTION") || !strings.Contains(body, "SIDE-ANSWER") {
				t.Error("lost native chat context or affinity")
			}
			if n == 2 {
				close(entered)
				<-ctx.Done()
				return protocol.ProviderResponse{}, ctx.Err()
			}
			if strings.Count(body, "FRESH-INPUT") != 1 {
				t.Error("cancelled request replayed instead of fresh user input")
			}
			return finalResponse("SIDE-FRESH"), nil
		case 4:
			if req.CacheAffinity == affinity || strings.Contains(body, "SIDE-") || !strings.Contains(body, "MAIN-QUESTION") {
				t.Error("cross-chat transcript or cache identity")
			}
			return finalResponse("MAIN-ANSWER"), nil
		default:
			return protocol.ProviderResponse{}, errors.New("unexpected request")
		}
	}}
	e, supervisor := openBotRuntime(t, h, p)
	store := e.BotStore()
	a, err := store.BotAuthority(ctx, h.Profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	side, err := store.CreateBotChat(ctx, session.BotChat{ID: "side", BotID: a.BotID, AuthorityRevision: a.Revision, Title: "PRIVATE-TITLE"})
	if err != nil {
		t.Fatal(err)
	}
	main, err := store.CreateBotChat(ctx, session.BotChat{ID: "main", BotID: a.BotID, AuthorityRevision: a.Revision, Title: "main"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan HostRunSettlement, 1)
	settled := func(end HostRunSettlement) { done <- end }
	denied := claimManualTurnForChat(t, e, 10, 5*time.Minute, side.ID)
	deny := func(context.Context, func() error) error { return session.ErrBotAuthority }
	if _, _, err := supervisor.StartBotChatTurn(ctx, denied, side, "REFUSED-INPUT", deny, settled); !errors.Is(err, session.ErrBotAuthority) {
		t.Fatal("admitted despite denial", err)
	}
	if err := store.SettleBotTurn(ctx, denied.ID, denied.Fence, "admission_failed"); err != nil {
		t.Fatal(err)
	}
	for i, input := range []string{"SIDE-QUESTION", "SIDE-CANCEL", "FRESH-INPUT", "MAIN-QUESTION"} {
		chat, epoch := side, int64(i+1)
		if i == 3 {
			chat, epoch = main, 1
		}
		turn := claimManualTurnForChat(t, e, i+1, 5*time.Minute, chat.ID)
		id, start, err := supervisor.StartBotChatTurn(ctx, turn, chat, input, allowManualTurn, settled)
		if err != nil || id != chat.SessionID || start.Epoch != epoch {
			t.Fatalf("turn %d admission %q %+v: %v", i, id, start, err)
		}
		want := "completed"
		if i == 1 {
			awaitBot(t, entered)
			if _, ok := supervisor.CancelRun(id, start.RunID); !ok {
				t.Fatal("cancel refused")
			}
			want = "cancelled"
		}
		end := awaitBot(t, done)
		if err := store.SettleBotTurn(ctx, turn.ID, turn.Fence, ""); err != nil {
			t.Fatal(err)
		}
		if got, err := store.BotTurn(ctx, turn.ID); err != nil || got.State != want || got.SessionID != chat.SessionID || got.Epoch != epoch || got.RunID != start.RunID {
			t.Fatalf("settlement %+v, receipt %+v: %v", end, got, err)
		}
		if i == 1 {
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			e, supervisor = openBotRuntime(t, h, p)
			store = e.BotStore()
		}
	}
	if thoughts, err := store.DisplayThoughts(ctx, side.SessionID, 0, 100); err != nil || len(thoughts) != 0 {
		t.Fatal("chat retained thoughts", err)
	}
	archived, err := store.SetBotChatArchived(ctx, side, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CheckBotChatDelete(ctx, archived); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DeleteSession(ctx, side.SessionID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BotChat(ctx, side.BotID, side.AuthorityRevision, side.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatal("chat survived Session deletion", err)
	}
	if _, err := store.Get(ctx, side.SessionID); !errors.Is(err, session.ErrNotFound) {
		t.Fatal("native session survived deletion", err)
	}
	if row, err := store.Get(ctx, main.SessionID); err != nil || row.Final == nil || *row.Final != "MAIN-ANSWER" {
		t.Fatal("deletion touched main", err)
	}
}

func TestBotTurnAuthorityBoundaries(t *testing.T) {
	ctx, h := t.Context(), newBotHome(t)
	writeBotInput(t, filepath.Join(h.SkillsDir, "art", "SKILL.md"), "Write in pencil")
	p := &exitProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n != 1 {
			t.Error("a second prompt was disclosed after revocation")
		}
		return toolCallResponse("art", "read_skill", `{"id":"art"}`), nil
	}}
	e, s := openBotRuntime(t, h, p)
	turn := claimManualTurn(t, e, 1, 5*time.Minute)
	refused := errors.New("revoked")
	deny := func(context.Context, func() error) error { return refused }
	done := make(chan HostRunSettlement, 1)
	settled := func(end HostRunSettlement) { done <- end }
	if _, _, err := s.StartBotTurn(ctx, turn, "not admitted", deny, settled); !errors.Is(err, refused) {
		t.Fatalf("guard refusal: %v", err)
	}
	if rows, err := e.ListSessions(ctx, 5, 0); err != nil || len(rows) != 0 || p.n != 0 {
		t.Fatalf("refusal retained private input or dispatched: rows=%v, calls=%d, err=%v", rows, p.n, err)
	}
	if err := e.BotStore().SettleBotTurn(ctx, turn.ID, turn.Fence, "refused"); err != nil {
		t.Fatal(err)
	}
	turn = claimManualTurn(t, e, 2, 5*time.Minute)
	guard := func(_ context.Context, commit func() error) error {
		if p.n > 0 {
			return refused
		}
		return commit()
	}
	if _, _, err := s.StartBotTurn(ctx, turn, "read art", guard, settled); err != nil {
		t.Fatal(err)
	}
	if end := awaitBot(t, done); end.Status == "completed" || p.n != 1 {
		t.Fatalf("guard failed: %+v, calls=%d", end, p.n)
	}
}

func TestBotTurnGlobalBudgetAndSkillConfinement(t *testing.T) {
	ctx, h := t.Context(), newBotHome(t)
	useGlobalConfig(t, strings.Replace(boundCatalog("test/b0"), "{", `{"execution":{"budget":{"maxModelRequests":1}},`, 1))
	p := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return toolCallResponse("private", "read_skill", `{"id":"art"}`), nil
	}}
	e, s := openBotRuntime(t, h, p)
	path := filepath.Join(h.SkillsDir, "art", "SKILL.md")
	writeBotInput(t, path, "Draw a portrait")
	turn := claimManualTurn(t, e, 1, 5*time.Minute)
	done := make(chan HostRunSettlement, 1)
	settled := func(end HostRunSettlement) { done <- end }
	if _, _, err := s.StartBotTurn(ctx, turn, "read art", allowManualTurn, settled); err != nil {
		t.Fatal(err)
	}
	if end := awaitBot(t, done); end.Status != "interrupted" || p.n != 1 {
		t.Fatalf("global request ceiling relaxed: %+v, calls=%d", end, p.n)
	}
	if err := e.BotStore().SettleBotTurn(ctx, turn.ID, turn.Fence, ""); err != nil {
		t.Fatal(err)
	}
	// A regular-looking SKILL.md must not become a second name for another
	// document, even when the outside link predates the Turn snapshot.
	if err := os.Link(path, filepath.Join(h.WorkDir, "outside")); err != nil {
		t.Fatal(err)
	}
	turn = claimManualTurn(t, e, 2, 5*time.Minute)
	if _, _, err := s.StartBotTurn(ctx, turn, "read linked art", allowManualTurn, settled); err == nil || p.n != 1 {
		t.Fatalf("linked private skill admitted: %v", err)
	}
}

func TestBotTurnCancellationAndDeadline(t *testing.T) {
	for _, kind := range []string{"cancelled", "deadline"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			entered := make(chan struct{})
			p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if len(req.Tools) != 0 {
					t.Error("a Home with no private skills offered tools")
				}
				if n == 1 {
					close(entered)
				}
				<-ctx.Done()
				return protocol.ProviderResponse{}, ctx.Err()
			}}
			e, s := openBotRuntime(t, newBotHome(t), p)
			lease := 5 * time.Minute
			if kind == "deadline" {
				lease = 2 * time.Second
			}
			turn := claimManualTurn(t, e, 1, lease)
			done := make(chan HostRunSettlement, 1)
			id, a, err := s.StartBotTurn(ctx, turn, "wait", allowManualTurn, func(end HostRunSettlement) { done <- end })
			if err != nil {
				t.Fatal(err)
			}
			awaitBot(t, entered)
			if kind == "cancelled" {
				if active, stopped := s.CancelRun(id, "other"); stopped || active != a.RunID {
					t.Fatal("inexact cancellation")
				}
				if _, stopped := s.CancelRun(id, a.RunID); !stopped {
					t.Fatal("cancel refused")
				}
			}
			if end := awaitBot(t, done); end.Status != "interrupted" || end.Kind != kind || p.n != 1 {
				t.Fatalf("terminal %+v, calls=%d", end, p.n)
			}
			if kind == "cancelled" {
				if err := e.BotStore().SettleBotTurn(ctx, turn.ID, turn.Fence, "cancelled"); err != nil {
					t.Fatal(err)
				}
				if row, err := e.BotStore().BotTurn(ctx, turn.ID); err != nil || row.State != "cancelled" {
					t.Fatalf("durable cancellation %+v: %v", row, err)
				}
			}
		})
	}
}

func claimNativeGoal(t *testing.T, e *Engine, tools int64) (session.Goal, session.GoalAttempt) {
	t.Helper()
	ctx, store := t.Context(), e.BotStore()
	authority, err := store.BotAuthority(ctx, "muse")
	if err != nil {
		t.Fatal(err)
	}
	g, err := store.CreateGoal(ctx, session.GoalSpec{
		BotID: authority.BotID, AuthorityRevision: authority.Revision, Mode: "continuous", Objective: "Report on private verse",
		Acceptance: session.GoalAcceptance{FinalSHA256: "sha256:" + strings.Repeat("e", 64), RequiredKeys: []string{"verseReport"}},
		Limits:     session.CampaignLimits{Attempts: 3, Requests: 5, Tools: tools, ActiveMS: 60000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()},
	})
	if err != nil {
		t.Fatal(err)
	}
	g, err = store.GoalControl(ctx, g.ID, g.Revision, "authorize")
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.ClaimGoal(ctx, g.ID, g.Revision, "owner")
	if err != nil {
		t.Fatal(err)
	}
	return g, a
}

// A catalog page that has to shrink still advances without losing the next
// skill or reducing what an ordinary caller can read from the same snapshot.
func TestGoalSkillCatalogDeadlineBudget(t *testing.T) {
	reader := newSkillReader([]skills.SnapshottedSkill{
		{Skill: skills.Skill{ID: "one", Scope: skills.ScopeBot, Description: strings.Repeat("好<&", 300)}},
		{Skill: skills.Skill{ID: "two", Scope: skills.ScopeBot, Description: "short"}},
	})
	tools, err := toolset.New(toolset.Options{Workspace: t.TempDir(), Skills: reader, Policy: toolset.PolicyReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	const limit = 512
	ctx := toolset.WithSkillResultLimit(t.Context(), limit)
	first, err := tools.Execute(ctx, "read_skill", map[string]any{}, nil)
	var page toolset.SkillCatalogPage
	if err != nil || !first.OK || len(first.Content) > limit || json.Unmarshal([]byte(first.Content), &page) != nil || len(page.Skills) != 1 ||
		page.Skills[0].ID != "one" || !page.Skills[0].DescriptionTruncated || !page.HasMore || page.NextOffset != 1 {
		t.Fatalf("invalid bounded page (%d bytes): %v", len(first.Content), err)
	}
	next, err := tools.Execute(ctx, "read_skill", map[string]any{"offset": page.NextOffset}, nil)
	if err != nil || !next.OK || len(next.Content) > limit || !strings.Contains(next.Content, `"id":"two"`) {
		t.Fatalf("missing following skill: %v", err)
	}
	full, err := tools.Execute(t.Context(), "read_skill", map[string]any{}, nil)
	if err != nil || !full.OK || !strings.Contains(full.Content, `"id":"two"`) || strings.Contains(full.Content, `"descriptionTruncated":true`) {
		t.Fatalf("the private budget changed the snapshot: %v", err)
	}
}

func TestGoalAttemptPrivateSkillMetering(t *testing.T) {
	ctx, h := t.Context(), newBotHome(t)
	writeBotInput(t, filepath.Join(h.SkillsDir, "verse", "SKILL.md"), "---\ndescription: private poems\n---\nSKILL-START"+strings.Repeat("a", 18000)+"SKILL-END")
	var g session.Goal
	var a session.GoalAttempt
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if d, ok := ctx.Deadline(); !ok || d.After(time.UnixMilli(a.DeadlineMS)) {
			t.Error("attempt exceeded its reservation deadline")
		}
		if len(req.Tools) != 1 || req.Tools[0].Name != "read_skill" {
			t.Errorf("unexpected grant: %v", req.Tools)
		}
		var text strings.Builder
		for _, m := range req.Messages {
			if strings.Contains(m.Content, g.ID) && (m.Role != "user" || m.Origin != protocol.OriginRuntimeNotice) {
				t.Error("goal claim was not a runtime notice")
			}
			text.WriteString(m.Content)
		}
		body := text.String()
		for _, field := range []string{g.ID, a.EpisodeID, a.ID, g.Objective, "verseReport", "requests=5", "tools=2"} {
			if !strings.Contains(body, field) {
				t.Errorf("request %d lacks goal field %q", n, field)
			}
		}
		if strings.Contains(body, g.Acceptance.FinalSHA256) || strings.Contains(body, "SKILL-END") {
			t.Error("disclosed the hidden answer digest or unbounded tool output")
		}
		switch n {
		case 1:
			return toolCallResponse("catalog", "read_skill", `{"query":"poems"}`), nil
		case 2:
			if !strings.Contains(body, `"totalEligible":1`) {
				t.Error("catalog call did not reach the private snapshot")
			}
			return toolCallResponse("body", "read_skill", `{"id":"verse"}`), nil
		case 3:
			if !strings.Contains(body, "SKILL-START") || !strings.Contains(body, `"truncated":true`) {
				t.Error("long private skill did not return a bounded resource")
			}
			return finalResponse(`{"verseReport":"candidate"}`), nil
		default:
			return protocol.ProviderResponse{}, errors.New("unexpected auxiliary request")
		}
	}}
	e, s := openBotRuntime(t, h, p)
	g, a = claimNativeGoal(t, e, 2)
	done := make(chan HostRunSettlement, 1)
	var guarded []string
	guard := func(ctx context.Context, commit func() error) error {
		if id := protocol.ToolCallID(ctx); id != "" {
			guarded = append(guarded, id)
		}
		return commit()
	}
	rpc, cancel := context.WithCancel(ctx)
	admission, err := s.StartGoalAttempt(rpc, g, a, guard, func(end HostRunSettlement) { done <- end })
	cancel()
	if err != nil || admission.RunID == "" || admission.Epoch != 1 || admission.Effective != nil {
		t.Fatalf("admission %+v: %v", admission, err)
	}
	if end := awaitBot(t, done); end.Status != "completed" || p.n != 3 || strings.Join(guarded, ",") != "catalog,body" {
		t.Fatalf("terminal %+v, calls=%d, guarded tools=%v", end, p.n, guarded)
	}
	if err := e.BotStore().SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	current, err := e.BotStore().Goal(ctx, g.ID)
	if err != nil || current.Budget.Attempts != 1 || current.Budget.Requests != 3 || current.Budget.Tools != 2 || current.State != "ready" {
		t.Fatalf("settled %s (%s), totals=%+v: %v", current.State, current.Reason, current.Budget, err)
	}
}

func TestGoalAttemptAdmissionAndToolRefusal(t *testing.T) {
	for _, kind := range []string{"authority", "zero-tools"} {
		t.Run(kind, func(t *testing.T) {
			ctx, h := t.Context(), newBotHome(t)
			writeBotInput(t, filepath.Join(h.SkillsDir, "verse", "SKILL.md"), "---\ndescription: a poem\n---\nNEVER-READ")
			p := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return toolCallResponse("read", "read_skill", `{"id":"verse"}`), nil
			}}
			e, s := openBotRuntime(t, h, p)
			tools := int64(1)
			if kind == "zero-tools" {
				tools = 0
			}
			g, a := claimNativeGoal(t, e, tools)
			done := make(chan HostRunSettlement, 1)
			settled := func(end HostRunSettlement) { done <- end }
			deny := func(context.Context, func() error) error { return session.ErrBotAuthority }
			if _, err := s.StartGoalAttempt(ctx, g, a, deny, settled); !errors.Is(err, session.ErrBotAuthority) {
				t.Fatalf("Start guard: %v", err)
			}
			row, err := e.BotStore().Get(ctx, a.SessionID)
			if err != nil || row.RunEpoch != 0 || p.n != 0 {
				t.Fatalf("refused Start ran: epoch=%d, calls=%d, err=%v", row.RunEpoch, p.n, err)
			}
			var checked bool
			guard := func(ctx context.Context, commit func() error) error {
				if protocol.ToolCallID(ctx) == "read" {
					checked = true
					if kind == "authority" {
						return session.ErrBotAuthority
					}
				}
				return commit()
			}
			if _, err := s.StartGoalAttempt(ctx, g, a, guard, settled); err != nil {
				t.Fatal(err)
			}
			if end := awaitBot(t, done); end.Status != "interrupted" || p.n != 1 || !checked {
				t.Fatalf("refusal %+v, calls=%d, checked=%v", end, p.n, checked)
			}
			if err := e.BotStore().SettleGoal(ctx, a.Lease(), ""); err != nil {
				t.Fatal(err)
			}
			current, err := e.BotStore().Goal(ctx, g.ID)
			if err != nil || current.Budget.Requests != 1 || current.Budget.Tools != 0 {
				t.Fatalf("refusal totals=%+v: %v", current.Budget, err)
			}
			handle, _, err := e.Session(ctx, a.SessionID)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range transcript(t, handle) {
				if strings.Contains(m.Content, "NEVER-READ") {
					t.Fatal("denied skill reached the transcript")
				}
			}
		})
	}
}

func TestBotHomeReconcileAndWorkspaceIsolation(t *testing.T) {
	ctx, h := t.Context(), newBotHome(t)
	p := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{}, errors.New("recovery must not dispatch")
	}}
	e, _ := openBotRuntime(t, h, p)
	turn := claimManualTurn(t, e, 1, 5*time.Minute)
	if err := e.BotStore().Create(ctx, session.Session{ID: "abandoned", Goal: "private", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.BotStore().BeginRun(ctx, "abandoned", session.RunStart{RunID: "lost", BotTurn: &turn, Input: &protocol.Message{Role: "user", Content: "never replay"}, CommitGuard: allowManualTurn}); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	wrong := *h
	wrong.Profile.DBIncarnation = "inc_wrong"
	if other, err := OpenBotHome(ctx, &wrong, Options{}); err == nil {
		other.Close()
		t.Fatal("recovered a different DB incarnation")
	}
	e, _ = openBotRuntime(t, h, p)
	if row, err := e.BotStore().BotTurn(ctx, turn.ID); err != nil || row.State != "interrupted" || p.n != 0 {
		t.Fatalf("recovery %+v err=%v calls=%d", row, err, p.n)
	}
	root := filepath.Dir(filepath.Dir(h.Root))
	writeBotInput(t, filepath.Join(root, "public.txt"), "public")
	workspace, err := Open(Options{Workspace: root, ProtectedBotRoot: filepath.Dir(h.Root)})
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	if workspace.BotStore() != nil {
		t.Fatal("workspace exposed a Bot ledger")
	}
	if got, err := workspace.ReadWorkspaceFile(ctx, "public.txt"); err != nil || got.Content != "public" {
		t.Fatalf("ordinary workspace read %+v: %v", got, err)
	}
	if _, err := workspace.ReadWorkspaceFile(ctx, "bots/muse/MEMORY.md"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("private read not protected: %v", err)
	}
	s, err := NewRunSupervisor(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartBotTurn(ctx, turn, "private", allowManualTurn, func(HostRunSettlement) {}); !errors.Is(err, session.ErrBotAuthority) {
		t.Fatalf("workspace accepted Bot admission: %v", err)
	}
}
