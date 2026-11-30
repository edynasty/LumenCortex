package runtime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/resource"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

var (
	ErrRunSupervisorClosed = errors.New("run supervisor is closed")
	ErrAgentLimitExceeded  = resource.ErrAgentLimitExceeded
)

type ActiveRun struct {
	SessionID       string    `json:"sessionId"`
	StartedAt       time.Time `json:"startedAt"`
	CancelRequested bool      `json:"cancelRequested,omitempty"`
}

type managedRun struct {
	stop            context.CancelCauseFunc
	done            chan struct{}
	startedAt       time.Time
	cancelRequested bool
	parentID        string
	ownerRun        *managedRun
	releaseAgent    func()
	// hostCancelled marks a run the host cancelled (Cancel), as opposed to one its supervisor or Engine
	// shut down: it ends cancelled, so its pause clears even when the Engine closes meanwhile. Guarded by mu.
	hostCancelled bool
	// handoff marks a run stopped for a handoff: its end keeps the session's Task Leases, which the
	// handoff moves to the target, so no unit is unowned while the work changes hands. Guarded by mu.
	handoff    bool
	leasesKept bool
}

// hubRunRecord is what the Hub remembers of a session's most recent run: its run id and the options a
// retry reuses. It is process-local on purpose — a retry resumes an execution this process observed, and
// after a restart a host passes the options it wants instead (the run's transcript and Task State are the
// checkpoint, not this record).
type hubRunRecord struct {
	runID string
	opts  AgentOptions
	// retryOf names the run this run was started to retry, and retryOfRun the run it belongs to.
	retryOf    string
	retryOfRun string
}

// RunSupervisor is the process-local source of truth for active agent executions
// owned by an Engine. Durable session lifecycle remains in SQLite; this type
// answers the separate question "is there a live goroutine executing this
// session in this process right now?".
type RunSupervisor struct {
	mu     sync.RWMutex
	engine *Engine
	runs   map[string]*managedRun
	// lastRuns holds each session's most recent run identity and options for the Hub's retry verb,
	// bounded to maxHubRunRecords entries (oldest forgotten first).
	lastRuns  map[string]hubRunRecord
	closed    bool
	closeDone chan struct{}
	// stopping counts runs whose cleanup has not finished, including runs that already left runs: Close
	// waits for all of them, so no run.stopped or stop checkpoint is written after the Engine closes.
	stopping sync.WaitGroup
	// handoffs counts operations that can touch the store after the source run stops. Close must
	// wait for them before Engine.Close closes SQLite, including rollback after a refused Start.
	handoffs sync.WaitGroup
}

// maxHubRunRecords bounds the run records kept for retry.
const maxHubRunRecords = 256

func NewRunSupervisor(engine *Engine) (*RunSupervisor, error) {
	if engine == nil {
		return nil, errors.New("engine is required")
	}
	sup := &RunSupervisor{
		engine:    engine,
		runs:      map[string]*managedRun{},
		lastRuns:  map[string]hubRunRecord{},
		closeDone: make(chan struct{}),
	}
	// Agent schedules start their runs here (ADR-0019 §4): without a registered supervisor they stay
	// due, and registering one retries them.
	engine.setAgentRunner(sup)
	return sup, nil
}

