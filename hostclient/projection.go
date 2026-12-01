package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) MessageViews(ctx context.Context, req hostapi.MessageViewsRequest) (hostapi.MessageViewsPage, error) {
	if err := c.requireCapability(hostapi.CapMessageViews); err != nil {
		return hostapi.MessageViewsPage{}, err
	}
	return callAs[hostapi.MessageViewsPage](ctx, c, hostapi.MethodMessageViews, req)
}

func (c *Client) TaskView(ctx context.Context, req hostapi.TaskViewRequest) (hostapi.TaskView, error) {
	if err := c.requireCapability(hostapi.CapTaskView); err != nil {
		return hostapi.TaskView{}, err
	}
	return callAs[hostapi.TaskView](ctx, c, hostapi.MethodTaskView, req)
}

func (c *Client) TaskResult(ctx context.Context, req hostapi.TaskResultRequest) (hostapi.TaskResultView, error) {
	if err := c.requireCapability(hostapi.CapTaskResult); err != nil {
		return hostapi.TaskResultView{}, err
	}
	return callAs[hostapi.TaskResultView](ctx, c, hostapi.MethodTaskResult, req)
}
