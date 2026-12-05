package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) StartIntent(ctx context.Context, req hostapi.StartIntentRequest) (hostapi.CommandReceipt, error) {
	if err := c.requireCapability(hostapi.CapExecutionIntent); err != nil {
		return hostapi.CommandReceipt{}, err
	}
	for _, cap := range req.RequiredCapabilities {
		if cap == hostapi.CapStartRefusals {
			if err := c.requireConsumerAPI(); err != nil {
				return hostapi.CommandReceipt{}, err
			}
		}
		if err := c.require(cap); err != nil {
			return hostapi.CommandReceipt{}, err
		}
	}
	if req.CommandNamespace == "" {
		req.CommandNamespace = c.handshake.CommandNamespace
	}
	return callAs[hostapi.CommandReceipt](ctx, c, hostapi.MethodStartIntent, req)
}
