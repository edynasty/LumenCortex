package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireV14Capability(name string) error {
	if _, minor, err := hostapi.ParseVersion(c.handshake.HostAPI); err != nil || minor < 4 {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.4")
	}
	return c.require(name)
}

// AcquireWriteFileLease acquires or renews a guarded write lease on a checkout-relative path (CORE-REQ-02).
func (c *Client) AcquireWriteFileLease(ctx context.Context, req hostapi.WriteFileLeaseAcquireRequest) (hostapi.WriteFileLeaseView, error) {
	if err := c.requireV14Capability(hostapi.CapFilesWriteLease); err != nil {
		return hostapi.WriteFileLeaseView{}, err
	}
	return callAs[hostapi.WriteFileLeaseView](ctx, c, hostapi.MethodWriteFileLeaseAcquire, req)
}

// RenewWriteFileLease extends an active write lease owned by this authenticated principal/session scope.
func (c *Client) RenewWriteFileLease(ctx context.Context, req hostapi.WriteFileLeaseRenewRequest) (hostapi.WriteFileLeaseView, error) {
	if err := c.requireV14Capability(hostapi.CapFilesWriteLease); err != nil {
		return hostapi.WriteFileLeaseView{}, err
	}
	return callAs[hostapi.WriteFileLeaseView](ctx, c, hostapi.MethodWriteFileLeaseRenew, req)
}

// ReleaseWriteFileLease drops an active write lease owned by this authenticated principal/session scope.
func (c *Client) ReleaseWriteFileLease(ctx context.Context, req hostapi.WriteFileLeaseReleaseRequest) (hostapi.WriteFileLeaseReleaseResult, error) {
	if err := c.requireV14Capability(hostapi.CapFilesWriteLease); err != nil {
		return hostapi.WriteFileLeaseReleaseResult{}, err
	}
	return callAs[hostapi.WriteFileLeaseReleaseResult](ctx, c, hostapi.MethodWriteFileLeaseRelease, req)
}

// WriteFileCAS writes one bounded UTF-8 text file using strict compare-and-swap or explicit creation (CORE-REQ-02).
func (c *Client) WriteFileCAS(ctx context.Context, req hostapi.WriteFileCASRequest) (hostapi.WriteFileCASResult, error) {
	if err := c.requireV14Capability(hostapi.CapFilesWriteCAS); err != nil {
		return hostapi.WriteFileCASResult{}, err
	}
	return callAs[hostapi.WriteFileCASResult](ctx, c, hostapi.MethodWriteFileCAS, req)
}

// GitDiffPair fetches one bounded, read-only two-sided Git diff pair for a checkout-relative path (CORE-REQ-18).
func (c *Client) GitDiffPair(ctx context.Context, req hostapi.GitDiffPairRequest) (hostapi.GitDiffPairView, error) {
	if err := c.requireV14Capability(hostapi.CapGitDiffPair); err != nil {
		return hostapi.GitDiffPairView{}, err
	}
	return callAs[hostapi.GitDiffPairView](ctx, c, hostapi.MethodGitDiffPair, req)
}
