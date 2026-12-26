package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/diag"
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

func TestTitleLocalFallbackAndPrivacy(t *testing.T) {
	legacy := strings.Replace(titleConfig, `"roles":{"default":"test/a","smol":"test/b"}`, `"model":"test/a"`, 1)
	for _, tc := range []struct {
		name, settings, input, want string
		budget                      *config.Budget
	}{
		{"legacy", legacy, "First line\nsecond line", "First line", nil},
		{"budget", titleConfig, "First line\nsecond line", "First line", &config.Budget{MaxModelRequests: 1}},
		{"credential", titleConfig, strings.Repeat("x", 149) + " sk-PRIVATE123456789012345", diag.Redacted, nil},
		{"private", titleConfig, `{"reasoning_content":"PRIVATE"}`, diag.Redacted, nil},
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
			waitTitle(t, updated)
			if got := readTitle(t, e, h.ID); got != tc.want || countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='title'`, h.ID) != 0 {
				t.Fatal("unexpected title or model request")
			}
		})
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
			case "close":
				if err := e.Close(); err != nil {
					t.Fatal(err)
				}
			}
			waitTitle(t, cancelled)
		})
	}
}
