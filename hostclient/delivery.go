package hostclient

import (
	"context"
	"encoding/hex"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) GoalCreateDelivery(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalCreateRequestV2) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalCreateDelivery, ref, p)
}

func (c *Client) DispatchMerge(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.DispatchMergeRequest) (hostapi.DispatchMergeView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchMergeView](ctx, c, hostapi.MethodDispatchMerge, ref, p)
}

func (c *Client) DispatchMerges(ctx context.Context, p hostapi.MergeQuery) (hostapi.MergePage, error) {
	return botQuery[hostapi.MergePage](ctx, c, hostapi.MethodDispatchMerges, p)
}

func (c *Client) DispatchCancelMerge(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.MergeDecision) (hostapi.DispatchMergeView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchMergeView](ctx, c, hostapi.MethodDispatchCancelMerge, ref, p)
}

func (c *Client) DispatchResolveMerge(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.MergeResolution) (hostapi.DispatchMergeView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchMergeView](ctx, c, hostapi.MethodDispatchResolveMerge, ref, p)
}

// WorktreesVerifyAndApply returns the proof needed for a human decision even
// when the checkout outcome is unknown. Never retry with a fresh command ID.
func (c *Client) WorktreesVerifyAndApply(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.WorktreesVerifyApplyRequest) (hostapi.WorktreesVerifyApplyView, *hostapi.CommandReceipt, error) {
	const method = hostapi.MethodWorktreesVerifyAndApply
	var view hostapi.WorktreesVerifyApplyView
	if err := c.requireV17(method, p.Scope, ""); err != nil {
		return view, nil, err
	}
	raw, receipt, err := callDurableP4(ctx, c, method, ref, p)
	if err != nil {
		if he, ok := hostapi.AsError(err); ok && (he.Code == hostapi.CodePreconditionFailed || he.Code == hostapi.CodeCapacityExceeded) {
			var hint struct{ Reason, Namespace, CommandID, ExpectedState, DeliveryOID, ProofDigest string }
			if json.Unmarshal(he.Details, &hint) == nil && hint.Reason == "reconciliation_required" {
				v := hostapi.WorktreesVerifyApplyView{State: hint.ExpectedState, Reason: hint.Reason, Namespace: hint.Namespace, CommandID: hint.CommandID, DeliveryOID: hint.DeliveryOID, ProofDigest: hint.ProofDigest}
				if validApplyHint(v) {
					return v, receipt, err
				}
			}
		}
		return view, receipt, err
	}
	if receipt.Phase == hostapi.PhaseSettled && json.Unmarshal(raw, &view) == nil && view.DeliveryOID == p.DeliveryOID && hostapi.ValidP4Digest(view.ProofDigest) {
		switch {
		case receipt.Outcome == hostapi.OutcomeSucceeded && receipt.DispositionRef == "" && view.State == "applied":
			return view, receipt, nil
		case receipt.Outcome == hostapi.OutcomeUnknown && (view.State == "partial" || view.State == "outcome_unknown"):
			return view, receipt, hostapi.NewError(hostapi.CodeOutcomeUnknown, "checkout requires human reconciliation")
		case receipt.Outcome == hostapi.OutcomeFailed && view.State == "unchanged":
			return view, receipt, hostapi.NewError(hostapi.CodePreconditionFailed, "checkout unchanged")
		}
	}
	return hostapi.WorktreesVerifyApplyView{}, receipt, hostapi.NewError(hostapi.CodeOutcomeUnknown, "checkout proof unavailable; reconcile the original command")
}

func (c *Client) WorktreesResolveApply(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.ApplyResolution) (hostapi.WorktreesVerifyApplyView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.WorktreesVerifyApplyView](ctx, c, hostapi.MethodWorktreesResolveApply, ref, p, p.Scope, "")
}

func validApplyHint(v hostapi.WorktreesVerifyApplyView) bool {
	if (v.State != "partial" && v.State != "outcome_unknown") || !hostapi.ValidP4ID(v.Namespace) || !hostapi.ValidP4ID(v.CommandID) || !hostapi.ValidP4Digest(v.ProofDigest) || (len(v.DeliveryOID) != 40 && len(v.DeliveryOID) != 64) {
		return false
	}
	_, err := hex.DecodeString(v.DeliveryOID)
	return err == nil
}

// WorktreesPendingApply is a read. It never retries an application to find
// the original namespace, command identity and immutable proof.
func (c *Client) WorktreesPendingApply(ctx context.Context, p hostapi.WorktreesPendingApplyRequest) (hostapi.WorktreesVerifyApplyView, error) {
	v, err := queryV17[hostapi.WorktreesVerifyApplyView](ctx, c, hostapi.MethodWorktreesPendingApply, p, p.Scope)
	if err != nil {
		return hostapi.WorktreesVerifyApplyView{}, err
	}
	if !validApplyHint(v) {
		return hostapi.WorktreesVerifyApplyView{}, hostapi.NewError(hostapi.CodeOutcomeUnknown, "invalid pending application evidence")
	}
	return v, nil
}
