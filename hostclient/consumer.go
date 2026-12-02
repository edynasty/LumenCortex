package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireConsumerAPI() error {
	if _, minor, err := hostapi.ParseVersion(c.handshake.HostAPI); err != nil || minor < 2 {
		return hostapi.NewError(hostapi.CodeNotSupported, "this operation requires Host API 1.2")
	}
	return nil
}

func (c *Client) ListSessionRows(ctx context.Context, req hostapi.ListSessionsRequest) (hostapi.SessionRowPage, error) {
	if err := c.requireConsumerAPI(); err != nil {
		return hostapi.SessionRowPage{}, err
	}
	return callAs[hostapi.SessionRowPage](ctx, c, hostapi.MethodListSessionRows, req)
}

func (c *Client) GetSessionRow(ctx context.Context, sessionID string) (hostapi.SessionRow, error) {
	if err := c.requireConsumerAPI(); err != nil {
		return hostapi.SessionRow{}, err
	}
	return callAs[hostapi.SessionRow](ctx, c, hostapi.MethodGetSessionRow, hostapi.GetSessionRequest{Scope: c.Session(sessionID)})
}

// PatchPresentation changes UI fields only. Use GetSessionRow for authorized readback.
func (c *Client) PatchPresentation(ctx context.Context, req hostapi.UpdateSessionUIRequest) (hostapi.SessionPresentationPatched, error) {
	if err := c.requireConsumerAPI(); err != nil {
		return hostapi.SessionPresentationPatched{}, err
	}
	return callAs[hostapi.SessionPresentationPatched](ctx, c, hostapi.MethodPatchPresentation, req)
}
