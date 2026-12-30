package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) CardList(ctx context.Context, p hostapi.SentinelListRequest) (hostapi.CardListView, error) {
	return botQuery[hostapi.CardListView](ctx, c, hostapi.MethodCardList, p)
}

func (c *Client) CardGet(ctx context.Context, p hostapi.CardGetRequest) (hostapi.CardView, error) {
	return botQuery[hostapi.CardView](ctx, c, hostapi.MethodCardGet, p)
}

// CardAnswer records the reviewed decision. Use CardDecision to observe a
// subsequent continuation, which may still be pending or invalidated.
func (c *Client) CardAnswer(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.CardAnswerRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodCardAnswer, ref, p)
}

func (c *Client) CardCancel(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.CardAnswerRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodCardCancel, ref, p)
}

func (c *Client) CardDecision(ctx context.Context, p hostapi.CardGetRequest) (hostapi.CardView, error) {
	return botQuery[hostapi.CardView](ctx, c, hostapi.MethodCardDecision, p)
}

func (c *Client) RoutineProposals(ctx context.Context, p hostapi.SentinelListRequest) (hostapi.RoutineListView, error) {
	return botQuery[hostapi.RoutineListView](ctx, c, hostapi.MethodRoutineProposals, p)
}

func (c *Client) RoutineProposal(ctx context.Context, p hostapi.RoutineGetRequest) (hostapi.RoutineView, error) {
	return botQuery[hostapi.RoutineView](ctx, c, hostapi.MethodRoutineProposal, p)
}

// RoutineApprove records authorization but does not enable the routine.
func (c *Client) RoutineApprove(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.RoutineControlRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodRoutineApprove, ref, p)
}

func (c *Client) RoutineReject(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.RoutineControlRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodRoutineReject, ref, p)
}

func (c *Client) RoutineList(ctx context.Context, p hostapi.SentinelListRequest) (hostapi.RoutineListView, error) {
	return botQuery[hostapi.RoutineListView](ctx, c, hostapi.MethodRoutineList, p)
}

func (c *Client) RoutineGet(ctx context.Context, p hostapi.RoutineGetRequest) (hostapi.RoutineView, error) {
	return botQuery[hostapi.RoutineView](ctx, c, hostapi.MethodRoutineGet, p)
}

func (c *Client) RoutineEnable(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.RoutineControlRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodRoutineEnable, ref, p)
}

func (c *Client) RoutinePause(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.RoutineControlRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodRoutinePause, ref, p)
}

func (c *Client) RoutineDisable(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.RoutineControlRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodRoutineDisable, ref, p)
}

func (c *Client) RoutineRevoke(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.RoutineControlRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodRoutineRevoke, ref, p)
}

func (c *Client) RoutineHistory(ctx context.Context, p hostapi.RoutineGetRequest) (hostapi.GoalHistoryView, error) {
	return botQuery[hostapi.GoalHistoryView](ctx, c, hostapi.MethodRoutineHistory, p)
}

func (c *Client) NotificationList(ctx context.Context, p hostapi.SentinelListRequest) (hostapi.NotificationListView, error) {
	return botQuery[hostapi.NotificationListView](ctx, c, hostapi.MethodNotificationList, p)
}

func (c *Client) NotificationGet(ctx context.Context, p hostapi.NotificationGetRequest) (hostapi.NotificationView, error) {
	return botQuery[hostapi.NotificationView](ctx, c, hostapi.MethodNotificationGet, p)
}

func (c *Client) NotificationRetry(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.NotificationRetryRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodNotificationRetry, ref, p)
}

func (c *Client) NotificationChannels(ctx context.Context, p hostapi.SentinelListRequest) (hostapi.NotificationChannelsView, error) {
	return botQuery[hostapi.NotificationChannelsView](ctx, c, hostapi.MethodNotificationChannels, p)
}

func (c *Client) NotificationChannelPut(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.NotificationChannelPutRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodNotificationChannelPut, ref, p)
}

func (c *Client) NotificationChannelDisable(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.NotificationChannelRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodNotificationChannelDisable, ref, p)
}

// NotificationChannelTest enqueues a real delivery, never a read-only probe.
func (c *Client) NotificationChannelTest(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.NotificationChannelRequest) (hostapi.SentinelResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SentinelResult](ctx, c, hostapi.MethodNotificationChannelTest, ref, p)
}
