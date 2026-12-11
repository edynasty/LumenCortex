package hostclient

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"
)

// OPUS-P3A-N01: pages of one scan are separate reads, so an ID missing from a multi-page
// scan is held, never counted, and removed only on an authoritative absence.
func TestOpusP3StitchedScanHoldsMissingIDUntilProven(t *testing.T) {
	ctx := context.Background()
	pages := map[string]MembershipSnapshot{
		"":   {Revisions: map[string]string{"a": "1", "b": "1"}, NextPageToken: "p2"},
		"p2": {Revisions: map[string]string{"c": "1"}},
	}
	var (
		answer   MembershipConfirmation
		asked    [][]string
		calls    int
		failNext bool
		diffs    []MembershipDiff
		view     map[string]string
	)
	busy := errors.New("view temporarily unavailable")
	v := NewRevalidator(RevalidatorConfig{
		MaxListPagesPerCycle: 1,
		ListMembership: func(_ context.Context, ws, token string) (MembershipSnapshot, error) {
			calls++
			p := pages[token]
			return MembershipSnapshot{Revisions: maps.Clone(p.Revisions), NextPageToken: p.NextPageToken}, nil
		},
		ConfirmMembership: func(_ context.Context, ws string, ids []string) (MembershipConfirmation, error) {
			calls++
			if ws != "w" {
				t.Errorf("confirmation for workspace %q", ws)
			}
			asked = append(asked, ids)
			return answer, nil
		},
		OnMembershipDiff: func(_ context.Context, _ string, d MembershipDiff, s MembershipSnapshot, p *Publication) error {
			if failNext {
				failNext = false
				return busy
			}
			return p.Commit(func() { diffs = append(diffs, d); view = s.Revisions })
		},
	})
	defer v.Stop()
	v.WatchWorkspace("w")
	cycles := func(n int) {
		t.Helper()
		for range n {
			calls = 0
			if _, err := v.RevalidateNow(ctx); err != nil && !errors.Is(err, busy) {
				t.Fatal(err)
			}
			if calls > 1 {
				t.Fatalf("global request budget exceeded: %d", calls)
			}
		}
	}
	removed := func(id string) int {
		n := 0
		for _, d := range diffs {
			if slices.Contains(d.Removed, id) {
				n++
			}
		}
		return n
	}

	cycles(2)
	if len(diffs) != 1 || len(view) != 3 {
		t.Fatalf("baseline: %+v %v", diffs, view)
	}

	// c disappears from the stitched scan; unproven answers never remove it, however often.
	pages["p2"] = MembershipSnapshot{Revisions: map[string]string{}}
	cycles(12)
	answer = MembershipConfirmation{Present: map[string]string{"c": "1"}, Absent: []string{"c"}} // contradictory
	cycles(4)
	answer = MembershipConfirmation{Absent: []string{"zz"}} // not asked
	cycles(4)
	if removed("c") != 0 || view["c"] != "1" || len(asked) < 5 {
		t.Fatalf("unproven removal published: diffs=%+v view=%v asked=%v", diffs, view, asked)
	}
	for _, ids := range asked {
		if !slices.Equal(ids, []string{"c"}) {
			t.Fatalf("asked for %v, want only the held ID", ids)
		}
	}

	// An authoritative absence removes c once; a failed publication is delivered again.
	answer = MembershipConfirmation{Absent: []string{"c"}}
	failNext = true
	cycles(6)
	if removed("c") != 1 || len(view) != 2 {
		t.Fatalf("proven removal: diffs=%+v view=%v", diffs, view)
	}

	// b moves out of the scan window but is present: its revision refreshes, never removed.
	pages[""] = MembershipSnapshot{Revisions: map[string]string{"a": "1"}, NextPageToken: "p2"}
	answer = MembershipConfirmation{Present: map[string]string{"b": "2"}}
	cycles(6)
	if removed("b") != 0 || view["b"] != "2" {
		t.Fatalf("present ID: diffs=%+v view=%v", diffs, view)
	}
}

