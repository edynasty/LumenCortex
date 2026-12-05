package schedule

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// The claim is already committed but the scheduler has not called an action yet.
type cancelAfterClaimStore struct {
	Store
	cancel context.CancelFunc
	done   <-chan struct{}
}

func (s cancelAfterClaimStore) ClaimSchedule(ctx context.Context, row session.ScheduledTask, next *time.Time, at time.Time) (session.ScheduleClaim, bool, error) {
	claim, ok, err := s.Store.ClaimSchedule(ctx, row, next, at)
	if ok {
		s.cancel()
		select {
		case <-ctx.Done():
		case <-s.done:
			return claim, false, errors.New("test: startup cancellation did not reach claim waiter")
		}
	}
	return claim, ok, err
}

func TestScheduleCancellationAfterClaimBeforeDispatchRestoresSlot(t *testing.T) {
	ctx := context.Background()
	bound, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	startCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	clock := newFakeClock(testBase)
	dir := filepath.Join(t.TempDir(), ".lumencortex")
	store := openScheduleStore(t, dir)
	defer store.Close()
	actions := newFakeActions()
	s := newTestScheduler(t, cancelAfterClaimStore{store, cancel, bound.Done()}, actions, clock, nil)
	at := testBase.Add(time.Minute)
	task, err := s.Create(ctx, Spec{Name: "undispatched", Kind: KindShell, Shell: &ShellPayload{Command: "true"}, Trigger: Trigger{Kind: TriggerOnce, At: at}, MissedPolicy: MissedRunOnce})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(5 * time.Minute)
	if err := s.Start(startCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("startup = %v, want cancellation", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if n, _ := actions.count(); n != 0 {
		t.Fatalf("executed %d actions despite pre-dispatch cancellation", n)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openScheduleStore(t, dir)
	defer reopened.Close()
	row := mustTask(t, reopened, task.ID)
	if row.FireCount != 0 || row.LastFiredAt != nil || row.LastStatus != "" || row.NextRunAt == nil || !row.NextRunAt.Equal(at) {
		t.Fatalf("cancelled occurrence not restored: %+v", row)
	}
	retry := newTestScheduler(t, reopened, actions, clock, nil)
	defer retry.Close()
	if err := retry.Start(ctx); err != nil {
		t.Fatal(err)
	}
	row = mustTask(t, reopened, task.ID)
	if n, _ := actions.count(); n != 1 || row.FireCount != 1 || row.LastStatus != session.ScheduleStatusFired || row.NextRunAt != nil {
		t.Fatalf("unsafe retry: actions=%d row=%+v", n, row)
	}
}
