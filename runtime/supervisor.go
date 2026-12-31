package runtime

import (
	"context"
	"errors"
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
	SessionID string `json:"sessionId"`
	// RunID is the run the Start transaction committed, "" while the Start is still admitting it.
	RunID           string    `json:"runId,omitempty"`
	StartedAt       time.Time `json:"startedAt"`
	CancelRequested bool      `json:"cancelRequested,omitempty"`
}

type managedRun struct {
	stop            context.CancelCauseFunc
	done            chan struct{}
	epoch           int64 // set with runID at handoff, under mu
	startedAt       time.Time
	cancelRequested bool
	terminal        bool // execution has returned; cleanup may still hold the run lock
	parentID        string
	ownerRun        *managedRun
	capacity        runCapacity
	// hostCancelled marks a run the host cancelled (Cancel), as opposed to one its supervisor or Engine
	// shut down: it ends cancelled, so its pause clears even when the Engine closes meanwhile. Guarded by mu.
	hostCancelled bool
	// handoff marks a run stopped for a handoff: its end keeps the session's Task Leases, which the
	// handoff moves to the target, so no unit is unowned while the work changes hands. Guarded by mu.
	handoff    bool
	leasesKept bool
	// Observation may match the admission against a committed row during the start hooks. It is not
	// a stop target until prepareRun hands off the run and epoch together.
	admissionID string
	// runID is the run the Start transaction committed, set once under mu before Start returns; "" while
	// the run is still being admitted.
	runID string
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
	// Both guarded by mu. No store call may be made while sampling these.
	generation uint64 // admission, handoff, cancellation, terminal and removal
	idleStamp  string // store stamp last observed without durable running rows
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
	sup := newRunSupervisor(engine)
	// Agent schedules start their runs here (ADR-0019 §4): without a registered supervisor they stay
	// due, and registering one retries them.
	engine.setAgentRunner(sup)
	return sup, nil
}

func newRunSupervisor(engine *Engine) *RunSupervisor {
	return &RunSupervisor{
		engine:    engine,
		runs:      map[string]*managedRun{},
		lastRuns:  map[string]hubRunRecord{},
		closeDone: make(chan struct{}),
	}
}

// RunAgentWithSubagents runs one synchronous root with read-only children. It
// does not register a scheduler, grant isolated execution, or activate unrelated
// due agent schedules. Spend and budget are per run, not pooled across children.
func (e *Engine) RunAgentWithSubagents(ctx context.Context, sessionID string, opts AgentOptions) (AgentResult, error) {
	if opts.Delegation != "" && opts.Delegation != DelegationNone {
		return AgentResult{}, errors.New("one-shot subagents do not support task delegation")
	}
	e.runsMu.Lock()
	if e.closing {
		e.runsMu.Unlock()
		return AgentResult{}, ErrRunSupervisorClosed
	}
	e.oneShotRuns.Add(1)
	e.runsMu.Unlock()
	defer e.oneShotRuns.Done()
	s := newRunSupervisor(e)
	defer s.Close()
	var capacity runCapacity
	defer capacity.release()
	var result AgentResult
	_, _, err := s.start(ctx, sessionID, opts, &capacity, &result)
	return result, err
}

// OwnsEngine requires instance identity; matching workspace paths are not authority.
func (s *RunSupervisor) OwnsEngine(e *Engine) bool { return s != nil && e != nil && s.engine == e }

// Start begins an agent run and returns once its goroutine has started.
//
//	take run lock → reserve capacity → admit posture → Reconcile → validate → execution Start → loop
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
	var capacity runCapacity
	defer capacity.release()
	return s.startWithCapacity(ctx, sessionID, opts, &capacity)
}

// StartRun is Start that also returns the id of the run its Start transaction committed: the durable run
// identity (SR-01) a host binds later commands to, such as CancelRun.
func (s *RunSupervisor) StartRun(ctx context.Context, sessionID string, opts AgentOptions) (SessionInfo, string, error) {
	var capacity runCapacity
	defer capacity.release()
	return s.start(ctx, sessionID, opts, &capacity, nil)
}

