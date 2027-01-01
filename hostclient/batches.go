package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) DispatchStartBatch(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.DispatchStartBatchRequest) (hostapi.DispatchBatchResult, *hostapi.CommandReceipt, error) {
	if p.External {
		for _, cap := range []string{hostapi.CapDispatchExternal, hostapi.CapExternalHarness, hostapi.CapDaemonDetach} {
			if err := c.require(cap); err != nil {
				return hostapi.DispatchBatchResult{}, nil, err
			}
		}
	}
	return botCommand[hostapi.DispatchBatchResult](ctx, c, hostapi.MethodDispatchStartBatch, ref, p)
}
