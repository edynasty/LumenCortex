package runtime

import (
	"errors"
	"math"
	"slices"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/protocol"
)

var ErrHostIntentUnsupported = errors.New("an explicit Host execution constraint cannot be represented")

// HostIntentLimits is the internal admission ceiling built by the trusted embedding adapter.
// It is not decoded from the wire or used as a grant by direct Core callers.
type HostIntentLimits struct {
	PolicyCeiling, DelegationCeiling         string
	MaxSteps, MaxTokens, MaxToolCallsPerStep int
	requested                                agent.AgentGrant
	interactive                              bool
	Budget                                   config.Budget
}

type HostEffectiveIntent struct {
	Interactive                              bool
	Policy, Delegation, AgentID              string
	ModelRef                                 config.ModelRef
	RequestedEffort, Effort                  config.Effort
	MaxSteps, MaxTokens, MaxToolCallsPerStep int
	Budget                                   config.Budget
	CostMicrosUSD                            int64
	DeniedTools, Reductions                  []string
}

func (l *HostIntentLimits) constrainModel(plan *modelPlan, opts *AgentOptions) error {
	if l == nil {
		return nil
	}
	if l.MaxTokens > 0 {
		opts.MaxTokens = minPositiveLimit(opts.MaxTokens, l.MaxTokens)
		// One cap covers every candidate that might be sent, including failover.
		for _, route := range plan.candidates {
			if !route.ToolCalling {
				continue
			}
			switch route.Package {
			case "", config.PackageOpenAICompatible, config.PackageOpenAIResponses, config.PackageAnthropicMessages:
			default:
				return ErrHostIntentUnsupported
			}
			if route.OutputSet {
				opts.MaxTokens = minPositiveLimit(opts.MaxTokens, route.Output)
			}
		}
		if planner, ok := plan.models[plan.session].Client.(protocol.EffortOutputPlanner); ok && opts.Effort.IsLevel() {
			if minimum, ok := planner.MinimumOutputForEffort(string(opts.Effort)); ok && minimum > opts.MaxTokens {
				return ErrHostIntentUnsupported
			}
		}
	}
	if opts.Effort.IsLevel() && !slices.Contains(agent.WireEfforts(plan.models[plan.session].Client, plan.resolved.Efforts), opts.Effort) {
		return ErrHostIntentUnsupported
	}
	return nil
}

func (l *HostIntentLimits) constrainBudget(profile *config.ModelProfile, current config.Budget) config.Budget {
	if l == nil {
		return current
	}
	if profile != nil && profile.Budget != nil {
		current = intersectProposalBudget(current, *profile.Budget)
	}
	return intersectProposalBudget(current, l.Budget)
}

func (l *HostIntentLimits) effective(plan *modelPlan, opts AgentOptions, loop *agent.Options, original agent.AgentGrant) *HostEffectiveIntent {
	if l == nil {
		return nil
	}
	loop.MaxSteps = minPositiveLimit(loop.MaxSteps, l.MaxSteps)
	loop.MaxToolCallsPerStep = minPositiveLimit(loop.MaxToolCallsPerStep, l.MaxToolCallsPerStep)
	out := &HostEffectiveIntent{Interactive: loop.Interactive, Policy: plan.grant.Policy, Delegation: loop.Delegation, AgentID: plan.agentID, ModelRef: plan.session, RequestedEffort: opts.Effort, Effort: loop.Effort, MaxSteps: loop.MaxSteps, MaxTokens: loop.MaxTokens, MaxToolCallsPerStep: loop.MaxToolCallsPerStep, Budget: loop.Budget, DeniedTools: loop.ToolDenylist}
	if out.Delegation == "" {
		out.Delegation = "none"
	}
	if out.Effort == "" {
		out.Effort = loop.EffortDefault
		if candidate, ok := loop.CandidateEfforts[plan.session]; ok {
			out.Effort = candidate.Default
		}
	}
	if l.interactive != loop.Interactive {
		out.Reductions = append(out.Reductions, "mode")
	}
	if original.Policy != out.Policy {
		out.Reductions = append(out.Reductions, "policy")
	}
	if original.Delegation != out.Delegation {
		out.Reductions = append(out.Reductions, "delegation")
	}
	if l.MaxSteps > 0 && out.MaxSteps < l.MaxSteps {
		out.Reductions = append(out.Reductions, "maxSteps")
	}
	if l.MaxTokens > 0 && out.MaxTokens < l.MaxTokens {
		out.Reductions = append(out.Reductions, "maxTokens")
	}
	if l.MaxToolCallsPerStep > 0 && out.MaxToolCallsPerStep < l.MaxToolCallsPerStep {
		out.Reductions = append(out.Reductions, "maxToolCallsPerStep")
	}
	if l.Budget.MaxToolCalls > 0 && out.Budget.MaxToolCalls < l.Budget.MaxToolCalls {
		out.Reductions = append(out.Reductions, "maxToolCalls")
	}
	if l.Budget.MaxModelRequests > 0 && out.Budget.MaxModelRequests < l.Budget.MaxModelRequests {
		out.Reductions = append(out.Reductions, "maxModelRequests")
	}
	if l.Budget.TokenBudget > 0 && out.Budget.TokenBudget < l.Budget.TokenBudget {
		out.Reductions = append(out.Reductions, "tokenBudget")
	}
	if l.Budget.CostLimitUSD > 0 && out.Budget.CostLimitUSD < l.Budget.CostLimitUSD {
		out.Reductions = append(out.Reductions, "costLimit")
	}
	if micro := math.Round(out.Budget.CostLimitUSD * 1e6); micro > 0 && micro < math.MaxInt64 {
		out.CostMicrosUSD = int64(micro)
	}
	return out
}
