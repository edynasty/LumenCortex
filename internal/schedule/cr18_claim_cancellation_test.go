package schedule

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// The callback barrier sits after the real SQLite claim but before any job is admitted.
// It models a local action that has not yet done work when activation is cancelled.
type solCR18ClaimBarrier struct {
	*fakeActions
	entered chan context.Context
	release chan struct{}
}

func (a *solCR18ClaimBarrier) RunShell(ctx context.Context, task Task) (string, error) {
	if task.Name == "first occurrence" {
		a.entered <- ctx
		<-a.release
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	return a.fakeActions.RunShell(ctx, task)
}

func TestSolCR18CancelAtClaimDoesNotSilentlyConsumeOneShot(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(testBase)
	dir := filepath.Join(t.TempDir(), ".lumencortex")
	store := openScheduleStore(t, dir)
	defer func() { _ = store.Close() }()
	seed, err := New(Options{Store: store, Actions: newFakeActions(), Now: clock.Now, MinInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer seed.Close()
	at := testBase.Add(time.Minute)
	task, err := seed.Create(ctx, Spec{Name: "first occurrence", Kind: KindShell, Shell: &ShellPayload{Command: "true"}, Trigger: Trigger{Kind: TriggerOnce, At: at}, MissedPolicy: MissedRunOnce})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(5 * time.Minute)
	actions := &solCR18ClaimBarrier{fakeActions: newFakeActions(), entered: make(chan context.Context, 1), release: make(chan struct{})}
	s, err := New(Options{Store: store, Actions: actions, Now: clock.Now, MinInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	released := false
	defer func() {
		if !released {
			close(actions.release)
		}
	}()
	startCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	started := make(chan error, 1)
	go func() { started <- s.Start(startCtx) }()
	var actionCtx context.Context
	select {
	case actionCtx = <-actions.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("startup did not reach the post-claim action barrier")
	}
	claimed := mustTask(t, store, task.ID)
	if claimed.FireCount != 1 || claimed.NextRunAt != nil || claimed.LastStatus != session.ScheduleStatusOutcomeUnknown {
		t.Fatalf("not at durable claim barrier: %+v", claimed)
	}
	cancel()
	select {
	case <-actionCtx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("activation cancellation did not reach the in-flight action")
	}
	close(actions.release)
	released = true
	select {
	case err := <-started:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Start returned %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Start did not return after cancellation")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openScheduleStore(t, dir)
	resumed := newFakeActions()
	next := newTestScheduler(t, store, resumed, clock, nil)
	defer next.Close()
	if err := next.Start(ctx); err != nil {
		t.Fatalf("activate after reopen: %v", err)
	}
	final := mustTask(t, store, task.ID)
	before, _ := actions.count()
	after, _ := resumed.count()
	if before == 0 && after == 0 && final.NextRunAt == nil && final.LastStatus == "" {
		t.Fatalf("cancelled one-shot silently consumed across reopen: fire_count=%d last_status=%q last_ref=%q next_run_at=%v admitted_before_cancel=%d admitted_after_reopen=%d", final.FireCount, final.LastStatus, final.LastRef, final.NextRunAt, before, after)
	}
	if before+after > 1 || (final.LastStatus == session.ScheduleStatusFired && before+after != 1) {
		t.Fatalf("firing history inconsistent: before=%d after=%d row=%+v", before, after, final)
	}
	if before != 0 || after != 0 || final.FireCount != 1 || final.NextRunAt != nil ||
		final.LastStatus != session.ScheduleStatusOutcomeUnknown || final.LastRef != "" || final.LastError == "" {
		t.Fatalf("unclassified cancellation must remain visible and must not replay: before=%d after=%d row=%+v", before, after, final)
	}
}
