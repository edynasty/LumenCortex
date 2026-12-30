package schedule

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// ErrClosed reports an operation on a scheduler that was closed.
var ErrClosed = errors.New("scheduler is closed")

// Settlement may wait out one SQLite busy interval; it does not extend action execution.
const settlementTimeout = 6 * time.Second

// DueSource owns eligibility and admission for a private Home. NextDue returns
// zero when only an explicit Wake can make work eligible. DispatchDue must
// recheck authority and claim work durably; it starts work, never waits for a
// Run to finish. Both calls run serially without the scheduler lock.
type DueSource interface {
	NextDue(context.Context) (time.Time, error)
	DispatchDue(context.Context, time.Time) error
}

// Options configures a Scheduler. Only Store and Actions are required.
type Options struct {
	// Store is the scheduled_tasks table (session.Store).
	Store Store
	// Actions runs a firing: the job queue for a shell task, the RunSupervisor for an agent task.
	Actions Actions
	// BeginEffect holds workspace ownership before changing an occurrence until settlement.
	BeginEffect func() (release func(), admitted bool)
	// Logger receives the scheduler's warnings; nil discards them.
	Logger *slog.Logger
	// Notify is called after a firing or a missed occurrence is recorded, with the event word
	// ("fired" or "missed") and the task as it now stands. It must not block: the scheduler calls it
	// on its own goroutine.
	Notify func(event string, t Task)
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// MinInterval is the shortest interval a task may have; 0 means DefaultMinEvery (60 s).
	MinInterval time.Duration
}

// Scheduler runs either the workspace's scheduled tasks or a private DueSource
// on one goroutine with at most one timer. Workspace firings use a durable CAS
// claim per occurrence; Actions.Active checks for overlap with the last firing.
type Scheduler struct {
	store       Store
	actions     Actions
	beginEffect func() (func(), bool)
	log         *slog.Logger
	notify      func(string, Task)
	clock       func() time.Time
	minInterval time.Duration

	mu          sync.Mutex
	starting    bool
	started     bool
	sourceOnly  bool
	closed      bool
	startDone   chan struct{}
	startCancel context.CancelFunc
	cancel      context.CancelFunc

	done chan struct{}
	kick chan struct{}
}

