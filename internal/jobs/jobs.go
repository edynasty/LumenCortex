// Package jobs runs the background commands of ADR-0019 §3: a durable queue in the session database, a
// fixed worker pool per process, bounded output on disk, and a recovery rule that never re-runs a
// command whose owner died while it ran.
//
// The jobs table is the queue's source of truth. Every state change is one UPDATE guarded by the state
// it leaves, so two writers (two workers, two Engines on one database) never both move a job, and a
// restart finds every job where its last committed transition left it.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/resource"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
)

// Job is one row of the jobs table; the manager's API speaks it directly.
type Job = session.Job

// MaxActivePerRun bounds the queued and running jobs of one run (ADR-0019 §3).
const MaxActivePerRun = 8

// MaxCommandBytes bounds a job's command, matching the jobs table's CHECK.
const MaxCommandBytes = 65536

// killGrace is the time a job that reached its timeout gets between SIGTERM and SIGKILL.
const killGrace = 2 * time.Second

// retentionInterval is how often an open manager sweeps finished jobs.
const retentionInterval = time.Hour

// flushEvery bounds how much of the tail buffer is written to disk between flushes: the head is
// flushed on every write, so a reader sees a job's first output at once.
const flushEvery = 64 << 10

// The kinds of stop a running job can be asked for. The kind decides the signal and the final state.
const (
	stopCancel = "cancel"
	stopTimed  = "timeout"
	stopClosed = "closed"
	stopLease  = "lease"
)

// Errors the manager returns. ErrQueueFull and ErrRunJobLimit come from the store's transactional
// check; ErrClosed reports that the manager no longer accepts or starts work.
var (
	ErrQueueFull         = session.ErrJobQueueFull
	ErrRunJobLimit       = session.ErrJobRunLimit
	ErrScheduleJobActive = session.ErrJobScheduleActive
	ErrClosed            = errors.New("job manager is closed")
)

// Store is the part of the session store the manager uses. The SQL stays in internal/session.
type Store interface {
	InsertJob(ctx context.Context, job session.Job, maxQueued, maxRunActive int) error
	GetJob(ctx context.Context, id string) (session.Job, error)
	ListJobs(ctx context.Context, filter session.JobFilter) ([]session.Job, error)
	QueuedJob(ctx context.Context, runnerID string) (session.Job, error)
	UpdateJob(ctx context.Context, id, from string, change session.JobChange) (bool, error)
	ActiveJobsForRun(ctx context.Context, runID string) ([]session.Job, error)
	JobRunners(ctx context.Context) ([]session.JobRunner, error)
	CancelOrphanedQueuedJobs(ctx context.Context, runnerID string, at time.Time) (int64, error)
	RequestJobCancel(ctx context.Context, id, reason string) (bool, error)
	DeleteFinishedJobsBefore(ctx context.Context, cutoff time.Time) ([]string, error)
}

// Options configures a Manager. Limits is read at Start, on every submission and on every sweep, so a
// saved configuration change applies to the next job without reopening the Engine. A nil Logger
// discards. Notify runs after every committed transition, on the goroutine that made it, and must not
// block.
type Options struct {
	Store    Store
	StateDir string
	Limits   func() config.Execution
	Logger   *slog.Logger
	Notify   func(Job)
	Now      func() time.Time
	// Swept, when set, is called by every Sweep with its cutoff, so other command output kept beside the
	// jobs' ages with it.
	Swept func(ctx context.Context, cutoff time.Time) error
	// These callbacks run outside manager locks and must respect cancellation.
	// Watchdog can renew a progressing lease. All other answers escalate.
	Watchdog func(context.Context, LeaseSnapshot) string
	// LeaseExpiring receives metadata only, once on entry to a grace period.
	// Check current at publication, after waiting for other writers.
	LeaseExpiring func(snapshot LeaseSnapshot, current func() bool)
	// LockIdleOwner returns a release function only when it can exclude new
	// runs until reclamation commits. A missing callback or nil result defers it.
	LockIdleOwner func(context.Context, string) func()
}

// Spec is one submission. Source defaults to host; SessionID may be empty for a host job.
// A zero timeout leases an agent job and leaves other sources unbounded.
type Spec struct {
	Command    string
	Workspace  string
	SessionID  string
	RunID      string
	ToolCallID string
	ScheduleID string
	Source     string
	Timeout    time.Duration
	// WatchdogAllowed is an in-process grant, never inferred from a stored job.
	WatchdogAllowed bool
}

// Filter selects jobs for List.
type Filter = session.JobFilter

// Manager is the process's job runner: one worker pool, the jobs it is running, and the recovery and
// retention passes of the queue it shares with every other process on the database.
type Manager struct {
	store    Store
	stateDir string
	limits   func() config.Execution
	logger   *slog.Logger
	notify   func(Job)
	now      func() time.Time
	swept    func(context.Context, time.Time) error

	watchdog      func(context.Context, LeaseSnapshot) string
	leaseExpiring func(LeaseSnapshot, func() bool)
	lockIdleOwner func(context.Context, string) func()
	leaseGrace    time.Duration
	pending       map[string]*agentAdmission

	runnerID  string
	runnerPID int

	claimMu      sync.Mutex // serializes only dequeue, not execution or cancellation
	mu           sync.Mutex
	closed       bool
	started      bool
	active       map[string]*runningJob
	cancelClaims context.CancelFunc
	claimErr     error
	uncertainID  string
	finishErrors map[string]error
	// beforeAdmission is an instance-only seam for deterministic tests: it runs after a job is registered and
	// before its start admission. Nil in production.
	beforeAdmission func(jobID string)
	start           func(string, string, io.Writer, io.Writer, config.Execution) (*execCommand, error)
	watchers        map[uint64]*watcher
	nextWatcher     uint64
	queue           chan struct{}
	stop            chan struct{}
	wg              sync.WaitGroup
	admissions      sync.WaitGroup
	closeOnce       sync.Once
	closeErr        error
	cleanupErr      error
}

type watcher struct {
	ids map[string]bool
	ch  chan struct{}
}

// stopReason is why a running job was asked to end: the kind decides the signal and the final state,
// the message is recorded on the row.
type stopReason struct {
	kind      string
	message   string
	afterExit bool // the owned command had already exited before this stop
}

type runningJob struct {
	settled   chan struct{}
	jobID     string
	output    *jobOutput
	cmd       *execCommand
	stop      *stopReason
	timeout   *time.Timer
	killTimer *time.Timer
	lease     *jobLease
	done      bool
	// startMu serialises the start of the command with terminate: a stop waits until the handle is
	// published, so it is either seen before the start or stops the started command.
	startMu sync.Mutex
}

