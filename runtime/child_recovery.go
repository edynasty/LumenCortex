package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

type ChildRecoveryCommand = session.ChildRecoveryCommand
type ChildRecoveryResult = session.ChildRecoveryResult

const (
	ChildResume    = session.ChildResume
	ChildAbandon   = session.ChildAbandon
	ChildRestart   = session.ChildRestart
	ChildReexplore = session.ChildReexplore
)

// RecoverNativeChild is an explicit Host operation, never a tool or an Open
// callback. Resume continues the original transcript under a new Run ID/epoch.
// Abandon closes it. Restart and read-only Re-explore reserve a new identity and
// goal-only transcript. Restart preserves the original worktree. A repeated
// command observes the same result; no invocation resumes an idle parent.
func (s *RunSupervisor) RecoverNativeChild(ctx context.Context, c ChildRecoveryCommand) (ChildRecoveryResult, error) {
	if c.IsParentResume() {
		return ChildRecoveryResult{}, session.ErrRunAdmission
	}
	return s.recoverNativeChild(session.WithHostRecovery(ctx, c), c)
}

type d10RecoveryKey struct{}
type d10RecoveryPin struct {
	revision   string
	freshGrant bool
}

// RecoverNativeChildExpected shares the supervisor's authoritative admission
// path. An H2 may consume its retained H1 once; returning another H2's native
// result would incorrectly acknowledge a distinct Host intent.
func (s *RunSupervisor) RecoverNativeChildExpected(ctx context.Context, c ChildRecoveryCommand, revision string, consumeFreshGrant bool) (ChildRecoveryResult, error) {
	if revision == "" || c.IsParentResume() || (consumeFreshGrant && c.Action != ChildResume) {
		return ChildRecoveryResult{}, session.ErrRunAdmission
	}
	return s.RecoverNativeChild(context.WithValue(session.WithRecoveryRevision(ctx, c, revision), d10RecoveryKey{}, d10RecoveryPin{revision, consumeFreshGrant}), c)
}

func (e *Engine) checkD10RecoveryPin(ctx context.Context, c ChildRecoveryCommand, expected d10RecoveryPin) error {
	if expected.revision == "" {
		return nil
	}
	subject, err := e.store.NativeChildSubject(ctx, c.ParentID, c.ChildID)
	if err != nil {
		return err
	}
	if subject.RunID != c.RunID || subject.RunEpoch != c.Epoch {
		return session.ErrRunSuperseded
	}
	if subject.Revision != expected.revision {
		return session.ErrChildSubjectChanged
	}
	if expected.freshGrant {
		state, err := e.store.NativeChildGrant(ctx, c, true)
		if err != nil {
			return err
		}
		if state != "recorded" {
			return session.ErrRunAdmission
		}
	}
	return nil
}

