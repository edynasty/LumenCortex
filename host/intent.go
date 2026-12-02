package host

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func handleStartIntent(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.StartIntentRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	invalid := func(message string) error { return hostapi.NewError(hostapi.CodeInvalidArgument, message) }
	if req.Mode != hostapi.ModeInteractive && req.Mode != hostapi.ModeNonInteractive {
		return nil, invalid("mode must be interactive or non_interactive")
	}
	switch req.Policy {
	case "", hostapi.PolicyReadOnly, hostapi.PolicyWorkspace, hostapi.PolicyFull:
	default:
		return nil, invalid("invalid requested policy")
	}
	switch req.Delegation {
	case "", "none", "propose", "isolated":
	default:
		return nil, invalid("invalid requested delegation")
	}
	if len(req.DeniedToolIDs) > hostapi.MaxIntentToolIDs {
		return nil, invalid("too many denied tools")
	}
	for _, id := range req.DeniedToolIDs {
		if id == "" || len(id) > hostapi.MaxIntentToolIDBytes || strings.ContainsAny(id, " \t\r\n\x00") {
			return nil, invalid("invalid denied tool ID")
		}
	}
	req.DeniedToolIDs = canonicalStrings(protocol.CanonicalToolNames(req.DeniedToolIDs))
	req.RequiredCapabilities = canonicalStrings(req.RequiredCapabilities)
	limits := runtime.HostIntentLimits{PolicyCeiling: string(h.cc.IntentAuthority.Policy), DelegationCeiling: h.cc.IntentAuthority.Delegation}
	if req.Limits != nil {
		l := req.Limits
		for _, v := range []*int{l.MaxSteps, l.MaxTokens, l.MaxToolCallsPerStep, l.MaxToolCalls, l.MaxModelRequests} {
			if !positiveBound(v, hostapi.MaxIntentCount) {
				return nil, invalid("execution count limit is out of range")
			}
		}
		if !positiveBound(l.TokenBudget, hostapi.MaxIntentTokenBudget) || !positiveBound(l.CostLimit, hostapi.MaxIntentCostMicrosUSD) {
			return nil, invalid("token or cost limit is out of range")
		}
		limits.MaxSteps, limits.MaxTokens, limits.MaxToolCallsPerStep = valueOf(l.MaxSteps), valueOf(l.MaxTokens), valueOf(l.MaxToolCallsPerStep)
		limits.Budget = config.Budget{MaxToolCalls: valueOf(l.MaxToolCalls), MaxModelRequests: valueOf(l.MaxModelRequests), TokenBudget: valueOf(l.TokenBudget), CostLimitUSD: float64(valueOf(l.CostLimit)) / 1e6}
		if *l == (hostapi.ExecutionLimits{}) {
			req.Limits = nil
		}
	}
	if req.Policy == "" {
		req.Policy = hostapi.PolicyReadOnly
	}
	if req.Delegation == "" {
		req.Delegation = "none"
	}
	opts := runtime.AgentOptions{Input: req.Input, Agent: req.AgentID, ModelRef: config.ModelRef(req.ModelRef), Effort: config.Effort(req.Effort), Policy: string(req.Policy), Interactive: req.Mode == hostapi.ModeInteractive, Delegation: req.Delegation, ToolDenylist: req.DeniedToolIDs}
	namespace, command := req.CommandNamespace, req.CommandID
	if h.cc.CommandMeta != nil {
		if namespace == "" {
			namespace = h.cc.CommandMeta.CommandNamespace
		}
		if command == "" {
			command = h.cc.CommandMeta.CommandID
		}
	}
	req.CommandNamespace, req.CommandID = "", ""
	return h.startHost(ctx, req.Scope, namespace, command, digestIntent(hostapi.MethodStartIntent, req), hostapi.CapExecutionIntent, req.RequiredCapabilities, opts, &limits)
}

func canonicalStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	values = slices.Clone(values)
	slices.Sort(values)
	return slices.Compact(values)
}

func positiveBound[T ~int | ~int64](value *T, maxValue T) bool {
	return value == nil || *value > 0 && *value <= maxValue
}
func valueOf[T any](v *T) (value T) {
	if v != nil {
		return *v
	}
	return value
}
func positivePointer[T ~int | ~int64](v T) *T {
	if v <= 0 {
		return nil
	}
	return &v
}

func publicIntent(value *runtime.HostEffectiveIntent) *hostapi.EffectiveIntent {
	if value == nil {
		return nil
	}
	mode := hostapi.ModeNonInteractive
	if value.Interactive {
		mode = hostapi.ModeInteractive
	}
	return &hostapi.EffectiveIntent{Mode: mode, Policy: hostapi.Policy(value.Policy), Delegation: value.Delegation, AgentID: value.AgentID, ModelRef: string(value.ModelRef), RequestedEffort: string(value.RequestedEffort), Effort: string(value.Effort), DeniedToolIDs: value.DeniedTools, Reductions: value.Reductions,
		Limits: hostapi.ExecutionLimits{MaxSteps: positivePointer(value.MaxSteps), MaxTokens: positivePointer(value.MaxTokens), MaxToolCallsPerStep: positivePointer(value.MaxToolCallsPerStep), MaxToolCalls: positivePointer(value.Budget.MaxToolCalls), MaxModelRequests: positivePointer(value.Budget.MaxModelRequests), TokenBudget: positivePointer(value.Budget.TokenBudget), CostLimit: positivePointer(value.CostMicrosUSD)}}
}
