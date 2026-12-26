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
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestLeaseIdleProofExcludesRunBeforeBeginRun(t *testing.T) {
	workspace := t.TempDir()
	owner := openEngineAt(t, workspace)
	other := openEngineAt(t, workspace)
	h := newTestSession(t, owner, "lease owner")
	ctx := t.Context()
	pending, err := other.acquireRun(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Release()
	if release := owner.lockIdleLeaseOwner(ctx, h.ID); release != nil {
		release()
		t.Fatal("session was considered idle between lock acquisition and BeginRun")
	}
	if err := pending.Release(); err != nil {
		t.Fatal(err)
	}
	release := owner.lockIdleLeaseOwner(ctx, h.ID)
	if release == nil {
		t.Fatal("free session did not permit reclamation")
	}
	lock, err := other.acquireRun(ctx, h.ID)
	release()
	if !errors.Is(err, ErrRunHeld) {
		_ = lock.Release()
		t.Fatalf("run was not excluded during reclamation: %v", err)
	}
	lock, err = other.acquireRun(ctx, h.ID)
	if err != nil {
		t.Fatalf("reclamation retained ownership: %v", err)
	}
	_ = lock.Release()
}

func TestLeaseIdleProofFailsClosedOnLockError(t *testing.T) {
	e := openTestEngine(t)
	h := newTestSession(t, e, "lease owner")
	if err := os.MkdirAll(filepath.Join(e.runDir(), h.ID+".lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if release := e.lockIdleLeaseOwner(t.Context(), h.ID); release != nil {
		release()
		t.Fatal("inaccessible lock was treated as proof of idleness")
	}
}

func TestWatchdogVerdictHasNoToolOrTranscriptAuthority(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/main","smol":"test/judge"},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"main":{},"judge":{}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "job owner")
	ctx := t.Context()
	answer := ""
	judge := &exitProvider{fn: func(ctx context.Context, n int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		raw, _ := json.Marshal(r.Messages)
		if _, ok := ctx.Deadline(); !ok || len(r.Tools) != 0 || len(r.Echo) != 0 || r.MaxTokens > 256 || !r.DisablePromptCache || strings.Contains(string(raw), "untrusted-output") {
			t.Errorf("unsafe watchdog request: %s", raw)
		}
		if countRows(t, e, `select count(*) from request_envelopes where purpose='watchdog' and state='admitted' and session_id=?`, h.ID) != 1 {
			t.Error("sent without admission")
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: answer}}, nil
	}}
	bindRef(e, "judge", judge)
	s := jobs.LeaseSnapshot{SessionID: h.ID, RunID: "run-lease", Alive: true, RecentBytes: 120, Elapsed: time.Hour, StdoutTail: "untrusted-output", StderrTail: "untrusted-output"}
	if result := e.judgeLease(ctx, s); result != "escalate" || judge.n != 0 {
		t.Fatalf("unauthorized request %q", result)
	}
	s.WatchdogAllowed = true
	for _, tc := range []struct {
		answer, want string
		interactive  bool
	}{{`{"decision":"renew"}`, "renew", false}, {`{"decision":"terminate"}`, "escalate", false}, {`{"decision":"terminate"}`, "terminate", true}, {`{"decision":"renew"}`, "escalate", true}, {`{"decision":"renew","command":"x"}`, "escalate", false}, {`{"decision":"escalate","decision":"terminate"}`, "escalate", true}, {"bad-json", "escalate", false}} {
		answer = tc.answer
		s.Interactive = tc.interactive
		if s.Interactive {
			s.RecentBytes = 0
		}
		if result := e.judgeLease(ctx, s); result != tc.want {
			t.Errorf("%s + prompt=%t: verdict %s", answer, s.Interactive, result)
		}
	}
	if judge.n != 7 || countRows(t, e, `select count(*) from request_envelopes where session_id=? and purpose='watchdog' and state='answered'`, h.ID) != 7 || countRows(t, e, `select count(*) from session_messages where session_id=? and role='assistant'`, h.ID) != 0 {
		t.Errorf("verdict stored or not settled: calls=%d", judge.n)
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.auxiliaryCompletion(ctx, cfg, auxiliaryRequest{SessionID: h.ID, Purpose: session.PurposeWatchdog, Model: "test/judge", Budget: config.Budget{CostLimitUSD: 1}, MaxTokens: 256})
	if err == nil || judge.n != 7 {
		t.Fatal("watchdog bypassed hard cost limit")
	}
}