// Internal callers do not acquire the Host's authority by entering dispatch.
func (s *RunSupervisor) recoverNativeChild(ctx context.Context, c ChildRecoveryCommand) (result ChildRecoveryResult, err error) {
	e := s.engine
	releaseEffect, admitted := e.beginWorkspaceEffect()
	if !admitted {
		return ChildRecoveryResult{}, ErrRunSupervisorClosed
	}
	defer releaseEffect()
	prior, found, err := e.store.ChildCommandResult(ctx, c)
	if err != nil {
		return ChildRecoveryResult{}, err
	}
	expected, _ := ctx.Value(d10RecoveryKey{}).(d10RecoveryPin)
	if found && prior.RunID != "" {
		if expected.freshGrant {
			return ChildRecoveryResult{}, session.ErrRunAdmission
		}
		return prior, nil
	}
	switch c.Action {
	case ChildResume:
		launch, err := e.store.ChildLaunch(ctx, c.ChildID)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		if launch == nil || launch.ParentID != c.ParentID {
			return ChildRecoveryResult{}, ErrChildLaunchContract
		}
		opts := recoveryOptions(launch)
		opts.recovery = &c
		if _, err := s.Start(ctx, c.ChildID, opts); err != nil {
			return ChildRecoveryResult{}, err
		}
	case ChildAbandon:
		lock, lockErr := e.acquireRun(ctx, c.ChildID)
		if lockErr != nil {
			return ChildRecoveryResult{}, lockErr
		}
		defer func() { err = errors.Join(err, lock.Release()) }()
		prior, found, err = e.store.ChildCommandResult(ctx, c)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		if found && prior.RunID != "" {
			return prior, nil
		}
		ctx, err = e.reconcileRecoveryOwner(ctx, c)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		if err := e.store.AbandonChild(ctx, c); err != nil {
			return ChildRecoveryResult{}, err
		}
	case ChildRestart, ChildReexplore:
		lock, lockErr := e.acquireRun(ctx, c.ChildID)
		if lockErr != nil {
			return ChildRecoveryResult{}, lockErr
		}
		defer func() { err = errors.Join(err, lock.Release()) }()
		prior, found, err = e.store.ChildCommandResult(ctx, c)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		if found && prior.RunID != "" {
			return prior, nil
		}
		old, err := e.store.ChildLaunch(ctx, c.ChildID)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		if old == nil || old.ParentID != c.ParentID {
			return ChildRecoveryResult{}, ErrChildLaunchContract
		}
		if c.Action == ChildReexplore && old.Kind != RelationSubagent {
			return ChildRecoveryResult{}, session.ErrRunAdmission
		}
		if err := e.checkD10RecoveryPin(ctx, c, expected); err != nil {
			return ChildRecoveryResult{}, err
		}
		row, err := e.store.Get(ctx, c.ChildID)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		if row.CurrentRunID != c.RunID || row.RunEpoch != c.Epoch {
			return ChildRecoveryResult{}, session.ErrRunSuperseded
		}
		capacity, err := e.reserveCapacity(ctx, c.ParentID)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		defer capacity.release()
		if row.Status != "completed" && row.Status != "failed" && row.Status != "closed" {
			return ChildRecoveryResult{}, session.ErrInvalidTransition
		}
		if err := s.startChildSuccessor(ctx, c, old, prior.SessionID, &capacity); err != nil {
			return ChildRecoveryResult{}, err
		}
	default:
		return ChildRecoveryResult{}, session.ErrRunAdmission
	}
	// BeginRun succeeded. Do not turn caller cancellation after commit into a
	// second execution: the durable command is independently retrievable.
	result, found, err = e.store.ChildCommandResult(context.WithoutCancel(ctx), c)
	if err != nil {
		return ChildRecoveryResult{}, err
	}
	if !found {
		return ChildRecoveryResult{}, session.ErrRunAdmission
	}
	return result, nil
}

// Called under the subject's run lock. Reconciliation is safe only after the
// expected owner is pinned: a stale command cannot settle a different Run.
func (e *Engine) reconcileRecoveryOwner(ctx context.Context, c ChildRecoveryCommand) (context.Context, error) {
	expected, _ := ctx.Value(d10RecoveryKey{}).(d10RecoveryPin)
	if err := e.checkD10RecoveryPin(ctx, c, expected); err != nil {
		return ctx, err
	}
	row, err := e.store.Get(ctx, c.ChildID)
	if err != nil {
		return ctx, err
	}
	if row.CurrentRunID != c.RunID || row.RunEpoch != c.Epoch {
		return ctx, session.ErrRunSuperseded
	}
	if row.Status != "running" && row.Status != "interrupted" {
		return ctx, nil
	}
	var r session.ChildReconciliation
	if expected.revision == "" {
		r, err = e.store.ReconcileNativeChild(ctx, c.ParentID, c.ChildID)
	} else {
		r, err = e.store.ReconcileNativeChildExpected(ctx, c.ParentID, c.ChildID, c.RunID, c.Epoch, expected.revision)
		if err == nil && r.RecoveryRevision != "" {
			expected.revision = r.RecoveryRevision
			ctx = context.WithValue(session.WithRecoveryRevision(ctx, c, expected.revision), d10RecoveryKey{}, expected)
		}
	}
	if err != nil {
		return ctx, err
	}
	if r.Decision == session.ChildNeedsRepair {
		return ctx, fmt.Errorf("%w: child Jobs are not quiescent", session.ErrInvalidTransition)
	}
	return ctx, nil
}

func recoveryOptions(c *session.ChildLaunchContract) AgentOptions {
	opts := AgentOptions{Source: c.Source, Policy: c.Policy, parentSessionID: c.ParentID, childAgent: c.Agent, SystemPrompt: explorePrompt, disableSubagents: true, disableMCP: true, Deadline: c.Deadline, MaxSteps: c.MaxSteps, MaxTokens: c.MaxTokens, MaxToolCallsPerStep: c.MaxToolCallsPerStep, Temperature: c.Temperature}
	if c.Kind == RelationExecution {
		opts.SystemPrompt = workerPrompt + "\n" + policyAuthority(toolset.PolicyWorkspace)
	}
	return opts
}

