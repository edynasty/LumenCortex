package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ToolPolicy reads the workspace's effective tool policy (Host API 1.1). A client that did not
// negotiate the 1.1 minor refuses the call locally instead of silently using a weaker operation.
func (c *Client) ToolPolicy(ctx context.Context, req hostapi.ToolPolicyRequest) (hostapi.ToolPolicyView, error) {
	if err := c.requireCapability(hostapi.CapToolPolicyRead); err != nil {
		return hostapi.ToolPolicyView{}, err
	}
	return callAs[hostapi.ToolPolicyView](ctx, c, hostapi.MethodToolPolicyGet, req)
}

// UpdateToolPolicy replaces the workspace's disabled tool ids. ExpectedRevision is the revision read
// from ToolPolicy; a mismatch is PRECONDITION_FAILED with nothing written, and the client re-reads
// instead of resending.
func (c *Client) UpdateToolPolicy(ctx context.Context, req hostapi.UpdateToolPolicyRequest) (hostapi.ToolPolicyView, error) {
	if err := c.requireCapability(hostapi.CapToolPolicyWrite); err != nil {
		return hostapi.ToolPolicyView{}, err
	}
	return callAs[hostapi.ToolPolicyView](ctx, c, hostapi.MethodToolPolicyUpdate, req)
}
