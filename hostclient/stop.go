package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) StopRun(ctx context.Context, req hostapi.StopRunRequest) (hostapi.CancelExecutionResult, error) {
	if err := c.requireCapability(hostapi.CapStopRun); err != nil {
		return hostapi.CancelExecutionResult{}, err
	}
	return callAs[hostapi.CancelExecutionResult](ctx, c, hostapi.MethodStopRun, req)
}

func (c *Client) PreviewStopSubtree(ctx context.Context, root string) (hostapi.StopSubtreeResult, error) {
	if err := c.requireCapability(hostapi.CapStopSubtree); err != nil {
		return hostapi.StopSubtreeResult{}, err
	}
	return callAs[hostapi.StopSubtreeResult](ctx, c, hostapi.MethodPreviewStopSubtree, hostapi.PreviewStopSubtreeRequest{Scope: c.Session(root)})
}

func (c *Client) StopSubtree(ctx context.Context, req hostapi.StopSubtreeRequest) (hostapi.StopSubtreeResult, error) {
	if err := c.requireCapability(hostapi.CapStopSubtree); err != nil {
		return hostapi.StopSubtreeResult{}, err
	}
	return callAs[hostapi.StopSubtreeResult](ctx, c, hostapi.MethodStopSubtree, req)
}
