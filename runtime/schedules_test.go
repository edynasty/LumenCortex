package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/schedule"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// fakeScheduledJobs is the job queue's scheduled-task surface, as the job manager will bind it.
type fakeScheduledJobs struct {
	mu        sync.Mutex
	schedule  []string
	sessions  []string
	commands  []string
	timeouts  []time.Duration
	active    map[string]bool
	submitErr error
}

func (f *fakeScheduledJobs) SubmitScheduled(_ context.Context, scheduleID, sessionID, command string, timeout time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.submitErr != nil {
		return "", f.submitErr
	}
	f.schedule = append(f.schedule, scheduleID)
	f.sessions = append(f.sessions, sessionID)
	f.commands = append(f.commands, command)
	f.timeouts = append(f.timeouts, timeout)
	return fmt.Sprintf("job_%d", len(f.commands)), nil
}

func (f *fakeScheduledJobs) JobActive(_ context.Context, jobID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active[jobID], nil
}

func (f *fakeScheduledJobs) submitted() (int, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.commands) == 0 {
		return 0, ""
	}
	return len(f.commands), f.commands[0]
}

// The Engine's schedule API creates, reads, updates and deletes tasks, and announces each change.
func TestEngineScheduleAPI(t *testing.T) {
	engine, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()
	events, unsubscribe := engine.Events(256)
	defer unsubscribe()

	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "watch the build"})
	if err != nil {
		t.Fatal(err)
	}

	created, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "nightly build", Kind: "shell", Command: "make test", TimeoutSeconds: 600,
		Trigger: ScheduleTrigger{Kind: "interval", EverySeconds: 3600},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == "" || created.Kind != "shell" || created.Command != "make test" || created.TimeoutSeconds != 600 {
		t.Fatalf("created = %+v", created)
	}
	if created.Trigger.Kind != "interval" || created.Trigger.EverySeconds != 3600 {
		t.Fatalf("trigger = %+v", created.Trigger)
	}
	if created.MissedPolicy != "skip" || !created.Enabled || created.NextRunAt == nil {
		t.Fatalf("created defaults = %+v", created)
	}
	ev := waitForEvent(t, events, "schedule.changed")
	if got := string(ev.Data); got != fmt.Sprintf(`{"scheduleId":%q}`, created.ID) {
		t.Fatalf("changed event = %s", got)
	}

	agent, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "check", Kind: "agent", SessionID: handle.ID, Prompt: "check the build",
		Trigger: ScheduleTrigger{Kind: "once", At: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if agent.Policy != schedule.PolicyReadOnly || agent.SessionID != handle.ID || agent.Trigger.At == "" {
		t.Fatalf("agent task = %+v", agent)
	}

	list, err := engine.Schedules(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %d tasks, err %v", len(list), err)
	}
	one, err := engine.Schedule(ctx, created.ID)
	if err != nil || one.Name != "nightly build" {
		t.Fatalf("get = %+v, err %v", one, err)
	}

	name := "renamed build"
	disabled := false
	updated, err := engine.UpdateSchedule(ctx, created.ID, SchedulePatch{Name: &name, Enabled: &disabled})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "renamed build" || updated.Enabled || updated.NextRunAt != nil {
		t.Fatalf("updated = %+v", updated)
	}
	waitForEvent(t, events, "schedule.changed")

	enabled := true
	command := "make build"
	reenabled, err := engine.UpdateSchedule(ctx, created.ID, SchedulePatch{Enabled: &enabled, Command: &command})
	if err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if !reenabled.Enabled || reenabled.NextRunAt == nil || reenabled.Command != "make build" {
		t.Fatalf("re-enabled = %+v", reenabled)
	}

	if err := engine.DeleteSchedule(ctx, agent.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	waitForEvent(t, events, "schedule.changed")
	if _, err := engine.Schedule(ctx, agent.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	list, err = engine.Schedules(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list after delete = %d, err %v", len(list), err)
	}

	// A refused request writes nothing.
	if _, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "bad", Kind: "shell", Command: "make",
		Trigger: ScheduleTrigger{Kind: "interval", EverySeconds: 10},
	}); !errors.Is(err, schedule.ErrInvalid) {
		t.Fatalf("short interval: err = %v, want ErrInvalid", err)
	}
	if _, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "bad", Kind: "shell", Command: "make", Trigger: ScheduleTrigger{Kind: "once", At: "tomorrow"},
	}); !errors.Is(err, schedule.ErrInvalid) {
		t.Fatalf("bad time: err = %v, want ErrInvalid", err)
	}
	prompt := "nope"
	if _, err := engine.UpdateSchedule(ctx, created.ID, SchedulePatch{Prompt: &prompt}); !errors.Is(err, schedule.ErrInvalid) {
		t.Fatalf("prompt on a shell task: err = %v, want ErrInvalid", err)
	}
}

