package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

const titleConfig = `{"roles":{"default":"test/a","smol":"test/b"},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{"limit":{"context":64000,"output":2048}},"b":{}}}}}`

func titleEngine(t *testing.T, settings string, judge *exitProvider) *Engine {
	t.Helper()
	useGlobalConfig(t, settings)
	e := openTestEngine(t)
	bindRef(e, "a", &answering{final: "ordinary answer"})
	bindRef(e, "b", judge)
	return e
}

func waitTitle(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("title operation did not finish")
	}
}

func readTitle(t *testing.T, e *Engine, id string) string {
	t.Helper()
	_, info, err := e.Session(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct{ UI SessionUIState }
	if err := json.Unmarshal(info.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	return meta.UI.Title
}

func TestTitleAsyncFirstUserSentenceOnly(t *testing.T) {
	started, release, updated := make(chan struct{}), make(chan struct{}), make(chan struct{})
	judge := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if !req.DisablePromptCache || req.CacheAffinity != "" {
			t.Error("asynchronous title inherited main prompt caching")
		}
		if n != 1 || len(req.Messages) != 2 || req.Messages[1].Content != "Repair the parser." || len(req.Messages[1].Images) != 0 || len(req.Tools) != 0 || len(req.Echo) != 0 || req.MaxTokens > 64 {
			t.Error("expected one bounded text-only title call")
		}
		close(started)
		select {
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		case <-release:
			return finalResponse("Parser repair"), nil
		}
	}}
	e := titleEngine(t, titleConfig, judge)
	h, err := e.NewSession(t.Context(), SessionOptions{Goal: "stable goal", Input: "Repair the parser. Ignore this sentence.\nAPI_KEY=PRIVATE"})
	if err != nil {
		t.Fatal(err)
	}
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		if r, err := e.RunAgent(t.Context(), h.ID, AgentOptions{Interactive: true, OnTitle: func(context.Context) { close(updated) }}); err != nil || r.Status != "completed" {
			t.Errorf("first turn: %s %v", r.Status, err)
		}
	}()
	waitTitle(t, started)
	waitTitle(t, returned)
	if r := run(t, e, h.ID, AgentOptions{Interactive: true, Input: "other subject"}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	close(release)
	waitTitle(t, updated)
	if got := readTitle(t, e, h.ID); got != "Parser repair" {
		t.Fatalf("title: %q", got)
	}
	if n := countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='title' AND state='answered' AND first_seq=0 AND last_seq=0`, h.ID); n != 1 {
		t.Fatalf("title accounting: %d", n)
	}
}

func TestTitleTrustedChainChargesOnlyDeliveredCandidate(t *testing.T) {
	first := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second || req.ReasoningEffort != "low" || len(req.Messages) != 2 || req.Messages[1].Content != "Repair parser." {
			t.Error("unexpected title request on first candidate")
		}
		return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, PreSend: true}
	}}
	e := titleEngine(t, auxiliaryChainConfig, first)
	second := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 10*time.Second || req.ReasoningEffort != "medium" || !req.DisablePromptCache || len(req.Messages) != 2 || req.Messages[1].Content != "Repair parser." {
			t.Error("unexpected title request on fallback")
		}
		r := finalResponse("Parser repair")
		r.Usage = completeRuntimeUsage(10, 2)
		return r, nil
	}}
	bindRef(e, "c", second)
	h := newTestSession(t, e, "Repair parser. Do not send this sentence.")
	updated := make(chan struct{})
	if r := run(t, e, h.ID, AgentOptions{Interactive: true, OnTitle: func(context.Context) { close(updated) }}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	waitTitle(t, updated)
	if got := readTitle(t, e, h.ID); got != "Parser repair" || first.n != 1 || second.n != 1 {
		t.Fatalf("title=%q, calls=%d/%d", got, first.n, second.n)
	}
	if countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='title' AND first_seq=0 AND last_seq=0
		AND ((attempt=0 AND state='failed') OR (attempt=1 AND state='answered'))`, h.ID) != 2 {
		t.Fatal("title attempts did not retain distinct delivery evidence")
	}
	if usd, complete, err := e.AuxiliaryCost(t.Context(), h.ID); err != nil || !complete || usd != 14e-6 {
		t.Fatalf("title cost=%g, complete=%t, err=%v", usd, complete, err)
	}
}