func TestOpusP3ConfirmationIsFencedByGeneration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}, 1), make(chan struct{})
	pages := map[string]MembershipSnapshot{
		"":   {Revisions: map[string]string{"a": "1"}, NextPageToken: "p2"},
		"p2": {Revisions: map[string]string{"c": "1"}},
	}
	blocking := false
	writes := 0
	var view map[string]string
	v := NewRevalidator(RevalidatorConfig{
		MaxListPagesPerCycle: 1,
		ListMembership: func(_ context.Context, _, token string) (MembershipSnapshot, error) {
			p := pages[token]
			return MembershipSnapshot{Revisions: maps.Clone(p.Revisions), NextPageToken: p.NextPageToken}, nil
		},
		ConfirmMembership: func(ctx context.Context, _ string, ids []string) (MembershipConfirmation, error) {
			if blocking {
				entered <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return MembershipConfirmation{Absent: ids}, nil
		},
		OnMembershipDiff: func(_ context.Context, _ string, _ MembershipDiff, s MembershipSnapshot, p *Publication) error {
			return p.Commit(func() { writes++; view = s.Revisions })
		},
	})
	defer v.Stop()
	v.WatchWorkspace("w")
	for range 2 {
		if _, err := v.RevalidateNow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	pages["p2"] = MembershipSnapshot{Revisions: map[string]string{}}
	for range 2 { // scan both pages; c becomes held
		if _, err := v.RevalidateNow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	base := writes
	blocking = true
	done := make(chan error, 1)
	go func() { _, err := v.RevalidateNow(ctx); done <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("confirmation did not start")
	}
	v.TriggerReconnect()
	close(release)
	if err := <-done; err == nil {
		t.Fatal("confirmation from a retired generation was accepted")
	}
	if writes != base || view["c"] != "1" {
		t.Fatalf("retired-generation confirmation published: writes=%d view=%v", writes, view)
	}
	blocking = false
	for range 3 { // confirmations alternate with scan pages
		if _, err := v.RevalidateNow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := view["c"]; ok || writes != base+1 {
		t.Fatalf("current-generation confirmation not applied: writes=%d view=%v", writes, view)
	}
}

// OPUS-P3A-N02: the shared fetch belongs to the generation; a caller's context bounds only
// its own wait, and client guards still fence the cycle they belong to.
func TestOpusP3SharedRefreshLifecycleIsGenerationOwned(t *testing.T) {
	key := ResourceKey{WorkspaceID: "w", Kind: ResourceSession, ID: "s"}
	commit := func(_ context.Context, _ ResourceKey, _ RefreshResult, p *Publication) error {
		return p.Commit(func() {})
	}
	waitDirty := func(t *testing.T, r *Reconciler, ctx context.Context) {
		t.Helper()
		for r.Health().DirtyCount != 1 {
			select {
			case <-ctx.Done():
				t.Fatal("caller did not coalesce")
			case <-time.After(time.Millisecond):
			}
		}
	}

	t.Run("owner leaving does not fail the cycle a live caller awaits", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		entered := make(chan int, 2)
		release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		n := 0
		r := NewReconciler(func(ctx context.Context, _ ResourceKey) (RefreshResult, error) {
			i := n
			n++
			entered <- i
			select {
			case <-release[i]:
			case <-ctx.Done():
				return RefreshResult{}, ctx.Err()
			}
			return RefreshResult{ResourceRevision: []string{"r1", "r2"}[i]}, nil
		}, commit)
		ownerCtx, cancelOwner := context.WithCancel(ctx)
		owner := make(chan error, 1)
		go func() { owner <- r.Refresh(ownerCtx, key) }()
		<-entered
		live := make(chan error, 1)
		go func() { live <- r.Refresh(ctx, key) }()
		waitDirty(t, r, ctx)
		close(release[0])
		if err := <-owner; err != nil {
			t.Fatal(err)
		}
		<-entered // follow-up fetch is running
		cancelOwner()
		close(release[1])
		if err := <-live; err != nil {
			t.Fatalf("live caller failed: %v", err)
		}
		if rev, _ := r.LastRevision(key); rev != "r2" {
			t.Fatalf("follow-up not applied: %q", rev)
		}
	})

	t.Run("last caller leaving cancels the fetch but keeps a later caller's follow-up", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		canceled := make(chan struct{})
		n := 0
		r := NewReconciler(func(fctx context.Context, _ ResourceKey) (RefreshResult, error) {
			n++
			if n == 1 {
				<-fctx.Done() // only the abandoned-cycle cancellation can end this fetch
				close(canceled)
				return RefreshResult{}, fctx.Err()
			}
			return RefreshResult{ResourceRevision: "r2"}, nil
		}, commit)
		ownerCtx, cancelOwner := context.WithCancel(ctx)
		owner := make(chan error, 1)
		go func() { owner <- r.Refresh(ownerCtx, key) }()
		for r.Health().InFlightCount != 1 {
			time.Sleep(time.Millisecond)
		}
		cancelOwner()
		if err := <-owner; !errors.Is(err, context.Canceled) {
			t.Fatalf("owner: %v", err)
		}
		select {
		case <-canceled:
		case <-ctx.Done():
			t.Fatal("abandoned fetch kept running")
		}
		if err := r.Refresh(ctx, key); err != nil {
			t.Fatal(err)
		}
		if rev, _ := r.LastRevision(key); rev != "r2" || r.Health().Degraded {
			t.Fatalf("later refresh: rev=%q health=%+v", rev, r.Health())
		}
	})

	t.Run("client guard still fences the follow-up it requested", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		entered := make(chan int, 2)
		release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		n := 0
		r := NewReconciler(func(ctx context.Context, _ ResourceKey) (RefreshResult, error) {
			i := n
			n++
			entered <- i
			<-release[i]
			return RefreshResult{ResourceRevision: []string{"r1", "r2"}[i]}, nil
		}, commit)
		owner := make(chan error, 1)
		go func() { owner <- r.Refresh(ctx, key) }()
		<-entered
		guard := newViewGeneration()
		guarded := make(chan error, 1)
		go func() { guarded <- r.refresh(ctx, key, nil, guard) }()
		waitDirty(t, r, ctx)
		close(release[0])
		if err := <-owner; err != nil {
			t.Fatal(err)
		}
		<-entered
		guard.retire()
		close(release[1])
		if err := <-guarded; !errors.Is(err, ErrStaleGeneration) {
			t.Fatalf("guarded follow-up: %v", err)
		}
		if rev, _ := r.LastRevision(key); rev != "r1" {
			t.Fatalf("retired guard did not fence the write: %q", rev)
		}
	})
}
