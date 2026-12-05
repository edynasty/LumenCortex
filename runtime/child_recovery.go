package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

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

// Internal callers do not acquire the Host's authority by entering dispatch.
func (s *RunSupervisor) recoverNativeChild(ctx context.Context, c ChildRecoveryCommand) (ChildRecoveryResult, error) {
	e := s.engine
	prior, found, err := e.store.ChildCommandResult(ctx, c)
	if err != nil {
		return ChildRecoveryResult{}, err
	}
	if found && prior.RunID != "" {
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
	case ChildAbandon, ChildRestart, ChildReexplore:
		lock, err := e.acquireRun(ctx, c.ChildID)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		defer lock.Release()
		prior, found, err = e.store.ChildCommandResult(ctx, c)
		if err != nil {
			return ChildRecoveryResult{}, err
		}
		if found && prior.RunID != "" {
			return prior, nil
		}
		if err := e.reconcileRecoveryOwner(ctx, c); err != nil {
			return ChildRecoveryResult{}, err
		}
		if c.Action == ChildAbandon {
			if err := e.store.AbandonChild(ctx, c); err != nil {
				return ChildRecoveryResult{}, err
			}
		} else if err := s.startChildSuccessor(ctx, c, prior.SessionID); err != nil {
			return ChildRecoveryResult{}, err
		}
	default:
		return ChildRecoveryResult{}, session.ErrRunAdmission
	}
	// BeginRun succeeded. Do not turn caller cancellation after commit into a
	// second execution: the durable command is independently retrievable.
	result, found, err := e.store.ChildCommandResult(context.WithoutCancel(ctx), c)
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
func (e *Engine) reconcileRecoveryOwner(ctx context.Context, c ChildRecoveryCommand) error {
	row, err := e.store.Get(ctx, c.ChildID)
	if err != nil {
		return err
	}
	if row.CurrentRunID != c.RunID || row.RunEpoch != c.Epoch {
		return session.ErrRunSuperseded
	}
	if row.Status != "running" && row.Status != "interrupted" {
		return nil
	}
	r, err := e.store.ReconcileNativeChild(ctx, c.ParentID, c.ChildID)
	if err != nil {
		return err
	}
	if r.Decision == session.ChildNeedsRepair {
		return fmt.Errorf("%w: child Jobs are not quiescent", session.ErrInvalidTransition)
	}
	return nil
}

func recoveryOptions(c *session.ChildLaunchContract) AgentOptions {
	opts := AgentOptions{Policy: c.Policy, parentSessionID: c.ParentID, childAgent: c.Agent, SystemPrompt: explorePrompt, disableSubagents: true, disableMCP: true, Deadline: c.Deadline, MaxSteps: c.MaxSteps, MaxTokens: c.MaxTokens, MaxToolCallsPerStep: c.MaxToolCallsPerStep, Temperature: c.Temperature}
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
		if err := e.reconcileRecoveryOwner(ctx, c); err != nil {
			return opts, err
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
		r, found, err := e.store.ChildCommandResult(ctx, c)
		if err != nil {
			return opts, err
		}
		if !found || r.SessionID != id || r.RunID != "" {
			return opts, session.ErrRunAdmission
		}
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

func (s *RunSupervisor) startChildSuccessor(ctx context.Context, c ChildRecoveryCommand, reserved string) error {
	e := s.engine
	old, err := e.store.ChildLaunch(ctx, c.ChildID)
	if err != nil {
		return err
	}
	if old == nil || old.ParentID != c.ParentID {
		return ErrChildLaunchContract
	}
	if c.Action == ChildReexplore && old.Kind != RelationSubagent {
		return session.ErrRunAdmission
	}
	capacity, err := e.reserveCapacity(ctx, c.ParentID)
	if err != nil {
		return err
	}
	defer capacity.release()
	id := reserved
	if id == "" {
		id, err = newSessionID()
		if err != nil {
			return err
		}
	}
	// Verify source Effort before reserving an identity or creating a checkout.
	opts := recoveryOptions(old)
	opts.recovery = &c
	if err := e.restoreChildEffort(ctx, c.ChildID, &opts); err != nil {
		return err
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
		lease, err := runlock.TryAcquire(e.runDir(), id)
		if err != nil {
			return err
		}
		held := true
		defer func() {
			if held {
				_ = lease.Release()
			}
		}()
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
				releaseErr := lease.Release()
				held = false
				if releaseErr != nil {
					return errors.Join(provisionErr, releaseErr)
				}
				_, cleanErr := e.deleteSession(context.WithoutCancel(ctx), id, WorktreeCleanup{}, true, &receipt, nil)
				var abortErr error
				if cleanErr != nil {
					checkoutCreated := receipt.created.Path != ""
					recommended := "verify_no_checkout_exists_then_discard_keep_branch"
					if checkoutCreated {
						recommended = "dispose_checkout_and_registration_locally_then_discard_keep_branch"
					}
					abortErr = e.recordChildLaunchAbort(context.WithoutCancel(ctx), session.ChildLaunchAbort{
						SessionID:                      id,
						ParentSessionID:                c.ParentID,
						Stage:                          session.ChildLaunchAbortStageProvisionBinding,
						Cause:                          provisionErr.Error(),
						CleanupError:                   cleanErr.Error(),
						WorktreePath:                   cmp.Or(receipt.created.Path, plan.Path),
						Branch:                         cmp.Or(receipt.created.Branch, plan.Branch),
						Base:                           cmp.Or(receipt.created.Base, plan.Base),
						Head:                           receipt.created.Head,
						CheckoutCreated:                checkoutCreated,
						BindingCommitted:               false,
						RequiresLocalDisposal:          checkoutCreated,
						RequiresRegistrationResolution: checkoutCreated,
						RecommendedCleanup:             recommended,
					})
				}
				return errors.Join(provisionErr, cleanErr, abortErr)
			}
		}
		if err := lease.Release(); err != nil {
			return err
		}
		held = false
	}
	_, err = s.startWithCapacity(ctx, id, opts, &capacity)
	return err
}