// Start begins an agent run and returns once its goroutine has started.
//
//	take run lock → admit posture → Reconcile → validate → execution Start → loop
//
// When another Engine (in this process or another) holds the session's run lock,
// including this supervisor's own active run, Start returns ErrRunHeld and writes
// nothing. The lock is held until the run has persisted its terminal status, and
// is released on every exit path.
func (s *RunSupervisor) Start(
	ctx context.Context,
	sessionID string,
	opts AgentOptions,
) (info SessionInfo, err error) {
	callerCtx := ctx
	if err := callerCtx.Err(); err != nil {
		return SessionInfo{}, err
	}
	if opts.sessionTask {
		// A session task keeps the caller's values and deadline, but not its cancellation once Start commits.
		if d, ok := ctx.Deadline(); ok && (opts.Deadline == nil || d.Before(*opts.Deadline)) {
			opts.Deadline = &d
		}
		ctx = context.WithoutCancel(ctx)
	}
	base, cancelBase := executionContext(ctx, opts)
	ctx, stop := context.WithCancelCause(base)
	cancel := func() {
		stop(context.Canceled)
		cancelBase()
	}
	var detach func() bool
	if opts.sessionTask {
		detach = context.AfterFunc(callerCtx, func() { stop(context.Cause(callerCtx)) })
	}
	handedOff := false
	defer func() {
		if !handedOff {
			cancel()
			if detach != nil {
				detach()
			}
		}
	}()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return SessionInfo{}, ErrRunSupervisorClosed
	}
	s.mu.Unlock()

	lock, err := s.engine.acquireRun(ctx, sessionID)
	if err != nil {
		return SessionInfo{}, err
	}
	ctx, done := s.engine.trackRun(ctx, sessionID)
	defer func() {
		if !handedOff {
			done()
		}
	}()
	if err := ctx.Err(); err != nil {
		_ = lock.Release()
		return SessionInfo{}, err
	}
	if opts.recovery != nil {
		opts, err = s.engine.admitChildRecovery(ctx, sessionID, opts)
	} else {
		opts, err = s.engine.admitCognitionRun(ctx, sessionID, opts)
	}
	if err != nil {
		_ = lock.Release()
		return SessionInfo{}, err
	}
	if opts, err = s.engine.constrainChild(ctx, sessionID, opts); err != nil {
		_ = lock.Release()
		return SessionInfo{}, err
	}
	// The worktree lease (ADR-0005 §2) is held from here until the run has left the
	// supervisor, so no process can remove the worktree while the run uses it.
	// A retained execution checkout must not admit another Core writer between
	// the Host's worktree comparison and the resumed worker's execution.
	exclusive := opts.recovery != nil && opts.recovery.Action == ChildResume && opts.Policy == toolset.PolicyWorkspace
	_, lease, err := s.engine.leaseWorkspaceMode(ctx, sessionID, exclusive)
	if err != nil {
		_ = lock.Release()
		return SessionInfo{}, err
	}
	// The limits are read at every Start, so a saved change applies to the next run. A lower limit
	// never stops a running agent; a Start beyond it is refused at once, never queued (ADR-0008).
	releaseAgent, err := s.acquireAgent()
	if err != nil {
		_ = lease.Release()
		_ = lock.Release()
		return SessionInfo{}, err
	}
	defer func() {
		if !handedOff {
			releaseAgent()
			_ = lease.Release()
			_ = lock.Release()
		}
	}()

	runCtx := ctx
	run := &managedRun{
		stop:         stop,
		done:         make(chan struct{}),
		startedAt:    time.Now().UTC(),
		releaseAgent: releaseAgent,
		parentID:     opts.parentSessionID,
		ownerRun:     opts.ownerRun,
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		return SessionInfo{}, ErrRunSupervisorClosed
	}
	if origin := opts.ownerRun; opts.recovery != nil && opts.recovery.IsParentResume() && (origin == nil || s.runs[opts.parentSessionID] != origin || origin.cancelRequested) {
		s.mu.Unlock()
		return SessionInfo{}, session.ErrRunAdmission
	}
	if opts.sessionTask {
		if callerCtx.Err() != nil {
			s.mu.Unlock()
			return SessionInfo{}, callerCtx.Err()
		}
		// The launching run must still be the parent's active run, and not already cancelled.
		if origin := opts.ownerRun; origin != nil && (s.runs[opts.parentSessionID] != origin || origin.cancelRequested) {
			s.mu.Unlock()
			return SessionInfo{}, context.Canceled
		}
		run.ownerRun = nil
	}
	s.runs[sessionID] = run
	s.stopping.Add(1)
	s.mu.Unlock()
	defer func() {
		if !handedOff {
			s.mu.Lock()
			if s.runs[sessionID] == run {
				delete(s.runs, sessionID)
			}
			s.mu.Unlock()
			cancel()
			close(run.done)
			s.stopping.Done()
		}
	}()

	// Child lifetimes belong to this invocation, not every historical child of the session.
	opts.ownerRun = run
	if !opts.disableSubagents && opts.subagents == nil {
		opts.subagents = &subagentController{
			supervisor: s,
			parentID:   sessionID,
			parentOpts: opts,
		}
	}
	if opts.Delegation == DelegationIsolated && opts.parentSessionID == "" && opts.tasks == nil {
		opts.tasks = &taskStarter{supervisor: s, parentID: sessionID, parentOpts: opts}
	}
	prepared, err := s.engine.prepareRun(runCtx, sessionID, opts)
	if err != nil {
		return SessionInfo{}, err
	}
	prepared.finishOwned = func() { s.stopChildren(run) }
	// The Start transaction has committed: the session is durably running. Nothing
	// fallible may sit between here and the goroutine that owns the run, so the
	// returned info comes from the transaction itself.
	info = prepared.info
	handedOff = true
	if detach != nil {
		detach()
	}

	// The Hub's retry verb reuses the options of a session's most recent run; the record is bounded and
	// process-local (a restart reconciles the session, and a retry after it needs explicit options).
	if tracked := s.engine.trackedRun(sessionID); tracked != nil && tracked.debug != nil {
		opts.recovery = nil // A process-local Hub retry never inherits a Host recovery command.
		s.rememberRun(sessionID, tracked.debug.Snapshot().RunID, opts)
	}

	s.engine.events.publish("run.started", sessionID, map[string]any{
		"startedAt": run.startedAt,
	})

	go func() {
		var runErr error
		// Cleanup order: the loop has already persisted the terminal status and
		// published its terminal event; the lock is released before the run leaves
		// the supervisor, so a host that sees the run stopped can Start again.
		defer func() {
			_ = lease.Release()
			_ = lock.Release()
			// A finished or cancelled worker leaves no Task Lease behind: its units are ready for the next
			// worker without waiting for the expiry. A run stopped for handoff keeps them only after cleanup
			// records that decision under the supervisor lock.
			s.mu.Lock()
			handoff := run.handoff
			if handoff {
				run.leasesKept = true
			}
			s.mu.Unlock()
			if handoff && testHookAfterHandoffLeaseDecision != nil {
				testHookAfterHandoffLeaseDecision()
			}
			if !handoff {
				s.engine.releaseHeldLeases(sessionID)
			}
			// The Engine's run record ends here too, before the run leaves the supervisor: that closes the
			// run's DebugControl, which clears a durable pause, so a host that sees the run stopped never
			// reads interrupted(paused) for a run that was cancelled while paused.
			done()
			s.mu.Lock()
			if current, ok := s.runs[sessionID]; ok && current == run {
				delete(s.runs, sessionID)
			}
			s.mu.Unlock()
			if testHookAfterRunLeaves != nil {
				testHookAfterRunLeaves()
			}
			run.releaseAgent()
			cancel()
			if testHookBeforeRunStopped != nil {
				testHookBeforeRunStopped()
			}

			data := map[string]any{}
			if runErr != nil {
				data["error"] = runErr.Error()
			}
			s.engine.events.publish("run.stopped", sessionID, data)
			if opts.parentSessionID != "" {
				if testHookBeforeStopCheckpoint != nil {
					testHookBeforeStopCheckpoint()
				}
				s.engine.checkpointSubagentStop(opts.parentSessionID, sessionID, runErr)
			}
			// done closes last: RunSupervisor.Close and Engine.Close wait on it (and on stopping), so the
			// stopped event and the parent's checkpoint are written before the Engine closes its bus and store.
			close(run.done)
			s.stopping.Done()
		}()
		defer func() {
			if opts.parentSessionID != "" {
				s.engine.publishHubResult(opts.parentSessionID, sessionID)
			}
		}()
		_, runErr = prepared.execute(runCtx)
	}()

	return info, nil
}

