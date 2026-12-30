//go:build darwin || linux

package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/schedule"
	"github.com/edynasty/LumenCortex/internal/session"
)

type goalScheduleProbe struct {
	ready    atomic.Bool
	checked  chan struct{}
	admitted chan struct{}
	exited   chan struct{}
}

func (p *goalScheduleProbe) NextDue(ctx context.Context) (time.Time, error) {
	var due time.Time
	if p.ready.Load() {
		due = time.Now()
	}
	select {
	case p.checked <- struct{}{}:
		return due, nil
	case <-ctx.Done():
		return time.Time{}, ctx.Err()
	}
}

func (p *goalScheduleProbe) DispatchDue(ctx context.Context, _ time.Time) error {
	close(p.admitted)
	<-ctx.Done()
	close(p.exited)
	return ctx.Err()
}

func TestGoalSchedulerPrivateHomeIsolationAndClose(t *testing.T) {
	ctx := t.Context()
	e, _ := openBotRuntime(t, newBotHome(t), &answeringProvider{})
	overdue := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for _, policy := range []schedule.MissedPolicy{schedule.MissedSkip, schedule.MissedRunOnce} {
		if err := e.BotStore().CreateSchedule(ctx, session.ScheduledTask{
			ID: "legacy_" + string(policy), Name: "legacy", Kind: "shell", Payload: []byte(`{"command":"echo legacy"}`),
			TriggerKind: "once", RunAt: &overdue, MissedPolicy: string(policy), Enabled: true,
			NextRunAt: &overdue, CreatedAt: overdue, UpdatedAt: overdue,
		}); err != nil {
			t.Fatal(err)
		}
	}
	probe := &goalScheduleProbe{checked: make(chan struct{}, 4), admitted: make(chan struct{}), exited: make(chan struct{})}
	if err := e.StartGoalScheduler(ctx, nil); !errors.Is(err, schedule.ErrInvalid) {
		t.Fatalf("nil source: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := e.StartGoalScheduler(cancelled, probe); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled start: %v", err)
	}
	if err := e.StartGoalScheduler(ctx, probe); err != nil {
		t.Fatal(err)
	}
	awaitBot(t, probe.checked)
	if err := e.StartScheduler(ctx); !errors.Is(err, schedule.ErrClosed) {
		t.Fatalf("private engine accepted workspace scheduler: %v", err)
	}
	e.SetSchedulerQuiescing(true)
	probe.ready.Store(true)
	// The second check proves the first due pass returned without admission.
	for range 2 {
		e.WakeGoals()
		awaitBot(t, probe.checked)
	}
	e.SetSchedulerQuiescing(false)
	awaitBot(t, probe.admitted)
	rows, err := e.Schedules(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("legacy schedules: %+v, %v", rows, err)
	}
	for _, row := range rows {
		if !row.Enabled || row.FireCount != 0 || row.LastStatus != "" || row.NextRunAt == nil || !row.NextRunAt.Equal(overdue) {
			t.Fatalf("private scheduler advanced a legacy row: %+v", row)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-probe.exited:
	default:
		t.Fatal("Engine closed before cancelling and joining admission")
	}
	if err := e.StartGoalScheduler(ctx, probe); !errors.Is(err, schedule.ErrClosed) {
		t.Fatalf("closed Home restarted: %v", err)
	}
}

func TestGoalSchedulerRejectsWorkspace(t *testing.T) {
	e, err := Open(Options{Workspace: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.StartGoalScheduler(t.Context(), &goalScheduleProbe{}); !errors.Is(err, schedule.ErrClosed) {
		t.Fatalf("ordinary workspace accepted a Goal source: %v", err)
	}
	if err := e.StartScheduler(t.Context()); err != nil {
		t.Fatal(err)
	}
}