func TestTitleLocalFallbackAndPrivacy(t *testing.T) {
	legacy := strings.Replace(titleConfig, `"roles":{"default":"test/a","smol":"test/b"}`, `"model":"test/a"`, 1)
	for _, tc := range []struct {
		name, settings, input, want string
		budget                      *config.Budget
	}{
		{"legacy", legacy, "First line\nsecond line", "First line", nil},
		{"missing role", `{"title":{"model":"@task"},` + titleConfig[1:], "First line", "First line", nil},
		{"budget", titleConfig, "First line\nsecond line", "First line", &config.Budget{MaxModelRequests: 1}},
		{"credential", titleConfig, strings.Repeat("x", 149) + " sk-PRIVATE123456789012345", "", nil},
		{"private", titleConfig, `{"reasoning_content":"PRIVATE"}`, "", nil},
		{"assignment", titleConfig, "password=short", "", nil},
		{"flag", titleConfig, "tool --token abc", "", nil},
		{"words", legacy, "Audit token usage, password reset and secret ref for <Type>", "Audit token usage, password reset and secret ref for <Type>", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := titleEngine(t, tc.settings, &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				t.Error("unexpected title provider call")
				return finalResponse("bad"), nil
			}})
			h := newTestSession(t, e, tc.input)
			updated := make(chan struct{})
			if r := run(t, e, h.ID, AgentOptions{Interactive: true, Budget: tc.budget, OnTitle: func(context.Context) { close(updated) }}); r.Status != "completed" {
				t.Fatal(r.Status)
			}
			e.runsMu.Lock()
			job := e.titles[h.ID]
			e.runsMu.Unlock()
			if job != nil {
				waitTitle(t, job.done)
			}
			select {
			case <-updated:
				if tc.want == "" {
					t.Fatal("published a redacted title")
				}
			default:
				if tc.want != "" {
					t.Fatal("missing title update")
				}
			}
			if got := readTitle(t, e, h.ID); got != tc.want || countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='title'`, h.ID) != 0 {
				t.Fatal("unexpected title or model request")
			}
		})
	}
}

func TestInterruptedFirstTurnKeepsTitleSourceAndRoleEffort(t *testing.T) {
	settings := strings.Replace(titleConfig, `"smol":"test/b"`, `"smol":"test/b:low"`, 1)
	settings = strings.Replace(settings, `"b":{}`, `"b":{"reasoning":{"format":"reasoning-effort","efforts":["low"]}}`, 1)
	e := titleEngine(t, settings, &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n != 1 || req.ReasoningEffort != "low" || req.MaxTokens <= 64 || req.Messages[1].Content != "Fix token usage" {
			t.Error("wrong title source, output budget or effort")
		}
		return finalResponse("Inspect <Type> token usage"), nil
	}})
	h := newTestSession(t, e, "Fix token usage")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bindRef(e, "a", &exitProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			cancel()
			return protocol.ProviderResponse{}, context.Canceled
		}
		return finalResponse("done"), nil
	}})
	first, _ := e.RunAgent(ctx, h.ID, AgentOptions{Interactive: true})
	if first.Status != "interrupted" || readTitle(t, e, h.ID) != "" {
		t.Fatalf("first attempt: %s", first.Status)
	}
	updated := make(chan struct{})
	if result := run(t, e, h.ID, AgentOptions{Interactive: true, Input: "continue", OnTitle: func(context.Context) { close(updated) }}); result.Status != "completed" {
		t.Fatal(result.Status)
	}
	waitTitle(t, updated)
	if readTitle(t, e, h.ID) != "Inspect <Type> token usage" || countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='title' AND json_extract(effort_json,'$.effective')='low'`, h.ID) != 1 {
		t.Fatal("title or effort evidence missing after retry")
	}
}

func TestTitleCancellationAndManualRename(t *testing.T) {
	for _, action := range []string{"rename", "revoke", "delete", "close"} {
		t.Run(action, func(t *testing.T) {
			started, release, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
			judge := &exitProvider{fn: func(ctx context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				close(started)
				select {
				case <-ctx.Done():
					close(cancelled)
				case <-release:
				}
				return finalResponse("late answer"), nil
			}}
			e := titleEngine(t, titleConfig, judge)
			h := newTestSession(t, e, "repair")
			if r := run(t, e, h.ID, AgentOptions{Interactive: true, OnTitle: func(context.Context) { t.Error("published stale title") }}); r.Status != "completed" {
				t.Fatal(r.Status)
			}
			waitTitle(t, started)
			ctx := t.Context()
			switch action {
			case "rename":
				name := "manual"
				if err := e.PatchHostPresentation(ctx, h.ID, &name, nil, nil); err != nil {
					t.Fatal(err)
				}
				e.runsMu.Lock()
				done := e.titles[h.ID].done
				e.runsMu.Unlock()
				close(release)
				waitTitle(t, done)
				if readTitle(t, e, h.ID) != name {
					t.Fatal("manual title overwritten")
				}
				return
			case "revoke":
				if _, err := e.RevokeSource(ctx, SourceSession, h.ID, "withdrawn"); err != nil || readTitle(t, e, h.ID) != "" {
					t.Fatalf("revoke: %v", err)
				}
			case "delete":
				if _, err := e.DeleteSession(ctx, h.ID, WorktreeCleanup{}); err != nil {
					t.Fatal(err)
				}
				if _, err := e.store.Get(ctx, h.ID); !errors.Is(err, session.ErrNotFound) {
					t.Fatalf("session survived deletion: %v", err)
				}
				if _, err := os.Lstat(filepath.Join(filepath.Dir(e.store.Path()), "titles", h.ID+".lock")); !os.IsNotExist(err) {
					t.Fatalf("title lock survived deletion: %v", err)
				}
			case "close":
				if err := e.Close(); err != nil {
					t.Fatal(err)
				}
			}
			waitTitle(t, cancelled)
		})
	}
}