func (s *RunSupervisor) acquireAgent() (func(), error) {
	if _, err := s.engine.concurrency(); err != nil {
		return nil, err
	}
	return s.engine.resources.AcquireAgent()
}

// checkChildLimit refuses another child of parentID once its running children, of both kinds,
// reach concurrency.maxChildrenPerParent.
func (s *RunSupervisor) checkChildLimit(ctx context.Context, parentID string) error {
	limits, err := s.engine.concurrency()
	if err != nil {
		return err
	}
	active, err := s.activeChildren(ctx, parentID)
	if err != nil {
		return err
	}
	if active >= limits.MaxChildrenPerParent {
		return fmt.Errorf("%w (%d running, limit %d): let a running child finish (wait_subagent waits for a read-only one), then retry",
			ErrSubagentLimitExceeded, active, limits.MaxChildrenPerParent)
	}
	return nil
}

// stopChildren settles owned child runs before publishing the parent's stopped state.
func (s *RunSupervisor) stopChildren(owner *managedRun) {
	s.mu.Lock()
	var children []*managedRun
	for _, run := range s.runs {
		if run.ownerRun == owner {
			run.cancelRequested = true
			run.stop(agent.ErrParentRunEnded)
			children = append(children, run)
		}
	}
	s.mu.Unlock()
	for _, run := range children {
		<-run.done
	}
}

