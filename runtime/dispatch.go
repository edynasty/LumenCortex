package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

var errDispatchUnconfirmed = errors.New("dispatch execution requires reconciliation")

func (e *Engine) dispatchIdentity(job dispatch.Job) bool {
	o := job.Order
	return e.botHome == nil && e.state.DBIncarnation != "" && e.state.DBIncarnation == o.Incarnation &&
		WorkspaceIDForCanonical(e.state.Workspace) == o.WorkspaceID && o.Digest != ""
}

// ExecuteDispatch is synchronous: even after cancellation, the caller owns its
// Engine reference until the target has joined and saved its result. A durable
// ticket, never an RPC return value, decides who may create a checkout or run.
func (s *RunSupervisor) ExecuteDispatch(ctx context.Context, job dispatch.Job, hooks dispatch.Hooks) (dispatch.Evidence, error) {
	e := s.engine
	if !e.dispatchIdentity(job) || job.Order.Digest != dispatch.OrderDigest(job.Order) || hooks.Guard == nil || hooks.Started == nil || job.State != "admitting" {
		return dispatch.Evidence{}, session.ErrRunAdmission
	}
	now := time.Now()
	deadline := time.UnixMilli(job.DeadlineMS)
	ctx, cancel := context.WithDeadlineCause(ctx, deadline, agent.ErrRunDeadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return dispatch.Evidence{}, err
	}
	if err := dispatch.ValidateSpec(job.Order.Spec, now.UnixMilli()); err != nil {
		return dispatch.Evidence{}, err
	}
	assessment, native, err := e.dispatchPlan(ctx, job.Order.Spec)
	if err != nil || !assessment.Registered || assessment.ConfigDigest == "" || assessment.ConfigDigest != job.Order.ConfigDigest ||
		(native != nil && !assessment.Admissible) {
		return dispatch.Evidence{}, session.ErrRunAdmission
	}
	id, err := newSessionID()
	if err != nil {
		return dispatch.Evidence{}, err
	}
	base := "HEAD"
	if job.Order.SpecVersion == 2 {
		base = job.Order.Candidate.BaseOID
	}
	planned, err := e.plannedWorktree(id, base)
	if err != nil {
		return dispatch.Evidence{}, ErrWorktreeMissing
	}
	runID, err := newRunID()
	if err != nil {
		return dispatch.Evidence{}, err
	}
	// Reserve the lock before publishing even a body-free draft. acquireRun
	// cannot be used yet because it requires an already-created session.
	lock, err := runlock.TryAcquire(e.runDir(), id)
	if err != nil {
		return dispatch.Evidence{}, ErrRunHeld
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(context.Canceled)
	run := &managedRun{stop: stop, startedAt: now.UTC(), done: make(chan struct{}), admissionID: runID}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = lock.Release()
		return dispatch.Evidence{}, ErrRunSupervisorClosed
	}
	s.stopping.Add(1)
	s.runs[id] = run
	s.generation++
	s.mu.Unlock()
	ctx, done := e.trackRun(ctx, id)
	defer func() {
		done()
		_ = lock.Release()
		s.mu.Lock()
		delete(s.runs, id)
		s.generation++
		s.mu.Unlock()
		if run.runID != "" {
			e.events.publish("run.stopped", id, map[string]any{"runId": run.runID})
		}
		close(run.done)
		s.stopping.Done()
	}()
	var t dispatch.Ticket
	var fresh bool
	if err := hooks.Guard(ctx, func() error {
		var err error
		t, fresh, err = e.store.PrepareDispatchTarget(ctx, job, id, worktreeLeaseID(planned.Path))
		return err
	}); err != nil {
		return dispatch.Evidence{}, err
	}
	if !fresh {
		return s.ReconcileDispatch(ctx, job, hooks.Guard)
	}
	// A cancelled coordinator may no longer have business credentials. Its
	// cleanup still has to persist a tombstone and stop the exact live owner.
	cancelledTarget := make(chan error, 1)
	unlink := context.AfterFunc(ctx, func() {
		cleanup, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer finish()
		cancelledTarget <- s.CancelDispatch(cleanup, job)
	})
	// Hold the checkout exclusively through evidence collection and commit.
	// Partial provisioning is retained with its original ticket and identity.
	ev := dispatch.Evidence{ResultID: "result_" + runID, DispatchID: job.ID, OrderDigest: job.Order.Digest,
		Harness: job.Order.Harness, Target: t.Target, State: "blocked", Reason: "preparation_failed", CleanupConfirmed: true, UsageKnown: true}
	lease, err := e.acquireWorktreeLease(planned.Path, true)
	if err == nil {
		defer lease.Release()
		var release func()
		release, err = e.resources.AcquireAgent()
		if err == nil {
			defer release()
			s.executeDispatchOwner(ctx, run, job, hooks, planned, native, &t, &ev)
		} else {
			ev.Reason = "capacity_unavailable"
		}
	}
	if !unlink() {
		if err := <-cancelledTarget; err != nil {
			return dispatch.Evidence{}, errDispatchUnconfirmed
		}
	}
	s.mu.Lock()
	run.terminal = true
	s.generation++
	cancelled := run.cancelRequested
	s.mu.Unlock()
	phaseTimeout := job.Order.SpecVersion == 2 && (ev.Reason == "verify_timeout" || ev.Reason == "budget_deadline")
	if !phaseTimeout && (ctx.Err() != nil || cancelled || !time.Now().Before(deadline)) {
		ev.Drift = nil
		ev.State, ev.Reason = "cancelled", "cancelled"
		switch {
		case errors.Is(context.Cause(ctx), errDispatchChange):
			ev.State, ev.Reason = "blocked", "change_limit_or_witness"
		case errors.Is(context.Cause(ctx), agent.ErrRunDeadline) || !time.Now().Before(deadline):
			ev.State, ev.Reason = "failed", "deadline"
		}
	}
	cleanup, finish := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer finish()
	if native != nil {
		ev.Requests, ev.Tools, ev.UsageKnown, err = e.store.DispatchUsage(cleanup, t)
		if err != nil {
			return dispatch.Evidence{}, errDispatchUnconfirmed
		}
	}
	// Include cold activation and preparation already charged by Home. Use a
	// monotonic duration locally; a backwards wall clock cannot refill time.
	if job.Order.Version() == 1 {
		ev.WallMS = max(0, now.UnixMilli()-job.StartedMS) + time.Since(now).Milliseconds()
	} else if _, remaining, _, clockErr := e.store.VerificationClock(cleanup, t); clockErr == nil {
		ev.VerifyMSUsed = job.Order.Limits.VerifyMS - remaining
	}
	ev.Digest = dispatch.EvidenceDigest(ev)
	ev.State, ev.Reason = dispatch.Evaluate(job, ev)
	ev.Digest = dispatch.EvidenceDigest(ev)
	if job.Order.SpecVersion == 2 {
		compactCandidateReceipt(&ev)
	}
	if ev.State == "succeeded" {
		err := hooks.Guard(ctx, func() error {
			if job.Order.AcceptanceMode() == "checks" {
				return e.recordCandidate(ctx, t, job.Order, ev)
			}
			return e.store.RecordDispatchResult(ctx, t, ev)
		})
		if err == nil {
			return ev, nil
		}
		if ev.Certificate != nil {
			if errors.Is(err, repository.ErrCandidateRef) {
				return s.ReconcileDispatch(cleanup, job, hooks.Guard)
			}
			if _, pending := e.store.PendingCandidate(cleanup, t); pending == nil {
				return s.ReconcileDispatch(cleanup, job, hooks.Guard)
			}
		}
		// Never publish a positive result after losing the final admission.
		ev.State, ev.Reason, ev.Verified = "blocked", "settlement_fenced", false
		ev.Digest = dispatch.EvidenceDigest(ev)
	}
	if err := e.store.RecordDispatchResult(cleanup, t, ev); err != nil {
		return dispatch.Evidence{}, errDispatchUnconfirmed
	}
	return ev, nil
}

