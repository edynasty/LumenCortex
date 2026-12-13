package hostclient

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/hostapi"
	"sync/atomic"
	"testing"
	"time"
)

func TestR3TypedFutureRetry(t *testing.T) {
	supplied := decodeHostError(500, []byte(`{"code":"FUTURE_DECISION_R3","message":"busy","retry":"after_refresh"}`), false)
	fallback := decodeHostError(500, []byte(`{"code":"FUTURE_DECISION_R3","message":"busy"}`), false)
	if supplied == nil || fallback == nil || supplied.Code != "FUTURE_DECISION_R3" || fallback.Code != supplied.Code || supplied.Code.Known() {
		t.Fatal("expected unknown typed result")
	}
	if supplied.Retry != hostapi.RetryAfterRefresh || fallback.Retry != hostapi.CodeInternal.DefaultRetry() || fallback.Retry != hostapi.RetryAfterReconcile {
		t.Fatal("explicit and default retry semantics diverged")
	}
}
func TestR3CurrentWaiterLeaves(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	first, second, releaseFirst, releaseSecond := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	key := ResourceKey{WorkspaceID: "fixture", Kind: ResourceSession, ID: "s"}
	var calls atomic.Int32
	rec := NewReconciler(func(fetch context.Context, _ ResourceKey) (RefreshResult, error) {
		var gate chan struct{}
		var revision string
		switch calls.Add(1) {
		case 1:
			close(first)
			gate = releaseFirst
			revision = "v1"
		case 2:
			close(second)
			gate = releaseSecond
			revision = "v2"
		default:
			return RefreshResult{}, errors.New("unexpected third fetch")
		}
		select {
		case <-gate:
			return RefreshResult{ResourceRevision: revision}, nil
		case <-fetch.Done():
			return RefreshResult{}, fetch.Err()
		case <-ctx.Done():
			return RefreshResult{}, ctx.Err()
		}
	}, nil)
	launch := func(c context.Context) chan error {
		done := make(chan error, 1)
		go func() { done <- rec.Refresh(c, key) }()
		return done
	}
	await := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("cycle start timeout")
		}
	}
	check := func(ch <-chan error, want error) {
		t.Helper()
		select {
		case got := <-ch:
			if !errors.Is(got, want) {
				t.Fatalf("cycle returned %v", got)
			}
		case <-ctx.Done():
			t.Fatal("cycle result timeout")
		}
	}
	counts := func() (int, int) {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		s := rec.slotLocked(key)
		return len(s.waiters), len(s.nextWaiters)
	}
	owner := launch(ctx)
	await(first)
	leaving, cancel := context.WithCancel(ctx)
	defer cancel()
	early := launch(leaving)
	survivor := launch(ctx)
	for {
		a, b := counts()
		if a == 1 && b == 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("waiters never joined")
		case <-time.After(time.Millisecond):
		}
	}
	close(releaseFirst)
	await(second)
	check(owner, nil)
	if a, b := counts(); a != 2 || b != 0 {
		t.Fatal("not two waiters on the same current cycle")
	}
	cancel()
	check(early, context.Canceled)
	if a, b := counts(); a != 1 || b != 0 {
		t.Fatal("survivor not waiting in second cycle")
	}
	close(releaseSecond)
	check(survivor, nil)
	if v, ok := rec.LastRevision(key); !ok || v != "v2" || calls.Load() != 2 {
		t.Fatal("surviving caller failed to publish the same cycle")
	}
}
