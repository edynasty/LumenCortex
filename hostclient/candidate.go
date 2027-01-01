package hostclient

import (
	"context"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) GoalCreateV2(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalCreateRequestV2) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalCreateV2, ref, p)
}
func (c *Client) GoalGetV2(ctx context.Context, p hostapi.GoalQuery) (hostapi.GoalViewV2, error) {
	return botQuery[hostapi.GoalViewV2](ctx, c, hostapi.MethodGoalGetV2, p)
}
func (c *Client) GoalBudgetGetV2(ctx context.Context, p hostapi.GoalQuery) (hostapi.GoalBudgetViewV2, error) {
	return botQuery[hostapi.GoalBudgetViewV2](ctx, c, hostapi.MethodGoalBudgetGetV2, p)
}
func (c *Client) DispatchPrepareOrderV2(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.PrepareOrderRequestV2) (hostapi.OrderReceiptV2, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.OrderReceiptV2](ctx, c, hostapi.MethodDispatchPrepareOrderV2, ref, p)
}
func (c *Client) DispatchWorkOrderV2(ctx context.Context, p hostapi.OrderQueryV2) (hostapi.WorkOrderV2, error) {
	return botQuery[hostapi.WorkOrderV2](ctx, c, hostapi.MethodDispatchWorkOrderV2, p)
}
func (c *Client) DispatchAuthorizeV2(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.OrderCASV2) (hostapi.OrderReceiptV2, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.OrderReceiptV2](ctx, c, hostapi.MethodDispatchAuthorizeV2, ref, p)
}
func (c *Client) DispatchStartV2(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.OrderCASV2) (hostapi.DispatchReceiptV2, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.DispatchReceiptV2](ctx, c, hostapi.MethodDispatchStartV2, ref, p)
}
func (c *Client) DispatchRevokeV2(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.OrderCASV2) (hostapi.OrderReceiptV2, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.OrderReceiptV2](ctx, c, hostapi.MethodDispatchRevokeV2, ref, p)
}
func (c *Client) DispatchEvidenceV2(ctx context.Context, p hostapi.DispatchQueryV2) (hostapi.EvidenceV2, error) {
	return botQuery[hostapi.EvidenceV2](ctx, c, hostapi.MethodDispatchEvidenceV2, p)
}