// Cancel stops this session and its active descendants, even if the parent has already ended.
// Context cancellation also reaches children started concurrently from the parent's run context.
func (s *RunSupervisor) Cancel(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := map[string]bool{sessionID: true}
	for changed := true; changed; {
		changed = false
		for id, run := range s.runs {
			if !ids[id] && ids[run.parentID] {
				ids[id], changed = true, true
			}
		}
	}
	n := 0
	for id, run := range s.runs {
		if ids[id] {
			run.cancelRequested = true
			run.hostCancelled = true
			run.stop(agent.ErrUserStopped)
			n++
		}
	}
	return n > 0
}

// hostCancelled reports that the host cancelled the session's supervised run. A run is still registered
// while its DebugControl closes, which is when the pause projection asks.
func (s *RunSupervisor) hostCancelled(sessionID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	run := s.runs[sessionID]
	return run != nil && run.hostCancelled
}

func (s *RunSupervisor) Active(sessionID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.runs[sessionID]
	return ok
}

func (s *RunSupervisor) Runs() []ActiveRun {
	s.mu.RLock()
	out := make([]ActiveRun, 0, len(s.runs))
	for sessionID, run := range s.runs {
		out = append(out, ActiveRun{
			SessionID:       sessionID,
			StartedAt:       run.startedAt,
			CancelRequested: run.cancelRequested,
		})
	}
	s.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].SessionID < out[j].SessionID
		}
		return out[i].StartedAt.Before(out[j].StartedAt)
	})
	return out
}

func (s *RunSupervisor) Close() {
	s.mu.Lock()
	if s.closed {
		done := s.closeDone
		s.mu.Unlock()
		<-done
		return
	}
	s.closed = true
	defer close(s.closeDone)
	for sessionID, run := range s.runs {
		// Closing the supervisor is a shutdown, not a cancel of the run: a paused run keeps its pause. A run
		// the host already cancelled stays cancelled, so its pause clears as it ends.
		if !run.cancelRequested {
			s.engine.markRunShutdown(sessionID)
		}
		run.cancelRequested = true
		run.stop(agent.ErrHostShutdown)
	}
	s.mu.Unlock()

	// No Handoff can enter after closed is set under mu. An in-flight handoff may still
	// transfer a claim and then need to return it when Start refuses shutdown.
	s.handoffs.Wait()
	// Start adds to stopping only while the supervisor is open, so no Add races this Wait. It also covers
	// a run that ended on its own and left runs but is still publishing its stop.
	s.stopping.Wait()
	s.engine.clearAgentRunner(s)
}