func (s *RunSupervisor) startWithCapacity(ctx context.Context, sessionID string, opts AgentOptions, capacity *runCapacity) (SessionInfo, error) {
	info, _, err := s.start(ctx, sessionID, opts, capacity, nil)
	return info, err
}

// A synchronous caller supplies syncResult. Admission, child ownership and
// settlement are identical; no event subscription or polling can miss the exit.
func (s *RunSupervisor) start(ctx context.Context, sessionID string, opts AgentOptions, capacity *runCapacity, syncResult *AgentResult) (info SessionInfo, runID string, err error) {
	if s.engine.botHome != nil && !opts.hostStart.privateBotRun() {
		return SessionInfo{}, "", ErrHostIntentUnsupported
	}
	callerCtx := ctx
	if err := callerCtx.Err(); err != nil {
		return SessionInfo{}, "", err
	}
	if opts.sessionTask {
		// A session task keeps the caller's values and deadline, but not its cancellation once Start commits.
		if d, ok := ctx.Deadline(); ok && (opts.Deadline == nil || d.Before(*opts.Deadline)) {
			opts.Deadline = &d
		}
		ctx = context.WithoutCancel(ctx)
	}
	if opts.hostStart != nil {
		// The owner holds the execution deadline, independent of the transport.
		// Only a separate preparation context is linked to request cancellation.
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
		return SessionInfo{}, "", ErrRunSupervisorClosed
	}
	s.mu.Unlock()

	lockCtx := ctx
	if opts.hostStart != nil {
		lockCtx = callerCtx
	}
	lock, err := s.engine.acquireRun(lockCtx, sessionID)
	if err != nil {
		return SessionInfo{}, "", err
	}
	ctx, done := s.engine.trackRun(ctx, sessionID)
	var run *managedRun // non-nil only after registration under s.mu
	preparing := false
	defer func() {
		if handedOff {
			return
		}
		if err != nil && opts.admission != nil && opts.admission.FirstLaunch {
			err = s.engine.settleFirstChildLaunch(ctx, opts.admission, preparing, err)
		}
		if run != nil {
			s.mu.Lock()
			if s.runs[sessionID] == run {
				delete(s.runs, sessionID)
				s.generation++
			}
			s.mu.Unlock()
		}
		done()
		_ = lock.Release()
		if run != nil {
			cancel()
			close(run.done)
			s.stopping.Done()
		}
	}()
	ownerCtx := ctx
	if opts.hostStart != nil {
		prep, stopPrep := context.WithCancelCause(ctx)
		stopLink := context.AfterFunc(callerCtx, func() { stopPrep(context.Cause(callerCtx)) })
		defer stopPrep(context.Canceled)
		defer stopLink()
		ctx = prep
		opts.hostStart.owner = ownerCtx
		opts.hostStart.request = callerCtx
	}
	if err := ctx.Err(); err != nil {
		return SessionInfo{}, "", err
	}
	relation, err := s.engine.reserveRunCapacity(ctx, sessionID, capacity)
	if err != nil {
		return SessionInfo{}, "", err
	}
	if opts.recovery != nil {
		opts, err = s.engine.admitChildRecovery(ctx, sessionID, opts)
		if err == nil && opts.recoveryRevision != "" {
			ctx = session.WithRecoveryRevision(ctx, *opts.recovery, opts.recoveryRevision)
		}
	} else {
		opts, err = s.engine.admitCognitionRun(ctx, sessionID, opts)
	}
	if err != nil {
		return SessionInfo{}, "", err
	}
	ctx = withFirstChildLaunch(ctx, opts.admission)
	if opts, err = s.engine.constrainChild(ctx, relation, opts); err != nil {
		return SessionInfo{}, "", err
	}
	// The worktree lease (ADR-0005 §2) is held from here until the run has left the
	// supervisor, so no process can remove the worktree while the run uses it.
	// A retained execution checkout must not admit another Core writer between
	// the Host's worktree comparison and the resumed worker's execution.
	exclusive := opts.recovery != nil && opts.recovery.Action == ChildResume && opts.Policy == toolset.PolicyWorkspace
	_, lease, err := s.engine.leaseWorkspaceMode(ctx, sessionID, exclusive)
	if err != nil {
		return SessionInfo{}, "", err
	}
	defer func() {
		if !handedOff {
			_ = lease.Release()
		}
	}()

	runCtx := ownerCtx
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		return SessionInfo{}, "", ErrRunSupervisorClosed
	}
	if origin := opts.ownerRun; opts.recovery != nil && opts.recovery.IsParentResume() && (origin == nil || s.runs[opts.parentSessionID] != origin || origin.cancelRequested) {
		s.mu.Unlock()
		return SessionInfo{}, "", session.ErrRunAdmission
	}
	if opts.sessionTask {
		if callerCtx.Err() != nil {
			s.mu.Unlock()
			return SessionInfo{}, "", callerCtx.Err()
		}
		// The launching run must still be the parent's active run, and not already cancelled.
		if origin := opts.ownerRun; origin != nil && (s.runs[opts.parentSessionID] != origin || origin.cancelRequested) {
			s.mu.Unlock()
			return SessionInfo{}, "", context.Canceled
		}
	}
	run = &managedRun{
		stop: stop, done: make(chan struct{}), startedAt: time.Now().UTC(),
		parentID: opts.parentSessionID, ownerRun: opts.ownerRun, admissionID: opts.admission.RunID,
	}
	if opts.sessionTask {
		run.ownerRun = nil
	}
	s.runs[sessionID] = run
	s.generation++
	s.stopping.Add(1)
	s.mu.Unlock()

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
	if err := ctx.Err(); err != nil {
		return SessionInfo{}, "", err
	}
	var after int64
	if opts.observer != nil {
		after, err = s.engine.store.NewestMessageSeq(ctx, sessionID)
		if err != nil {
			return SessionInfo{}, "", err
		}
	}
	preparing = true
	prepared, err := s.engine.prepareRun(ctx, sessionID, opts)
	if err != nil {
		return SessionInfo{}, "", err
	}
	prepared.finishOwned = func() { s.stopChildren(run) }
	s.mu.Lock()
	run.runID = prepared.runID
	run.epoch = prepared.loopOpts.RecoveryOwner.Epoch
	s.generation++
	s.mu.Unlock()
	// The Start transaction has committed: the session is durably running. Nothing
	// fallible may sit between here and the goroutine that owns the run, so the
	// returned info comes from the transaction itself.
	info = prepared.info
	run.capacity = *capacity
	*capacity = runCapacity{}
	handedOff = true
	if detach != nil {
		detach()
	}

	// The Hub's retry verb reuses the options of a session's most recent run; the record is bounded and
	// process-local (a restart reconciles the session, and a retry after it needs explicit options).
	if opts.hostStart != nil {
		opts.hostStart.admission.RunID = prepared.runID
		opts.hostStart.admission.Epoch = run.epoch
	}
	if tracked := s.engine.trackedRun(sessionID); s.engine.botHome == nil && tracked != nil && tracked.debug != nil {
		opts.recovery = nil  // A process-local Hub retry never inherits a Host recovery command.
		opts.hostStart = nil // the retry is a direct Core operation, not the original Host command
		s.rememberRun(sessionID, tracked.debug.Snapshot().RunID, opts)
	}

	s.engine.events.publish("run.started", sessionID, map[string]any{
		"startedAt": run.startedAt,
		"runId":     prepared.runID,
	})

	execute := func() (runErr error) {
		receipt := prepared.hostStart
		var settled HostRunSettlement
		// Cleanup order: the loop has already persisted the terminal status and
		// published its terminal event; the lock is released before the run leaves
		// the supervisor, so a host that sees the run stopped can Start again.
		defer func() {
			_ = lease.Release()
			run.capacity.release()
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
			// Snapshot and finish the child's last store write while this generation still
			// owns its run lock. Its parent checkpoint must not race a successor.
			// Notification is separate: preserve child run.stopped before parent subagent.stopped.
			var childStop map[string]any
			if opts.parentSessionID != "" {
				if testHookBeforeStopCheckpoint != nil {
					testHookBeforeStopCheckpoint()
				}
				childStop = s.engine.checkpointSubagentStop(opts.parentSessionID, sessionID, runErr)
			}
			// The Engine's run record and run lock end BEFORE the run leaves s.runs (matching the
			// cleanup contract above, Opus O07), so any host observing ActiveHere==false can
			// immediately approve a workflow gate or Start a successor without spurious RUN_HELD.
			done()
			_ = lock.Release()
			s.mu.Lock()
			if current, ok := s.runs[sessionID]; ok && current == run {
				delete(s.runs, sessionID)
				s.generation++
			}
			s.mu.Unlock()
			if receipt != nil && receipt.settled != nil {
				receipt.settled(settled)
			}
			if testHookAfterRunLeaves != nil {
				testHookAfterRunLeaves()
			}
			cancel()
			if testHookBeforeRunStopped != nil {
				testHookBeforeRunStopped()
			}

			data := map[string]any{"runId": prepared.runID}
			if runErr != nil {
				data["error"] = runErr.Error()
			}
			s.engine.events.publish("run.stopped", sessionID, data)
			if childStop != nil {
				s.engine.events.publish("subagent.stopped", opts.parentSessionID, childStop)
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
		result, runErr := prepared.executeObserved(runCtx, after, opts.observer)
		if syncResult != nil {
			*syncResult = result
		}
		s.mu.Lock()
		run.terminal = true
		s.generation++
		s.mu.Unlock()
		if receipt != nil && (receipt.settled != nil || receipt.durableReceipt != nil) {
			settled = receipt.captureSettlement(s.engine, sessionID, prepared.runID, run.epoch)
			if receipt.durableReceipt != nil {
				sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
				outcome := mapHostSettlementOutcome(settled.Status)
				_ = s.engine.store.SettleRunReceipt(sctx, sessionID, prepared.runID, run.epoch, outcome, "")
				scancel()
			}
		}
		return runErr
	}
	if syncResult != nil {
		return info, prepared.runID, execute()
	}
	go execute()
	return info, prepared.runID, nil
}

// requestCancelLocked records the observable transition even if execution
// remains blocked and no durable settlement or stopped event follows yet.
func (s *RunSupervisor) requestCancelLocked(run *managedRun) {
	if !run.cancelRequested {
		run.cancelRequested = true
		s.generation++
	}
}

// stopChildren settles owned child runs before publishing the parent's stopped state.
func (s *RunSupervisor) stopChildren(owner *managedRun) {
	s.mu.Lock()
	var children []*managedRun
	for _, run := range s.runs {
		if run.ownerRun == owner {
			s.requestCancelLocked(run)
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
	return s.cancelLocked(sessionID)
}

// CancelRun is Cancel bound to one run: it stops the session's active run and its descendants only while
// that run is runID, checked under the same lock as the stop, so a cancel aimed at an earlier run can
// never stop its successor. active is the id of the session's run executing in this supervisor ("" when
// none, or while a Start has not committed yet); cancelled reports that runID was asked to stop.
func (s *RunSupervisor) CancelRun(sessionID, runID string) (active string, cancelled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[sessionID]
	if run == nil {
		return "", false
	}
	if runID == "" || run.runID != runID {
		return run.runID, false
	}
	return run.runID, s.cancelLocked(sessionID)
}

func (s *RunSupervisor) cancelLocked(sessionID string) bool {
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
			s.requestCancelLocked(run)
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

// ActiveRun reports the session's run executing in this supervisor, if any.
func (s *RunSupervisor) ActiveRun(sessionID string) (ActiveRun, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	run, ok := s.runs[sessionID]
	if !ok {
		return ActiveRun{}, false
	}
	return activeRun(sessionID, run), true
}

func activeRun(sessionID string, run *managedRun) ActiveRun {
	return ActiveRun{SessionID: sessionID, RunID: run.runID, StartedAt: run.startedAt, CancelRequested: run.cancelRequested}
}

func (s *RunSupervisor) Runs() []ActiveRun {
	s.mu.RLock()
	out := make([]ActiveRun, 0, len(s.runs))
	for sessionID, run := range s.runs {
		out = append(out, activeRun(sessionID, run))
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
		s.requestCancelLocked(run)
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