func (s *RunSupervisor) executeDispatchOwner(ctx context.Context, run *managedRun, job dispatch.Job, hooks dispatch.Hooks, planned SessionRuntime, native *nativeDispatch, t *dispatch.Ticket, ev *dispatch.Evidence) {
	e := s.engine
	id := t.Target.SessionID
	if job.Order.SpecVersion == 2 && verifyTargetContract(ctx, e, job.Order) != nil {
		ev.Reason = "candidate_contract_changed"
		return
	}
	if err := e.dispatchEffect(ctx, hooks, *t, "session", func() error {
		return e.createDispatchSession(ctx, *t, planned)
	}); err != nil {
		return
	}
	var checkout SessionRuntime
	if err := e.dispatchEffect(ctx, hooks, *t, "checkout", func() error {
		var err error
		checkout, err = e.createDispatchCheckout(ctx, planned)
		if err != nil {
			return err
		}
		binding, err := json.Marshal(checkout)
		if err != nil {
			return err
		}
		return e.store.SetCoreMetadataKey(ctx, id, session.MetadataKeyRuntime, binding)
	}); err != nil {
		ev.Reason = "checkout_unconfirmed"
		return
	}
	baseline, err := repository.CaptureDispatchBaseline(ctx, checkout.Path)
	if err != nil {
		ev.Reason = "measurement_incomplete"
		return
	}
	if job.Order.SpecVersion == 2 {
		if err := baseline.Clean(ctx, job.Order.Candidate.BaseOID); err != nil {
			ev.Reason = "baseline_dirty"
			return
		}
		if job.Order.AcceptanceMode() == "checks" {
			if reason := e.verifyDispatch(ctx, *t, job.Order, baseline.Head(), ev); reason != "" {
				ev.Reason = reason
				return
			}
		}
	}
	ctx = session.WithDispatchTarget(ctx, *t)
	mode := session.CognitionDisabled
	if job.Order.Cognition() != "disabled" {
		mode = session.CognitionInherit
	}
	admission, err := e.store.AdmitRun(ctx, id, run.admissionID, mode, nil)
	if err != nil {
		return
	}
	start := session.RunStart{RunID: run.admissionID, Harness: t.Harness, Admission: &admission, Dispatch: t,
		Input: &protocol.Message{Role: "user", Content: job.Order.Objective}}
	var prepared *preparedRun
	if native != nil {
		prepared, err = e.prepareNativeDispatch(ctx, native, job, hooks, checkout.Path, baseline, &start)
		if err != nil {
			return
		}
	}
	var committed session.Session
	if err := hooks.Guard(ctx, func() error {
		var err error
		committed, _, err = e.store.BeginRun(ctx, id, start)
		return err
	}); err != nil {
		return
	}
	t.State, t.Target.RunID, t.Target.Epoch = "running", committed.CurrentRunID, committed.RunEpoch
	ev.Target, job.Target = t.Target, t.Target
	s.mu.Lock()
	run.runID, run.epoch = committed.CurrentRunID, committed.RunEpoch
	s.generation++
	s.mu.Unlock()
	e.noteRunStarted(id, run.runID)
	e.announceSession(ctx, id, committed.Goal)
	e.announceWorktree(id, checkout)
	e.events.publish("run.started", id, map[string]any{"startedAt": run.startedAt, "runId": run.runID})
	owner := session.RunOwner{SessionID: id, RunID: run.runID, Epoch: run.epoch}
	ctx = session.WithDispatchTarget(ctx, *t)
	outer := ctx
	workerStart := time.Now()
	if job.Order.SpecVersion == 2 {
		_, _, startedMS, clockErr := e.store.VerificationClock(ctx, *t)
		if clockErr != nil || startedMS <= 0 {
			startedMS = 1
		}
		deadline := time.UnixMilli(min(job.DeadlineMS, startedMS+job.Order.Limits.WallMS))
		var stopWorker context.CancelFunc
		ctx, stopWorker = context.WithDeadlineCause(ctx, deadline, agent.ErrRunDeadline)
		defer stopWorker()
		if prepared != nil {
			prepared.loopOpts.Deadline = deadline
		}
		ev.WallMS = max(int64(0), workerStart.UnixMilli()-startedMS)
	}
	started := hooks.Started(ctx, t.Target)
	// After BeginRun, even a refused handoff must drive the exact owner to a
	// terminal write. The native loop handles an aborted prepare without a send.
	finishWatch := s.watchDispatch(ctx, run, job, baseline)
	if prepared != nil {
		prepared.loopOpts.RecoveryOwner, prepared.loopOpts.RecoveryState = owner, committed.Retry
		prepared.loop.Store = dispatchAgentStore{agentStore{store: e.store, owner: owner, requestGuard: hooks.Guard}}
		if started != nil {
			prepared.loop.Prepare = func(context.Context, *agent.Options) error { return session.ErrFenced }
		}
		result, runErr := prepared.execute(ctx)
		ev.SettingsConfirmed = true
		ev.State, ev.Reason = "failed", "execution_failed"
		out := result.Outcome
		if started == nil && runErr == nil && out.TaskCompleted && out.Facts.Clean && out.RunID == owner.RunID && out.RunEpoch == owner.Epoch && strings.TrimSpace(result.Final) != "" {
			ev.State, ev.Reason = "succeeded", ""
			ev.FinalSHA256 = config.Digest([]byte(result.Final))
			ev.Verified = ev.FinalSHA256 == job.Order.FinalSHA256
			if job.Order.AcceptanceMode() == "report_keys" {
				keys := job.Order.Candidate.RequiredKeys
				ev.MatchedKeyBitmap = session.GoalReportBitmap(result.Final, keys)
				ev.Verified = ev.MatchedKeyBitmap == dispatch.Mask(len(keys))
			}
		}
	} else {
		e.runOMPDispatch(ctx, job, *t, hooks, checkout.Path, owner, started, ev)
	}
	peak := finishWatch()
	// Cleanup and the last witness still run after a cancellation or deadline.
	inspect, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer stop()
	var witness repository.DispatchWitness
	if job.Order.AcceptanceMode() == "checks" {
		witness, err = repository.MeasureDispatchWitness(inspect, baseline, job.Order.Spec)
		ev.Changes = witness.Changes
	} else {
		ev.Changes, err = repository.MeasureDispatchChanges(inspect, baseline, job.Order.Spec)
	}
	if err != nil || !ev.Changes.Complete {
		ev.Changes.Complete = false
		ev.State, ev.Reason = "blocked", "measurement_incomplete"
	}
	if peak != nil {
		ev.Changes.Files = max(peak.Files, ev.Changes.Files)
		ev.Changes.Bytes = max(peak.Bytes, ev.Changes.Bytes)
		ev.Changes.PatchBytes = max(peak.PatchBytes, ev.Changes.PatchBytes)
		ev.Changes.Complete = ev.Changes.Complete && peak.Complete
		ev.Changes.WithinScope = ev.Changes.WithinScope && peak.WithinScope
		ev.Changes.WithinLimits = ev.Changes.WithinLimits && peak.WithinLimits
	}
	if job.Order.SpecVersion == 2 {
		ev.WallMS += time.Since(workerStart).Milliseconds()
		if errors.Is(context.Cause(ctx), agent.ErrRunDeadline) || ev.WallMS > job.Order.Limits.WallMS {
			ev.State, ev.Reason = "failed", "budget_deadline"
			return
		}
		if prepared != nil && job.Order.WorkUnitID != "" && ev.State == "failed" && ev.Changes.Complete && ev.Changes.WithinScope && ev.Changes.WithinLimits {
			drift, readErr := e.store.DispatchDrift(inspect, job)
			if readErr != nil {
				ev.State, ev.Reason = "blocked", "measurement_incomplete"
				return
			}
			if drift != nil {
				ev.State, ev.Reason, ev.Drift = "blocked", "contract_drift", drift
				return
			}
		}
		if job.Order.AcceptanceMode() == "checks" && ev.State == "succeeded" && ev.Changes.Complete && ev.Changes.WithinScope && ev.Changes.WithinLimits && ev.CleanupConfirmed {
			if err := hooks.Guard(outer, outer.Err); err != nil {
				ev.State, ev.Reason = "blocked", verificationStop(outer, *t, err, "verification_fenced")
				return
			}
			if reason := e.sealDispatch(outer, *t, job.Order, witness, ev); reason != "" {
				ev.State, ev.Reason = "blocked", reason
			}
		}
	}
}

