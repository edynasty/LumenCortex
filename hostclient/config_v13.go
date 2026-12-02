package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ConfigSchema returns the canonical Core configuration JSON Schema and its SHA-256 digest.
func (c *Client) ConfigSchema(ctx context.Context) (hostapi.ConfigSchemaView, error) {
	if err := c.requireV13(hostapi.CapConfiguration); err != nil {
		return hostapi.ConfigSchemaView{}, err
	}
	return callAs[hostapi.ConfigSchemaView](ctx, c, hostapi.MethodConfigSchema, hostapi.ConfigSchemaRequest{})
}

// ConfigGet reads the redacted effective configuration and per-layer CAS digests.
func (c *Client) ConfigGet(ctx context.Context, req hostapi.ConfigGetRequest) (hostapi.ConfigView, error) {
	if err := c.requireV13(hostapi.CapConfiguration); err != nil {
		return hostapi.ConfigView{}, err
	}
	return callAs[hostapi.ConfigView](ctx, c, hostapi.MethodConfigGet, req)
}

// ConfigPatch writes a validated global or project config document under CAS digest protection.
func (c *Client) ConfigPatch(ctx context.Context, req hostapi.ConfigPatchRequest) (hostapi.ConfigPatchResult, error) {
	if err := c.requireV13(hostapi.CapConfiguration); err != nil {
		return hostapi.ConfigPatchResult{}, err
	}
	return callAs[hostapi.ConfigPatchResult](ctx, c, hostapi.MethodConfigPatch, req)
}

// ConfigTrustSet updates canonical workspace trust in the global config under CAS protection.
func (c *Client) ConfigTrustSet(ctx context.Context, req hostapi.ConfigTrustSetRequest) (hostapi.ConfigTrustSetResult, error) {
	if err := c.requireV13(hostapi.CapConfigTrustWrite); err != nil {
		return hostapi.ConfigTrustSetResult{}, err
	}
	return callAs[hostapi.ConfigTrustSetResult](ctx, c, hostapi.MethodConfigTrustSet, req)
}

// CredentialsStatus returns stored secret names only (never secret values).
func (c *Client) CredentialsStatus(ctx context.Context) (hostapi.CredentialsStatusView, error) {
	if err := c.requireV13(hostapi.CapCredentialsRead); err != nil {
		return hostapi.CredentialsStatusView{}, err
	}
	return callAs[hostapi.CredentialsStatusView](ctx, c, hostapi.MethodCredentialsStatus, hostapi.CredentialsStatusRequest{})
}

// CredentialsSet writes one named secret through the daemon single-writer credential store.
func (c *Client) CredentialsSet(ctx context.Context, req hostapi.CredentialsSetRequest) (hostapi.CredentialsMutationResult, error) {
	if err := c.requireV13(hostapi.CapCredentialsWrite); err != nil {
		return hostapi.CredentialsMutationResult{}, err
	}
	return callAs[hostapi.CredentialsMutationResult](ctx, c, hostapi.MethodCredentialsSet, req)
}

// CredentialsDelete removes one named secret from the daemon credential store.
func (c *Client) CredentialsDelete(ctx context.Context, req hostapi.CredentialsDeleteRequest) (hostapi.CredentialsMutationResult, error) {
	if err := c.requireV13(hostapi.CapCredentialsWrite); err != nil {
		return hostapi.CredentialsMutationResult{}, err
	}
	return callAs[hostapi.CredentialsMutationResult](ctx, c, hostapi.MethodCredentialsDelete, req)
}

// MCPConfigGet reads the MCP configuration document and CAS digest for global or project scope.
func (c *Client) MCPConfigGet(ctx context.Context, req hostapi.MCPConfigGetRequest) (hostapi.MCPConfigView, error) {
	if err := c.requireV13(hostapi.CapConfiguration); err != nil {
		return hostapi.MCPConfigView{}, err
	}
	return callAs[hostapi.MCPConfigView](ctx, c, hostapi.MethodMCPConfigGet, req)
}

// MCPConfigUpdate replaces an MCP configuration document under CAS protection.
func (c *Client) MCPConfigUpdate(ctx context.Context, req hostapi.MCPConfigUpdateRequest) (hostapi.MCPConfigView, error) {
	if err := c.requireV13(hostapi.CapConfigMCPWrite); err != nil {
		return hostapi.MCPConfigView{}, err
	}
	return callAs[hostapi.MCPConfigView](ctx, c, hostapi.MethodMCPConfigUpdate, req)
}

// PluginsDesiredUpdate atomically updates desired plugin enablement and reconciles open Engines.
func (c *Client) PluginsDesiredUpdate(ctx context.Context, req hostapi.PluginsDesiredUpdateRequest) (hostapi.PluginsDesiredUpdateResult, error) {
	if err := c.requireV13(hostapi.CapConfigPluginsWrite); err != nil {
		return hostapi.PluginsDesiredUpdateResult{}, err
	}
	return callAs[hostapi.PluginsDesiredUpdateResult](ctx, c, hostapi.MethodPluginsDesiredUpdate, req)
}
