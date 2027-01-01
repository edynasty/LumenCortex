package hostclient

import (
	"context"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) GoalBudgetUpdateV2(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalBudgetUpdateRequestV2) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalBudgetUpdateV2, ref, p)
}

func (c *Client) DelegationPrepare(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.PrepareEnvelopeRequest) (hostapi.EnvelopeResult, *hostapi.CommandReceipt, error) {
	if p.Spec.ExternalFallback {
		for _, cap := range []string{hostapi.CapDispatchExternal, hostapi.CapExternalHarness, hostapi.CapDaemonDetach} {
			if err := c.require(cap); err != nil {
				return hostapi.EnvelopeResult{}, nil, err
			}
		}
	}
	return botCommand[hostapi.EnvelopeResult](ctx, c, hostapi.MethodDelegationPrepare, ref, p)
}

func (c *Client) DelegationAuthorize(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.EnvelopeCAS) (hostapi.EnvelopeResult, *hostapi.CommandReceipt, error) {
	if p.External {
		for _, cap := range []string{hostapi.CapDispatchExternal, hostapi.CapExternalHarness, hostapi.CapDaemonDetach} {
			if err := c.require(cap); err != nil {
				return hostapi.EnvelopeResult{}, nil, err
			}
		}
	}
	return botCommand[hostapi.EnvelopeResult](ctx, c, hostapi.MethodDelegationAuthorize, ref, p)
}

func (c *Client) DelegationRevoke(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.EnvelopeCAS) (hostapi.EnvelopeResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.EnvelopeResult](ctx, c, hostapi.MethodDelegationRevoke, ref, p)
}

func (c *Client) DelegationList(ctx context.Context, p hostapi.EnvelopeQuery) (hostapi.EnvelopePage, error) {
	return botQuery[hostapi.EnvelopePage](ctx, c, hostapi.MethodDelegationList, p)
}

func (c *Client) WorktreesDispatchHolds(ctx context.Context, p hostapi.DispatchHoldQuery) (hostapi.DispatchHoldPage, error) {
	return queryV17[hostapi.DispatchHoldPage](ctx, c, hostapi.MethodWorktreesDispatchHolds, p, p.Scope)
}

func (c *Client) WorktreesResolveDispatchHold(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.DispatchHoldResolution) (hostapi.DispatchHoldReceipt, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.DispatchHoldReceipt](ctx, c, hostapi.MethodWorktreesResolveDispatchHold, ref, p, p.Scope, "")
}

func (c *Client) HubRespawnDriftedTask(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.HubRespawnDriftedRequest) (hostapi.HubCommandOutcomeView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.HubCommandOutcomeView](ctx, c, hostapi.MethodHubRespawnDriftedTask, ref, p, p.Scope, "")
}
