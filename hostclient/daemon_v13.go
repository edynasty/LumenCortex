package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireV13(capability string) error {
	if _, minor, err := hostapi.ParseVersion(c.handshake.HostAPI); err != nil || minor < 3 {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.3")
	}
	return c.require(capability)
}

// WorkspaceScope builds a Scope for an explicit workspaceID (used when one daemon client works
// across multiple managed workspaces).
func WorkspaceScope(workspaceID string) hostapi.Scope {
	return hostapi.Scope{WorkspaceID: workspaceID}
}

// SessionScope builds a Scope for an explicit workspaceID and sessionID.
func SessionScope(workspaceID, sessionID string) hostapi.Scope {
	return hostapi.Scope{WorkspaceID: workspaceID, SessionID: sessionID}
}

// WorkspaceOpen opens or attaches to a canonical workspace path in the local daemon.
func (c *Client) WorkspaceOpen(ctx context.Context, req hostapi.WorkspaceOpenRequest) (hostapi.WorkspaceOpenView, error) {
	if err := c.requireV13(hostapi.CapDaemonDetach); err != nil {
		return hostapi.WorkspaceOpenView{}, err
	}
	return callAs[hostapi.WorkspaceOpenView](ctx, c, hostapi.MethodWorkspaceOpen, req)
}

// WorkspaceRelease detaches one client attachment without closing the workspace or stopping runs.
func (c *Client) WorkspaceRelease(ctx context.Context, req hostapi.WorkspaceReleaseRequest) (hostapi.WorkspaceReleaseResult, error) {
	if err := c.requireV13(hostapi.CapDaemonDetach); err != nil {
		return hostapi.WorkspaceReleaseResult{}, err
	}
	return callAs[hostapi.WorkspaceReleaseResult](ctx, c, hostapi.MethodWorkspaceRelease, req)
}

// WorkspaceClose requests quiesce or irreversible close of one managed workspace.
func (c *Client) WorkspaceClose(ctx context.Context, req hostapi.WorkspaceCloseRequest) (hostapi.WorkspaceCloseResult, error) {
	if err := c.requireV13(hostapi.CapDaemonAdmin); err != nil {
		return hostapi.WorkspaceCloseResult{}, err
	}
	return callAs[hostapi.WorkspaceCloseResult](ctx, c, hostapi.MethodWorkspaceClose, req)
}

// WorkspaceList lists daemon-managed workspaces visible to the authenticated client.
func (c *Client) WorkspaceList(ctx context.Context) (hostapi.WorkspaceListView, error) {
	if err := c.requireV13(hostapi.CapDaemonDetach); err != nil {
		return hostapi.WorkspaceListView{}, err
	}
	return callAs[hostapi.WorkspaceListView](ctx, c, hostapi.MethodWorkspaceList, hostapi.WorkspaceListRequest{})
}

// DaemonHealth reads bounded local daemon health and resource counters.
func (c *Client) DaemonHealth(ctx context.Context) (hostapi.DaemonHealthView, error) {
	if err := c.requireV13(hostapi.CapDaemonDetach); err != nil {
		return hostapi.DaemonHealthView{}, err
	}
	return callAs[hostapi.DaemonHealthView](ctx, c, hostapi.MethodDaemonHealth, hostapi.DaemonHealthRequest{})
}

// DaemonDrain transitions the daemon between ready, quiescing (reversible) and stopping (irreversible).
func (c *Client) DaemonDrain(ctx context.Context, req hostapi.DaemonDrainRequest) (hostapi.DaemonDrainResult, error) {
	if err := c.requireV13(hostapi.CapDaemonAdmin); err != nil {
		return hostapi.DaemonDrainResult{}, err
	}
	return callAs[hostapi.DaemonDrainResult](ctx, c, hostapi.MethodDaemonDrain, req)
}

// AcknowledgeReceipt acknowledges one of the caller's settled outcome-unknown durable receipts after
// the caller reconciled it (Host API 1.3, CapReceiptsAcknowledge). It never claims the original
// execution succeeded; the receipt keeps its outcome and its command id stays fenced. An empty
// scope.workspaceId targets the daemon's global control receipt domain.
func (c *Client) AcknowledgeReceipt(ctx context.Context, req hostapi.AcknowledgeReceiptRequest) (hostapi.AcknowledgeReceiptResult, error) {
	if err := c.requireV13(hostapi.CapReceiptsAcknowledge); err != nil {
		return hostapi.AcknowledgeReceiptResult{}, err
	}
	return callAs[hostapi.AcknowledgeReceiptResult](ctx, c, hostapi.MethodAcknowledgeReceipt, req)
}
