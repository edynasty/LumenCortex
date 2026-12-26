package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
)

func (c *subagentController) RecoveryPlan(ctx context.Context, after string) (any, error) {
	return c.supervisor.engine.store.ParentRecoveryPlan(ctx, c.parentID, after)
}

type NativeChildRecoveryPlanEntry = session.NativeChildRecoveryPlanEntry

func (e *Engine) NativeChildRecoveryPlan(ctx context.Context, parentID, after string) ([]NativeChildRecoveryPlanEntry, error) {
	return e.store.NativeChildRecoveryPlan(ctx, parentID, after)
}

// Resume is deliberately not RecoverNativeChild: a model neither speaks for the
// Host nor owns an idle parent. No callback, tool argument or persisted hint
// can create a live parent Run or supply a Host grant.
func (c *subagentController) Resume(ctx context.Context, childID string, epoch int64) (any, error) {
	d, ok := session.ParentResumeDispatchFrom(ctx)
	parent := c.parentOpts
	if !ok || parent.disableSubagents || parent.parentSessionID != "" || parent.ownerRun == nil || parent.admission == nil || parent.admission.SessionID != c.parentID || parent.admission.RunID != d.Ref.ParentRunID {
		return nil, session.ErrRunAdmission
	}
	s := c.supervisor
	e := s.engine
	launch, err := e.store.ChildLaunch(ctx, childID)
	if err != nil {
		return nil, err
	}
	if launch == nil || launch.ParentID != c.parentID {
		return nil, ErrChildLaunchContract
	}
	switch launch.Kind {
	case RelationSubagent:
		if !d.CanExplore {
			return nil, session.ErrRunAdmission
		}
	case RelationExecution:
		if !d.CanExecute {
			return nil, session.ErrRunAdmission
		}
	default:
		return nil, ErrChildLaunchContract
	}
	row, err := e.store.Get(ctx, childID)
	if err != nil {
		return nil, err
	}
	if row.RunEpoch != epoch {
		return nil, session.ErrRunSuperseded
	}
	cmd := session.NewParentResumeCommand(c.parentID, childID, row.CurrentRunID, epoch, d.Ref)
	opts := inheritChildExecution(recoveryOptions(launch), parent)
	opts.ownerRun = parent.ownerRun
	opts.recovery = &cmd
	opts.MaxTokens = minPositiveLimit(parent.MaxTokens, launch.MaxTokens)
	if launch.Deadline != nil && (opts.Deadline == nil || launch.Deadline.Before(*opts.Deadline)) {
		opts.Deadline = launch.Deadline
	}
	if err := capChildToolDeadline(ctx, &opts); err != nil {
		return nil, err
	}
	opts.ToolDenylist = append([]string(nil), parent.ToolDenylist...)
	opts.proposalBudgetCeiling = &d.Budget
	if _, err := s.Start(ctx, childID, opts); err != nil {
		return nil, err
	}
	r, found, err := e.store.ChildCommandResult(context.WithoutCancel(ctx), cmd)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, session.ErrRunAdmission
	}
	return r, nil
}

// A resume cannot raise effort to a new parent default. Refuse a restored
// request incompatible with this dispatch's current grant before client construction.
func (e *Engine) checkParentResumeEffort(ctx context.Context, opts AgentOptions) error {
	d, ok := session.ParentResumeDispatchFrom(ctx)
	if !ok || opts.restoredEffort == nil {
		return session.ErrRunAdmission
	}
	x, err := e.store.Execution(ctx, d.Ref.ExecutionID)
	if err != nil {
		return err
	}
	r, err := e.store.Request(ctx, x.RequestID)
	if err != nil {
		return err
	}
	if r.State != session.RequestAnswered || r.Purpose != session.PurposeMain || r.Effort == nil {
		return ErrChildLaunchContract
	}
	in := opts.childEffortInputs
	// restoreChildEffort already checked the original reservation, route and
	// current policy. Never recompute the child's effort from a new parent.
	configured := opts.restoredEffort.ChildSource == session.ChildEffortProfile && opts.restoredEffort.ChildRequested.IsLevel()
	cap := config.MinEffort(in.Max, parentDispatchCeiling(r.Effort, configured))
	eff := opts.restoredEffort.Effective
	if (in.Lock != "" && eff != in.Lock) || (eff.IsLevel() && cap.IsLevel() && config.MinEffort(eff, cap) != eff) {
		return ErrChildLaunchContract
	}
	return nil
}
