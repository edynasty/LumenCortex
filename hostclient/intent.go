package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) checkStartServiceTier(harness, tier string) error {
	if tier == "" {
		return nil
	}
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor < hostapi.StartServiceTierMinor || c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "serviceTier requires Host API 1.13 on a local daemon")
	}
	return hostapi.CheckStartServiceTier(harness, tier)
}

func (c *Client) StartIntent(ctx context.Context, req hostapi.StartIntentRequest) (hostapi.CommandReceipt, error) {
	if err := c.requireCapability(hostapi.CapExecutionIntent); err != nil {
		return hostapi.CommandReceipt{}, err
	}
	if err := c.checkStartServiceTier(req.Harness, req.ServiceTier); err != nil {
		return hostapi.CommandReceipt{}, err
	}
	if req.Harness != "" || req.HarnessSettings != nil || req.HarnessPaths != nil {
		if err := c.requireHarnessVersion(req.Harness); err != nil {
			return hostapi.CommandReceipt{}, err
		}
		if req.Harness == "" || req.Harness == "lcx" {
			if req.HarnessSettings != nil || req.HarnessPaths != nil {
				return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeInvalidArgument, "harness options require an external executor")
			}
		} else {
			if err := c.require(hostapi.CapExternalHarness); err != nil {
				return hostapi.CommandReceipt{}, err
			}
		}
	}
	for _, cap := range req.RequiredCapabilities {
		if cap == hostapi.CapExternalHarness {
			if err := c.requireHarnessVersion(req.Harness); err != nil {
				return hostapi.CommandReceipt{}, err
			}
		}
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