func (e *Engine) admitChildRecovery(ctx context.Context, id string, opts AgentOptions) (AgentOptions, error) {
	c := *opts.recovery
	if c.Action == ChildResume {
		if c.ChildID != id {
			return opts, session.ErrRunAdmission
		}
		if c.IsParentResume() {
			if err := e.store.CheckParentResume(ctx, c); err != nil {
				return opts, err
			}
		}
		var err error
		ctx, err = e.reconcileRecoveryOwner(ctx, c)
		if err != nil {
			return opts, err
		}
		if pin, ok := ctx.Value(d10RecoveryKey{}).(d10RecoveryPin); ok {
			opts.recoveryRevision = pin.revision
		}
		run, err := newRunID()
		if err != nil {
			return opts, err
		}
		a, b, err := e.store.AdmitChildRecovery(ctx, c, run)
		if err != nil {
			return opts, err
		}
		opts.admission = &a
		if ceiling := opts.proposalBudgetCeiling; ceiling != nil {
			b = intersectProposalBudget(b, *ceiling)
		}
		opts.proposalBudgetCeiling = &b
	} else {
		var admitErr error
		opts, admitErr = e.admitCognitionRun(ctx, id, opts)
		if admitErr != nil {
			return opts, admitErr
		}
	}
	// Missing or legacy Q16 evidence is never interpreted as permission to run
	// at the current model/profile default, or to re-run an auto effort judge.
	if err := e.restoreChildEffort(ctx, c.ChildID, &opts); err != nil {
		return opts, err
	}
	if c.IsParentResume() {
		if err := e.checkParentResumeEffort(ctx, opts); err != nil {
			return opts, err
		}
	}
	return opts, nil
}

func (s *RunSupervisor) startChildSuccessor(ctx context.Context, c ChildRecoveryCommand, old *session.ChildLaunchContract, reserved string, capacity *runCapacity) (err error) {
	e := s.engine
	id := reserved
	if id != "" {
		if err := e.store.CheckChildLaunch(ctx, id, nil); err != nil {
			return err
		}
	}
	if id == "" {
		id, err = newSessionID()
		if err != nil {
			return err
		}
	}
	opts := recoveryOptions(old)
	opts.recovery = &c
	if reserved == "" {
		// Verify source effort before reserving an identity or creating a checkout.
		if err := e.restoreChildEffort(ctx, c.ChildID, &opts); err != nil {
			return err
		}
	}
	if old.Kind == RelationExecution {
		origin, err := e.store.Get(ctx, c.ChildID)
		if err != nil {
			return err
		}
		opts.WorkUnits, err = e.taskUnits(origin.Goal)
		if err != nil {
			return err
		}
	}
	if reserved == "" {
		lease, lockErr := runlock.TryAcquire(e.runDir(), id)
		if lockErr != nil {
			return lockErr
		}
		defer func() { err = errors.Join(err, lease.Release()) }()
		stored := old.Workspace
		var runtime json.RawMessage
		var plan SessionRuntime
		switch old.Kind {
		case RelationExecution:
			plan, err = e.plannedWorktree(id, old.Workspace.Base)
			if err != nil {
				return err
			}
			stored = launchBinding(plan)
			plan.Kind, plan.Provisioning = runtimeWorktreeProvisioning, true
			runtime, err = json.Marshal(plan)
		case RelationSubagent:
			var parent SessionRuntime
			parent, err = e.SessionRuntime(ctx, c.ParentID)
			if err != nil {
				return err
			}
			if !launchBindingMatches(launchBinding(parent), stored) {
				return ErrChildLaunchContract
			}
			if parent.Kind == RuntimeWorktree {
				runtime, err = json.Marshal(parent)
			}
		default:
			return ErrChildLaunchContract
		}
		if err != nil {
			return err
		}
		if err := e.store.ReserveChildSuccessor(ctx, c, id, stored, runtime); err != nil {
			return err
		}
		if old.Kind == RelationExecution {
			_, receipt, provisionErr := e.provisionWorktree(ctx, id, plan)
			if provisionErr != nil {
				// The durable command already names this successor. Keep that session and
				// settle the abort under its bootstrap lock rather than deleting the row
				// and leaving the command pointing at a missing successor.
				var cleanupErr error
				switch {
				case receipt.created.Path != "":
					cleanupErr = ErrWorktreeAutoMoveUnsupported
				case receipt.attempted:
					cleanupErr = ErrWorktreeOwnership
				}
				record := provisionLaunchAbort(id, c.ParentID, receipt, provisionErr, cleanupErr)
				abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				abortErr := e.store.RecordChildLaunchAbort(abortCtx, record)
				if abortErr != nil {
					abortErr = errors.Join(session.ErrChildLaunchUnsettled, abortErr)
				}
				return errors.Join(provisionErr, cleanupErr, abortErr)
			}
		}
		if err := lease.Release(); err != nil {
			return err
		}
	}
	_, err = s.startWithCapacity(ctx, id, opts, capacity)
	return err
}
