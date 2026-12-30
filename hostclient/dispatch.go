package hostclient

import (
	"context"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) BotWorkspaceList(ctx context.Context, req hostapi.DispatchPageRequest) (hostapi.BoundWorkspaces, error) {
	return botQuery[hostapi.BoundWorkspaces](ctx, c, hostapi.MethodBotWorkspaceList, req)
}

func (c *Client) DispatchHarnesses(ctx context.Context, req hostapi.DispatchHarnessRequest) (hostapi.DispatchHarnessesView, error) {
	return botQuery[hostapi.DispatchHarnessesView](ctx, c, hostapi.MethodDispatchHarnesses, req)
}

func (c *Client) DispatchGet(ctx context.Context, req hostapi.DispatchGetRequest) (hostapi.DispatchView, error) {
	return botQuery[hostapi.DispatchView](ctx, c, hostapi.MethodDispatchGet, req)
}

func (c *Client) DispatchList(ctx context.Context, req hostapi.DispatchPageRequest) (hostapi.DispatchListView, error) {
	return botQuery[hostapi.DispatchListView](ctx, c, hostapi.MethodDispatchList, req)
}

func (c *Client) DispatchWorkOrder(ctx context.Context, req hostapi.WorkOrderRequest) (hostapi.WorkOrderPage, error) {
	return botQuery[hostapi.WorkOrderPage](ctx, c, hostapi.MethodDispatchWorkOrder, req)
}

func (c *Client) DispatchEvidence(ctx context.Context, req hostapi.DispatchGetRequest) (hostapi.DispatchEvidenceView, error) {
	return botQuery[hostapi.DispatchEvidenceView](ctx, c, hostapi.MethodDispatchEvidence, req)
}

func (c *Client) DispatchEffects(ctx context.Context, req hostapi.DispatchGetRequest) (hostapi.DispatchEffectsView, error) {
	return botQuery[hostapi.DispatchEffectsView](ctx, c, hostapi.MethodDispatchEffects, req)
}

func (c *Client) DispatchHistory(ctx context.Context, req hostapi.DispatchGetRequest) (hostapi.DispatchHistoryView, error) {
	return botQuery[hostapi.DispatchHistoryView](ctx, c, hostapi.MethodDispatchHistory, req)
}

func (c *Client) DispatchPrepareOrder(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.PrepareOrderRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchPrepareOrder, ref, req)
}

func (c *Client) DispatchAuthorize(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.OrderDecisionRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchAuthorize, ref, req)
}

func (c *Client) DispatchRevoke(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.OrderDecisionRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchRevoke, ref, req)
}

func (c *Client) DispatchInstruction(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DispatchInstructionRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchInstruction, ref, req)
}

func (c *Client) DispatchProbe(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DispatchHarnessRequest) (hostapi.DispatchHarnessView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchHarnessView](ctx, c, hostapi.MethodDispatchProbe, ref, req)
}

func (c *Client) DispatchStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DispatchStartRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchStart, ref, req)
}

func (c *Client) DispatchSteer(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DispatchSteerRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchSteer, ref, req)
}

func (c *Client) DispatchCancel(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DispatchStopRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchCancel, ref, req)
}

func (c *Client) DispatchEffectResolve(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DispatchStopRequest) (hostapi.DispatchResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchEffectResolve, ref, req)
}

func (c *Client) DispatchAnswerPermission(ctx context.Context, req hostapi.DispatchPermissionRequest) (hostapi.DispatchResult, error) {
	if err := c.requireBot(hostapi.MethodDispatchAnswerPermission); err != nil {
		return hostapi.DispatchResult{}, err
	}
	if _, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok || !hostapi.ValidGoalID(req.PermissionID) {
		return hostapi.DispatchResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	ctx = WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: c.handshake.CommandNamespace, CommandID: req.PermissionID})
	return callAs[hostapi.DispatchResult](ctx, c, hostapi.MethodDispatchAnswerPermission, req)
}
