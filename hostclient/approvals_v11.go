// Package hostclient is the client side of the Stable Host Contract: the typed 1.1 approval methods.
//
// Each method first checks the negotiated capability: a 1.0 server reports none of these, and a client
// that required one never reaches the call. The server never falls back to a weaker approval for a
// request that names a generation.
package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ApproveCurrentChecks approves the project's current check set under a new epoch, bound to the approval
// generation it names (setDigest, expectedEpoch, expectedState). A generation that changed is
// PRECONDITION_FAILED and nothing is approved; read the view again.
func (c *Client) ApproveCurrentChecks(ctx context.Context, req hostapi.ApproveCurrentChecksRequest) (hostapi.CheckApprovalView, error) {
	if err := c.requireCapability(hostapi.CapChecksApproveCurrent); err != nil {
		return hostapi.CheckApprovalView{}, err
	}
	return callAs[hostapi.CheckApprovalView](ctx, c, hostapi.MethodApproveCurrentChecks, req)
}

// ChecksSessionView reads one session's checks and, per check, the acceptance target a person's
// acceptance must name. A check with no target reports why it cannot be accepted now.
func (c *Client) ChecksSessionView(ctx context.Context, sessionID string) (hostapi.SessionChecksView, error) {
	if err := c.requireCapability(hostapi.CapChecksSessionRead); err != nil {
		return hostapi.SessionChecksView{}, err
	}
	return callAs[hostapi.SessionChecksView](ctx, c, hostapi.MethodSessionChecks, hostapi.SessionChecksRequest{Scope: c.Session(sessionID)})
}

// AcceptCheckResult records a person's acceptance of one session check at the definition, approval epoch
// and workspace fingerprint the client was shown. It is evidence only: it approves no project rule,
// completes no task and starts nothing. A mismatch is PRECONDITION_FAILED and nothing is written.
func (c *Client) AcceptCheckResult(ctx context.Context, req hostapi.AcceptCheckResultRequest) (hostapi.CheckAcceptanceView, error) {
	if err := c.requireCapability(hostapi.CapChecksAcceptResult); err != nil {
		return hostapi.CheckAcceptanceView{}, err
	}
	return callAs[hostapi.CheckAcceptanceView](ctx, c, hostapi.MethodAcceptCheckResult, req)
}

// WorkflowSummary reads the session's workflow: its identity, current action, gates, Task State
// revision, pending edits and run identity. Present is false for a session without a workflow.
func (c *Client) WorkflowSummary(ctx context.Context, sessionID string) (hostapi.WorkflowView, error) {
	if err := c.requireCapability(hostapi.CapWorkflowRead); err != nil {
		return hostapi.WorkflowView{}, err
	}
	return callAs[hostapi.WorkflowView](ctx, c, hostapi.MethodWorkflowSummary, hostapi.WorkflowSummaryRequest{Scope: c.Session(sessionID)})
}

// ApproveWorkflowGate decides one human gate of the session's workflow, bound to the workflow, action,
// Task State revision and run identity the client was shown. The approval writes the next Task State
// version only: it starts no model and settles nothing. A mismatch is PRECONDITION_FAILED (STALE_EPOCH
// for the run identity).
func (c *Client) ApproveWorkflowGate(ctx context.Context, req hostapi.ApproveWorkflowGateRequest) (hostapi.WorkflowView, error) {
	if err := c.requireCapability(hostapi.CapWorkflowApprove); err != nil {
		return hostapi.WorkflowView{}, err
	}
	return callAs[hostapi.WorkflowView](ctx, c, hostapi.MethodApproveWorkflowGate, req)
}