// New builds a scheduler. Nothing runs until Start.
func New(opts Options) (*Scheduler, error) {
	if opts.Store == nil {
		return nil, errors.New("schedule: a store is required")
	}
	if opts.Actions == nil {
		return nil, errors.New("schedule: actions are required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	clock := opts.Now
	if clock == nil {
		clock = time.Now
	}
	minInterval := opts.MinInterval
	if minInterval <= 0 {
		minInterval = DefaultMinEvery
	}
	return &Scheduler{
		store:       opts.Store,
		actions:     opts.Actions,
		beginEffect: opts.BeginEffect,
		log:         logger,
		notify:      opts.Notify,
		clock:       clock,
		minInterval: minInterval,
		done:        make(chan struct{}),
		kick:        make(chan struct{}, 1),
	}, nil
}

func (s *Scheduler) now() time.Time { return s.clock().UTC() }

// Start applies the missed policy to the tasks that came due while no scheduler ran (more than
// missedGrace ago), then starts the scheduler goroutine. A second Start is a no-op; concurrent
// Start calls wait for the single in-flight start. ctx bounds startup and cancellation before the
// loop begins; once Start succeeds, the goroutine lives until Close and ctx supplies values only.
func (s *Scheduler) Start(ctx context.Context) error {
	return s.start(ctx, nil)
}

// StartSource binds the scheduler exclusively to source, without reconciling,
// reading or firing scheduled_tasks. Like Start, the first successful call owns
// the loop until Close; duplicate calls do not replace the source.
func (s *Scheduler) StartSource(ctx context.Context, source DueSource) error {
	if source == nil {
		return invalidf("a due source is required")
	}
	return s.start(ctx, source)
}

func (s *Scheduler) start(ctx context.Context, source DueSource) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return ErrClosed
		}
		if s.started {
			sourceOnly := s.sourceOnly
			s.mu.Unlock()
			if sourceOnly != (source != nil) {
				return invalidf("cannot change the scheduler's source after startup")
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			s.mu.Unlock()
			return err
		}
		if s.starting {
			wait := s.startDone
			s.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		startDone := make(chan struct{})
		runCtx, cancelRun := context.WithCancel(context.WithoutCancel(ctx))
		stopWatch := context.AfterFunc(ctx, cancelRun)
		s.starting = true
		s.startDone = startDone
		s.startCancel = cancelRun
		s.mu.Unlock()

		var err error
		if source == nil {
			err = s.applyMissed(runCtx)
		}
		stopped := stopWatch()

		s.mu.Lock()
		s.starting = false
		s.startDone = nil
		s.startCancel = nil
		if s.closed {
			close(startDone)
			s.mu.Unlock()
			cancelRun()
			return ErrClosed
		}
		if err != nil {
			close(startDone)
			s.mu.Unlock()
			cancelRun()
			if !stopped && ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if !stopped || ctx.Err() != nil {
			close(startDone)
			s.mu.Unlock()
			cancelRun()
			return ctx.Err()
		}
		s.consumeWake()
		s.started = true
		s.sourceOnly = source != nil
		s.cancel = cancelRun
		close(startDone)
		s.mu.Unlock()
		go s.loop(runCtx, source)
		return nil
	}
}

// BeginClose marks the scheduler closed and cancels any in-flight startup or loop without waiting
// for goroutines to leave. Close must still be called to wait for teardown to finish.
func (s *Scheduler) BeginClose() {
	s.mu.Lock()
	s.closed = true
	cancel, startCancel := s.cancel, s.startCancel
	s.mu.Unlock()
	if startCancel != nil {
		startCancel()
	}
	if cancel != nil {
		cancel()
	}
}

// Close stops the scheduler goroutine and its timer and waits for any in-flight Start or loop to
// leave. A firing in progress finishes or is cancelled first, so nothing of this scheduler runs
// after Close returns.
func (s *Scheduler) Close() error {
	s.mu.Lock()
	s.closed = true
	cancel, startCancel := s.cancel, s.startCancel
	startDone, started := s.startDone, s.started
	s.mu.Unlock()
	if startCancel != nil {
		startCancel()
	}
	if cancel != nil {
		cancel()
	}
	if startDone != nil {
		<-startDone
	}
	if started {
		<-s.done
	}
	return nil
}

// Wake rechecks due tasks immediately after a schedule change or runner registration.
func (s *Scheduler) Wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// A fresh eligibility read will include changes announced before it starts.
func (s *Scheduler) consumeWake() {
	select {
	case <-s.kick:
	default:
	}
}

// applyMissed handles the tasks that came due while no scheduler ran: skip advances past them without
// firing (a one-shot is disabled), run_once fires one occurrence and then advances. Only occurrences
// more than missedGrace overdue count as missed. A more recent one may be queued behind a live
// scheduler's firing (another Engine on this database), so it is left to the normal claim, which
// fires it once, whichever scheduler wins.
func (s *Scheduler) applyMissed(ctx context.Context) error {
	now := s.now()
	// A missed skip still advances even in a process that cannot start agents.
	due, err := s.store.DueSchedules(ctx, now.Add(-missedGrace), true)
	if err != nil {
		return err
	}
	for _, row := range due {
		if err := ctx.Err(); err != nil {
			return err
		}
		t := fromRow(row)
		if t.NextRunAt == nil {
			continue
		}
		if t.MissedPolicy == MissedRunOnce {
			s.fire(ctx, row, t, now)
			if err := ctx.Err(); err != nil {
				return err
			}
			continue
		}
		if err := s.markMissed(ctx, row, t, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scheduler) markMissed(ctx context.Context, row session.ScheduledTask, t Task, now time.Time) error {
	if s.beginEffect != nil {
		release, ok := s.beginEffect()
		if !ok {
			return ErrClosed
		}
		defer release()
	}
	next, err := nextSlot(t, now)
	if err != nil {
		s.log.Warn("schedule: computing the next slot failed", "schedule_id", t.ID, "error", err)
		return nil
	}
	disable := next == nil
	claimed, err := s.store.MarkScheduleMissed(ctx, row, next, disable)
	if errors.Is(err, session.ErrNotFound) || (err == nil && !claimed) {
		return nil
	}
	if err != nil {
		return err
	}
	t.NextRunAt, t.Enabled, t.LastStatus, t.LastError = next, !disable, session.ScheduleStatusMissed, ""
	attrs := []any{"schedule_id", t.ID, "kind", string(t.Kind), "status", session.ScheduleStatusMissed}
	if t.SessionID != "" {
		attrs = append(attrs, "session_id", t.SessionID)
	}
	s.log.Info("schedule: missed occurrence advanced past without firing", attrs...)
	s.emit("missed", t)
	return nil
}

func (s *Scheduler) loop(ctx context.Context, source DueSource) {
	defer close(s.done)
	var timer *time.Timer
	for ctx.Err() == nil {
		var delay time.Duration
		if source != nil {
			delay = s.sourceDelay(ctx, source)
		} else {
			s.tick(ctx)
			if ctx.Err() != nil {
				return
			}
			delay = s.nextDelay(ctx)
		}
		var alarm <-chan time.Time
		if delay > 0 {
			if timer == nil {
				timer = time.NewTimer(delay)
			} else {
				timer.Reset(delay)
			}
			alarm = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-s.kick:
			if timer != nil {
				timer.Stop()
			}
		case <-alarm:
		}
	}
}

// sourceDelay admits at most once, then re-reads eligibility. A busy owner
// may leave work due; back off rather than spinning. Unlike shared workspaces,
// a Home has a single writer and needs no periodic cross-process refresh.
func (s *Scheduler) sourceDelay(ctx context.Context, source DueSource) time.Duration {
	for dispatched := false; ctx.Err() == nil; dispatched = true {
		due, err := source.NextDue(ctx)
		if ctx.Err() != nil {
			return 0
		}
		if err != nil {
			s.log.Warn("schedule: reading source due time failed", "error", err)
			return busyRetry
		}
		if due.IsZero() {
			return 0
		}
		now := s.now()
		if due.After(now) {
			return due.Sub(now)
		}
		if dispatched {
			return minSleep
		}
		var release func()
		if s.beginEffect != nil {
			var admitted bool
			release, admitted = s.beginEffect()
			if !admitted {
				return 0 // Quiesce rollback wakes the scheduler.
			}
		}
		err = source.DispatchDue(ctx, now)
		if release != nil {
			release()
		}
		if err != nil && ctx.Err() == nil {
			s.log.Warn("schedule: source admission failed", "error", err)
		}
		s.consumeWake()
	}
	return 0
}

// tick fires due tasks this process can dispatch, one at a time on this goroutine.
func (s *Scheduler) tick(ctx context.Context) {
	now := s.now()
	due, err := s.store.DueSchedules(ctx, now, s.actions.AgentReady())
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("schedule: reading due tasks failed", "error", err)
		}
		return
	}
	for _, row := range due {
		if ctx.Err() != nil {
			return
		}
		s.fire(ctx, row, fromRow(row), now)
	}
}

// fire claims one occurrence and runs it. The claim is the only place an occurrence is taken: a
// scheduler that loses the compare-and-set (another process fired it, or a later tick already
// advanced the row) returns without running anything.
func (s *Scheduler) fire(ctx context.Context, row session.ScheduledTask, t Task, now time.Time) {
	if t.NextRunAt == nil || ctx.Err() != nil {
		return
	}
	// Startup catch-up includes all kinds. A runner can also close during an
	// earlier firing in the same batch. Leave the slot available to other Engines.
	if t.Kind == KindAgent && !s.actions.AgentReady() {
		return
	}
	if s.beginEffect != nil {
		release, ok := s.beginEffect()
		if !ok {
			return
		}
		defer release()
	}
	from := *t.NextRunAt
	next, err := nextSlot(t, now)
	if err != nil {
		// The stored trigger yields no further slot (a corrupted expression or an unknown zone). The
		// task cannot be rescheduled, so it is disabled with the reason instead of staying due and
		// failing on every tick.
		disabled, disableErr := s.store.DisableSchedule(ctx, row, session.ScheduleStatusFailed, err.Error())
		if disableErr != nil {
			s.log.Warn("schedule: disabling an unschedulable task failed", "schedule_id", t.ID, "error", disableErr)
			return
		}
		if disabled {
			t.Enabled, t.NextRunAt, t.LastStatus, t.LastError = false, nil, session.ScheduleStatusFailed, err.Error()
			s.emit("fired", t)
		}
		return
	}
	claim, claimed, err := s.store.ClaimSchedule(ctx, row, next, now)
	if err != nil {
		s.log.Warn("schedule: claiming a firing failed", "schedule_id", t.ID, "error", err)
		return
	}
	if !claimed {
		return
	}
	t.NextRunAt, t.LastFiredAt, t.FireCount = next, &now, t.FireCount+1
	s.run(ctx, claim, t, from)
}

// run performs a claimed firing: overlap check, then the action, then the recorded outcome.
func (s *Scheduler) run(ctx context.Context, claim session.ScheduleClaim, t Task, claimedFrom time.Time) {
	started := time.Now()
	if ctx.Err() != nil {
		// No action has been dispatched. Restore only this claim's occurrence.
		s.revert(ctx, claim, t.ID, &claimedFrom)
		return
	}
	if err := payloadProblem(t); err != nil {
		s.record(ctx, claim, t, session.ScheduleStatusFailed, t.LastRef, err.Error(), started)
		return
	}
	if t.LastRef != "" || t.Kind == KindShell {
		active, err := s.actions.Active(ctx, t, t.LastRef)
		if ctx.Err() != nil {
			s.revert(ctx, claim, t.ID, &claimedFrom)
			return
		}
		if err != nil {
			s.record(ctx, claim, t, session.ScheduleStatusFailed, t.LastRef, "checking the previous firing: "+err.Error(), started)
			return
		}
		if active {
			s.overlap(ctx, claim, t, started)
			return
		}
	}
	var ref string
	var err error
	if t.Kind == KindAgent {
		ref, err = s.actions.RunAgent(ctx, t)
	} else {
		ref, err = s.actions.RunShell(ctx, t)
	}
	// A stable admission ID is stronger than a subsequent response or cancellation error.
	if ref != "" {
		s.record(ctx, claim, t, session.ScheduleStatusFired, ref, "", started)
		return
	}
	var refused notAdmitted
	switch {
	case errors.Is(err, ErrBusy):
		s.overlap(ctx, claim, t, started)
	case errors.Is(err, ErrNoRunner):
		s.revert(ctx, claim, t.ID, &claimedFrom)
	case errors.As(err, &refused):
		s.record(ctx, claim, t, session.ScheduleStatusFailed, t.LastRef, err.Error(), started)
	default:
		// No positive proof of admission or refusal. The claim already persisted outcome_unknown.
		s.record(ctx, claim, t, session.ScheduleStatusOutcomeUnknown, t.LastRef, "action admission could not be confirmed", started)
	}
}

// overlap handles a claimed occurrence whose previous firing or session is still running. A recurring
// task records the skip and waits for its next slot. A task with no next slot (a one-shot, such as a
// wake-up that comes due while the run that scheduled it still holds the session) would never fire if
// it were skipped: its claim is given back with next_run_at busyRetry from now, so it stays pending,
// in the database where every scheduler sees it, and fires once the session is free.
func (s *Scheduler) overlap(ctx context.Context, claim session.ScheduleClaim, t Task, started time.Time) {
	if t.NextRunAt != nil {
		s.record(ctx, claim, t, session.ScheduleStatusSkippedOverlap, t.LastRef, "", started)
		return
	}
	retry := s.now().Add(busyRetry)
	s.revert(ctx, claim, t.ID, &retry)
}

func (s *Scheduler) revert(ctx context.Context, claim session.ScheduleClaim, id string, retry *time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settlementTimeout)
	defer cancel()
	if _, err := s.store.RevertScheduleClaim(ctx, claim, retry); err != nil {
		s.log.Warn("schedule: restoring a claim failed; outcome remains unconfirmed", "schedule_id", id, "error", err)
	}
}

func payloadProblem(t Task) error {
	switch t.Kind {
	case KindShell:
		if t.Shell == nil {
			return invalidf("stored shell payload is unreadable")
		}
	case KindAgent:
		if t.Agent == nil {
			return invalidf("stored agent payload is unreadable")
		}
	default:
		return invalidf("stored kind %q is unknown", t.Kind)
	}
	return nil
}

// record writes the outcome of a firing, logs it with its correlation fields and notifies the host. A
// task that vanished meanwhile is not an error: a deleted session takes its tasks with it.
func (s *Scheduler) record(ctx context.Context, claim session.ScheduleClaim, t Task, status, ref, errText string, elapsed time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settlementTimeout)
	defer cancel()
	ok, err := s.store.RecordScheduleResult(ctx, claim, status, ref, errText)
	if err != nil {
		s.log.Warn("schedule: recording a firing failed", "schedule_id", t.ID, "ref", ref, "error", err)
	}
	if !ok || err != nil {
		return
	}
	t.LastStatus, t.LastRef, t.LastError = status, ref, errText
	s.logFiring(t, status, ref, errText, time.Since(elapsed))
	s.emit("fired", t)
}

