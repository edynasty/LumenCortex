package hostclient

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireV15(names ...string) error {
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor < 5 {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.5")
	}
	for _, name := range names {
		if err := c.require(name); err != nil {
			return err
		}
	}
	return nil
}

func callV15[Resp any](ctx context.Context, c *Client, method string, req any, caps ...string) (Resp, error) {
	if err := c.requireV15(caps...); err != nil {
		var zero Resp
		return zero, err
	}
	return callAs[Resp](ctx, c, method, req)
}

// SessionContextWindow reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) SessionContextWindow(ctx context.Context, req hostapi.ContextWindowRequest) (hostapi.ContextWindowView, error) {
	return callV15[hostapi.ContextWindowView](ctx, c, hostapi.MethodSessionContextWindow, req, hostapi.CapSessionContextWindow, hostapi.CapSessionsRead)
}

// SessionContextGraph reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) SessionContextGraph(ctx context.Context, req hostapi.ContextGraphRequest) (hostapi.ContextGraphView, error) {
	caps := []string{hostapi.CapSessionContextGraph, hostapi.CapSessionsRead}
	if req.IncludeExperience {
		caps = append(caps, hostapi.CapSessionContextExperience)
	}
	return callV15[hostapi.ContextGraphView](ctx, c, hostapi.MethodSessionContextGraph, req, caps...)
}

// VerificationGet reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) VerificationGet(ctx context.Context, req hostapi.VerificationGetRequest) (hostapi.VerificationView, error) {
	return callV15[hostapi.VerificationView](ctx, c, hostapi.MethodVerificationGet, req, hostapi.CapVerificationRead, hostapi.CapSessionsRead)
}

// RecoveryChildPlan reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) RecoveryChildPlan(ctx context.Context, req hostapi.RecoveryChildPlanRequest) (hostapi.RecoveryChildPlanResult, error) {
	return callV15[hostapi.RecoveryChildPlanResult](ctx, c, hostapi.MethodRecoveryChildPlan, req, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead)
}

// RecoveryChildEffects reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) RecoveryChildEffects(ctx context.Context, req hostapi.RecoveryChildEffectsRequest) (hostapi.RecoveryChildEffectsResult, error) {
	return callV15[hostapi.RecoveryChildEffectsResult](ctx, c, hostapi.MethodRecoveryChildEffects, req, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead)
}

// RecoveryChildInspections reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) RecoveryChildInspections(ctx context.Context, req hostapi.RecoveryChildInspectionsRequest) (hostapi.RecoveryChildInspectionsResult, error) {
	return callV15[hostapi.RecoveryChildInspectionsResult](ctx, c, hostapi.MethodRecoveryChildInspections, req, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead)
}

// RecoveryChildInspection reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) RecoveryChildInspection(ctx context.Context, req hostapi.RecoveryChildInspectionRequest) (hostapi.RecoveryChildInspectionResult, error) {
	return callV15[hostapi.RecoveryChildInspectionResult](ctx, c, hostapi.MethodRecoveryChildInspection, req, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead)
}

// RecoveryChildReadObservation reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) RecoveryChildReadObservation(ctx context.Context, req hostapi.RecoveryChildReadObservationRequest) (hostapi.RecoveryChildReadObservationResult, error) {
	return callV15[hostapi.RecoveryChildReadObservationResult](ctx, c, hostapi.MethodRecoveryChildReadObservation, req, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead)
}

// RecoveryChildDecision reads the requested Host API 1.5 projection without opening a workspace.
func (c *Client) RecoveryChildDecision(ctx context.Context, req hostapi.RecoveryChildDecisionRequest) (hostapi.RecoveryChildDecisionResult, error) {
	return callV15[hostapi.RecoveryChildDecisionResult](ctx, c, hostapi.MethodRecoveryChildDecision, req, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead, hostapi.CapExecutionRead)
}

type durableRecoveryTransport interface {
	CallWithReceipt(context.Context, string, json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error)
}

func recoveryHostIdentity(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 128
}

