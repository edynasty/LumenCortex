package hostclient

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestSolP3ApplyCannotCommitAfterGenerationAdvance(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, reason := range []string{"workspace switch", "reconnect", "close", "authorization revoked"} {
		t.Run(reason, func(t *testing.T) {
			entered, advanced := make(chan struct{}), make(chan struct{})
			applied := make(chan struct{}, 1)
			r := NewReconciler(func(context.Context, ResourceKey) (RefreshResult, error) {
				return RefreshResult{ResourceRevision: "old"}, nil
			}, func(ctx context.Context, _ ResourceKey, _ RefreshResult, p *Publication) error {
				close(entered)
				select {
				case <-advanced:
				case <-ctx.Done():
					return ctx.Err()
				}
				return p.Commit(func() { applied <- struct{}{} })
			})
			result := make(chan error, 1)
			go func() { result <- r.Refresh(ctx, ResourceKey{WorkspaceID: "first", ID: "s"}) }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("apply did not enter")
			}
			go func() { r.AdvanceGeneration(reason); close(advanced) }()
			select {
			case <-advanced:
			case <-ctx.Done():
				t.Fatal("generation could not advance with prepare in flight")
			}
			select {
			case err := <-result:
				if !errors.Is(err, ErrStaleGeneration) {
					t.Fatalf("obsolete refresh: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("old refresh did not settle")
			}
			select {
			case <-applied:
				t.Fatal("old view was applied after generation advance")
			default:
			}
		})
	}
}

func TestSolP3MembershipCallbackFailureRemainsRetryable(t *testing.T) {
	attempts, applied := 0, 0
	transient := errors.New("view write temporarily unavailable")
	v := NewRevalidator(RevalidatorConfig{
		ListMembership: func(context.Context, string, string) (MembershipSnapshot, error) {
			return MembershipSnapshot{Revisions: map[string]string{"s": "r1:a"}}, nil
		},
		OnMembershipDiff: func(_ context.Context, _ string, diff MembershipDiff, _ MembershipSnapshot, pub *Publication) error {
			attempts++
			if !slices.Equal(diff.Added, []string{"s"}) {
				return fmt.Errorf("unapplied diff was consumed: %+v", diff)
			}
			if attempts == 1 {
				return transient
			}
			return pub.Commit(func() { applied++ })
		},
	})
	defer v.Stop()
	v.WatchWorkspace("w")
	if _, err := v.RevalidateNow(context.Background()); !errors.Is(err, transient) {
		t.Fatalf("first attempt: %v", err)
	}
	if _, err := v.RevalidateNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || applied != 1 {
		t.Fatalf("same change not retried: attempts=%d applied=%d", attempts, applied)
	}
}

func TestSolP3PartialMembershipDoesNotForgetDeletionBaseline(t *testing.T) {
	cycle, removals := 0, 0
	views := []MembershipSnapshot{
		{Revisions: map[string]string{"a": "r1:a", "b": "r1:b"}},
		{Revisions: map[string]string{"a": "r1:a"}, Truncated: true},
		{Revisions: map[string]string{"a": "r1:a"}},
	}
	v := NewRevalidator(RevalidatorConfig{
		ListMembership: func(context.Context, string, string) (MembershipSnapshot, error) {
			s := views[cycle]
			cycle++
			return s, nil
		},
		OnMembershipDiff: func(_ context.Context, _ string, d MembershipDiff, _ MembershipSnapshot, p *Publication) error {
			return p.Commit(func() {
				if slices.Contains(d.Removed, "b") {
					removals++
				}
			})
		},
	})
	defer v.Stop()
	v.WatchWorkspace("w")
	for i := range views {
		if _, err := v.RevalidateNow(context.Background()); err != nil {
			t.Fatal(err)
		}
		if i < 2 && removals != 0 {
			t.Fatal("partial scan asserted removal")
		}
	}
	if removals != 1 {
		t.Fatalf("complete scan forgot previously-known b: removals=%d", removals)
	}
}

func TestSolP3MembershipProgressSharesPageBudget(t *testing.T) {
	const pages = 5
	const budget = 2
	phase := 0
	calls := 0
	applied := map[string]MembershipSnapshot{}
	removed := map[string][]string{}
	v := NewRevalidator(RevalidatorConfig{
		MaxListPagesPerCycle: budget, MaxWorkspaceRegistrations: 3,
		ListMembership: func(_ context.Context, ws, token string) (MembershipSnapshot, error) {
			calls++
			i := 0
			if token != "" {
				if _, err := fmt.Sscanf(token, "%d", &i); err != nil {
					return MembershipSnapshot{}, err
				}
			}
			page := MembershipSnapshot{Revisions: map[string]string{}}
			if phase == 0 || i != 1 {
				page.Revisions[fmt.Sprintf("%s%d", ws, i)] = "same"
			}
			if i < pages-1 {
				page.NextPageToken = fmt.Sprint(i + 1)
			}
			return page, nil
		},
		// Pages are separate reads, so a row missing from a multi-page scan is removed only
		// after an authoritative confirmation, which costs a unit of the same global budget.
		ConfirmMembership: func(_ context.Context, ws string, ids []string) (MembershipConfirmation, error) {
			calls++
			c := MembershipConfirmation{Present: map[string]string{}}
			for _, id := range ids {
				if phase == 1 && id == ws+"1" {
					c.Absent = append(c.Absent, id)
				} else {
					c.Present[id] = "same"
				}
			}
			return c, nil
		},
		OnMembershipDiff: func(_ context.Context, ws string, d MembershipDiff, s MembershipSnapshot, p *Publication) error {
			return p.Commit(func() { applied[ws] = s; removed[ws] = append(removed[ws], d.Removed...) })
		},
	})
	defer v.Stop()
	ids := []string{"a", "b", "c"}
	for _, id := range ids {
		if !v.WatchWorkspace(id) {
			t.Fatalf("watch %s failed", id)
		}
	}
	if v.WatchWorkspace("d") {
		t.Fatal("workspace registration cap not enforced")
	}
	for phase = 0; phase < 2; phase++ {
		for i := 0; i < 2*pages*len(ids); i++ {
			calls = 0
			if _, err := v.RevalidateNow(context.Background()); err != nil {
				t.Fatal(err)
			}
			if calls > budget {
				t.Fatalf("global budget exceeded: %d > %d", calls, budget)
			}
			for _, view := range applied {
				if n := len(view.Revisions); n != pages && n != pages-1 {
					t.Fatalf("partial snapshot published: %d rows", n)
				}
			}
		}
		for _, id := range ids {
			if got := len(applied[id].Revisions); got != pages-phase {
				t.Fatalf("workspace %s did not converge: %d rows in phase %d", id, got, phase)
			}
			if phase == 1 && !slices.Equal(removed[id], []string{id + "1"}) {
				t.Fatalf("workspace %s removals: %v", id, removed[id])
			}
		}
	}
}

func TestSolP3MembershipPrepareFencedOnReconnectAndStop(t *testing.T) {
	for _, mode := range []string{"reconnect", "membership-only reconnect", "stop"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			writes := make(chan struct{}, 1)
			var r *Reconciler
			if mode == "reconnect" {
				r = NewReconciler(nil, nil)
			}
			v := NewRevalidator(RevalidatorConfig{Reconciler: r,
				ListMembership: func(context.Context, string, string) (MembershipSnapshot, error) {
					return MembershipSnapshot{Revisions: map[string]string{"s": "r"}}, nil
				},
				OnMembershipDiff: func(ctx context.Context, _ string, _ MembershipDiff, _ MembershipSnapshot, p *Publication) error {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
					}
					return p.Commit(func() { writes <- struct{}{} })
				},
			})
			v.WatchWorkspace("w")
			done := make(chan error, 1)
			go func() { _, err := v.RevalidateNow(ctx); done <- err }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("no publication preparation")
			}
			if mode == "stop" {
				stopped := make(chan struct{})
				go func() { v.Stop(); close(stopped) }()
				select {
				case <-stopped:
				case <-ctx.Done():
					t.Fatal("stop did not join in-flight scan")
				}
			} else {
				v.TriggerReconnect()
				close(release)
				defer v.Stop()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("obsolete scan accepted")
				}
			case <-ctx.Done():
				t.Fatal("scan did not finish")
			}
			select {
			case <-writes:
				t.Fatal("obsolete membership published")
			default:
			}
		})
	}
}