// logFiring writes one record per firing with the correlation fields a trace reads (ADR-0019 §5):
// which schedule, which session, what kind, how it ended and how long it took.
func (s *Scheduler) logFiring(t Task, status, ref, errText string, elapsed time.Duration) {
	attrs := []any{
		"schedule_id", t.ID, "kind", string(t.Kind), "status", status,
		"duration_ms", elapsed.Milliseconds(),
	}
	if t.SessionID != "" {
		attrs = append(attrs, "session_id", t.SessionID)
	}
	if ref != "" {
		attrs = append(attrs, "ref", ref)
	}
	switch status {
	case session.ScheduleStatusFailed:
		attrs = append(attrs, "error_code", "schedule_failed", "error", errText)
		s.log.Warn("schedule: firing failed", attrs...)
	case session.ScheduleStatusOutcomeUnknown:
		s.log.Warn("schedule: action admission could not be confirmed", attrs...)
	case session.ScheduleStatusSkippedOverlap:
		s.log.Info("schedule: firing skipped, the previous one is still active", attrs...)
	default:
		s.log.Info("schedule: fired", attrs...)
	}
}

func (s *Scheduler) emit(event string, t Task) {
	if s.notify != nil {
		s.notify(event, t)
	}
}

// nextDelay uses the same eligibility as tick. A due agent without a runner
// must neither force minSleep nor hide an upcoming shell timer.
func (s *Scheduler) nextDelay(ctx context.Context) time.Duration {
	now := s.now()
	delay := maxSleep
	if earliest, err := s.store.EarliestScheduleDue(ctx, s.actions.AgentReady()); err != nil {
		if ctx.Err() == nil {
			s.log.Warn("schedule: reading the next due time failed", "error", err)
		}
	} else if earliest != nil {
		if wait := earliest.Sub(now); wait < delay {
			delay = wait
		}
	}
	if delay < minSleep {
		// A row that is still due after a tick means its claim was lost (another process advanced it)
		// or its write is about to land: sleeping a moment re-reads the row instead of spinning.
		delay = minSleep
	}
	return delay
}

