package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func queryV18[T any](ctx context.Context, c *Client, method, capability string, req any) (T, error) {
	var zero T
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor < 8 || c.handshake.Transport != hostapi.TransportDaemon {
		return zero, hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.8 on a local daemon")
	}
	if err := c.require(capability); err != nil {
		return zero, err
	}
	return callAs[T](ctx, c, method, req)
}

// ProvidersTestConnection asks the daemon to reach a saved or draft provider. An unreachable or
// refusing provider is a view with a Failure, not an error.
func (c *Client) ProvidersTestConnection(ctx context.Context, req hostapi.ProvidersTestConnectionRequest) (hostapi.ProvidersTestConnectionView, error) {
	return queryV18[hostapi.ProvidersTestConnectionView](ctx, c, hostapi.MethodProvidersTestConnection, hostapi.CapProvidersProbe, req)
}

// ProvidersDiscoverModels asks the daemon for the model ids a saved or draft provider offers.
func (c *Client) ProvidersDiscoverModels(ctx context.Context, req hostapi.ProvidersDiscoverModelsRequest) (hostapi.ProvidersDiscoverModelsView, error) {
	return queryV18[hostapi.ProvidersDiscoverModelsView](ctx, c, hostapi.MethodProvidersDiscoverModels, hostapi.CapProvidersProbe, req)
}