// callRecovery sends one explicitly identified command. Callers must persist the exact reference
// and normalized request before submission. An uncertain response must be reconciled, not retried
// under a fresh identity. The typed result represents the action, not terminal child success.
func callRecovery[Resp any](ctx context.Context, c *Client, method, verbCap string, ref hostapi.RecoveryCommandRef, req any) (Resp, *hostapi.CommandReceipt, error) {
	var out Resp
	if c.handshake.Transport != hostapi.TransportDaemon {
		return out, nil, hostapi.NewError(hostapi.CodeNotSupported, "recovery commands require daemon transport")
	}
	if err := c.requireV15(hostapi.CapRecoveryChild, verbCap, hostapi.CapRecoveryChildRead,
		hostapi.CapSessionsRead, hostapi.CapSubagentsRead, hostapi.CapExecutionRead, hostapi.CapReceiptsDurable); err != nil {
		return out, nil, err
	}
	if !recoveryHostIdentity(ref.CommandNamespace) || !recoveryHostIdentity(ref.CommandID) {
		return out, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "an explicit recovery command namespace and ID are required")
	}
	t, ok := c.t.(durableRecoveryTransport)
	if !ok {
		return out, nil, hostapi.NewError(hostapi.CodeNotSupported, "transport cannot return durable command receipts")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return out, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "the recovery request cannot be encoded")
	}
	ctx = WithCommand(ctx, hostapi.IPCCommandMeta{
		CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID,
	})
	raw, receipt, err := t.CallWithReceipt(ctx, method, body)
	if err != nil {
		return out, nil, asHostError(err)
	}
	if receipt == nil || receipt.Durability != hostapi.ReceiptDurabilityDurable ||
		receipt.CommandNamespace != ref.CommandNamespace || receipt.CommandID != ref.CommandID {
		return out, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "no matching durable recovery receipt; reconcile the original command")
	}
	if receipt.Phase == hostapi.PhaseRejected && receipt.Error != nil {
		return out, receipt, receipt.Error
	}
	// An admitted receipt may describe a reservation, admitted successor, or pending settlement.
	// Only a clean settled success is authoritative. A disposition reference
	// marks a special state that must be reconciled, not a normal result.
	if receipt.Phase != hostapi.PhaseSettled || receipt.Outcome != hostapi.OutcomeSucceeded || receipt.DispositionRef != "" {
		return out, receipt, hostapi.NewError(hostapi.CodeOutcomeUnknown, "recovery receipt has no settled successful command disposition; reconcile the original command")
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(raw, &shape); err != nil || shape == nil {
		return out, receipt, hostapi.NewError(hostapi.CodeOutcomeUnknown, "cannot decode recovery result; reconcile the original command")
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		var zero Resp
		return zero, receipt, hostapi.NewError(hostapi.CodeOutcomeUnknown, "cannot decode recovery result; reconcile the original command")
	}
	return out, receipt, nil
}

// RecoveryChildInspect submits only the explicitly identified inspect action; it does not retry.
func (c *Client) RecoveryChildInspect(ctx context.Context, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildInspectRequest) (hostapi.RecoveryChildInspectResult, *hostapi.CommandReceipt, error) {
	return callRecovery[hostapi.RecoveryChildInspectResult](ctx, c, hostapi.MethodRecoveryChildInspect, hostapi.CapRecoveryChildInspect, ref, req)
}

// RecoveryChildReview submits only the explicitly identified review action; it does not retry.
func (c *Client) RecoveryChildReview(ctx context.Context, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReviewRequest) (hostapi.RecoveryChildReviewResult, *hostapi.CommandReceipt, error) {
	return callRecovery[hostapi.RecoveryChildReviewResult](ctx, c, hostapi.MethodRecoveryChildReview, hostapi.CapRecoveryChildReview, ref, req)
}

// RecoveryChildReconcile submits only the explicitly identified reconcile action; it does not retry.
func (c *Client) RecoveryChildReconcile(ctx context.Context, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReconcileRequest) (hostapi.RecoveryChildReconcileResult, *hostapi.CommandReceipt, error) {
	return callRecovery[hostapi.RecoveryChildReconcileResult](ctx, c, hostapi.MethodRecoveryChildReconcile, hostapi.CapRecoveryChildReconcile, ref, req)
}

// RecoveryChildAuthorize submits only the explicitly identified authorize action; it does not retry.
func (c *Client) RecoveryChildAuthorize(ctx context.Context, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildAuthorizeRequest) (hostapi.RecoveryChildAuthorizeResult, *hostapi.CommandReceipt, error) {
	return callRecovery[hostapi.RecoveryChildAuthorizeResult](ctx, c, hostapi.MethodRecoveryChildAuthorize, hostapi.CapRecoveryChildAuthorize, ref, req)
}

// RecoveryChildRecover submits only the explicitly identified recover action; it does not retry.
func (c *Client) RecoveryChildRecover(ctx context.Context, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildRecoverRequest) (hostapi.RecoveryChildRecoverResult, *hostapi.CommandReceipt, error) {
	if c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.RecoveryChildRecoverResult{}, nil, hostapi.NewError(hostapi.CodeNotSupported, "recovery commands require daemon transport")
	}
	capability := recoveryActionCapability(req.Action)
	if capability == "" {
		return hostapi.RecoveryChildRecoverResult{}, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "unknown recovery action")
	}
	if err := c.requireV15(capability); err != nil {
		return hostapi.RecoveryChildRecoverResult{}, nil, err
	}
	return callRecovery[hostapi.RecoveryChildRecoverResult](ctx, c, hostapi.MethodRecoveryChildRecover, hostapi.CapRecoveryChildRecover, ref, req)
}

func recoveryActionCapability(action string) string {
	switch action {
	case "resume", "restart", "re-explore":
		return hostapi.CapExecutionIntent
	case "abandon":
		return hostapi.CapStopRun
	default:
		return ""
	}
}
