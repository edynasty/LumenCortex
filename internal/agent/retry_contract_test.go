package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// The general SQLite test adapter omits exit causes. Persist the real interruption alongside
// the run-bound answer and recovery charges so a cold Start sees the same facts as the host.
type retryLoopStore struct{ imageRecoveryStore }

func (s retryLoopStore) Update(ctx context.Context, id string, p SessionPatch) error {
	patch := session.Patch{Owner: &s.owner, Status: p.Status, Final: p.Final, ClearError: p.ClearError}
	if p.Error != nil {
		raw, err := json.Marshal(p.Error)
		if err != nil {
			return err
		}
		patch.Error = (*json.RawMessage)(&raw)
	}
	return s.s.Update(ctx, id, patch)
}

func TestRecoveryAllowanceAfterInterruptedInput(t *testing.T) {
	const id, display, discarded = "turns", "display-only-marker", "discarded-attempt-marker"
	ctx, dir := t.Context(), filepath.Join(t.TempDir(), "state")
	db, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Create(ctx, session.Session{ID: id, Goal: "exercise recovery", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	run := func(runID string, ref config.ModelRef, p protocol.Provider, input string, limit int) (Result, error) {
		t.Helper()
		model := string(ref)
		start := session.RunStart{RunID: runID, RetryLimit: &limit, ModelRef: &model}
		if input != "" {
			start.Input = &protocol.Message{Role: "user", Content: input}
		}
		row, _, err := db.BeginRun(ctx, id, start)
		if err != nil {
			t.Fatal(err)
		}
		owner := session.RunOwner{SessionID: id, RunID: runID, Epoch: row.RunEpoch}
		store := retryLoopStore{imageRecoveryStore{realSQLiteAgentStore{s: db}, owner}}
		loop := Loop{Store: store, Tools: fakeTools{}, Models: map[config.ModelRef]Model{ref: testModel(ref, p)}}
		return loop.Run(ctx, id, Options{Session: ref, RunID: runID, Resumed: row.RunEpoch > 1, PersistThoughts: true,
			RecoveryOwner: owner, RecoveryState: row.Retry, MaxSteps: 2,
			Recovery: Recovery{MaxRetries: limit, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}})
	}
	fail := unavailable(protocol.ReasonServerError, 503, 0)
	first := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			req.OnDelta(protocol.StreamDelta{Thought: display})
			return shellCall("once"), nil
		}
		req.OnDelta(protocol.StreamDelta{Thought: discarded})
		return protocol.ProviderResponse{}, fail
	}}
	result, err := run("original", testRef, first, "inspect", 1)
	if err == nil || result.Status != StatusInterrupted || first.n != 3 {
		t.Fatalf("initial outage: status=%s requests=%d err=%v", result.Status, first.n, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db = reopened
	row, err := db.Get(ctx, id)
	if err != nil || row.Status != StatusInterrupted || !strings.Contains(string(row.Error), KindProviderAvailability) ||
		row.Retry == nil || !row.Retry.Pending || row.Retry.Used != 1 || row.Retry.Limit != 1 {
		t.Fatalf("reopened outage: status=%s retry=%+v err=%v", row.Status, row.Retry, err)
	}
	if thoughts, err := db.DisplayThoughts(ctx, id, 0, 10); err != nil || len(thoughts) != 1 || thoughts[1] != display {
		t.Fatalf("expected only the accepted answer's display history: %v", err)
	}
	next := &flakyProvider{script: []any{fail, fail, answerOf("recovered")}}
	result, err = run("resume", "test/alternate", next, "", 2)
	if !errors.Is(err, session.ErrRecoveryLimit) || result.Status != StatusInterrupted || len(next.seen) != 0 {
		t.Fatalf("bare model switch: status=%s requests=%d err=%v", result.Status, len(next.seen), err)
	}
	result, err = run("fresh", "test/replacement", next, "new host input", 2)
	if err != nil || result.Status != StatusCompleted || result.Final != "recovered" || len(next.seen) != 3 {
		t.Fatalf("new turn: status=%s requests=%d err=%v", result.Status, len(next.seen), err)
	}
	for _, req := range next.seen {
		wire, err := json.Marshal(req.Messages)
		if err != nil || !strings.Contains(string(wire), "new host input") || strings.Contains(string(wire), display) || strings.Contains(string(wire), discarded) {
			t.Fatalf("new turn dropped input or replayed reasoning: %v", err)
		}
	}
	row, err = db.Get(ctx, id)
	if err != nil || row.Retry == nil || row.Retry.Limit != 2 || row.Retry.Used != 2 || row.Retry.Pending {
		t.Fatalf("new turn recovery debits: %+v, err=%v", row.Retry, err)
	}
}

func TestAvailabilityAllowanceSpansAnsweredSteps(t *testing.T) {
	fail := unavailable(protocol.ReasonServerError, 503, 0)
	// Consume three recoveries before the tool, then three on the next step.
	p := &flakyProvider{script: []any{fail, fail, fail, shellCall("once"), fail, fail, fail, fail, answerOf("unexpected seventh recovery")}}
	tools, store := &countingTools{}, envStore("contract")
	result, err := (&Loop{Models: testModels(p), Store: store, Tools: tools}).Run(context.Background(), "contract", Options{
		Session: testRef, RunID: "run", MaxSteps: 3, Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond},
	})
	var stopped *RecoveryError
	if !errors.As(err, &stopped) || stopped.Stop != RecoveryStopMaxRetries || result.Status != StatusInterrupted ||
		len(p.seen) != 8 || store.admissions != 8 || result.Usage.Requests != 8 || tools.calls.Load() != 1 {
		t.Fatalf("2 first sends + 6 recoveries: requests=%d admissions=%d usage=%d tools=%d result=%s err=%v",
			len(p.seen), store.admissions, result.Usage.Requests, tools.calls.Load(), result.Status, err)
	}
}