// New returns a manager that has not started any work yet: call Start to recover the queue and open
// the workers.
func New(opts Options) (*Manager, error) {
	if opts.Store == nil {
		return nil, errors.New("jobs: a store is required")
	}
	if opts.StateDir == "" {
		return nil, errors.New("jobs: a state directory is required")
	}
	limits := opts.Limits
	if limits == nil {
		limits = func() config.Execution { return (&config.Execution{}).Limits() }
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	notify := opts.Notify
	if notify == nil {
		notify = func(Job) {}
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	runnerID, err := newRunnerID()
	if err != nil {
		return nil, err
	}
	return &Manager{
		store:         opts.Store,
		stateDir:      opts.StateDir,
		limits:        limits,
		logger:        logger,
		notify:        notify,
		now:           now,
		swept:         opts.Swept,
		watchdog:      opts.Watchdog,
		leaseExpiring: opts.LeaseExpiring,
		lockIdleOwner: opts.LockIdleOwner,
		leaseGrace:    120 * time.Second,
		pending:       make(map[string]*agentAdmission),
		start:         startCommand,
		runnerID:      runnerID,
		runnerPID:     os.Getpid(),
		active:        map[string]*runningJob{},
		watchers:      map[uint64]*watcher{},
		stop:          make(chan struct{}),
	}, nil
}

// Logger is the manager's diagnostics logger; it discards records when the host passed none.
func (m *Manager) Logger() *slog.Logger { return m.logger }

// RunnerID is this manager's identity in the jobs table.
func (m *Manager) RunnerID() string { return m.runnerID }

// Start recovers the queue and opens the worker pool. Recovery cancels the queued jobs of runners whose
// process is gone and records their running jobs as outcome_unknown: such a job may have had effects,
// so it is never run again. The pool size is execution.maxConcurrentJobs as it is now; a later change
// applies to the next Start, that is the next Engine open.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	if m.started {
		m.mu.Unlock()
		return nil
	}
	m.started = true
	m.admissions.Add(1)
	defer m.admissions.Done()
	workers := m.limits().MaxConcurrentJobs
	if workers < 1 {
		workers = 1
	}
	m.queue = make(chan struct{}, workers)
	// Start's caller only owns startup. BeginDrain cancels dequeues, never a
	// running command's reaping or terminal write.
	claimCtx, cancel := context.WithCancel(context.Background())
	m.cancelClaims = cancel
	m.mu.Unlock()

	if err := m.recover(ctx); err != nil {
		cancel()
		return err
	}
	if err := m.Sweep(ctx); err != nil {
		m.logger.Warn("job retention sweep failed", "error", err)
	}
	for range workers {
		m.wg.Add(1)
		go m.worker(claimCtx)
	}
	m.signal(workers)
	m.wg.Add(1)
	go m.retentionLoop()
	return nil
}

