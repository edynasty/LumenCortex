package runtime

import (
	"context"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

type botToolsKey struct{}
type botGrant struct{ card, proposal, routine, workspace, derive, control bool }

func WithDelegationTools(ctx context.Context, control bool) context.Context {
	grant, _ := ctx.Value(botToolsKey{}).(botGrant)
	grant.workspace, grant.derive, grant.control = true, true, control
	return context.WithValue(ctx, botToolsKey{}, grant)
}

// WithDispatchTools enables the fixed surface for an explicitly granted Goal.
// No workspace, order, or active execution is embedded in the schema.
func WithDispatchTools(ctx context.Context) context.Context {
	grant, _ := ctx.Value(botToolsKey{}).(botGrant)
	grant.workspace, grant.control = true, true
	return context.WithValue(ctx, botToolsKey{}, grant)
}

// WithSentinelTools narrows a daemon-managed private run to the requested
// decision/proposal surface. It grants nothing to other run entry points.
func WithSentinelTools(ctx context.Context, card, proposal bool) context.Context {
	if grant, _ := ctx.Value(botToolsKey{}).(botGrant); grant.routine {
		return WithRoutineTools(ctx, card && grant.card)
	}
	return context.WithValue(ctx, botToolsKey{}, botGrant{card: card, proposal: proposal})
}

// WithRoutineTools fixes an unattended run to its reviewed grant. In
// particular an empty allowlist is not the default private skill catalog.
func WithRoutineTools(ctx context.Context, allowCard bool) context.Context {
	return context.WithValue(ctx, botToolsKey{}, botGrant{routine: true, card: allowCard})
}

func botAllowlist(ctx context.Context) []string {
	grant, _ := ctx.Value(botToolsKey{}).(botGrant)
	allow := make([]string, 0, 3)
	if !grant.routine {
		allow = append(allow, "read_skill")
	}
	if grant.card {
		allow = append(allow, toolset.ToolShowCard)
	}
	if grant.proposal && !grant.routine {
		allow = append(allow, toolset.ToolProposeRoutine)
	}
	if grant.workspace {
		allow = append(allow, toolset.ToolWorkspaceList, toolset.ToolWorkspaceDispatch)
		if grant.derive {
			allow = append(allow, toolset.ToolWorkspaceOrderDerive)
		}
		if grant.control {
			allow = append(allow, toolset.ToolWorkspaceSteer, toolset.ToolWorkspaceCancel)
		}
	}
	return allow
}

func (t *botTools) SentinelSpecs() []protocol.ToolSpec { return t.sentinel }

func privateTools(set *toolset.Set, store *session.Store, opts AgentOptions, lease *session.GoalLease) *botTools {
	allow := opts.ToolAllowlist
	specs := toolset.SentinelSpecs(slices.Contains(allow, toolset.ToolShowCard), slices.Contains(allow, toolset.ToolProposeRoutine))
	if lease != nil && slices.Contains(allow, toolset.ToolWorkspaceDispatch) {
		for _, spec := range toolset.WorkspaceSpecs() {
			if slices.Contains(allow, spec.Name) {
				specs = append(specs, spec)
			}
		}
		if slices.Contains(allow, toolset.ToolWorkspaceOrderDerive) {
			specs = append(specs, toolset.DeriveOrderSpec())
		}
	}
	return &botTools{Set: set, store: store, lease: lease, guard: opts.hostStart.guard, stop: opts.ownerRun.stop,
		skills:   slices.Contains(allow, "read_skill"),
		sentinel: specs,
	}
}

func (t *botTools) WorkspaceReceipt(ctx context.Context, stage *session.SentinelStage) (string, error) {
	if t.lease == nil {
		return "", session.ErrBotAuthority
	}
	return t.store.WorkspaceReceipt(ctx, *t.lease, stage)
}

// StartBotContinuation runs the original Session without injecting fresh user
// input. BeginRun binds the claimed Turn to its decision and appends the
// trusted notice atomically; refusal never discards the existing Session.
func (s *RunSupervisor) StartBotContinuation(ctx context.Context, t session.BotTurn, sessionID string, deadline time.Time, remaining int, guard func(context.Context, func() error) error, settled func(HostRunSettlement)) (HostRunAdmission, error) {
	e := s.engine
	if e.botHome == nil || t.BotID != e.botHome.Profile.ID || t.State != "pending" || sessionID == "" ||
		t.SessionID != "" && t.SessionID != sessionID || guard == nil || settled == nil {
		return HostRunAdmission{}, session.ErrBotAuthority
	}
	if t.LeaseUntil.Before(deadline) {
		deadline = t.LeaseUntil
	}
	if remaining <= 0 || !deadline.After(time.Now()) {
		return HostRunAdmission{}, session.ErrGoalBudget
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	binding := &hostRunStart{guard: guard, settled: settled, botTurn: &t}
	opts := e.botOptions(ctx, binding, "", deadline)
	opts.MaxSteps = min(remaining, botTurnSteps)
	var capacity runCapacity
	defer capacity.release()
	_, _, err := s.start(ctx, sessionID, opts, &capacity, nil)
	return binding.admission, err
}

// A configuration edit can narrow an existing conversation, not refill it.
// Goal attempts have their own campaign ledger and per-attempt reservation.
func (e *Engine) botBudget(ctx context.Context, sessionID string, opts *AgentOptions, budget config.Budget) (config.Budget, error) {
	budget = intersectProposalBudget(budget, config.Budget{MaxModelRequests: botTurnSteps, MaxToolCalls: botTurnSteps})
	if goal := opts.hostStart.goal; goal != nil {
		budget.MaxModelRequests = min(budget.MaxModelRequests, goal.requests)
		return budget, nil
	}
	if opts.Input != "" {
		return budget, nil
	}
	spentRequests, spentTools, requests, tools, err := e.store.BotTurnRemainder(ctx, sessionID)
	if err != nil {
		return config.Budget{}, err
	}
	budget.MaxModelRequests = min(budget.MaxModelRequests-spentRequests, requests, opts.MaxSteps)
	if budget.MaxModelRequests <= 0 {
		return config.Budget{}, session.ErrGoalBudget
	}
	budget.MaxToolCalls = max(0, min(budget.MaxToolCalls-spentTools, tools))
	if budget.MaxToolCalls == 0 {
		// config.Budget treats zero as unlimited; revoke the capability instead.
		opts.ToolAllowlist = []string{}
	}
	return budget, nil
}

// The host checks current authority at both boundaries, not just at request
// admission. The SQLite writes independently recheck epoch, lease and fences.
func (s agentStore) guardSentinel(ctx context.Context, callID string, write func(context.Context) error) error {
	if s.requestGuard == nil {
		return session.ErrBotAuthority
	}
	ctx = protocol.WithToolCallID(ctx, callID)
	if s.goalLease != nil {
		ctx = session.WithGoalLease(ctx, *s.goalLease)
	} else if s.botTurn != nil {
		ctx = session.WithBotTurn(ctx, *s.botTurn, s.owner)
	}
	return s.requestGuard(ctx, func() error { return write(ctx) })
}