func TestOptionRefusalsFollowWireAndValueDuringFailover(t *testing.T) {
	const alias config.ModelRef = "test/another"
	route := config.Digest([]byte("same route"))
	for _, tc := range []struct {
		name, route, tier, ttl, wantTier string
		omitRetention                    bool
	}{
		{"same-wire", route, "priority", "24h", "", true},
		{"different-tier", route, "flex", "24h", "flex", true},
		{"different-retention", route, "priority", "1h", "", false},
		{"different-wire", config.Digest([]byte("other route")), "priority", "24h", "priority", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &flakyProvider{script: []any{
				&protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonServiceTierUnsupported},
				&protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonRetentionUnsupported},
				unavailable(protocol.ReasonServerError, 503, 0),
			}}
			q := &flakyProvider{script: []any{answerOf("done")}}
			a, b := testModel(testRef, p), testModel(alias, q)
			a.RouteDigest, a.ServiceTier, a.CacheTTL = route, "priority", "24h"
			b.RouteDigest, b.ServiceTier, b.CacheTTL = tc.route, tc.tier, tc.ttl
			l := Loop{Models: map[config.ModelRef]Model{testRef: a, alias: b}, Store: newState("route"), Tools: fakeTools{}}
			res, err := l.Run(t.Context(), "route", Options{RunID: "run", Session: testRef, Failover: []config.ModelRef{alias}, MaxSteps: 1, Interactive: true})
			if err != nil || res.Final != "done" || len(p.seen) != 3 || len(q.seen) != 1 || res.Spend.ModelRequests != 4 {
				t.Fatalf("unexpected attempts: %d + %d status=%s err=%v", len(p.seen), len(q.seen), res.Status, err)
			}
			req := q.seen[0]
			if req.ServiceTier != tc.wantTier || req.OmitCacheRetention != tc.omitRetention || req.CacheAffinityOnly || req.DisablePromptCache || req.CacheAffinity != p.seen[0].CacheAffinity {
				t.Fatalf("tier=%q omitRetention=%t cacheOnly=%t", req.ServiceTier, req.OmitCacheRetention, req.CacheAffinityOnly)
			}
		})
	}
}

func TestCacheAdaptationDoesNotSpendAvailabilityAllowance(t *testing.T) {
	cacheErr := &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported}
	p := &flakyProvider{script: []any{cacheErr, unavailable(protocol.ReasonServerError, 503, 0), answerOf("ok")}}
	result, err, store := runCacheFallbackTest(t, context.Background(), p, Options{
		Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1},
	}, &config.Cost{Input: 1, Output: 1})
	if err != nil || result.Status != StatusCompleted || len(p.seen) != 3 || store.admissions != 3 || result.Usage.Requests != 3 ||
		p.seen[0].CacheAffinityOnly || !p.seen[1].CacheAffinityOnly || !p.seen[2].CacheAffinityOnly {
		t.Fatalf("1 initial + 1 protocol adaptation + 1 availability recovery: requests=%d admissions=%d status=%s err=%v",
			len(p.seen), store.admissions, result.Status, err)
	}
}