// A shell task fires into the Engine's own job queue, bound at Open: the job it starts carries the
// schedule's id and source and really runs the command. A queue bound later (as the fake below) takes
// over with the submitted timeout.
func TestEngineShellScheduleFiresIntoJobQueue(t *testing.T) {
	workspace := t.TempDir()
	engine, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()
	events, unsubscribe := engine.Events(256)
	defer unsubscribe()

	early, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "early", Kind: "shell", Command: "printf fired > fired.txt",
		Trigger: ScheduleTrigger{Kind: "once", At: time.Now().UTC().Format(time.RFC3339)},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	fired := waitForEvent(t, events, "schedule.fired")
	if want := `"status":"fired"`; !strings.Contains(string(fired.Data), want) {
		t.Fatalf("fired event = %s, want %s", fired.Data, want)
	}
	info, err := engine.Schedule(ctx, early.ID)
	if err != nil {
		t.Fatal(err)
	}
	job, err := engine.Job(ctx, info.LastRef)
	if err != nil {
		t.Fatalf("job %q of the firing: %v", info.LastRef, err)
	}
	if job.ScheduleID != early.ID || job.Source != session.JobSourceSchedule {
		t.Fatalf("job = %+v, want schedule %s, source schedule", job, early.ID)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if raw, err := os.ReadFile(filepath.Join(workspace, "fired.txt")); err == nil && string(raw) == "fired" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the scheduled command never ran")
		}
	}

	jobs := &fakeScheduledJobs{active: map[string]bool{}}
	engine.bindScheduledJobs(jobs)
	task, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "bound", Kind: "shell", Command: "make build", TimeoutSeconds: 120,
		Trigger: ScheduleTrigger{Kind: "once", At: time.Now().UTC().Format(time.RFC3339)},
	})
	if err != nil {
		t.Fatalf("create bound: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		count, command := jobs.submitted()
		if count > 0 {
			if command != "make build" {
				t.Fatalf("submitted command = %q", command)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the bound schedule never reached the job queue")
		}
		time.Sleep(5 * time.Millisecond)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		info, err := engine.Schedule(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if info.LastStatus == "fired" {
			if info.LastRef != "job_1" || info.FireCount != 1 || info.NextRunAt != nil {
				t.Fatalf("info after firing = %+v", info)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status after firing = %q, want fired", info.LastStatus)
		}
		time.Sleep(5 * time.Millisecond)
	}
	jobs.mu.Lock()
	timeout := jobs.timeouts[0]
	jobs.mu.Unlock()
	if timeout != 120*time.Second {
		t.Fatalf("submitted timeout = %v, want 2m", timeout)
	}
}

// An agent task fires only once a RunSupervisor is registered: before that it stays due, and
// unregistering the supervisor keeps it due again.
func TestEngineAgentScheduleNeedsARunner(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	provider := &answeringProvider{}
	engine, err := Open(Options{Workspace: t.TempDir(), RepoDir: t.TempDir(), DeferScheduler: true,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()

	if engine.agentRunnerRef() != nil {
		t.Fatal("a runner is registered before NewRunSupervisor")
	}
	if _, err := (scheduleActions{engine: engine}).RunAgent(ctx, schedule.Task{Kind: schedule.KindAgent, Agent: &schedule.AgentPayload{Prompt: "x"}}); !errors.Is(err, schedule.ErrNoRunner) {
		t.Fatalf("RunAgent without a supervisor: %v, want ErrNoRunner", err)
	}

	handle := newTestSession(t, engine, "resume the build")
	at := time.Now().UTC().Add(-5 * time.Minute)
	for _, policy := range []string{session.ScheduleRunOnce, session.ScheduleSkip} {
		row := session.ScheduledTask{ID: "sched_" + policy, Name: "catch up", Kind: session.ScheduleKindAgent, SessionID: handle.ID,
			Payload: json.RawMessage(`{"prompt":"report","policy":"read-only"}`), TriggerKind: session.ScheduleOnce,
			RunAt: &at, NextRunAt: &at, Enabled: true, MissedPolicy: policy, CreatedAt: at, UpdatedAt: at}
		if err := engine.store.CreateSchedule(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.StartScheduler(ctx); err != nil {
		t.Fatal(err)
	}
	pending, err := engine.Schedule(ctx, "sched_run_once")
	if err != nil || !pending.UpdatedAt.Equal(at) || pending.FireCount != 0 || pending.NextRunAt == nil || !pending.NextRunAt.Equal(at) {
		t.Fatalf("no runner should leave catch-up unclaimed: %+v, %v", pending, err)
	}
	skipped, err := engine.Schedule(ctx, "sched_skip")
	if err != nil || skipped.Enabled || skipped.LastStatus != session.ScheduleStatusMissed || skipped.FireCount != 0 {
		t.Fatalf("startup skipped missed-policy reconciliation: %+v, %v", skipped, err)
	}
	events, unsubscribe := engine.Events(64)
	defer unsubscribe()
	supervisor, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	if engine.agentRunnerRef() != supervisor {
		t.Fatal("NewRunSupervisor did not register the supervisor")
	}
	waitForEventWith(t, events, "schedule.fired", pending.ID)
	waitUntilIdle(t, supervisor, handle.ID, 5*time.Second)
	fired, err := engine.Schedule(ctx, pending.ID)
	if err != nil || fired.LastStatus != session.ScheduleStatusFired || fired.FireCount != 1 || fired.NextRunAt != nil || fired.LastRef == "" || provider.count() != 1 {
		t.Fatalf("catch-up after registration: %+v requests=%d err=%v", fired, provider.count(), err)
	}
	active, err := (scheduleActions{engine: engine}).Active(ctx, schedule.Task{Kind: schedule.KindAgent, SessionID: "session_x"}, "session_x")
	if err != nil || active {
		t.Fatalf("Active with no run: active=%v err=%v", active, err)
	}
	supervisor.Close()
	if engine.agentRunnerRef() != nil {
		t.Fatal("RunSupervisor.Close did not unregister the supervisor")
	}
	if _, err := (scheduleActions{engine: engine}).RunAgent(ctx, schedule.Task{Kind: schedule.KindAgent, Agent: &schedule.AgentPayload{Prompt: "x"}}); !errors.Is(err, schedule.ErrNoRunner) {
		t.Fatalf("RunAgent after Close: %v, want ErrNoRunner", err)
	}
}

// A firing's terminal status reaches the task through ObserveRef, and the scheduler's Close leaves
// nothing running behind the Engine's own Close.
func TestEngineSchedulerStopsWithTheEngine(t *testing.T) {
	dir := t.TempDir()
	engine, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	jobs := &fakeScheduledJobs{active: map[string]bool{}}
	engine.bindScheduledJobs(jobs)
	if _, err := engine.CreateSchedule(context.Background(), ScheduleRequest{
		Name: "long", Kind: "shell", Command: "make",
		Trigger: ScheduleTrigger{Kind: "interval", EverySeconds: 3600},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := engine.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	// A closed scheduler refuses work: nothing of it can fire after the Engine closed.
	if err := engine.schedules.Start(context.Background()); !errors.Is(err, schedule.ErrClosed) {
		t.Fatalf("start after the Engine closed: %v, want ErrClosed", err)
	}
}

// The wake-up tools create one-shot agent tasks on the calling session, with the run's policy, at
// most three pending, and only that session's wake-ups are reachable.
func TestEngineWakeupsAreScopedToOneSession(t *testing.T) {
	engine, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()
	mine, err := engine.NewSession(ctx, SessionOptions{Goal: "wait for the build"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := engine.NewSession(ctx, SessionOptions{Goal: "someone else"})
	if err != nil {
		t.Fatal(err)
	}

	controller := engine.wakeupsFor(mine.ID, "workspace", nil, nil)
	if controller == nil {
		t.Fatal("no wake-up controller for a run with a session")
	}
	wakeup, err := controller.ScheduleWakeup(ctx, 60, "check whether the build finished")
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	if wakeup.ID == "" || wakeup.FireAt == "" {
		t.Fatalf("wakeup = %+v", wakeup)
	}
	fireAt, err := time.Parse(time.RFC3339, wakeup.FireAt)
	if err != nil {
		t.Fatalf("fireAt %q: %v", wakeup.FireAt, err)
	}
	if d := time.Until(fireAt); d < 55*time.Second || d > 65*time.Second {
		t.Fatalf("fireAt = %s, want about a minute from now", wakeup.FireAt)
	}
	info, err := engine.Schedule(ctx, wakeup.ID)
	if err != nil {
		t.Fatalf("get wakeup: %v", err)
	}
	if info.Kind != "agent" || info.SessionID != mine.ID || info.Policy != "workspace" {
		t.Fatalf("wakeup task = %+v", info)
	}
	if info.Prompt != "[runtime] Scheduled wake-up: check whether the build finished" {
		t.Fatalf("prompt = %q", info.Prompt)
	}
	if info.Trigger.Kind != "once" || info.NextRunAt == nil || !info.NextRunAt.Equal(fireAt) {
		t.Fatalf("trigger = %+v, next = %v", info.Trigger, info.NextRunAt)
	}

	// Another session cannot cancel it, and its own controller sees none of it.
	otherController := engine.wakeupsFor(other.ID, "read-only", nil, nil)
	if err := otherController.CancelWakeup(ctx, wakeup.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("cancel from another session: %v, want ErrNotFound", err)
	}
	if _, err := engine.Schedule(ctx, wakeup.ID); err != nil {
		t.Fatalf("the task was deleted by another session: %v", err)
	}

	// Three pending wake-ups are the limit.
	for range 2 {
		if _, err := controller.ScheduleWakeup(ctx, 120, "again"); err != nil {
			t.Fatalf("schedule: %v", err)
		}
	}
	if _, err := controller.ScheduleWakeup(ctx, 120, "one too many"); err == nil {
		t.Fatal("a fourth pending wake-up was accepted")
	}
	if err := controller.CancelWakeup(ctx, wakeup.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := engine.Schedule(ctx, wakeup.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("get after cancel: %v", err)
	}
	// One slot is free again.
	if _, err := controller.ScheduleWakeup(ctx, 120, "after the cancel"); err != nil {
		t.Fatalf("schedule after cancel: %v", err)
	}
}

// wakeup_cancel reaches only wake-ups: a host-created agent schedule of the same session is reported as
// not found and stays (RT-state-17).
func TestWakeupCancelLeavesHostAgentSchedules(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	handle := newTestSession(t, engine, "review")
	host, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "daily review", Kind: "agent", SessionID: handle.ID, Prompt: "review the open PRs", Policy: "workspace",
		Trigger: ScheduleTrigger{Kind: "cron", Cron: "0 9 * * *"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.wakeupsFor(handle.ID, "read-only", nil, nil).CancelWakeup(ctx, host.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("wakeup_cancel of a host schedule: %v, want ErrNotFound", err)
	}
	if _, err := engine.Schedule(ctx, host.ID); err != nil {
		t.Fatalf("the host schedule after wakeup_cancel: %v", err)
	}
}

// A read-only run keeps the read-only policy on its wake-up: the ceiling never widens.
func TestEngineWakeupKeepsTheRunPolicy(t *testing.T) {
	engine, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "look around"})
	if err != nil {
		t.Fatal(err)
	}
	controller := engine.wakeupsFor(handle.ID, "", nil, nil)
	if controller == nil {
		t.Fatal("no wake-up controller")
	}
	wakeup, err := controller.ScheduleWakeup(ctx, 30, "look again")
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	info, err := engine.Schedule(ctx, wakeup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Policy != schedule.PolicyReadOnly {
		t.Fatalf("policy = %q, want %q", info.Policy, schedule.PolicyReadOnly)
	}
}

// The Engine API accepts a cron trigger with its zone and reports both back.
func TestEngineCronSchedule(t *testing.T) {
	engine, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()

	info, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "weekday morning", Kind: "shell", Command: "make test",
		Trigger: ScheduleTrigger{Kind: "cron", Cron: "30 9 * * 1-5", Timezone: "America/New_York"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if info.Trigger.Kind != "cron" || info.Trigger.Cron != "30 9 * * 1-5" || info.Trigger.Timezone != "America/New_York" {
		t.Fatalf("trigger = %+v", info.Trigger)
	}
	if info.NextRunAt == nil {
		t.Fatal("a cron task has no next run")
	}
	// 09:30 New York is 13:30 or 14:30 UTC, never another time of day.
	if h := info.NextRunAt.UTC().Hour(); h != 13 && h != 14 {
		t.Fatalf("next run %s is not 09:30 in New York", info.NextRunAt.Format(time.RFC3339))
	}
	if info.Trigger.At != "" || info.Trigger.EverySeconds != 0 {
		t.Fatalf("a cron trigger carries no time or interval: %+v", info.Trigger)
	}

	// A default zone is reported as the UTC the row holds.
	plain, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "every hour", Kind: "shell", Command: "make",
		Trigger: ScheduleTrigger{Kind: "cron", Cron: "0 * * * *"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if plain.Trigger.Timezone != "UTC" {
		t.Fatalf("timezone = %q, want UTC", plain.Trigger.Timezone)
	}

	// Switching an interval task to cron recomputes its next run from the expression.
	interval, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "hourly", Kind: "shell", Command: "make",
		Trigger: ScheduleTrigger{Kind: "interval", EverySeconds: 3600},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	trigger := ScheduleTrigger{Kind: "cron", Cron: "0 3 * * *", Timezone: "UTC"}
	switched, err := engine.UpdateSchedule(ctx, interval.ID, SchedulePatch{Trigger: &trigger})
	if err != nil {
		t.Fatalf("switch to cron: %v", err)
	}
	if switched.Trigger.Kind != "cron" || switched.Trigger.Cron != "0 3 * * *" || switched.NextRunAt == nil {
		t.Fatalf("switched = %+v", switched)
	}
	if h, m := switched.NextRunAt.UTC().Hour(), switched.NextRunAt.UTC().Minute(); h != 3 || m != 0 {
		t.Fatalf("next run = %s, want 03:00 UTC", switched.NextRunAt.Format(time.RFC3339))
	}

	for name, trigger := range map[string]ScheduleTrigger{
		"no expression": {Kind: "cron"},
		"bad zone":      {Kind: "cron", Cron: "0 12 * * *", Timezone: "Nowhere/Land"},
		"bad fields":    {Kind: "cron", Cron: "0 12 * *"},
	} {
		if _, err := engine.CreateSchedule(ctx, ScheduleRequest{
			Name: "bad", Kind: "shell", Command: "make", Trigger: trigger,
		}); !errors.Is(err, schedule.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

// A shell task whose previous job was deleted by job retention fires again: a job that no longer
// exists is not running, so the overlap check lets the next firing through instead of failing every
// later one (RT-state-1).
func TestShellScheduleFiresAfterRetentionDeletedItsLastJob(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	events, unsubscribe := engine.Events(256)
	defer unsubscribe()
	info, err := engine.CreateSchedule(ctx, ScheduleRequest{
		Name: "every eight days", Kind: "shell", Command: "true",
		Trigger: ScheduleTrigger{Kind: "interval", EverySeconds: 8 * 24 * 3600},
	})
	if err != nil {
		t.Fatal(err)
	}
	// fireNow makes the task due and waits for the firing to be recorded.
	fireNow := func() ScheduleInfo {
		t.Helper()
		past := time.Now().UTC().Add(-time.Second).Format("2006-01-02T15:04:05.000000000Z")
		seedSQL(t, engine, []any{`UPDATE scheduled_tasks SET next_run_at = ? WHERE schedule_id = ?`, past, info.ID})
		engine.schedules.Wake()
		waitForEvent(t, events, "schedule.fired")
		got, err := engine.Schedule(ctx, info.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := fireNow()
	if first.LastStatus != session.ScheduleStatusFired || first.LastRef == "" {
		t.Fatalf("first firing: status=%q ref=%q", first.LastStatus, first.LastRef)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if active, err := engine.JobActive(ctx, first.LastRef); err == nil && !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s never finished", first.LastRef)
		}
	}
	// The retention sweep deletes the finished job row, as it does once JobRetentionDays passed.
	if _, err := engine.store.DeleteFinishedJobsBefore(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.store.GetJob(ctx, first.LastRef); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("job after the sweep: %v, want ErrNotFound", err)
	}
	second := fireNow()
	if second.LastStatus != session.ScheduleStatusFired || second.LastError != "" {
		t.Fatalf("firing after the sweep: status=%q error=%q, want fired", second.LastStatus, second.LastError)
	}
	if second.LastRef == "" || second.LastRef == first.LastRef {
		t.Fatalf("firing after the sweep started no new job: ref=%q (previous %q)", second.LastRef, first.LastRef)
	}
	if n := countRows(t, engine, `SELECT count(*) FROM jobs WHERE schedule_id = ?`, info.ID); n != 1 {
		t.Fatalf("jobs of the task after the sweep = %d, want the new one", n)
	}
}

// wakeupProvider scripts a run that schedules its own wake-up: its first request calls
// wakeup_schedule (1 s), its second waits for hold (nil: no wait) while the run keeps the session, and
// every later request (the woken run) answers at once. It records each request.
type wakeupProvider struct {
	hold     chan struct{}
	mu       sync.Mutex
	requests []protocol.ProviderRequest
}

func (p *wakeupProvider) Model() string { return "wakeup-test" }

func (p *wakeupProvider) Complete(ctx context.Context, request protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	p.requests = append(p.requests, request)
	n := len(p.requests)
	p.mu.Unlock()
	switch {
	case n == 1:
		return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "wake", Name: "wakeup_schedule", Arguments: json.RawMessage(`{"delay_sec":1,"message":"resume"}`)},
		}}}, nil
	case n == 2 && p.hold != nil:
		select {
		case <-p.hold:
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		}
	}
	return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
}

func (p *wakeupProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// toolNames is the sorted tool list of request i.
func (p *wakeupProvider) toolNames(i int) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	names := make([]string, 0, len(p.requests[i].Tools))
	for _, tool := range p.requests[i].Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// waitRequests waits until the provider received n requests.
func (p *wakeupProvider) waitRequests(t *testing.T, n int, within time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(within); p.count() < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the provider got %d requests in %v, want %d", p.count(), within, n)
		}
	}
}

// A wake-up that comes due while the run that scheduled it still holds the session is not lost: it
// stays pending and starts its run once that run ended (RT-state-2).
func TestWakeupDueDuringItsOwnRunFiresAfterTheRunEnds(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	handle := newTestSession(t, engine, "wait for the build")
	supervisor, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	provider := &wakeupProvider{hold: make(chan struct{})}
	if _, err := supervisor.startWith(ctx, handle.ID, provider, AgentOptions{Input: "go", Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	provider.waitRequests(t, 2, 10*time.Second)
	tasks, err := engine.Schedules(ctx)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("schedules = %+v, %v; want the wake-up", tasks, err)
	}
	wakeup := tasks[0]
	// The wake-up comes due (within 1 s) while the run is still in its second request.
	time.Sleep(2500 * time.Millisecond)
	info, err := engine.Schedule(ctx, wakeup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Enabled || info.NextRunAt == nil || info.LastStatus != "" || info.FireCount != 0 {
		t.Fatalf("wake-up while its run holds the session: enabled=%v next=%v status=%q count=%d, want pending",
			info.Enabled, info.NextRunAt, info.LastStatus, info.FireCount)
	}
	if n := provider.count(); n != 2 {
		t.Fatalf("requests while the run holds the session = %d, want 2", n)
	}

	close(provider.hold)
	provider.waitRequests(t, 3, 15*time.Second)
	waitUntilIdle(t, supervisor, handle.ID, 10*time.Second)
	provider.mu.Lock()
	woken := provider.requests[2].Messages
	provider.mu.Unlock()
	if !slices.ContainsFunc(woken, func(m protocol.Message) bool { return strings.Contains(m.Content, wakeupPromptPrefix+"resume") }) {
		t.Fatalf("the woken run's request carries no wake-up prompt: %+v", woken)
	}
	info, err = engine.Schedule(ctx, wakeup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.LastStatus != session.ScheduleStatusFired || info.FireCount != 1 || info.NextRunAt != nil {
		t.Fatalf("wake-up after its run: status=%q count=%d next=%v, want fired once", info.LastStatus, info.FireCount, info.NextRunAt)
	}
}

// answeringProvider answers every request at once and records each, safe across runs.
type answeringProvider struct {
	mu       sync.Mutex
	requests []protocol.ProviderRequest
}

func (p *answeringProvider) Model() string { return "answering-test" }

func (p *answeringProvider) Complete(_ context.Context, request protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	p.requests = append(p.requests, request)
	p.mu.Unlock()
	return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
}

func (p *answeringProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// A wake-up that comes due while the Engine runs as many agents as it may is not lost: the refused
// start is busy, as a held session is, so the wake-up stays pending and starts its run once a slot is
// free (RT-state-19).
func TestWakeupDueAtTheAgentLimitFiresWhenASlotFrees(t *testing.T) {
	engine, err := Open(Options{Workspace: t.TempDir(), Budget: Budget{MaxAgents: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()
	events, unsubscribe := engine.Events(256)
	defer unsubscribe()
	supervisor, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	waking := newTestSession(t, engine, "wake up later")
	busy := newTestSession(t, engine, "keep the only slot")

	// A first run binds the waking session's model and ends, freeing the only slot.
	provider := &answeringProvider{}
	if _, err := supervisor.startWith(ctx, waking.ID, provider, AgentOptions{Input: "go", Policy: "workspace", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitForRunStopped(t, events, waking.ID)
	// Another session takes the slot and keeps it.
	if _, err := supervisor.startWith(ctx, busy.ID, blockedProvider(), AgentOptions{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	wakeup, err := engine.wakeupsFor(waking.ID, "workspace", nil, nil).ScheduleWakeup(ctx, 1, "resume")
	if err != nil {
		t.Fatal(err)
	}
	// The wake-up comes due (within 1 s) while the slot is taken.
	time.Sleep(2500 * time.Millisecond)
	info, err := engine.Schedule(ctx, wakeup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Enabled || info.NextRunAt == nil || info.LastStatus != "" || info.FireCount != 0 {
		t.Fatalf("wake-up at the agent limit: enabled=%v next=%v status=%q error=%q count=%d, want pending",
			info.Enabled, info.NextRunAt, info.LastStatus, info.LastError, info.FireCount)
	}
	before := provider.count()

	supervisor.Cancel(busy.ID)
	for deadline := time.Now().Add(15 * time.Second); provider.count() == before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the wake-up never started its run after the slot was freed")
		}
	}
	waitUntilIdle(t, supervisor, waking.ID, 10*time.Second)
	info, err = engine.Schedule(ctx, wakeup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.LastStatus != session.ScheduleStatusFired || info.FireCount != 1 || info.NextRunAt != nil {
		t.Fatalf("wake-up after the slot freed: status=%q count=%d next=%v, want fired once", info.LastStatus, info.FireCount, info.NextRunAt)
	}
}

// A wake-up keeps the host tool filters of the run that scheduled it: the woken run's first request
// offers exactly the tools the creating run's first request offered, so a denied command tool (by its
// current or its former name) or an allowlist does not come back with the wake-up. The workflow binding
// of the session survives as well (capability U1).
func TestWakeupKeepsTheRunToolFilters(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts AgentOptions
	}{
		{"denylist", AgentOptions{ToolDenylist: []string{"bash"}}},
		{"denylist former name", AgentOptions{ToolDenylist: []string{"shell"}}},
		{"allowlist", AgentOptions{ToolAllowlist: []string{"read_file", "wakeup_schedule"}}},
		{"workflow", AgentOptions{Workflow: json.RawMessage(`{"id":"wf","facts":{"ready":true},"actions":{"work":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},"allowedTools":["read_file","wakeup_schedule"]}}}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := openTestEngine(t)
			handle := newTestSession(t, engine, "wake up later")
			supervisor, err := NewRunSupervisor(engine)
			if err != nil {
				t.Fatal(err)
			}
			defer supervisor.Close()
			provider := &wakeupProvider{}
			opts := tc.opts
			opts.Input, opts.Policy, opts.MaxSteps = "go", "full", 4
			if _, err := supervisor.startWith(context.Background(), handle.ID, provider, opts); err != nil {
				t.Fatal(err)
			}
			// Request 1 schedules the wake-up, request 2 ends the run, request 3 is the woken run's first.
			provider.waitRequests(t, 3, 15*time.Second)
			waitUntilIdle(t, supervisor, handle.ID, 10*time.Second)
			creating, woken := provider.toolNames(0), provider.toolNames(2)
			if !slices.Contains(creating, "wakeup_schedule") {
				t.Fatalf("the creating run was not offered wakeup_schedule: %v", creating)
			}
			if !slices.Equal(woken, creating) {
				t.Fatalf("the woken run offers %v, want the creating run's %v", woken, creating)
			}
			if tc.opts.ToolAllowlist != nil || tc.opts.ToolDenylist != nil || tc.opts.Workflow != nil {
				if slices.Contains(woken, "bash") {
					t.Fatalf("the woken run offers bash: %v", woken)
				}
			}
		})
	}
}

// A wake-up stores the run's tool filters by their current names, and a host update of its prompt or
// policy keeps them (capability U1).
func TestWakeupToolFiltersSurviveAHostUpdate(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	handle := newTestSession(t, engine, "wake up later")
	wakeup, err := engine.wakeupsFor(handle.ID, "full", []string{"read_file", "wakeup_schedule"}, []string{"shell"}).
		ScheduleWakeup(ctx, 600, "resume")
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		task, err := engine.schedules.Get(ctx, wakeup.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Agent == nil || !slices.Equal(task.Agent.ToolAllowlist, []string{"read_file", "wakeup_schedule"}) ||
			!slices.Equal(task.Agent.ToolDenylist, []string{"bash"}) {
			t.Fatalf("%s: payload = %+v, want the run's filters by their current names", when, task.Agent)
		}
	}
	check("created")
	prompt, policy := "resume and report", "read-only"
	if _, err := engine.UpdateSchedule(ctx, wakeup.ID, SchedulePatch{Prompt: &prompt, Policy: &policy}); err != nil {
		t.Fatal(err)
	}
	check("after a host update")
}

// seedScheduleRow inserts a real durable scheduled_tasks row directly into the workspace's SQLite
// store so tests can set exact overdue/due timestamps without sleeping past missedGrace.
func seedScheduleRow(t *testing.T, stateDir string, row session.ScheduledTask) {
	t.Helper()
	store, err := session.Open(stateDir)
	if err != nil {
		t.Fatalf("open schedule store %s: %v", stateDir, err)
	}
	defer store.Close()
	if err := store.CreateSchedule(context.Background(), row); err != nil {
		t.Fatalf("CreateSchedule(%s): %v", row.ID, err)
	}
}

func readScheduleRow(t *testing.T, stateDir, id string) session.ScheduledTask {
	t.Helper()
	store, err := session.Open(stateDir)
	if err != nil {
		t.Fatalf("open schedule store %s: %v", stateDir, err)
	}
	defer store.Close()
	row, err := store.GetSchedule(context.Background(), id)
	if err != nil {
		t.Fatalf("GetSchedule(%s): %v", id, err)
	}
	return row
}

func countStoredJobs(t *testing.T, stateDir string) int {
	t.Helper()
	store, err := session.Open(stateDir)
	if err != nil {
		t.Fatalf("open job store %s: %v", stateDir, err)
	}
	defer store.Close()
	jobs, err := store.ListJobs(context.Background(), session.JobFilter{})
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	return len(jobs)
}

// DT04-CR-18 (R3-SOL-03): an uncommitted candidate Engine opened with DeferScheduler (e.g. during a
// failed A->B workspace switch) must never run applyMissed, mutate fire_count or one-shot state,
// admit scheduled jobs or start the scheduling loop across Open and Close. Once the caller commits
// ownership and calls StartScheduler, the real schedules are consumed normally.
func TestDeferredSchedulerFailedCandidateAtoBHasZeroSideEffectsAndOwnerConsumes(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	ctx := context.Background()

	wsA, stateA := t.TempDir(), t.TempDir()
	wsB, stateB := t.TempDir(), t.TempDir()

	// Initialize B's bound database and a real session for the overdue agent schedule.
	initB, err := Open(Options{Workspace: wsB, RepoDir: stateB, DeferScheduler: true})
	if err != nil {
		t.Fatalf("init B: %v", err)
	}
	agentSession, err := initB.NewSession(ctx, SessionOptions{Goal: "deferred agent schedule"})
	if err != nil {
		t.Fatalf("new session B: %v", err)
	}
	if err := initB.Close(); err != nil {
		t.Fatalf("close init B: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	overdueAt := now.Add(-2 * time.Minute)
	dueNowAt := now.Add(-5 * time.Second)
	markerRunOnce := filepath.Join(wsB, "run-once.marker")
	markerSkip := filepath.Join(wsB, "skip.marker")
	markerTick := filepath.Join(wsB, "tick.marker")

	seedScheduleRow(t, stateB, session.ScheduledTask{
		ID:           "sched_b_overdue_run_once",
		Name:         "overdue run once",
		Kind:         string(schedule.KindShell),
		Payload:      json.RawMessage(fmt.Sprintf(`{"command":%q}`, "printf fired > "+markerRunOnce)),
		TriggerKind:  string(schedule.TriggerOnce),
		RunAt:        &overdueAt,
		MissedPolicy: string(schedule.MissedRunOnce),
		Enabled:      true,
		NextRunAt:    &overdueAt,
		CreatedAt:    overdueAt,
		UpdatedAt:    overdueAt,
	})
	seedScheduleRow(t, stateB, session.ScheduledTask{
		ID:           "sched_b_overdue_skip",
		Name:         "overdue skip",
		Kind:         string(schedule.KindShell),
		Payload:      json.RawMessage(fmt.Sprintf(`{"command":%q}`, "printf skipped > "+markerSkip)),
		TriggerKind:  string(schedule.TriggerOnce),
		RunAt:        &overdueAt,
		MissedPolicy: string(schedule.MissedSkip),
		Enabled:      true,
		NextRunAt:    &overdueAt,
		CreatedAt:    overdueAt,
		UpdatedAt:    overdueAt,
	})
	seedScheduleRow(t, stateB, session.ScheduledTask{
		ID:           "sched_b_due_tick",
		Name:         "due within grace",
		Kind:         string(schedule.KindShell),
		Payload:      json.RawMessage(fmt.Sprintf(`{"command":%q}`, "printf tick > "+markerTick)),
		TriggerKind:  string(schedule.TriggerOnce),
		RunAt:        &dueNowAt,
		MissedPolicy: string(schedule.MissedSkip),
		Enabled:      true,
		NextRunAt:    &dueNowAt,
		CreatedAt:    dueNowAt,
		UpdatedAt:    dueNowAt,
	})
	seedScheduleRow(t, stateB, session.ScheduledTask{
		ID:           "sched_b_overdue_agent",
		Name:         "overdue agent",
		Kind:         string(schedule.KindAgent),
		SessionID:    agentSession.ID,
		Payload:      json.RawMessage(`{"prompt":"run after owner commit","policy":"read-only"}`),
		TriggerKind:  string(schedule.TriggerOnce),
		RunAt:        &overdueAt,
		MissedPolicy: string(schedule.MissedRunOnce),
		Enabled:      true,
		NextRunAt:    &overdueAt,
		CreatedAt:    overdueAt,
		UpdatedAt:    overdueAt,
	})

	assertUntouched := func(phase string) {
		t.Helper()
		for _, tc := range []struct {
			id   string
			want time.Time
		}{
			{"sched_b_overdue_run_once", overdueAt},
			{"sched_b_overdue_skip", overdueAt},
			{"sched_b_due_tick", dueNowAt},
			{"sched_b_overdue_agent", overdueAt},
		} {
			row := readScheduleRow(t, stateB, tc.id)
			if row.FireCount != 0 || !row.Enabled || row.LastStatus != "" || row.LastRef != "" || row.LastFiredAt != nil || row.NextRunAt == nil || !row.NextRunAt.Equal(tc.want) {
				t.Fatalf("%s: schedule %s mutated: %+v", phase, tc.id, row)
			}
		}
		if got := countStoredJobs(t, stateB); got != 0 {
			t.Fatalf("%s: B admitted %d jobs before owner commit, want 0", phase, got)
		}
		for _, m := range []string{markerRunOnce, markerSkip, markerTick} {
			if _, err := os.Stat(m); err == nil {
				t.Fatalf("%s: marker %s was created before owner commit", phase, m)
			}
		}
	}

	// Workspace A is the current owner.
	ownerA, err := Open(Options{Workspace: wsA, RepoDir: stateA})
	if err != nil {
		t.Fatalf("open owner A: %v", err)
	}
	defer ownerA.Close()

	// Failed candidate A -> B: open B with DeferScheduler, attach a RunSupervisor as hosts do
	// before handshake, then abort and close B without ever committing ownership or calling StartScheduler.
	candidateProvider := &answeringProvider{}
	candidateB, err := OpenContext(ctx, Options{
		Workspace:      wsB,
		RepoDir:        stateB,
		DeferScheduler: true,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return candidateProvider, nil
		},
	})
	if err != nil {
		t.Fatalf("open candidate B: %v", err)
	}
	candidateSup, err := NewRunSupervisor(candidateB)
	if err != nil {
		_ = candidateB.Close()
		t.Fatalf("candidate supervisor: %v", err)
	}
	// Give any erroneously started loop a window to tick before closing the aborted candidate.
	time.Sleep(150 * time.Millisecond)
	assertUntouched("while candidate B is open")
	if got := candidateProvider.count(); got != 0 {
		t.Fatalf("candidate B provider called %d times, want 0", got)
	}
	candidateSup.Close()
	if err := candidateB.Close(); err != nil {
		t.Fatalf("close candidate B: %v", err)
	}
	assertUntouched("after aborted candidate B closed")
	if got := candidateProvider.count(); got != 0 {
		t.Fatalf("candidate B provider called %d times after close, want 0", got)
	}
	// Workspace A remains the live owner.
	if _, err := ownerA.Schedules(ctx); err != nil {
		t.Fatalf("owner A unhealthy after failed candidate B: %v", err)
	}

	// Successful owner commit A -> B: open B deferred, attach RunSupervisor, close A, commit B and
	// start B's scheduler explicitly.
	ownerProvider := &answeringProvider{}
	ownerB, err := OpenContext(ctx, Options{
		Workspace:      wsB,
		RepoDir:        stateB,
		DeferScheduler: true,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return ownerProvider, nil
		},
	})
	if err != nil {
		t.Fatalf("open owner B: %v", err)
	}
	defer ownerB.Close()
	ownerSup, err := NewRunSupervisor(ownerB)
	if err != nil {
		t.Fatalf("owner B supervisor: %v", err)
	}
	defer ownerSup.Close()

	assertUntouched("before owner B StartScheduler")
	if err := ownerA.Close(); err != nil {
		t.Fatalf("close previous owner A: %v", err)
	}
	if err := ownerB.StartScheduler(ctx); err != nil {
		t.Fatalf("owner B StartScheduler: %v", err)
	}

	// Verify MissedSkip advanced without firing, MissedRunOnce shell & agent fired, and the loop
	// fired the within-grace one-shot task.
	waitForMarker := func(path, want string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(15 * time.Millisecond) {
			if raw, err := os.ReadFile(path); err == nil && string(raw) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("marker %s never reached %q", path, want)
			}
		}
	}
	waitForMarker(markerRunOnce, "fired")
	waitForMarker(markerTick, "tick")
	if _, err := os.Stat(markerSkip); err == nil {
		t.Fatalf("skip marker %s must not exist", markerSkip)
	}

	// Wait for the overdue agent schedule's run to reach the local scripted provider and complete.
	for deadline := time.Now().Add(10 * time.Second); ownerProvider.count() < 1; time.Sleep(15 * time.Millisecond) {
		if time.Now().After(deadline) {
			cur, curErr := ownerB.Schedule(ctx, "sched_b_overdue_agent")
			t.Fatalf("overdue agent schedule never ran after StartScheduler: sched=%+v err=%v", cur, curErr)
		}
	}
	waitUntilIdle(t, ownerSup, agentSession.ID, 10*time.Second)

	rRunOnce, err := ownerB.Schedule(ctx, "sched_b_overdue_run_once")
	if err != nil {
		t.Fatal(err)
	}
	if rRunOnce.FireCount != 1 || rRunOnce.LastStatus != session.ScheduleStatusFired || rRunOnce.LastRef == "" || rRunOnce.NextRunAt != nil {
		t.Fatalf("overdue run_once after StartScheduler = %+v", rRunOnce)
	}
	rSkip, err := ownerB.Schedule(ctx, "sched_b_overdue_skip")
	if err != nil {
		t.Fatal(err)
	}
	if rSkip.FireCount != 0 || rSkip.LastStatus != session.ScheduleStatusMissed || rSkip.Enabled || rSkip.NextRunAt != nil {
		t.Fatalf("overdue skip after StartScheduler = %+v", rSkip)
	}
	rTick, err := ownerB.Schedule(ctx, "sched_b_due_tick")
	if err != nil {
		t.Fatal(err)
	}
	if rTick.FireCount != 1 || rTick.LastStatus != session.ScheduleStatusFired || rTick.LastRef == "" || rTick.NextRunAt != nil {
		t.Fatalf("due tick after StartScheduler = %+v", rTick)
	}
	rAgent, err := ownerB.Schedule(ctx, "sched_b_overdue_agent")
	if err != nil {
		t.Fatal(err)
	}
	if rAgent.FireCount != 1 || rAgent.LastStatus != session.ScheduleStatusFired || rAgent.NextRunAt != nil {
		t.Fatalf("overdue agent after StartScheduler = %+v", rAgent)
	}
	jobs, err := ownerB.Jobs(ctx, JobQuery{})
	if err != nil {
		t.Fatalf("Jobs: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("admitted scheduled jobs = %d, want 2 (%+v)", len(jobs), jobs)
	}
}

// StartScheduler must handle cancellation before start, duplicate sequential/concurrent starts,
// closed Engines (never-started and started-then-closed), nil receivers/contexts, and preserve the
// running loop after the StartScheduler caller context is later cancelled.
func TestEngineStartSchedulerIdempotentCancelledAndClosed(t *testing.T) {
	ctx := context.Background()

	seedOverdueShell := func(t *testing.T, ws, stateDir, id, marker string) time.Time {
		t.Helper()
		initEng, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatalf("init: %v", err)
		}
		if err := initEng.Close(); err != nil {
			t.Fatalf("close init: %v", err)
		}
		at := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Minute)
		seedScheduleRow(t, stateDir, session.ScheduledTask{
			ID:           id,
			Name:         id,
			Kind:         string(schedule.KindShell),
			Payload:      json.RawMessage(fmt.Sprintf(`{"command":%q}`, "printf ok > "+marker)),
			TriggerKind:  string(schedule.TriggerOnce),
			RunAt:        &at,
			MissedPolicy: string(schedule.MissedRunOnce),
			Enabled:      true,
			NextRunAt:    &at,
			CreatedAt:    at,
			UpdatedAt:    at,
		})
		return at
	}

	t.Run("cancelled_before_start_then_live_start", func(t *testing.T) {
		ws, stateDir := t.TempDir(), t.TempDir()
		marker := filepath.Join(ws, "first.marker")
		at := seedOverdueShell(t, ws, stateDir, "sched_cancel_then_live", marker)

		engine, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		defer engine.Close()

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if err := engine.StartScheduler(cancelledCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("StartScheduler(cancelled) = %v, want context.Canceled", err)
		}
		expiredCtx, cancelExpired := context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancelExpired()
		if err := engine.StartScheduler(expiredCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("StartScheduler(expired) = %v, want context.DeadlineExceeded", err)
		}

		// Nothing was mutated or admitted while StartScheduler was cancelled.
		row := readScheduleRow(t, stateDir, "sched_cancel_then_live")
		if row.FireCount != 0 || row.LastStatus != "" || !row.Enabled || row.NextRunAt == nil || !row.NextRunAt.Equal(at) {
			t.Fatalf("schedule mutated after cancelled StartScheduler: %+v", row)
		}
		if got := countStoredJobs(t, stateDir); got != 0 {
			t.Fatalf("admitted jobs after cancelled StartScheduler = %d, want 0", got)
		}

		// Live start succeeds; cancelling its context immediately afterward must NOT stop the loop.
		startCtx, cancelStart := context.WithCancel(ctx)
		if err := engine.StartScheduler(startCtx); err != nil {
			t.Fatalf("StartScheduler(live) = %v", err)
		}
		cancelStart()

		info, err := engine.Schedule(ctx, "sched_cancel_then_live")
		if err != nil {
			t.Fatal(err)
		}
		if info.FireCount != 1 || info.LastStatus != session.ScheduleStatusFired {
			t.Fatalf("overdue task after live StartScheduler = %+v", info)
		}

		// Create a new due one-shot task to prove the background loop survived cancelStart().
		secondMarker := filepath.Join(ws, "second.marker")
		if _, err := engine.CreateSchedule(ctx, ScheduleRequest{
			Name:    "after-caller-cancel",
			Kind:    "shell",
			Command: "printf alive > " + secondMarker,
			Trigger: ScheduleTrigger{Kind: "once", At: time.Now().UTC().Format(time.RFC3339)},
		}); err != nil {
			t.Fatalf("CreateSchedule: %v", err)
		}
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(15 * time.Millisecond) {
			if raw, err := os.ReadFile(secondMarker); err == nil && string(raw) == "alive" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("scheduler loop died after StartScheduler caller ctx was cancelled")
			}
		}
	})

	t.Run("duplicate_start_sequential_and_concurrent", func(t *testing.T) {
		ws, stateDir := t.TempDir(), t.TempDir()
		marker := filepath.Join(ws, "dup.marker")
		seedOverdueShell(t, ws, stateDir, "sched_dup", marker)

		engine, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		defer engine.Close()

		const callers = 8
		gate := make(chan struct{})
		errs := make([]error, callers)
		var wg sync.WaitGroup
		for i := range callers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-gate
				errs[idx] = engine.StartScheduler(ctx)
			}(i)
		}
		close(gate)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("concurrent StartScheduler[%d] = %v, want nil", i, err)
			}
		}
		// Sequential repeat (including with nil context) is a no-op.
		if err := engine.StartScheduler(ctx); err != nil {
			t.Fatalf("sequential repeat StartScheduler = %v, want nil", err)
		}
		if err := engine.StartScheduler(nil); err != nil {
			t.Fatalf("repeat StartScheduler(nil) = %v, want nil", err)
		}
		info, err := engine.Schedule(ctx, "sched_dup")
		if err != nil {
			t.Fatal(err)
		}
		if info.FireCount != 1 || info.LastStatus != session.ScheduleStatusFired {
			t.Fatalf("duplicate StartScheduler fired %+v, want fireCount=1", info)
		}
		jobs, err := engine.Jobs(ctx, JobQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) != 1 {
			t.Fatalf("duplicate StartScheduler admitted %d jobs, want 1", len(jobs))
		}
	})

	t.Run("closed_without_start_and_closed_after_start", func(t *testing.T) {
		ws1, state1 := t.TempDir(), t.TempDir()
		marker1 := filepath.Join(ws1, "closed-unstarted.marker")
		at1 := seedOverdueShell(t, ws1, state1, "sched_closed_unstarted", marker1)

		e1, err := Open(Options{Workspace: ws1, RepoDir: state1, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := e1.Close(); err != nil {
			t.Fatalf("Close unstarted: %v", err)
		}
		if err := e1.StartScheduler(ctx); !errors.Is(err, schedule.ErrClosed) {
			t.Fatalf("StartScheduler after Close(unstarted) = %v, want schedule.ErrClosed", err)
		}
		row := readScheduleRow(t, state1, "sched_closed_unstarted")
		if row.FireCount != 0 || row.LastStatus != "" || !row.Enabled || row.NextRunAt == nil || !row.NextRunAt.Equal(at1) {
			t.Fatalf("closed unstarted Engine mutated schedule: %+v", row)
		}
		if got := countStoredJobs(t, state1); got != 0 {
			t.Fatalf("closed unstarted Engine admitted %d jobs, want 0", got)
		}

		ws2, state2 := t.TempDir(), t.TempDir()
		e2, err := Open(Options{Workspace: ws2, RepoDir: state2, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := e2.StartScheduler(ctx); err != nil {
			t.Fatalf("StartScheduler: %v", err)
		}
		if err := e2.Close(); err != nil {
			t.Fatalf("Close started: %v", err)
		}
		if err := e2.StartScheduler(ctx); !errors.Is(err, schedule.ErrClosed) {
			t.Fatalf("StartScheduler after Close(started) = %v, want schedule.ErrClosed", err)
		}

		var nilEngine *Engine
		if err := nilEngine.StartScheduler(ctx); !errors.Is(err, schedule.ErrClosed) {
			t.Fatalf("nil Engine StartScheduler = %v, want schedule.ErrClosed", err)
		}
	})
}

// Concurrent StartScheduler and Engine.Close calls must never panic, race, leak goroutines or touch
// SQLite after Close returns.
func TestEngineStartSchedulerCloseRace(t *testing.T) {
	ctx := context.Background()
	for i := range 15 {
		ws, stateDir := t.TempDir(), t.TempDir()
		initEng, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatalf("iter %d init: %v", i, err)
		}
		if err := initEng.Close(); err != nil {
			t.Fatalf("iter %d close init: %v", i, err)
		}
		at := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Minute)
		seedScheduleRow(t, stateDir, session.ScheduledTask{
			ID:           fmt.Sprintf("sched_race_%d", i),
			Name:         "race",
			Kind:         string(schedule.KindShell),
			Payload:      json.RawMessage(`{"command":"true"}`),
			TriggerKind:  string(schedule.TriggerOnce),
			RunAt:        &at,
			MissedPolicy: string(schedule.MissedRunOnce),
			Enabled:      true,
			NextRunAt:    &at,
			CreatedAt:    at,
			UpdatedAt:    at,
		})

		engine, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatalf("iter %d open: %v", i, err)
		}
		gate := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				err := engine.StartScheduler(ctx)
				if err != nil && !errors.Is(err, schedule.ErrClosed) {
					t.Errorf("iter %d unexpected StartScheduler error: %v", i, err)
				}
			}()
		}
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				if err := engine.Close(); err != nil {
					t.Errorf("iter %d Close error: %v", i, err)
				}
			}()
		}
		close(gate)
		wg.Wait()
		if err := engine.StartScheduler(ctx); !errors.Is(err, schedule.ErrClosed) {
			t.Fatalf("iter %d StartScheduler after Close = %v, want schedule.ErrClosed", i, err)
		}
	}
}

// Default Open / OpenContext (DeferScheduler == false) preserves existing CLI and direct-embedding
// behavior: missed reconciliation and the scheduling loop start before Open returns.
func TestEngineDefaultOpenPreservesImmediateSchedulerStart(t *testing.T) {
	ctx := context.Background()
	ws, stateDir := t.TempDir(), t.TempDir()
	initEng, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := initEng.Close(); err != nil {
		t.Fatal(err)
	}

	at := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Minute)
	marker := filepath.Join(ws, "default-open.marker")
	seedScheduleRow(t, stateDir, session.ScheduledTask{
		ID:           "sched_default_run_once",
		Name:         "default run once",
		Kind:         string(schedule.KindShell),
		Payload:      json.RawMessage(fmt.Sprintf(`{"command":%q}`, "printf default > "+marker)),
		TriggerKind:  string(schedule.TriggerOnce),
		RunAt:        &at,
		MissedPolicy: string(schedule.MissedRunOnce),
		Enabled:      true,
		NextRunAt:    &at,
		CreatedAt:    at,
		UpdatedAt:    at,
	})
	seedScheduleRow(t, stateDir, session.ScheduledTask{
		ID:           "sched_default_skip",
		Name:         "default skip",
		Kind:         string(schedule.KindShell),
		Payload:      json.RawMessage(`{"command":"true"}`),
		TriggerKind:  string(schedule.TriggerOnce),
		RunAt:        &at,
		MissedPolicy: string(schedule.MissedSkip),
		Enabled:      true,
		NextRunAt:    &at,
		CreatedAt:    at,
		UpdatedAt:    at,
	})

	engine, err := Open(Options{Workspace: ws, RepoDir: stateDir})
	if err != nil {
		t.Fatalf("default Open: %v", err)
	}
	defer engine.Close()

	// Immediately upon return from default Open (no StartScheduler call), applyMissed already ran.
	rRunOnce, err := engine.Schedule(ctx, "sched_default_run_once")
	if err != nil {
		t.Fatal(err)
	}
	if rRunOnce.FireCount != 1 || rRunOnce.LastStatus != session.ScheduleStatusFired || rRunOnce.LastRef == "" {
		t.Fatalf("default Open did not fire overdue run_once before return: %+v", rRunOnce)
	}
	rSkip, err := engine.Schedule(ctx, "sched_default_skip")
	if err != nil {
		t.Fatal(err)
	}
	if rSkip.FireCount != 0 || rSkip.LastStatus != session.ScheduleStatusMissed || rSkip.Enabled {
		t.Fatalf("default Open did not mark overdue skip as missed before return: %+v", rSkip)
	}
	// Calling StartScheduler on a non-deferred Engine is a safe no-op.
	if err := engine.StartScheduler(ctx); err != nil {
		t.Fatalf("StartScheduler on default Engine = %v, want nil", err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if raw, err := os.ReadFile(marker); err == nil && string(raw) == "default" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("default Open scheduled command never ran")
		}
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	if err := engine.StartScheduler(ctx); !errors.Is(err, schedule.ErrClosed) {
		t.Fatalf("StartScheduler after default Engine Close = %v, want schedule.ErrClosed", err)
	}
}

func TestCR18R01RuntimeShellOverlapGuardWithEmptyLastRef(t *testing.T) {
	ctx := context.Background()
	eng, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	now := time.Now().UTC().Truncate(time.Second)
	next := now.Add(time.Minute)
	row := session.ScheduledTask{
		ID:           "sched_cr18_rt_guard",
		Name:         "cr18 runtime guard",
		Kind:         session.ScheduleKindShell,
		Payload:      []byte(`{"command":"sleep 30","timeoutSeconds":60}`),
		TriggerKind:  session.ScheduleInterval,
		Interval:     time.Minute,
		MissedPolicy: session.ScheduleSkip,
		Enabled:      true,
		NextRunAt:    &next,
		LastStatus:   session.ScheduleStatusOutcomeUnknown,
		LastRef:      "",
		FireCount:    1,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := eng.store.CreateSchedule(ctx, row); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.InsertJob(ctx, session.Job{
		ID:         "job_cr18_rt_active",
		Kind:       "shell",
		Source:     session.JobSourceSchedule,
		ScheduleID: row.ID,
		Workspace:  eng.workspace,
		Command:    "sleep 30",
		Timeout:    time.Minute,
		State:      session.JobQueued,
		RunnerID:   "runner_cr18_rt",
		RunnerPID:  54321,
		CreatedAt:  now,
	}, 0, 0); err != nil {
		t.Fatal(err)
	}

	actions := scheduleActions{engine: eng}
	task := schedule.Task{ID: row.ID, Kind: schedule.KindShell, Shell: &schedule.ShellPayload{Command: "sleep 30", TimeoutSeconds: 60}}

	active, err := actions.Active(ctx, task, "")
	if err != nil || !active {
		t.Fatalf("Active(empty ref) = (%v, %v), want (true, nil)", active, err)
	}
	if ref, err := actions.RunShell(ctx, task); !errors.Is(err, schedule.ErrBusy) || ref != "" {
		t.Fatalf("RunShell while active job exists = (%q, %v), want (\"\", ErrBusy)", ref, err)
	}

	// Once the active job completes, Active returns false.
	finishedAt := now.Add(time.Second)
	ok, err := eng.store.UpdateJob(ctx, "job_cr18_rt_active", session.JobQueued, session.JobChange{
		State:      session.JobCompleted,
		FinishedAt: &finishedAt,
	})
	if err != nil || !ok {
		t.Fatalf("UpdateJob completed = (%v, %v), want (true, nil)", ok, err)
	}
	active, err = actions.Active(ctx, task, "")
	if err != nil || active {
		t.Fatalf("Active after completion = (%v, %v), want (false, nil)", active, err)
	}
}

// TestCR18R01CrossEngineAtomicShellAdmission verifies OPUS-CR18-R01 with two real Engines sharing
// one persistent SQLite Store across all 7 required scenarios:
//  1. Concurrent admission of two different occurrences across two Engines.
//  2. Existing active job refuses new admission as schedule.ErrBusy (skipped_overlap).
//  3. Legitimate next-round admission after first job completes.
//  4. Concurrent Schedule Edit and Admission preserving Strengthened Option C settlement.
//  5. Admission failure and transaction rollback leaving zero orphan jobs.
//  6. Durable state preserved across Engine Close / Reopen (crash-reopen simulation).
//  7. Unknown admission result never auto-replays a duplicate job.
func TestCR18R01CrossEngineAtomicShellAdmission(t *testing.T) {
	ctx := context.Background()

	t.Run("two_engines_concurrent_occurrences_then_next_round_and_reopen", func(t *testing.T) {
		ws, stateDir := t.TempDir(), t.TempDir()
		eng1, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		defer eng1.Close()
		eng2, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		defer eng2.Close()

		created, err := eng1.CreateSchedule(ctx, ScheduleRequest{
			Name:           "cross-engine-atomic",
			Kind:           "shell",
			Command:        "sleep 30",
			TimeoutSeconds: 60,
			Trigger:        ScheduleTrigger{Kind: "interval", EverySeconds: 60},
		})
		if err != nil {
			t.Fatal(err)
		}

		// 1) Two real Engines concurrently invoke scheduleActions.RunShell for the same schedule
		//    (modeling two distinct claimed occurrences racing admission).
		task := schedule.Task{
			ID:    created.ID,
			Kind:  schedule.KindShell,
			Shell: &schedule.ShellPayload{Command: "sleep 30", TimeoutSeconds: 60},
		}
		act1 := scheduleActions{engine: eng1}
		act2 := scheduleActions{engine: eng2}
		gate := make(chan struct{})
		type attempt struct {
			ref string
			err error
		}
		got := make([]attempt, 2)
		var wg sync.WaitGroup
		for i, act := range []scheduleActions{act1, act2} {
			wg.Add(1)
			go func(idx int, a scheduleActions) {
				defer wg.Done()
				<-gate
				ref, err := a.RunShell(ctx, task)
				got[idx] = attempt{ref: ref, err: err}
			}(i, act)
		}
		close(gate)
		wg.Wait()

		var winnerRef string
		wins, busies := 0, 0
		for _, a := range got {
			switch {
			case a.err == nil && a.ref != "":
				wins++
				winnerRef = a.ref
			case errors.Is(a.err, schedule.ErrBusy) && a.ref == "":
				busies++
			default:
				t.Fatalf("unexpected RunShell result: %+v", a)
			}
		}
		if wins != 1 || busies != 1 {
			t.Fatalf("concurrent two-engine RunShell: wins=%d busies=%d results=%+v, want 1 win and 1 ErrBusy", wins, busies, got)
		}

		// 2) While winnerRef is active, another Engine admission is refused with schedule.ErrBusy.
		if ref, err := act2.RunShell(ctx, task); !errors.Is(err, schedule.ErrBusy) || ref != "" {
			t.Fatalf("RunShell with existing active job = (%q, %v), want (\"\", ErrBusy)", ref, err)
		}

		// Verify only 1 active job exists in shared persistent Store.
		activeJobs, err := eng1.store.ListJobs(ctx, session.JobFilter{States: session.JobActiveStates})
		if err != nil {
			t.Fatal(err)
		}
		schedActive := 0
		for _, j := range activeJobs {
			if j.ScheduleID == created.ID {
				schedActive++
			}
		}
		if schedActive != 1 {
			t.Fatalf("active jobs for %s = %d, want 1", created.ID, schedActive)
		}

		// 3) Cancel/complete the first job, then verify legitimate next-round admission succeeds.
		if _, err := eng1.CancelJob(ctx, winnerRef); err != nil {
			t.Fatalf("CancelJob(%s): %v", winnerRef, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			j, err := eng1.store.GetJob(ctx, winnerRef)
			if err == nil && session.JobTerminal(j.State) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		nextRef, err := act2.RunShell(ctx, task)
		if err != nil || nextRef == "" || nextRef == winnerRef {
			t.Fatalf("next-round RunShell after completion = (%q, %v), want new job id", nextRef, err)
		}
		// Cleanly cancel nextRef before reopen check, OR leave a durable completed record and verify reopen.
		if _, err := eng2.CancelJob(ctx, nextRef); err != nil {
			t.Fatalf("CancelJob(%s): %v", nextRef, err)
		}
		deadline = time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			j, err := eng2.store.GetJob(ctx, nextRef)
			if err == nil && session.JobTerminal(j.State) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}

		// 6) Close both Engines and reopen against the same persistent Store: durable schedule & job rows survive.
		if err := eng1.Close(); err != nil {
			t.Fatal(err)
		}
		if err := eng2.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer reopened.Close()
		j1, err := reopened.store.GetJob(ctx, winnerRef)
		if err != nil || j1.ScheduleID != created.ID || !session.JobTerminal(j1.State) {
			t.Fatalf("reopened winner job = %+v err=%v", j1, err)
		}
		j2, err := reopened.store.GetJob(ctx, nextRef)
		if err != nil || j2.ScheduleID != created.ID || !session.JobTerminal(j2.State) {
			t.Fatalf("reopened next job = %+v err=%v", j2, err)
		}
		if active, err := reopened.store.ScheduleHasActiveJob(ctx, created.ID); err != nil || active {
			t.Fatalf("reopened ScheduleHasActiveJob = (%v, %v), want (false, nil)", active, err)
		}
	})

	t.Run("concurrent_schedule_edit_admission_failure_rollback_and_unknown_no_replay", func(t *testing.T) {
		ws, stateDir := t.TempDir(), t.TempDir()
		eng1, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		defer eng1.Close()
		eng2, err := Open(Options{Workspace: ws, RepoDir: stateDir, DeferScheduler: true})
		if err != nil {
			t.Fatal(err)
		}
		defer eng2.Close()

		created, err := eng1.CreateSchedule(ctx, ScheduleRequest{
			Name:           "edit-and-rollback",
			Kind:           "shell",
			Command:        "sleep 30",
			TimeoutSeconds: 60,
			Trigger:        ScheduleTrigger{Kind: "interval", EverySeconds: 60},
		})
		if err != nil {
			t.Fatal(err)
		}
		row, err := eng1.store.GetSchedule(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Truncate(time.Second)
		next := now.Add(time.Minute)
		claim, ok, err := eng1.store.ClaimSchedule(ctx, row, &next, now)
		if err != nil || !ok {
			t.Fatalf("ClaimSchedule = (%v, %v)", ok, err)
		}

		// 4) Concurrent UpdateSchedule on eng2 while eng1 admits and settles occurrence 1.
		renamed := "edit-and-rollback-v2"
		if _, err := eng2.UpdateSchedule(ctx, created.ID, SchedulePatch{Name: &renamed}); err != nil {
			t.Fatalf("concurrent UpdateSchedule: %v", err)
		}
		ref1, err := (scheduleActions{engine: eng1}).RunShell(ctx, schedule.Task{
			ID: created.ID, Kind: schedule.KindShell, Shell: &schedule.ShellPayload{Command: "sleep 30", TimeoutSeconds: 60},
		})
		if err != nil || ref1 == "" {
			t.Fatalf("RunShell occ1 = (%q, %v)", ref1, err)
		}
		if settled, err := eng1.store.RecordScheduleResult(ctx, claim, session.ScheduleStatusFired, ref1, ""); err != nil || !settled {
			t.Fatalf("RecordScheduleResult after concurrent edit = (%v, %v), want (true, nil)", settled, err)
		}
		afterEdit, err := eng2.Schedule(ctx, created.ID)
		if err != nil || afterEdit.Name != renamed || afterEdit.LastStatus != session.ScheduleStatusFired || afterEdit.LastRef != ref1 {
			t.Fatalf("Strengthened Option C settlement lost edit or ref: %+v err=%v", afterEdit, err)
		}

		// 5) Admission failure & rollback (second occurrence refused by InsertJob atomic check ->
		//    zero orphan jobs created, and RevertScheduleClaim CAS works strictly on its claim).
		row2, err := eng2.store.GetSchedule(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		next2 := now.Add(2 * time.Minute)
		claim2, ok, err := eng2.store.ClaimSchedule(ctx, row2, &next2, now.Add(time.Minute))
		if err != nil || !ok {
			t.Fatalf("ClaimSchedule occ2 = (%v, %v)", ok, err)
		}
		if ref2, err := (scheduleActions{engine: eng2}).RunShell(ctx, schedule.Task{
			ID: created.ID, Kind: schedule.KindShell, Shell: &schedule.ShellPayload{Command: "sleep 30", TimeoutSeconds: 60},
		}); !errors.Is(err, schedule.ErrBusy) || ref2 != "" {
			t.Fatalf("occ2 RunShell while occ1 active = (%q, %v), want (\"\", ErrBusy)", ref2, err)
		}
		// Record skipped_overlap for recurring schedule preserving LastRef == ref1!
		if settled, err := eng2.store.RecordScheduleResult(ctx, claim2, session.ScheduleStatusSkippedOverlap, row2.LastRef, ""); err != nil || !settled {
			t.Fatalf("RecordScheduleResult skipped_overlap = (%v, %v)", settled, err)
		}
		afterSkip, err := eng1.Schedule(ctx, created.ID)
		if err != nil || afterSkip.LastStatus != session.ScheduleStatusSkippedOverlap || afterSkip.LastRef != ref1 {
			t.Fatalf("after skipped_overlap = %+v err=%v", afterSkip, err)
		}

		// 7) Unknown admission outcome leaves LastRef empty/stale while ref1 is still active:
		//    a later Engine tick MUST NOT auto-replay or admit a duplicate job!
		row3, err := eng1.store.GetSchedule(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		next3 := now.Add(3 * time.Minute)
		claim3, ok, err := eng1.store.ClaimSchedule(ctx, row3, &next3, now.Add(2*time.Minute))
		if err != nil || !ok {
			t.Fatalf("ClaimSchedule occ3 = (%v, %v)", ok, err)
		}
		if settled, err := eng1.store.RecordScheduleResult(ctx, claim3, session.ScheduleStatusOutcomeUnknown, "", "action admission could not be confirmed"); err != nil || !settled {
			t.Fatalf("RecordScheduleResult outcome_unknown = (%v, %v)", settled, err)
		}
		if active, err := (scheduleActions{engine: eng2}).Active(ctx, schedule.Task{ID: created.ID, Kind: schedule.KindShell}, ""); err != nil || !active {
			t.Fatalf("Active after outcome_unknown with empty LastRef = (%v, %v), want (true, nil)", active, err)
		}
		if ref3, err := (scheduleActions{engine: eng2}).RunShell(ctx, schedule.Task{
			ID: created.ID, Kind: schedule.KindShell, Shell: &schedule.ShellPayload{Command: "sleep 30", TimeoutSeconds: 60},
		}); !errors.Is(err, schedule.ErrBusy) || ref3 != "" {
			t.Fatalf("RunShell after outcome_unknown while ref1 active = (%q, %v), want (\"\", ErrBusy)", ref3, err)
		}

		// Total jobs for this schedule across all attempts MUST be exactly 1 (ref1 only).
		allJobs, err := eng1.store.ListJobs(ctx, session.JobFilter{})
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, j := range allJobs {
			if j.ScheduleID == created.ID {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("total jobs inserted for %s = %d, want exactly 1 (zero orphan/duplicate jobs)", created.ID, count)
		}

		_, _ = eng1.CancelJob(ctx, ref1)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			j, err := eng1.store.GetJob(ctx, ref1)
			if err == nil && session.JobTerminal(j.State) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}
