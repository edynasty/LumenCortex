package hostclient

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestRevalidatorBudgetedRoundRobinAndMembershipDiff(t *testing.T) {
	var (
		mu       sync.Mutex
		checked  = map[string]int{}
		memState = map[string]string{"s1": "r1:a", "s2": "r1:b"}
		diffs    []MembershipDiff
	)

	rec := NewReconciler(
		func(_ context.Context, key ResourceKey) (RefreshResult, error) {
			mu.Lock()
			checked[key.ID]++
			mu.Unlock()
			return RefreshResult{ResourceRevision: "r1:ok"}, nil
		},
		nil,
	)

	rev := NewRevalidator(RevalidatorConfig{
		Interval:             time.Hour, // driven synchronously here
		MaxWatchedPerCycle:   2,
		MaxListPagesPerCycle: 2,
		Reconciler:           rec,
		ListMembership: func(_ context.Context, _, _ string) (MembershipSnapshot, error) {
			mu.Lock()
			defer mu.Unlock()
			cp := make(map[string]string, len(memState))
			for k, v := range memState {
				cp[k] = v
			}
			return MembershipSnapshot{Revisions: cp}, nil
		},
		OnMembershipDiff: func(_ context.Context, _ string, diff MembershipDiff, _ MembershipSnapshot, p *Publication) error {
			return p.Commit(func() {
				mu.Lock()
				diffs = append(diffs, diff)
				mu.Unlock()
			})
		},
	})

	for i := 1; i <= 5; i++ {
		rev.Watch(ResourceKey{WorkspaceID: "ws-1", Kind: ResourceSession, ID: fmt.Sprintf("s%d", i)})
	}
	rev.WatchWorkspace("ws-1")

	// Cycle 1: probes only 2 watched resources (budgeted), captures initial membership [s1, s2].
	st1, err := rev.RevalidateNow(context.Background())
	if err != nil || st1.WatchedChecked != 2 {
		t.Fatalf("cycle 1 stats=%+v err=%v, want WatchedChecked=2", st1, err)
	}

	// Mutate membership: s1 changed, s2 removed, s3 added.
	mu.Lock()
	memState = map[string]string{"s1": "r1:a2", "s3": "r1:c"}
	mu.Unlock()

	// Cycle 2 + Cycle 3: round-robin visits all 5 watched keys within 3 cycles (2+2+2=6 checks).
	if _, err := rev.RevalidateNow(context.Background()); err != nil {
		t.Fatalf("cycle 2: %v", err)
	}
	if _, err := rev.RevalidateNow(context.Background()); err != nil {
		t.Fatalf("cycle 3: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("s%d", i)
		if checked[id] == 0 {
			t.Fatalf("round-robin missed watched key %s: %+v", id, checked)
		}
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 membership diffs (initial + mutation), got %+v", diffs)
	}
	d := diffs[1]
	if len(d.Added) != 1 || d.Added[0] != "s3" || len(d.Removed) != 1 || d.Removed[0] != "s2" || len(d.Changed) != 1 || d.Changed[0] != "s1" {
		t.Fatalf("unexpected membership diff: %+v", d)
	}
}

func TestRevalidatorTriggerReconnectRefocusAndAuthHalt(t *testing.T) {
	var (
		failAuth atomic.Bool
		authSeen atomic.Int32
	)
	rec := NewReconciler(
		func(_ context.Context, _ ResourceKey) (RefreshResult, error) {
			if failAuth.Load() {
				return RefreshResult{}, hostapi.NewError(hostapi.CodePermissionDenied, "revoked")
			}
			return RefreshResult{ResourceRevision: "r1:ok"}, nil
		},
		nil,
	)

	rev := NewRevalidator(RevalidatorConfig{
		Interval:   50 * time.Millisecond,
		Reconciler: rec,
		OnAuthError: func(_ error) {
			authSeen.Add(1)
		},
	})
	rev.Watch(ResourceKey{WorkspaceID: "ws-1", Kind: ResourceSession, ID: "s1"})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rev.Start(ctx)
	defer rev.Stop()

	rev.TriggerReconnect()
	rev.TriggerRefocus()

	deadline := time.Now().Add(3 * time.Second)
	for {
		if rev.Stats().Cycles >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("revalidator did not run triggered cycle: %+v", rev.Stats())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Simulate auth revocation: background loop must halt cleanly and invoke OnAuthError once.
	failAuth.Store(true)
	rev.TriggerRefocus()

	haltDeadline := time.Now().Add(3 * time.Second)
	for {
		if rev.Stats().AuthHalted && authSeen.Load() == 1 {
			break
		}
		if time.Now().After(haltDeadline) {
			t.Fatalf("revalidator did not halt on PERMISSION_DENIED: stats=%+v authSeen=%d", rev.Stats(), authSeen.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
