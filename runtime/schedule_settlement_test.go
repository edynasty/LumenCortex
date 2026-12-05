package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/schedule"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

type scheduleActionBoundary struct {
	scheduleActions
	afterAdmission func(context.Context)
}

func (a scheduleActionBoundary) RunShell(ctx context.Context, task schedule.Task) (string, error) {
	ref, err := a.scheduleActions.RunShell(ctx, task)
	if ref != "" {
		a.afterAdmission(ctx)
	}
	return ref, err
}

func (a scheduleActionBoundary) RunAgent(ctx context.Context, task schedule.Task) (string, error) {
	ref, err := a.scheduleActions.RunAgent(ctx, task)
	if ref != "" {
		a.afterAdmission(ctx)
	}
	return ref, err
}

func TestScheduleJobAndRunSettleAfterActivationCancellation(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	for _, kind := range []schedule.Kind{schedule.KindShell, schedule.KindAgent} {
		t.Run(string(kind), func(t *testing.T) {
			ctx := context.Background()
			start, cancel := context.WithCancel(ctx)
			defer cancel()
			provider := &answeringProvider{}
			opts := Options{Workspace: t.TempDir(), RepoDir: t.TempDir(), DeferScheduler: true,
				ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil }}
			engine, err := Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			handle, err := engine.NewSession(ctx, SessionOptions{Goal: "schedule settlement"})
			if err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC().Add(-5 * time.Minute)
			row := session.ScheduledTask{ID: "sched_late_cancel", Name: "late cancellation", Kind: string(kind),
				TriggerKind: session.ScheduleOnce, Enabled: true, MissedPolicy: session.ScheduleRunOnce, RunAt: &at, NextRunAt: &at}
			if kind == schedule.KindAgent {
				row.SessionID = handle.ID
				row.Payload = json.RawMessage(`{"prompt":"answer using the test provider","policy":"read-only"}`)
			} else {
				row.Payload = json.RawMessage(`{"command":"true"}`)
			}
			if err := engine.store.CreateSchedule(ctx, row); err != nil {
				t.Fatal(err)
			}
			if err := engine.schedules.Close(); err != nil {
				t.Fatal(err)
			}
			engine.schedules, err = schedule.New(schedule.Options{Store: engine.store, Actions: scheduleActionBoundary{scheduleActions{engine}, func(actionCtx context.Context) {
				cancel()
				select {
				case <-actionCtx.Done():
				case <-time.After(3 * time.Second):
					t.Error("activation cancellation did not reach action context before settlement")
				}
			}}})
			if err != nil {
				t.Fatal(err)
			}
			if kind == schedule.KindAgent {
				supervisor, err := NewRunSupervisor(engine)
				if err != nil {
					t.Fatal(err)
				}
				defer supervisor.Close()
			}
			if err := engine.StartScheduler(start); !errors.Is(err, context.Canceled) {
				t.Fatalf("activation = %v, want cancellation after durable %s admission", err, kind)
			}
			settled, err := engine.Schedule(ctx, row.ID)
			if err != nil || settled.LastStatus != session.ScheduleStatusFired || settled.LastRef == "" || settled.FireCount != 1 || settled.NextRunAt != nil {
				t.Fatalf("late cancellation lost admission: %+v %v", settled, err)
			}
			if err := engine.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if err := reopened.StartScheduler(ctx); err != nil {
				t.Fatal(err)
			}
			got, err := reopened.Schedule(ctx, row.ID)
			if err != nil || got.LastStatus != session.ScheduleStatusFired || got.LastRef != settled.LastRef || got.FireCount != 1 || got.NextRunAt != nil {
				t.Fatalf("reopen did not retain admission: %+v %v", got, err)
			}
			if kind == schedule.KindShell {
				jobs, err := reopened.Jobs(ctx, JobQuery{})
				if err != nil || len(jobs) != 1 || jobs[0].ID != got.LastRef || jobs[0].ScheduleID != row.ID {
					t.Fatalf("wrong Job identity after reopen: %+v %v", jobs, err)
				}
			} else {
				sess, err := reopened.store.Get(ctx, handle.ID)
				if err != nil || sess.RunEpoch != 1 || sess.CurrentRunID != got.LastRef {
					t.Fatalf("wrong Run identity after reopen: epoch=%d id=%q ref=%q err=%v", sess.RunEpoch, sess.CurrentRunID, got.LastRef, err)
				}
			}
		})
	}
}

func TestScheduleSettlementSurvivesStorageFaultWithoutReplay(t *testing.T) {
	for _, tc := range []struct {
		name, trigger string
		wantJobs      int
	}{
		{"insert", `CREATE TRIGGER reject_scheduled_admission BEFORE INSERT ON jobs WHEN NEW.source='schedule' BEGIN SELECT RAISE(ABORT,'fixture: job insert'); END`, 0},
		{"settle", `CREATE TRIGGER reject_schedule_result BEFORE UPDATE OF last_status ON scheduled_tasks WHEN NEW.last_status='fired' BEGIN SELECT RAISE(ABORT,'fixture: settle'); END`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			opts := Options{Workspace: t.TempDir(), RepoDir: t.TempDir(), DeferScheduler: true}
			engine, err := Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			at := time.Now().UTC().Add(-5 * time.Minute)
			row := session.ScheduledTask{ID: "sched_fault", Name: "fault", Kind: session.ScheduleKindShell,
				TriggerKind: session.ScheduleOnce, Enabled: true, MissedPolicy: session.ScheduleRunOnce, RunAt: &at, NextRunAt: &at,
				Payload: json.RawMessage(`{"command":"true"}`)}
			if err := engine.store.CreateSchedule(ctx, row); err != nil {
				t.Fatal(err)
			}
			faultSQL(t, engine, tc.trigger)
			if err := engine.StartScheduler(ctx); err != nil {
				t.Fatal(err)
			}
			if err := engine.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			faultSQL(t, reopened, `DROP TRIGGER IF EXISTS reject_scheduled_admission`, `DROP TRIGGER IF EXISTS reject_schedule_result`)
			if err := reopened.StartScheduler(ctx); err != nil {
				t.Fatal(err)
			}
			got, err := reopened.Schedule(ctx, row.ID)
			if err != nil || got.LastStatus != session.ScheduleStatusOutcomeUnknown || got.LastRef != "" || got.FireCount != 1 || got.NextRunAt != nil {
				t.Fatalf("fault did not retain uncertainty: %+v %v", got, err)
			}
			jobs, err := reopened.Jobs(ctx, JobQuery{})
			if err != nil || len(jobs) != tc.wantJobs {
				t.Fatalf("jobs after reopen = %+v, want %d: %v", jobs, tc.wantJobs, err)
			}
		})
	}
}
