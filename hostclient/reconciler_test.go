package hostclient

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReconcilerSingleFlightDirtyCoalescing(t *testing.T) {
	key := ResourceKey{WorkspaceID: "ws-1", Kind: ResourceSession, ID: "s-1"}

	var (
		inFlight       atomic.Int32
		maxConcurrent  atomic.Int32
		fetchCount     atomic.Int32
		firstEntered   = make(chan struct{})
		releaseFirst   = make(chan struct{})
		appliedMu      sync.Mutex
		appliedPayload any
	)

	rec := NewReconciler(
		func(ctx context.Context, k ResourceKey) (RefreshResult, error) {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			n := fetchCount.Add(1)
			if n == 1 {
				close(firstEntered)
				select {
				case <-releaseFirst:
				case <-ctx.Done():
					return RefreshResult{}, ctx.Err()
				}
			}
			return RefreshResult{
				ResourceRevision: fmt.Sprintf("r1:rev-%d", n),
				Payload:          n,
			}, nil
		},
		func(_ context.Context, _ ResourceKey, res RefreshResult, p *Publication) error {
			return p.Commit(func() {
				appliedMu.Lock()
				appliedPayload = res.Payload
				appliedMu.Unlock()
			})
		},
	)

	// Start first refresh and wait until it is inside Fetch.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := rec.Refresh(context.Background(), key); err != nil {
			t.Errorf("initial refresh failed: %v", err)
		}
	}()
	<-firstEntered

	// Fire 15 concurrent invalidations/refreshes while fetch #1 is in-flight.
	for i := 0; i < 15; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := rec.Refresh(context.Background(), key); err != nil {
				t.Errorf("concurrent refresh failed: %v", err)
			}
		}()
	}
	// Give goroutines a moment to queue behind single-flight.
	time.Sleep(25 * time.Millisecond)
	close(releaseFirst)
	wg.Wait()

	if maxConcurrent.Load() != 1 {
		t.Fatalf("max concurrent fetches for same key = %d, want 1", maxConcurrent.Load())
	}
	// 15 concurrent invalidations MUST coalesce into 1 follow-up fetch (total = 2 fetches).
	if got := fetchCount.Load(); got != 2 {
		t.Fatalf("total fetch count = %d, want 2 (1 initial + 1 coalesced follow-up)", got)
	}
	rev, ok := rec.LastRevision(key)
	if !ok || rev != "r1:rev-2" {
		t.Fatalf("LastRevision = (%q, %v), want (r1:rev-2, true)", rev, ok)
	}
	appliedMu.Lock()
	gotPayload := appliedPayload
	appliedMu.Unlock()
	if gotPayload != int32(2) {
		t.Fatalf("applied payload = %v, want 2", gotPayload)
	}
}

func TestReconcilerGenerationDropPreventsStaleApply(t *testing.T) {
	key := ResourceKey{WorkspaceID: "ws-1", Kind: ResourceRun, ID: "s-1"}

	entered := make(chan struct{})
	release := make(chan struct{})
	var applyCount atomic.Int32

	rec := NewReconciler(
		func(ctx context.Context, _ ResourceKey) (RefreshResult, error) {
			close(entered)
			// Even if fetch ignores ctx cancellation and returns stale data late, generation check MUST drop it!
			<-release
			return RefreshResult{ResourceRevision: "r1:stale", Payload: "stale-data"}, nil
		},
		func(_ context.Context, _ ResourceKey, _ RefreshResult, p *Publication) error {
			return p.Commit(func() { applyCount.Add(1) })
		},
	)

	errCh := make(chan error, 1)
	go func() {
		errCh <- rec.Refresh(context.Background(), key)
	}()
	<-entered

	// Advance generation while fetch is in-flight (e.g., grant replacement or reconnect).
	newGen := rec.AdvanceGeneration("grant_replaced")
	if newGen != 2 {
		t.Fatalf("new generation = %d, want 2", newGen)
	}
	close(release)

	err := <-errCh
	if !errors.Is(err, ErrStaleGeneration) {
		t.Fatalf("stale refresh error = %v, want ErrStaleGeneration", err)
	}
	if applyCount.Load() != 0 {
		t.Fatalf("stale response was applied %d times, want 0", applyCount.Load())
	}
	if _, ok := rec.LastRevision(key); ok {
		t.Fatal("stale revision must not be recorded")
	}
	if h := rec.Health(); h.DroppedStaleCount != 1 {
		t.Fatalf("DroppedStaleCount = %d, want 1", h.DroppedStaleCount)
	}
}

func TestReconcilerDegradedOnGapAndApplyFailureRecoversCleanly(t *testing.T) {
	key := ResourceKey{WorkspaceID: "ws-1", Kind: ResourceSession, ID: "s-1"}

	var failApply atomic.Bool
	failApply.Store(true)
	var revSeq atomic.Int32

	rec := NewReconciler(
		func(_ context.Context, _ ResourceKey) (RefreshResult, error) {
			n := revSeq.Add(1)
			return RefreshResult{ResourceRevision: fmt.Sprintf("r1:v%d", n)}, nil
		},
		func(_ context.Context, _ ResourceKey, _ RefreshResult, p *Publication) error {
			if failApply.Load() {
				return errors.New("disk full")
			}
			return p.Commit(func() {})
		},
	)

	// 1. Apply failure marks degraded and NEVER advances applied revision.
	if err := rec.Refresh(context.Background(), key); err == nil {
		t.Fatal("expected apply failure error")
	}
	if h := rec.Health(); !h.Degraded || h.DegradedReason != "apply_failed" {
		t.Fatalf("health after apply failure = %+v, want degraded=true reason=apply_failed", h)
	}
	if _, ok := rec.LastRevision(key); ok {
		t.Fatal("revision must not advance when apply fails")
	}

	// 2. Stream gap marks degraded and recovers once authoritative refresh + apply succeed.
	failApply.Store(false)
	if err := rec.HandleStreamGap(context.Background(), key); err != nil {
		t.Fatalf("HandleStreamGap recovery failed: %v", err)
	}
	if h := rec.Health(); h.Degraded {
		t.Fatalf("expected degraded cleared after recovery, got %+v", h)
	}
	rev1, ok := rec.LastRevision(key)
	if !ok || !RevisionChanged("", rev1) {
		t.Fatalf("unexpected revision after recovery: %q %v", rev1, ok)
	}

	// 3. Cursor reset also recovers cleanly and updates opaque revision.
	if err := rec.HandleCursorReset(context.Background(), key, "retention"); err != nil {
		t.Fatalf("HandleCursorReset recovery failed: %v", err)
	}
	rev2, ok := rec.LastRevision(key)
	if !ok || !RevisionChanged(rev1, rev2) {
		t.Fatalf("expected revision change after cursor reset recovery: rev1=%q rev2=%q", rev1, rev2)
	}
}