// recover settles the jobs of dead owners. A runner is dead when its process is gone; this manager's own
// runner id is always live. A running job is outcome_unknown and is never run again. A job started under
// the crash guard (every Unix job since this change) has had its command group killed with its owner; a
// job recorded before the guard is not checked here (ADR-0019 documents the legacy residue). A queued
// job never started: it is cancelled under its runner and no manager runs its command.
func (m *Manager) recover(ctx context.Context) error {
	runners, err := m.store.JobRunners(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	for _, runner := range runners {
		if runner.ID == m.runnerID || processAlive(runner.PID) {
			continue
		}
		running, err := m.store.ListJobs(ctx, session.JobFilter{
			RunnerID: runner.ID, States: []string{session.JobRunning}, AllActive: true,
		})
		if err != nil {
			return err
		}
		for _, job := range running {
			if _, err := m.settleDeadJob(ctx, job, now); err != nil {
				return err
			}
		}
		if _, err := m.store.CancelOrphanedQueuedJobs(ctx, runner.ID, now); err != nil {
			return err
		}
	}
	return nil
}

// settleDeadJob records a running job whose owner is confirmed dead as outcome_unknown. The change is
// guarded by the owner's runner id, so a job that already moved on is left as it is.
func (m *Manager) settleDeadJob(ctx context.Context, job Job, now time.Time) (bool, error) {
	reason := "the process that ran this job exited before recording how it ended"
	moved, err := m.store.UpdateJob(ctx, job.ID, session.JobRunning, session.JobChange{
		State: session.JobOutcomeUnknown, Error: &reason, FinishedAt: &now, ExpectedRunnerID: job.RunnerID,
	})
	if moved && err == nil {
		m.emit(job.ID)
	}
	return moved, err
}

// Submit validates and commits a queued job. The row is committed before any worker can see it, so a
// crash after Submit never loses the job. The queue limit is global (execution.maxQueuedJobs) and the
// run's active limit is MaxActivePerRun; both are counted in the insert's transaction.
func (m *Manager) Submit(ctx context.Context, spec Spec) (Job, error) {
	return m.submit(ctx, spec, nil)
}

// Promote registers a running foreground command directly; no queued row can
// ever cause a worker (or another Engine) to execute it a second time.
func (m *Manager) Promote(ctx context.Context, spec Spec, p *shell.Foreground) (Job, error) {
	return m.submit(ctx, spec, p)
}

func (m *Manager) submit(ctx context.Context, spec Spec, p *shell.Foreground) (Job, error) {
	if err := validate(spec); err != nil {
		return Job{}, err
	}
	limits := m.limits()
	source := spec.Source
	if source == "" {
		source = session.JobSourceHost
	}
	id, err := newJobID()
	if err != nil {
		return Job{}, err
	}
	job := Job{
		ID:         id,
		Kind:       "shell",
		Source:     source,
		SessionID:  spec.SessionID,
		RunID:      spec.RunID,
		ToolCallID: spec.ToolCallID,
		ScheduleID: spec.ScheduleID,
		Workspace:  spec.Workspace,
		Command:    spec.Command,
		Timeout:    spec.Timeout,
		State:      session.JobQueued,
		RunnerID:   m.runnerID,
		RunnerPID:  m.runnerPID,
		CreatedAt:  m.now(),
	}
	var admission agentAdmission
	if source == session.JobSourceAgent {
		admission, err = prepareAgentJob(ctx, &job, p, spec.WatchdogAllowed)
		if err != nil {
			return Job{}, err
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Job{}, ErrClosed
	}
	m.admissions.Add(1)
	if p == nil && (admission.allowed || !admission.deadline.IsZero()) {
		// A worker can see the row as soon as InsertJob commits.
		m.pending[id] = &admission
	}
	m.mu.Unlock()
	defer m.admissions.Done()
	if p != nil {
		return m.promote(ctx, job, p, limits, admission.allowed)
	}
	err = m.store.InsertJob(ctx, job, limits.MaxQueuedJobs, MaxActivePerRun)
	if err != nil {
		m.takeAdmission(id)
		return Job{}, err
	}
	m.armDeadline(id)
	m.emit(id)
	m.signal(1)
	return job, nil
}

func validate(spec Spec) error {
	if spec.Command == "" {
		return errors.New("job command is required")
	}
	if len(spec.Command) > MaxCommandBytes {
		return fmt.Errorf("job command is longer than %d bytes", MaxCommandBytes)
	}
	if spec.Workspace == "" {
		return errors.New("job workspace is required")
	}
	info, err := os.Stat(spec.Workspace)
	if err != nil {
		return fmt.Errorf("job workspace: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("job workspace %s is not a directory", spec.Workspace)
	}
	switch spec.Source {
	case "", session.JobSourceAgent, session.JobSourceHost, session.JobSourceSchedule:
	default:
		return fmt.Errorf("unknown job source %q", spec.Source)
	}
	if spec.Timeout < 0 {
		return errors.New("job timeout must not be negative")
	}
	return nil
}

// Get reads one job.
func (m *Manager) Get(ctx context.Context, id string) (Job, error) { return m.store.GetJob(ctx, id) }

// List reads jobs newest first.
func (m *Manager) List(ctx context.Context, filter Filter) ([]Job, error) {
	return m.store.ListJobs(ctx, filter)
}

// ActiveForRun reads a run's queued and running jobs, newest first.
func (m *Manager) ActiveForRun(ctx context.Context, runID string) ([]Job, error) {
	active, err := m.store.ActiveJobsForRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, job := range active {
		if err := m.progressError(job); err != nil {
			return nil, err
		}
	}
	return active, nil
}

// A stale active row must not turn a failed store write into an endless
// wait. Only the affected owner and state are suspect: external settlement
// or transfer takes precedence, and cleanup still inventories the raw rows.
func (m *Manager) progressError(job Job) error {
	if job.RunnerID != m.runnerID || session.JobTerminal(job.State) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimErr != nil && (job.State == session.JobQueued || job.ID == m.uncertainID) {
		return fmt.Errorf("job %s: claim storage failure: %w", job.ID, m.claimErr)
	}
	return m.finishErrors[job.ID]
}

// Output reads a job's bounded stdout and stderr: the head and the tail of each stream, the byte total
// the command produced, and whether anything was cut. It reads a running job's output as it stands, so
// a long command's progress is visible before it ends. maxBytes bounds each stream's head and tail
// together.
func (m *Manager) Output(ctx context.Context, id string, maxBytes int) (Output, error) {
	job, err := m.store.GetJob(ctx, id)
	if err != nil {
		return Output{}, err
	}
	if maxBytes <= 0 {
		maxBytes = 64 << 10
	}
	out := Output{Job: job}
	m.mu.Lock()
	active := m.active[id]
	m.mu.Unlock()
	if active != nil {
		out.Stdout, out.Stderr = active.output.Read(maxBytes)
		return out, nil
	}
	// The worker commits final counts before removing its live buffers. If it
	// finished between GetJob and the lookup, never read the retained files
	// using the old running row's zero counts (or acknowledge missing output).
	if !session.JobTerminal(job.State) {
		job, err = m.store.GetJob(ctx, id)
		if err != nil {
			return Output{}, err
		}
		out.Job = job
	}
	dir := m.jobDir(id)
	out.Stdout, err = readStream(dir, "stdout", maxBytes, job.StdoutBytes, job.OutputTruncated)
	if err != nil {
		return Output{}, err
	}
	out.Stderr, err = readStream(dir, "stderr", maxBytes, job.StderrBytes, job.OutputTruncated)
	if err != nil {
		return Output{}, err
	}
	return out, nil
}

// Cancel ends a job. A queued job becomes cancelled at once; a running job's process group is killed
// and the job ends cancelled; a terminal job is returned unchanged.
func (m *Manager) Cancel(ctx context.Context, id string) (Job, error) {
	return m.CancelGuarded(ctx, id, nil)
}

// CancelGuarded runs the queued CAS or running stop request under the admission guard.
func (m *Manager) CancelGuarded(ctx context.Context, id string, guard func(context.Context, func() error) error) (Job, error) {
	commit := func(effect func() error) error {
		if guard != nil {
			return guard(ctx, effect)
		}
		return effect()
	}
	job, err := m.store.GetJob(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if session.JobTerminal(job.State) {
		return job, m.waitLocalCleanup(ctx, job, time.Now().Add(10*time.Second))
	}
	if job.State == session.JobQueued {
		now := m.now()
		reason := "cancelled"
		var moved bool
		err := commit(func() error {
			var err error
			moved, err = m.store.UpdateJob(ctx, id, session.JobQueued, session.JobChange{State: session.JobCancelled, Error: &reason, FinishedAt: &now})
			return err
		})
		if err != nil {
			return Job{}, err
		}
		if moved {
			m.emit(id)
			return m.store.GetJob(ctx, id)
		}
		// A worker may have claimed the queued row after our read. Cancel its running
		// state instead of treating the lost compare-and-set as a completed cancel.
		job, err = m.store.GetJob(ctx, id)
		if err != nil {
			return Job{}, err
		}
		if session.JobTerminal(job.State) {
			return job, m.waitLocalCleanup(ctx, job, time.Now().Add(10*time.Second))
		}
	}
	if err := commit(func() error {
		_, err := m.cancelRunning(ctx, job, stopReason{kind: stopCancel, message: "cancelled"})
		return err
	}); err != nil {
		return Job{}, err
	}
	// The worker that owns a running job records its final state; wait for it to land. A job whose owner
	// does not act within the bound is reported as such, not as cancelled.
	return m.waitStopped(ctx, id, time.Now().Add(10*time.Second))
}

// waitStopped waits until the job is terminal or deadline passes. A deadline that passes first is an error
// wrapping context.DeadlineExceeded: the owner did not act on the request in time. When the shared deadline
// has already passed on a live context, one bounded non-blocking durable check still observes an already-ended
// job or reconciles a confirmed dead foreign owner without passing timeout <= 0 into wait.
func (m *Manager) waitStopped(ctx context.Context, id string, deadline time.Time) (Job, error) {
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	if remaining := time.Until(deadline); remaining > 0 {
		job, ended, err := m.wait(ctx, []string{id}, remaining, waitForStop)
		if err != nil {
			return Job{}, err
		}
		if ended {
			return job, m.waitLocalCleanup(ctx, job, deadline)
		}
	}
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	job, err := m.readOrReconcileJob(ctx, id, true)
	if err != nil {
		return Job{}, err
	}
	if !session.JobTerminal(job.State) {
		return Job{}, fmt.Errorf("job %s has not stopped: %w", id, context.DeadlineExceeded)
	}
	return job, m.waitLocalCleanup(ctx, job, deadline)
}

func (m *Manager) readOrReconcileJob(ctx context.Context, id string, reconcile bool) (Job, error) {
	job, err := m.store.GetJob(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if err := m.progressError(job); err != nil {
		return Job{}, err
	}
	if reconcile && job.State == session.JobRunning && job.RunnerID != "" && job.RunnerID != m.runnerID && job.RunnerPID > 0 && !processAlive(job.RunnerPID) {
		if _, err := m.settleDeadJob(ctx, job, m.now()); err != nil {
			return Job{}, err
		}
		job, err = m.store.GetJob(ctx, id)
		if err != nil {
			return Job{}, err
		}
	}
	return job, nil
}

// A legacy peer can write a terminal state while our process is still alive.
// A normal Wait reports durable state; local cleanup callers also join the worker.
func (m *Manager) waitLocalCleanup(ctx context.Context, job Job, deadline time.Time) error {
	m.mu.Lock()
	rj := m.active[job.ID]
	m.mu.Unlock()
	if rj == nil {
		return nil
	}
	select {
	case <-rj.settled:
		return nil
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return fmt.Errorf("job %s still cleaning up: %w", job.ID, context.DeadlineExceeded)
	}
	t := time.NewTimer(remaining)
	defer t.Stop()
	select {
	case <-rj.settled:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		select {
		case <-rj.settled:
			return nil
		default:
		}
		return fmt.Errorf("job %s still cleaning up: %w", job.ID, context.DeadlineExceeded)
	}
}

// CancelRun cancels every queued and running job of a run, with reason recorded on the cancelled jobs,
// and reports how many it moved. A run that ends any other way than completion calls it, so no job
// outlives the run that wanted it unobserved.
func (m *Manager) CancelRun(ctx context.Context, runID, reason string) (int, error) {
	if runID == "" {
		return 0, nil
	}
	active, err := m.store.ActiveJobsForRun(ctx, runID)
	if err != nil {
		return 0, err
	}
	return m.cancelJobs(ctx, active, reason)
}

// CancelSession cancels every queued and running job of a session, as session deletion does.
func (m *Manager) CancelSession(ctx context.Context, sessionID string) (int, error) {
	if sessionID == "" {
		return 0, nil
	}
	active, err := m.store.ListJobs(ctx, session.JobFilter{
		SessionID: sessionID, States: session.JobActiveStates, AllActive: true,
	})
	if err != nil {
		return 0, err
	}
	return m.cancelJobs(ctx, active, "session deleted")
}

func (m *Manager) cancelJobs(ctx context.Context, active []Job, reason string) (int, error) {
	moved := 0
	var errs []error
	type stopWait struct {
		id        string
		requested bool
	}
	var stopping []stopWait
	for _, job := range active {
		if session.JobTerminal(job.State) {
			continue
		}
		if job.State == session.JobQueued {
			now := m.now()
			ok, err := m.store.UpdateJob(ctx, job.ID, session.JobQueued, session.JobChange{
				State: session.JobCancelled, Error: &reason, FinishedAt: &now,
			})
			if err != nil {
				errs = append(errs, fmt.Errorf("job %s: %w", job.ID, err))
				continue
			}
			if ok {
				moved++
				m.emit(job.ID)
				continue
			}
			fresh, err := m.store.GetJob(ctx, job.ID)
			if err != nil {
				errs = append(errs, fmt.Errorf("job %s: %w", job.ID, err))
				continue
			}
			job = fresh
		}
		requested, err := m.cancelRunning(ctx, job, stopReason{kind: stopCancel, message: reason})
		if err != nil {
			errs = append(errs, fmt.Errorf("job %s: %w", job.ID, err))
			if !requested {
				continue
			}
		}
		// Every attempted job is waited for, requested or not, so its outcome is inspected.
		stopping = append(stopping, stopWait{id: job.ID, requested: requested})
	}
	// Each job is waited for concurrently under one shared bound; one job's failure or timeout cannot skip
	// the others. A job counts as moved only when it is confirmed cancelled after this request.
	type result struct {
		n   int
		err error
	}
	results := make(chan result, len(stopping))
	deadline := time.Now().Add(10 * time.Second)
	for _, w := range stopping {
		go func(w stopWait) {
			row, err := m.waitStopped(ctx, w.id, deadline)
			switch {
			case err != nil:
				results <- result{err: fmt.Errorf("job %s: %w", w.id, err)}
			case unconfirmedStop(row):
				results <- result{err: fmt.Errorf("job %s %s: %s", w.id, row.State, row.Error)}
			case row.State == session.JobCancelled && w.requested:
				results <- result{n: 1}
			default:
				results <- result{}
			}
		}(w)
	}
	for range stopping {
		r := <-results
		moved += r.n
		if r.err != nil {
			errs = append(errs, r.err)
		}
	}
	return moved, errors.Join(errs...)
}

// Wait blocks until one of the named jobs is terminal, the timeout passes or ctx ends. It reports the
// job that ended and whether one did; a timeout is not an error. Jobs this manager runs wake it through
// their own committed transitions; all rows are also polled for external transitions. An empty id list
// waits for nothing.
func (m *Manager) Wait(ctx context.Context, ids []string, timeout time.Duration) (Job, bool, error) {
	return m.wait(ctx, ids, timeout, waitForTerminal)
}

// WaitForDecision also wakes an agent for a watched lease in grace. The bool
// means terminal; a running job with false needs attention, zero means timeout.
func (m *Manager) WaitForDecision(ctx context.Context, ids []string, timeout time.Duration) (Job, bool, error) {
	return m.wait(ctx, ids, timeout, waitForDecision)
}

type waitMode int

const (
	waitForTerminal waitMode = iota
	waitForDecision
	waitForStop // settle confirmed dead foreign owners before reporting a stop
)

func (m *Manager) wait(ctx context.Context, ids []string, timeout time.Duration, mode waitMode) (Job, bool, error) {
	if len(ids) == 0 {
		return Job{}, false, nil
	}
	w, unwatch := m.watch(ids)
	defer unwatch()
	var deadline <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		deadline = timer.C
	}
	// Every watched job is re-read on a ticker: a terminal row written by another writer is observed even
	// when no local transition wakes this waiter.
	ticker := time.NewTicker(cancelPollInterval)
	defer ticker.Stop()
	for {
		var attention Job
		for _, id := range ids {
			job, err := m.readOrReconcileJob(ctx, id, mode == waitForStop)
			if err != nil {
				return Job{}, false, err
			}
			if session.JobTerminal(job.State) {
				return job, true, nil
			}
			if mode == waitForDecision && attention.ID == "" && job.State == session.JobRunning && !job.CancelRequested && job.RunnerID == m.runnerID {
				m.mu.Lock()
				rj := m.active[id]
				if m.leasedLocked(rj) && rj.lease.meta.Escalated {
					attention = job
				}
				m.mu.Unlock()
			}
		}
		if attention.ID != "" {
			return attention, false, ctx.Err()
		}
		select {
		case <-ctx.Done():
			return Job{}, false, ctx.Err()
		case <-m.stop:
			return Job{}, false, ErrClosed
		case <-deadline:
			return Job{}, false, nil
		case <-w.ch:
		case <-ticker.C:
		}
	}
}

// Sweep deletes the finished jobs that ended more than execution.jobRetentionDays ago, with their
// output, and removes the output of jobs whose row is gone (a purged session). Start runs it once and
// an open manager runs it hourly.
func (m *Manager) Sweep(ctx context.Context) error {
	limits := m.limits()
	retention := time.Duration(limits.JobRetentionDays) * 24 * time.Hour
	cutoff := m.now().Add(-retention)
	ids, err := m.store.DeleteFinishedJobsBefore(ctx, cutoff)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := os.RemoveAll(m.jobDir(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	err = m.RemoveOrphanOutput(ctx)
	if m.swept != nil {
		err = errors.Join(err, m.swept(ctx, cutoff))
	}
	return err
}

// RemoveOrphanOutput removes the output directories of jobs whose row is gone (a purged session).
// Sweep runs it on every pass, and session deletion as soon as its rows are purged, so a deleted
// session's command output does not wait for the next sweep.
func (m *Manager) RemoveOrphanOutput(ctx context.Context) error {
	entries, err := os.ReadDir(filepath.Join(m.stateDir, "jobs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := m.store.GetJob(ctx, entry.Name()); !errors.Is(err, session.ErrNotFound) {
			continue
		}
		if err := os.RemoveAll(m.jobDir(entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// OutputDirs lists the output directories on disk of the jobs of the named sessions: the copies of
// their command output that deleting the sessions removes besides the rows.
func (m *Manager) OutputDirs(ctx context.Context, sessionIDs []string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(m.stateDir, "jobs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		job, err := m.store.GetJob(ctx, entry.Name())
		if errors.Is(err, session.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if slices.Contains(sessionIDs, job.SessionID) {
			dirs = append(dirs, m.jobDir(job.ID))
		}
	}
	return dirs, nil
}

// Close stops accepting work, cancels the jobs this manager runs and the ones it still had queued
// (which would otherwise wait for a process that is going away), waits for its workers and its sweep
// goroutine, and leaves no child process behind.
func (m *Manager) Close() error {
	m.closeOnce.Do(func() { m.closeErr = m.close() })
	return m.closeErr
}

// BeginDrain stops admission and dequeue, then asks running jobs to stop, TERM first on Unix.
// Close joins workers and settles remaining queued rows. A second call is a no-op.
func (m *Manager) BeginDrain() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	if m.cancelClaims != nil {
		m.cancelClaims()
	}
	active := make([]*runningJob, 0, len(m.active))
	for _, rj := range m.active {
		active = append(active, rj)
	}
	m.mu.Unlock()
	for _, rj := range active {
		m.terminate(rj, stopReason{kind: stopClosed, message: "engine closed"})
	}
}

func (m *Manager) close() error {
	m.BeginDrain()
	close(m.stop)
	m.admissions.Wait()
	m.mu.Lock()
	for id := range m.pending {
		m.takeAdmissionLocked(id)
	}
	m.mu.Unlock()
	var closeErr error
	if err := m.cancelQueued(context.Background(), "engine closed"); err != nil {
		closeErr = fmt.Errorf("cancel queued jobs on close: %w", err)
	}
	m.wg.Wait()
	activeRows, err := m.store.ListJobs(context.Background(), session.JobFilter{
		RunnerID: m.runnerID, States: session.JobActiveStates, AllActive: true,
	})
	for _, row := range activeRows {
		err = errors.Join(err, fmt.Errorf("job %s still %s after close", row.ID, row.State))
	}
	return errors.Join(closeErr, m.cleanupErr, err)
}

func (m *Manager) cancelQueued(ctx context.Context, reason string) error {
	queued, err := m.store.ListJobs(ctx, session.JobFilter{
		RunnerID: m.runnerID, States: []string{session.JobQueued}, AllActive: true,
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, job := range queued {
		now := m.now()
		moved, err := m.store.UpdateJob(ctx, job.ID, session.JobQueued, session.JobChange{
			State: session.JobCancelled, Error: &reason, FinishedAt: &now, ExpectedRunnerID: m.runnerID,
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("cancel queued job %s: %w", job.ID, err))
			continue
		}
		if moved {
			m.emit(job.ID)
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) retentionLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(retentionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			m.pruneAdmissions()
			if err := m.Sweep(context.Background()); err != nil {
				m.logger.Warn("job retention sweep failed", "error", err)
			}
		case <-m.stop:
			return
		}
	}
}

func (m *Manager) worker(ctx context.Context) {
	defer m.wg.Done()
	for ctx.Err() == nil {
		job := m.claim(ctx)
		if job.ID != "" {
			m.emit(job.ID)
			m.execute(context.Background(), job)
			continue
		}
		select {
		case <-m.queue:
		case <-ctx.Done():
			return
		}
	}
}

const storageAttempts = 5

func waitRetry(ctx context.Context, failures int) bool {
	delay := time.Second // slow queue probe after the bounded retry burst
	if failures < storageAttempts {
		delay = 20 * time.Millisecond << (failures - 1)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// Only an empty queue parks a worker until the next submission. One worker
// probes a sick queue at a time; a lost UPDATE acknowledgement is resolved
// before another local worker can claim the same row under our runner ID.
func (m *Manager) claim(ctx context.Context) Job {
	m.claimMu.Lock()
	defer m.claimMu.Unlock()
	var pending Job
	failures := 0
	for ctx.Err() == nil {
		job, err := m.tryClaim(ctx, &pending)
		if err == nil {
			if failures >= storageAttempts {
				m.mu.Lock()
				m.claimErr, m.uncertainID = nil, ""
				m.mu.Unlock()
			}
			return job
		}
		failures++
		if failures >= storageAttempts {
			m.mu.Lock()
			m.claimErr, m.uncertainID = err, pending.ID
			if failures == storageAttempts {
				m.wakeLocked("") // a failed queue read has no job ID
			}
			m.mu.Unlock()
			if failures == storageAttempts {
				m.logger.Warn("job queue unavailable", "error", err)
			}
		}
		if !waitRetry(ctx, failures) {
			break
		}
	}
	// Cancellation can race a committed claim. The queued sweep cannot see
	// it; return it to execute's closed-manager path, which never launches.
	if pending.ID != "" {
		checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		job, err := m.resolveClaim(checkCtx, pending)
		if err != nil {
			m.recordCleanupError(pending.ID, fmt.Errorf("resolve claim on drain: %w", err))
		}
		return job
	}
	return Job{}
}

func (m *Manager) resolveClaim(ctx context.Context, pending Job) (Job, error) {
	row, err := m.store.GetJob(ctx, pending.ID)
	if errors.Is(err, session.ErrNotFound) {
		return Job{}, nil
	}
	if err != nil {
		return Job{}, err
	}
	if row.State == session.JobRunning && row.RunnerID == m.runnerID && row.StartedAt.Equal(pending.StartedAt) {
		return row, nil
	}
	return Job{}, nil
}

func (m *Manager) tryClaim(ctx context.Context, pending *Job) (Job, error) {
	if pending.ID != "" {
		row, err := m.resolveClaim(ctx, *pending)
		if err != nil || row.ID != "" {
			return row, err
		}
		*pending = Job{}
	}
	for range 8 {
		if err := ctx.Err(); err != nil {
			return Job{}, err
		}
		job, err := m.store.QueuedJob(ctx, m.runnerID)
		if errors.Is(err, session.ErrNotFound) {
			return Job{}, nil
		}
		if err != nil {
			return Job{}, err
		}
		now := m.now()
		moved, err := m.store.UpdateJob(ctx, job.ID, session.JobQueued, session.JobChange{
			State: session.JobRunning, StartedAt: &now, ExpectedRunnerID: m.runnerID,
		})
		job.StartedAt = now
		if err != nil {
			*pending = job
			return Job{}, err
		}
		if moved {
			job.State = session.JobRunning
			return job, nil
		}
		// A cancellation won the CAS. Keep draining without a new signal.
	}
	return Job{}, errors.New("queued transition repeatedly lost")
}

// cancelPollInterval bounds how long a request recorded on a running row waits before its owner's worker
// acts on it.
const cancelPollInterval = 250 * time.Millisecond

// waitCommand waits for the command to exit. While it runs, the worker reads the job's row every
// cancelPollInterval and stops the command once a request is recorded there. The single goroutine that
// calls cmd.Wait is joined before waitCommand returns, so no background work outlives the call.
func (m *Manager) waitCommand(ctx context.Context, id string, rj *runningJob, cmd *execCommand) (error, error) {
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var leaseTick <-chan time.Time
	if rj.lease != nil {
		leaseTick = rj.lease.timer.C
	}
	ticker := time.NewTicker(cancelPollInterval)
	defer ticker.Stop()
	for {
		select {
		case err := <-waited:
			return err, nil
		case <-leaseTick:
			m.checkLease(rj)
		case <-ticker.C:
			row, err := m.store.GetJob(ctx, id)
			if err != nil || row.State != session.JobRunning || row.RunnerID != m.runnerID {
				// Loss of authority is a reason to stop our handle, not proof of cleanup.
				// finish's owner CAS protects an externally changed or deleted record.
				m.terminate(rj, stopReason{kind: stopCancel, message: "job no longer owned"})
				if err == nil && row.State == session.JobOutcomeUnknown {
					err = fmt.Errorf("external outcome unknown: %s", row.Error)
				}
				if errors.Is(err, session.ErrNotFound) {
					err = nil
				}
				return <-waited, err
			}
			if row.CancelRequested {
				m.terminate(rj, stopReason{kind: stopCancel, message: cancelMessage(row.Error)})
				return <-waited, nil
			}
		}
	}
}

// cancelMessage is the reason a recorded request carries, or the generic one when it carries none.
func cancelMessage(reason string) string {
	if reason == "" {
		return "cancelled"
	}
	return reason
}

// testHookAfterClaim, when set, runs between a claim and the start of the command. A test uses it to
// cancel in that window.
var testHookAfterClaim func()

// execute runs one claimed job: the command in its own process group, its output to the job's files,
// and one terminal transition when it ends.
func (m *Manager) execute(ctx context.Context, job Job) {
	defer m.wake(job)
	admission := m.takeAdmission(job.ID)
	if hook := testHookAfterClaim; hook != nil {
		hook()
	}
	execution := m.limits()
	out, err := newJobOutput(m.jobDir(job.ID), execution.JobOutputBytes)
	if err != nil {
		m.finish(job, nil, session.JobFailed, intPtr(-1), "job output: "+err.Error())
		return
	}
	rj := &runningJob{jobID: job.ID, output: out, settled: make(chan struct{})}
	prepareLeaseOutput(job, out)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = out.Close()
		m.finish(job, nil, session.JobCancelled, intPtr(-1), "engine closed")
		return
	}
	m.active[job.ID] = rj
	m.mu.Unlock()
	if m.beforeAdmission != nil {
		m.beforeAdmission(job.ID)
	}
	defer m.removeRunning(job.ID, rj)
	// Start admission: startMu serialises the start with terminate. The row is read once: a cancel request
	// already on it, a local stop, or Close stops the command before it starts. This is a read then start
	// decision, not an atomic transaction over the OS start; a request recorded after the read is caught by
	// waitCommand while the command runs.
	rj.startMu.Lock()
	current, err := m.store.GetJob(ctx, job.ID)
	if err != nil {
		rj.startMu.Unlock()
		_ = out.Close()
		m.finish(job, nil, session.JobFailed, intPtr(-1), "read job before start: "+err.Error())
		return
	}
	if current.State != session.JobRunning || current.RunnerID != m.runnerID {
		// Terminal, stale or superseded: this worker does not start it, and does not change its outcome.
		rj.startMu.Unlock()
		_ = out.Close()
		if current.State == session.JobOutcomeUnknown {
			m.recordCleanupError(job.ID, fmt.Errorf("external outcome unknown: %s", current.Error))
		}
		return
	}
	m.mu.Lock()
	if rj.stop == nil && current.CancelRequested {
		rj.stop = &stopReason{kind: stopCancel, message: cancelMessage(current.Error)}
	}
	if rj.stop == nil && m.closed {
		rj.stop = &stopReason{kind: stopClosed, message: "engine closed"}
	}
	preStop := rj.stop
	m.mu.Unlock()
	if preStop != nil {
		rj.startMu.Unlock()
		_ = out.Close()
		m.finish(job, nil, session.JobCancelled, intPtr(-1), preStop.message)
		return
	}
	if !admission.deadline.IsZero() && !time.Now().Before(admission.deadline) {
		rj.startMu.Unlock()
		_ = out.Close()
		m.finish(job, nil, session.JobTimedOut, intPtr(-1), beforeStartDeadline)
		return
	}
	cmd, err := m.start(job.Workspace, job.Command, out.stdout, out.stderr, execution)
	if err != nil {
		rj.startMu.Unlock()
		_ = out.Close()
		m.finish(job, nil, session.JobFailed, intPtr(-1), "start: "+err.Error())
		return
	}
	untrack := resource.TrackChild(cmd.cmd)
	pid := cmd.Pid()
	m.mu.Lock()
	rj.cmd = cmd
	if job.Timeout > 0 {
		remaining := job.Timeout
		if !admission.deadline.IsZero() {
			remaining = min(remaining, time.Until(admission.deadline))
		}
		rj.timeout = time.AfterFunc(remaining, func() {
			m.terminate(rj, stopReason{kind: stopTimed, message: timedOutMessage(job.Timeout)})
		})
	} else {
		rj.lease = newLease(job, execution, admission.allowed)
	}
	m.mu.Unlock()
	rj.startMu.Unlock()
	moved, persistErr := m.store.UpdateJob(ctx, job.ID, session.JobRunning, session.JobChange{
		State: session.JobRunning, PID: &pid, ExpectedRunnerID: m.runnerID,
	})
	var waitErr, monitorErr error
	if persistErr != nil || !moved {
		m.terminate(rj, stopReason{kind: stopCancel, message: "could not register owned process"})
		waitErr = cmd.Wait()
		monitorErr = persistErr
	} else {
		waitErr, monitorErr = m.waitCommand(ctx, job.ID, rj, cmd)
	}
	untrack()
	m.settleProcess(job, rj, cmd, waitErr, monitorErr)
}

func (m *Manager) settleProcess(job Job, rj *runningJob, cmd *execCommand, waitErr, monitorErr error) {
	out, pid := rj.output, cmd.Pid()
	m.mu.Lock()
	rj.done = true
	rj.lease.stop()
	stop := rj.stop
	m.mu.Unlock()
	_ = out.Close()
	if errors.Is(waitErr, shell.ErrCleanup) {
		monitorErr = errors.Join(monitorErr, waitErr)
	}
	if stop != nil {
		monitorErr = errors.Join(monitorErr, waitStoppedGroup(pid))
	}
	if monitorErr != nil {
		m.recordCleanupError(job.ID, monitorErr)
		m.finish(job, out, session.JobOutcomeUnknown, intPtr(-1), monitorErr.Error())
		return
	}

	exitCode := -1
	if state := cmd.ProcessState(); state != nil {
		exitCode = state.ExitCode()
	}
	switch {
	case stop != nil && !stop.afterExit && stop.kind == stopTimed:
		m.finish(job, out, session.JobTimedOut, intPtr(-1), stop.message)
	case stop != nil && !stop.afterExit:
		m.finish(job, out, session.JobCancelled, intPtr(-1), stop.message)
	case waitErr == nil:
		m.finish(job, out, session.JobCompleted, intPtr(0), "")
	default:
		m.finish(job, out, session.JobFailed, intPtr(exitCode), waitErr.Error())
	}
}

func (m *Manager) removeRunning(id string, rj *runningJob) {
	m.mu.Lock()
	rj.done = true
	delete(m.active, id)
	close(rj.settled)
	timeout, killTimer := rj.timeout, rj.killTimer
	m.mu.Unlock()
	if timeout != nil {
		timeout.Stop()
	}
	if killTimer != nil {
		killTimer.Stop()
	}
}

func timedOutMessage(timeout time.Duration) string {
	return fmt.Sprintf("job timed out after %s; its process group was terminated and its effects are unknown", timeout)
}

// finish commits a job's terminal state with its output totals. A job another writer already moved
// stays where that writer put it.
func (m *Manager) finish(job Job, out *jobOutput, state string, exitCode *int, errText string) error {
	defer m.wake(job)
	now := m.now()
	change := session.JobChange{State: state, ExitCode: exitCode, Error: &errText, FinishedAt: &now, ExpectedRunnerID: m.runnerID}
	if out != nil {
		stdoutTotal, stderrTotal, truncated := out.Totals()
		change.StdoutBytes = &stdoutTotal
		change.StderrBytes = &stderrTotal
		change.OutputTruncated = &truncated
	}
	// The process and its streams are already closed. Keep a single immutable
	// receipt (including owner and timestamp), independent of caller shutdown.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := m.persistTerminal(ctx, job.ID, change)
	if err == nil {
		return nil
	}
	err = fmt.Errorf("persist terminal %s: %w", state, err)
	m.recordCleanupError(job.ID, err)
	err = fmt.Errorf("job %s: %w", job.ID, err)
	m.mu.Lock()
	if m.finishErrors == nil {
		m.finishErrors = make(map[string]error)
	}
	m.finishErrors[job.ID] = err
	m.mu.Unlock()
	return err
}

func (m *Manager) persistTerminal(ctx context.Context, id string, change session.JobChange) error {
	for attempt := 1; ; attempt++ {
		moved, err := m.store.UpdateJob(ctx, id, session.JobRunning, change)
		if err == nil && moved {
			m.emit(id)
			return nil
		}
		// An error need not mean rollback. Read before retrying, including
		// on the last attempt; a different writer's result is never ours.
		row, readErr := m.store.GetJob(ctx, id)
		switch {
		case errors.Is(readErr, session.ErrNotFound):
			return nil
		case readErr != nil:
			err = errors.Join(err, fmt.Errorf("read terminal transition: %w", readErr))
		case matchesReceipt(row, change):
			m.publish(row)
			return nil
		case row.State == session.JobOutcomeUnknown:
			return fmt.Errorf("external outcome unknown: %s", row.Error)
		case row.State != session.JobRunning || row.RunnerID != change.ExpectedRunnerID:
			return nil
		case err == nil:
			err = errors.New("terminal transition not applied")
		}
		if attempt >= storageAttempts || !waitRetry(ctx, attempt) {
			return err
		}
	}
}

func matchesReceipt(row Job, change session.JobChange) bool {
	return row.RunnerID == change.ExpectedRunnerID && row.State == change.State &&
		row.FinishedAt.Equal(*change.FinishedAt) && row.Error == *change.Error &&
		row.ExitCode != nil && *row.ExitCode == *change.ExitCode &&
		(change.StdoutBytes == nil || (row.StdoutBytes == *change.StdoutBytes &&
			row.StderrBytes == *change.StderrBytes && row.OutputTruncated == *change.OutputTruncated))
}

func (m *Manager) recordCleanupError(id string, err error) {
	m.logger.Error("job cleanup unconfirmed", "job_id", id, "error", err)
	m.mu.Lock()
	m.cleanupErr = errors.Join(m.cleanupErr, fmt.Errorf("job %s: %w", id, err))
	m.mu.Unlock()
}

// cancelRunning asks a running job to stop and reports whether the request was recorded. A job this manager
// runs is stopped here through its live handle, and its worker records the state. A job another manager
// owns gets a durable cancel request on its still-running row: the owner's worker reads it and acts, and no
// process is signalled from a stored pid, because this manager cannot prove that pid still names the
// owner's group. A row already terminal is not requested again.
func (m *Manager) cancelRunning(ctx context.Context, job Job, stop stopReason) (bool, error) {
	requested, err := m.store.RequestJobCancel(ctx, job.ID, stop.message)
	if err != nil || !requested {
		return requested, err
	}
	m.mu.Lock()
	rj := m.active[job.ID]
	m.mu.Unlock()
	if rj != nil {
		row, err := m.store.GetJob(ctx, job.ID)
		if err != nil {
			return true, err
		}
		if row.RunnerID == m.runnerID && row.State == session.JobRunning {
			stop.message = cancelMessage(row.Error)
			// A start already admitted under startMu consumes the durable request
			// after publishing its handle. Do not block cancellation's deadline on exec.
			if rj.startMu.TryLock() {
				m.stopLocked(rj, stop)
				rj.startMu.Unlock()
			}
		}
	}
	return true, nil
}

// terminate asks a running job to stop. A timeout sends SIGTERM to the group, then SIGKILL after the
// grace period; an explicit cancel or a crash-guard stop kills the group at once. Only the first stop reason counts.
func (m *Manager) terminate(rj *runningJob, stop stopReason) {
	rj.startMu.Lock()
	defer rj.startMu.Unlock()
	m.stopLocked(rj, stop)
}

func (m *Manager) stopLocked(rj *runningJob, stop stopReason) {
	m.mu.Lock()
	if rj.done || rj.stop != nil {
		m.mu.Unlock()
		return
	}
	// Stop the tree even if a descendant kept a pipe open after the command
	// exited. In that order the request did not cause the root's exit.
	if rj.cmd != nil {
		cmd := rj.cmd
		m.mu.Unlock() // waiting on this command's cleanup must not stall unrelated jobs
		stop.afterExit = cmd.managed.RootExited()
		m.mu.Lock()
		if rj.done {
			m.mu.Unlock()
			return
		}
	}
	rj.stop = &stop
	rj.lease.stop()
	cmd := rj.cmd
	graceful := stop.kind == stopTimed || stop.kind == stopClosed || stop.kind == stopLease
	if graceful && cmd != nil {
		rj.killTimer = time.AfterFunc(killGrace, func() {
			m.mu.Lock()
			done := rj.done
			m.mu.Unlock()
			if !done {
				signalGroup(cmd, sigKill)
			}
		})
	}
	m.mu.Unlock()
	if graceful {
		signalGroup(cmd, sigTerm)
		return
	}
	signalGroup(cmd, sigKill)
}

// emit reads a job back after a committed transition, logs it with its correlation fields, and tells
// the subscriber and the waiters. The log record carries identifiers, the state and the duration, never
// the command or its output.
func (m *Manager) emit(id string) {
	job, err := m.store.GetJob(context.Background(), id)
	if err != nil {
		m.logger.Warn("read job after transition", "job_id", id, "error", err)
		return
	}
	m.publish(job)
}

func (m *Manager) publish(job Job) {
	if session.JobTerminal(job.State) {
		m.takeAdmission(job.ID)
	}
	m.logTransition(job)
	m.notify(job)
	m.wake(job)
}

// logTransition records one committed state change with the diagnostics correlation fields.
func (m *Manager) logTransition(job Job) {
	attrs := []any{
		"job_id", job.ID,
		"state", job.State,
		"source", job.Source,
		"session_id", job.SessionID,
		"run_id", job.RunID,
		"schedule_id", job.ScheduleID,
	}
	if !job.StartedAt.IsZero() {
		end := job.FinishedAt
		if end.IsZero() {
			end = m.now()
		}
		attrs = append(attrs, "duration_ms", end.Sub(job.StartedAt).Milliseconds())
	}
	if job.ExitCode != nil {
		attrs = append(attrs, "exit_code", *job.ExitCode)
	}
	switch job.State {
	case session.JobFailed:
		attrs = append(attrs, "error_code", "job_failed")
	case session.JobTimedOut:
		attrs = append(attrs, "error_code", "job_timed_out")
	case session.JobOutcomeUnknown:
		attrs = append(attrs, "error_code", "job_outcome_unknown")
	}
	m.logger.Info("job.state", attrs...)
}

func (m *Manager) signal(n int) {
	m.mu.Lock()
	queue := m.queue
	m.mu.Unlock()
	if queue == nil {
		return
	}
	for range n {
		select {
		case queue <- struct{}{}:
		default:
			return
		}
	}
}

func (m *Manager) watch(ids []string) (*watcher, func()) {
	w := &watcher{ids: make(map[string]bool, len(ids)), ch: make(chan struct{}, 1)}
	for _, id := range ids {
		w.ids[id] = true
	}
	m.mu.Lock()
	m.nextWatcher++
	id := m.nextWatcher
	m.watchers[id] = w
	m.mu.Unlock()
	return w, func() {
		m.mu.Lock()
		delete(m.watchers, id)
		m.mu.Unlock()
	}
}

func (m *Manager) wake(job Job) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wakeLocked(job.ID)
}

func (m *Manager) wakeLocked(id string) {
	for _, w := range m.watchers {
		if id != "" && !w.ids[id] {
			continue
		}
		select {
		case w.ch <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) jobDir(id string) string { return filepath.Join(m.stateDir, "jobs", id) }

// intPtr takes the address of an int for a JobChange field; the module targets Go 1.23, which has no
// new(expr).
func intPtr(value int) *int { return &value }

func newRunnerID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("job runner id: %w", err)
	}
	return "runner_" + hex.EncodeToString(buf), nil
}

func newJobID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("job id: %w", err)
	}
	return "job_" + hex.EncodeToString(buf), nil
}

var waitRevokedTimeout = 10 * time.Second

// WaitRevoked waits until each job a session revocation asked to stop has ended, under one shared bound. The
// requests are already durable. Each job is checked concurrently so one unresponsive owner cannot block
// settling a confirmed dead owner or observing a sibling that already ended. It reads what the owners record,
// and reconciles an owner that is confirmed dead to outcome_unknown. A job that ended first, on its own, is
// terminal and not reported as cancelled. Nothing is started, signalled from a stored pid, or retried.
func (m *Manager) WaitRevoked(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	deadline := time.Now().Add(waitRevokedTimeout)
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			row, err := m.waitStopped(ctx, id, deadline)
			if err != nil {
				errs[i] = fmt.Errorf("job %s: %w", id, err)
				return
			}
			if unconfirmedStop(row) {
				errs[i] = fmt.Errorf("job %s %s: %s", id, row.State, row.Error)
			}
		}(i, id)
	}
	wg.Wait()
	return errors.Join(errs...)
}

// A normal failed command has its observed nonnegative exit code. Failure
// without such an observation (including legacy failed cleanup) is not a
// teardown receipt. The timeout writer checks cleanup before settling and
// writes its stop time; retain a conservative result for incomplete rows.
func unconfirmedStop(row Job) bool {
	switch row.State {
	case session.JobFailed:
		return row.ExitCode == nil || *row.ExitCode < 0 || row.FinishedAt.IsZero()
	case session.JobTimedOut:
		return row.Timeout <= 0 || row.ExitCode == nil || *row.ExitCode != -1 || row.FinishedAt.IsZero()
	default:
		return row.State == session.JobOutcomeUnknown
	}
}
