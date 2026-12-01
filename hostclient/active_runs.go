package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) ActiveRuns(ctx context.Context) (hostapi.ActiveRunsView, error) {
	if err := c.requireCapability(hostapi.CapActiveRuns); err != nil {
		return hostapi.ActiveRunsView{}, err
	}
	return callAs[hostapi.ActiveRunsView](ctx, c, hostapi.MethodActiveRuns, hostapi.ActiveRunsRequest{Scope: c.Workspace()})
}
