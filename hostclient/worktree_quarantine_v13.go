package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// requireV13 refuses a Host API 1.3 method before it is sent when the handshake agreed to an older minor or the
// capability is not usable. The server enforces the same binding.
func (c *Client) requireV13(capability string) error {
	if _, minor, err := hostapi.ParseVersion(c.handshake.HostAPI); err != nil || minor < 3 {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.3")
	}
	return c.require(capability)
}

// QuarantineList lists this workspace's worktree quarantine vault items and the vault's usage.
func (c *Client) QuarantineList(ctx context.Context, req hostapi.QuarantineListRequest) (hostapi.QuarantineVaultView, error) {
	if err := c.requireV13(hostapi.CapQuarantineRead); err != nil {
		return hostapi.QuarantineVaultView{}, err
	}
	return callAs[hostapi.QuarantineVaultView](ctx, c, hostapi.MethodQuarantineList, req)
}

// QuarantineInspect describes one of this workspace's vault items.
func (c *Client) QuarantineInspect(ctx context.Context, req hostapi.QuarantineItemRequest) (hostapi.QuarantineItemView, error) {
	if err := c.requireV13(hostapi.CapQuarantineRead); err != nil {
		return hostapi.QuarantineItemView{}, err
	}
	return callAs[hostapi.QuarantineItemView](ctx, c, hostapi.MethodQuarantineInspect, req)
}

// QuarantineRestore requests a restore of one vault item. Under DT04-CR-19 Sol Option A,
// worktrees.quarantine.restore.v1 is advertised as unsupported, so requireV13 refuses locally
// with NOT_SUPPORTED before sending an RPC.
func (c *Client) QuarantineRestore(ctx context.Context, req hostapi.QuarantineItemRequest) (hostapi.QuarantineRestoreResult, error) {
	if err := c.requireV13(hostapi.CapQuarantineRestore); err != nil {
		return hostapi.QuarantineRestoreResult{}, err
	}
	return callAs[hostapi.QuarantineRestoreResult](ctx, c, hostapi.MethodQuarantineRestore, req)
}