// Create validates a spec, stores it and re-arms the scheduler.
func (s *Scheduler) Create(ctx context.Context, spec Spec) (Task, error) {
	now := s.now()
	id, err := newID()
	if err != nil {
		return Task{}, err
	}
	t := Task{
		ID:           id,
		Name:         spec.Name,
		Kind:         spec.Kind,
		SessionID:    spec.SessionID,
		Shell:        spec.Shell,
		Agent:        spec.Agent,
		Trigger:      spec.Trigger.normalized(),
		MissedPolicy: spec.MissedPolicy,
		Enabled:      true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if spec.Enabled != nil {
		t.Enabled = *spec.Enabled
	}
	if t.MissedPolicy == "" {
		t.MissedPolicy = MissedSkip
	}
	if t.Kind == KindAgent && t.Agent != nil && t.Agent.Policy == "" {
		agent := *t.Agent
		agent.Policy = PolicyReadOnly
		t.Agent = &agent
	}
	if t.Trigger.Kind == TriggerOnce && !t.Trigger.At.IsZero() && t.Trigger.At.Before(now.Add(-oncePastTolerance)) {
		return Task{}, invalidf("a once task's time must be in the future")
	}
	if err := validate(t, s.minInterval); err != nil {
		return Task{}, err
	}
	if t.Enabled {
		if t.NextRunAt, err = firstRunAt(t, now); err != nil {
			return Task{}, err
		}
	}
	row, err := toRow(t)
	if err != nil {
		return Task{}, err
	}
	if err := s.store.CreateSchedule(ctx, row); err != nil {
		return Task{}, err
	}
	s.Wake()
	return t, nil
}

// firstRunAt is when a task that starts now first fires: its time for a once task (even a past one,
// which then fires at the next tick), one interval from now for an interval task, and the next match
// for a cron task.
func firstRunAt(t Task, now time.Time) (*time.Time, error) {
	if t.Trigger.Kind == TriggerOnce {
		at := t.Trigger.At.UTC()
		return &at, nil
	}
	return nextSlot(Task{Trigger: t.Trigger}, now)
}

// Update applies a patch and stores the result. Enabling a disabled task, or changing its trigger,
// recomputes next_run_at from the current time; disabling clears it. If a concurrent claim or edit
// invalidates the snapshot, the patch is applied again to the current row.
func (s *Scheduler) Update(ctx context.Context, id string, patch Patch) (Task, error) {
	for range maxUpdateAttempts {
		row, err := s.store.GetSchedule(ctx, id)
		if err != nil {
			return Task{}, err
		}
		t, err := applyPatch(fromRow(row), patch, s.now(), s.minInterval)
		if err != nil {
			return Task{}, err
		}
		next, err := toRow(t)
		if err != nil {
			return Task{}, err
		}
		updated, err := s.store.UpdateSchedule(ctx, next, row)
		if err != nil {
			return Task{}, err
		}
		if updated {
			s.Wake()
			return t, nil
		}
	}
	return Task{}, fmt.Errorf("schedule %s kept changing while it was updated; try again", id)
}

// applyPatch is t with patch applied at now, validated.
func applyPatch(t Task, patch Patch, now time.Time, minInterval time.Duration) (Task, error) {
	recompute := false
	if patch.Name != nil {
		t.Name = *patch.Name
	}
	if patch.MissedPolicy != nil {
		t.MissedPolicy = *patch.MissedPolicy
	}
	if patch.Trigger != nil {
		t.Trigger = patch.Trigger.normalized()
		recompute = true
	}
	switch t.Kind {
	case KindShell:
		if patch.Agent != nil {
			return Task{}, invalidf("a %s task carries no agent payload", KindShell)
		}
		if patch.Shell != nil {
			t.Shell = patch.Shell
		}
	case KindAgent:
		if patch.Shell != nil {
			return Task{}, invalidf("an %s task carries no shell payload", KindAgent)
		}
		if patch.Agent != nil {
			// The patch's payload replaces the task's whole, its tool filters included.
			agent := *patch.Agent
			if agent.Policy == "" {
				agent.Policy = PolicyReadOnly
			}
			t.Agent = &agent
		}
	}
	if patch.Enabled != nil && *patch.Enabled != t.Enabled {
		t.Enabled = *patch.Enabled
		recompute = true
	}
	if recompute {
		t.NextRunAt = nil
		if t.Enabled {
			var err error
			if t.NextRunAt, err = firstRunAt(t, now); err != nil {
				return Task{}, err
			}
		}
	}
	t.UpdatedAt = now
	if err := validate(t, minInterval); err != nil {
		return Task{}, err
	}
	return t, nil
}

// Delete removes a task and re-arms the scheduler.
func (s *Scheduler) Delete(ctx context.Context, id string) error {
	if err := s.store.DeleteSchedule(ctx, id); err != nil {
		return err
	}
	s.Wake()
	return nil
}

// Get returns one task.
func (s *Scheduler) Get(ctx context.Context, id string) (Task, error) {
	row, err := s.store.GetSchedule(ctx, id)
	if err != nil {
		return Task{}, err
	}
	return fromRow(row), nil
}

// List returns every task, oldest first.
func (s *Scheduler) List(ctx context.Context) ([]Task, error) {
	rows, err := s.store.ListSchedules(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Task, 0, len(rows))
	for _, row := range rows {
		out = append(out, fromRow(row))
	}
	return out, nil
}

// ObserveRef records the terminal status of the job or run a firing started (completed, failed,
// timed_out, cancelled). An observation of a ref the task no longer points at is dropped: a later
// firing's status is never overwritten by an earlier one's.
func (s *Scheduler) ObserveRef(ctx context.Context, scheduleID, ref, status string) error {
	if status == "" {
		return invalidf("status is required")
	}
	_, err := s.store.RecordScheduleObserved(ctx, scheduleID, ref, status)
	return err
}