func (e *Engine) runOMPDispatch(ctx context.Context, job dispatch.Job, t dispatch.Ticket, hooks dispatch.Hooks, root string, owner session.RunOwner, started error, ev *dispatch.Evidence) {
	var text string
	runErr := started
	if started == nil && ctx.Err() == nil {
		ev.CleanupConfirmed, ev.UsageKnown = false, false
		text, runErr = e.executeOMPDispatch(ctx, job, t, hooks, root, ev)
	}
	status, kind := agent.StatusFailed, "protocol_error"
	switch {
	case ctx.Err() != nil:
		status, kind = agent.StatusInterrupted, "cancelled"
		if errors.Is(context.Cause(ctx), agent.ErrRunDeadline) {
			kind = "deadline"
		}
	case runErr == nil && ev.State == "succeeded" && ev.CleanupConfirmed && strings.TrimSpace(text) != "" && ev.FinalSHA256 == config.Digest([]byte(text)):
		status, kind = agent.StatusCompleted, ""
		ev.Verified = ev.FinalSHA256 == job.Order.FinalSHA256
	}
	cleanup, finish := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer finish()
	var err error
	if status == agent.StatusCompleted {
		err = hooks.Guard(ctx, func() error {
			_, err := e.store.FinishHarness(ctx, owner, status, kind, text, "")
			return err
		})
		if err != nil {
			status, kind = agent.StatusFailed, "fenced"
		}
	}
	if status != agent.StatusCompleted {
		_, err = e.store.FinishHarness(cleanup, owner, status, kind, "", "")
		if ev.State == "succeeded" {
			ev.State, ev.Reason, ev.Verified = "blocked", "external_unconfirmed", false
		}
	}
	if err == nil {
		_, err = e.store.RecordRunOutcome(cleanup, owner, status, verify.Report{}, "", status == agent.StatusCompleted, -1)
	}
	if err != nil {
		ev.State, ev.Reason, ev.Verified = "blocked", "outcome_unknown", false
	}
}
