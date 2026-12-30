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
	if err := rejectLegacyHarnessFields(h.cc.HostAPIMinor, raw, req.Harness); err != nil {
		return nil, err
	}
	return startHostIntent(ctx, h, req, nil, raw)
}

// Like the other additive constraints, even an empty serviceTier member is
// unknown to an older contract. Inspect decoded names, including escaped ones.
func rejectLegacyServiceTier(minor int, raw json.RawMessage) error {
	if minor >= hostapi.StartServiceTierMinor {
		return nil
	}
	var fields struct {
		ServiceTier json.RawMessage `json:"serviceTier"`
		Intent      struct {
			ServiceTier json.RawMessage `json:"serviceTier"`
		} `json:"intent"`
	}
	if json.Unmarshal(raw, &fields) != nil || fields.ServiceTier != nil || fields.Intent.ServiceTier != nil {
		return hostapi.NewError(hostapi.CodeNotSupported, "serviceTier requires Host API 1.13 on a local daemon")
	}
	return nil
}

func startHostIntent(ctx context.Context, h *callEnv, req hostapi.StartIntentRequest, debug *runtime.AgentDebugOptions, raw json.RawMessage) (any, error) {
	invalid := func(message string) error { return hostapi.NewError(hostapi.CodeInvalidArgument, message) }
	if err := rejectLegacyServiceTier(h.cc.HostAPIMinor, raw); err != nil {
		return nil, err
	}
	if req.ServiceTier != "" && h.cc.TransportKind != hostapi.TransportDaemon {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "serviceTier requires a local daemon")
	}
	if err := hostapi.CheckStartServiceTier(req.Harness, req.ServiceTier); err != nil {
		return nil, err
	}
	if req.Mode != hostapi.ModeInteractive && req.Mode != hostapi.ModeNonInteractive {
		return nil, invalid("mode must be interactive or non_interactive")
	}
	external := externalHarness(req.Harness)
	if external {
		if h.cc.TransportKind != hostapi.TransportDaemon || h.cc.HostAPIMinor < 10 {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		if debug != nil || req.Mode != hostapi.ModeInteractive || req.AgentID != "" || req.ModelRef != "" || req.Effort != "" || req.Policy != "" || req.Delegation != "" || req.Limits != nil || len(req.DeniedToolIDs) != 0 {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "external execution requires an interactive turn without native execution settings")
		}
		if !validHarnessSettings(req.HarnessSettings) || !validContextPaths(req.HarnessPaths) {
			return nil, invalid("invalid harness settings or paths")
		}
	} else if (req.Harness != "" && req.Harness != "lcx") || req.HarnessSettings != nil || req.HarnessPaths != nil {
		return nil, invalid("invalid harness or external-only options")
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
	if err := validateIntentBounds(req.DeniedToolIDs, req.Limits); err != nil {
		return nil, err
	}
	req.DeniedToolIDs = canonicalStrings(protocol.CanonicalToolNames(req.DeniedToolIDs))
	req.RequiredCapabilities = canonicalStrings(req.RequiredCapabilities)
	limits := runtime.HostIntentLimits{PolicyCeiling: string(h.cc.IntentAuthority.Policy), DelegationCeiling: h.cc.IntentAuthority.Delegation}
	if req.Limits != nil {
		l := req.Limits
		limits.MaxSteps, limits.MaxTokens, limits.MaxToolCallsPerStep = valueOf(l.MaxSteps), valueOf(l.MaxTokens), valueOf(l.MaxToolCallsPerStep)
		limits.Budget = config.Budget{MaxToolCalls: valueOf(l.MaxToolCalls), MaxModelRequests: valueOf(l.MaxModelRequests), TokenBudget: valueOf(l.TokenBudget), CostLimitUSD: float64(valueOf(l.CostLimit)) / 1e6}
		if *l == (hostapi.ExecutionLimits{}) {
			req.Limits = nil
		}
	}
	if external {
		// Preserve StartIntent receipt identity without claiming native policy.
		limits = runtime.HostIntentLimits{}
	} else {
		if req.Policy == "" {
			req.Policy = hostapi.PolicyReadOnly
		}
		if req.Delegation == "" {
			req.Delegation = "none"
		}
	}
	opts := runtime.AgentOptions{Input: req.Input, Agent: req.AgentID, ModelRef: config.ModelRef(req.ModelRef), Effort: config.Effort(req.Effort), Policy: string(req.Policy), Interactive: req.Mode == hostapi.ModeInteractive, Delegation: req.Delegation, ToolDenylist: req.DeniedToolIDs}
	opts.ManualModel = req.ModelRef != ""
	opts.ServiceTier = req.ServiceTier
	opts.Harness, opts.HarnessSettings, opts.HarnessPaths = req.Harness, harnessSettings(req.HarnessSettings), req.HarnessPaths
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
	if debug != nil {
		if h.p4 == nil || h.p4.method.Name != hostapi.MethodDebugAgentStart || h.cc.SensitiveDigest == nil {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		digest := h.cc.SensitiveDigest(h.p4.method.Name, canonicalIntentPreimage(h.p4.method.Name, raw, h.p4.required))
		if digest == "" {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		opts.Debug = debug
		return h.startHost(ctx, req.Scope, namespace, command, digest, hostapi.CapAgentDebugStart, h.p4.required, opts, &limits)
	}
	return h.startHost(ctx, req.Scope, namespace, command, digestIntent(hostapi.MethodStartIntent, req), hostapi.CapExecutionIntent, req.RequiredCapabilities, opts, &limits)
}

// validateIntentBounds is the single static envelope for denied tool IDs and execution limits,
// shared by the interactive start path and the 1.6 wire admission. Order and messages are stable.
func validateIntentBounds(ids []string, l *hostapi.ExecutionLimits) error {
	invalid := func(message string) error { return hostapi.NewError(hostapi.CodeInvalidArgument, message) }
	if len(ids) > hostapi.MaxIntentToolIDs {
		return invalid("too many denied tools")
	}
	for _, id := range ids {
		if id == "" || len(id) > hostapi.MaxIntentToolIDBytes || strings.ContainsAny(id, " \t\r\n\x00") {
			return invalid("invalid denied tool ID")
		}
	}
	if l != nil {
		for _, v := range []*int{l.MaxSteps, l.MaxTokens, l.MaxToolCallsPerStep, l.MaxToolCalls, l.MaxModelRequests} {
			if !positiveBound(v, hostapi.MaxIntentCount) {
				return invalid("execution count limit is out of range")
			}
		}
		if !positiveBound(l.TokenBudget, hostapi.MaxIntentTokenBudget) || !positiveBound(l.CostLimit, hostapi.MaxIntentCostMicrosUSD) {
			return invalid("token or cost limit is out of range")
		}
	}
	return nil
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
