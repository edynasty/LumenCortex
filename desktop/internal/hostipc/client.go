// Package hostipc contains the Desktop compatibility client's daemon-only operations.
// The Wails workspace owner stays Embedded; this client never starts a daemon or falls back to Embedded.
package hostipc

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

type Client struct {
	transport *hostclient.IPCTransport
	Host      *hostclient.Client
}

func Open(ctx context.Context, cfg hostclient.IPCConfig) (*Client, error) {
	t, err := hostclient.NewIPCTransport(cfg)
	if err != nil {
		return nil, err
	}
	h, err := hostclient.Dial(ctx, t, "lumencortex-desktop-compat", "0.1.0-dev")
	if err != nil {
		t.Close()
		return nil, err
	}
	return &Client{transport: t, Host: h}, nil
}

func (c *Client) Close() { c.transport.Close() }

// Config reads canonical schema and redacted views without resolving credentials.
func (c *Client) Config(ctx context.Context, scope *hostapi.Scope) (hostapi.ConfigSchemaView, hostapi.ConfigView, error) {
	schema, err := c.Host.ConfigSchema(ctx)
	if err != nil {
		return schema, hostapi.ConfigView{}, err
	}
	view, err := c.Host.ConfigGet(ctx, hostapi.ConfigGetRequest{Scope: scope})
	return schema, view, err
}

// Patch takes the expected digest from an explicit snapshot. A CAS refusal is returned as-is;
// the client neither re-reads and retries nor round-trips a redacted document implicitly.
func (c *Client) Patch(ctx context.Context, scope *hostapi.Scope, kind, digest string, document json.RawMessage) (hostapi.ConfigPatchResult, error) {
	return c.Host.ConfigPatch(ctx, hostapi.ConfigPatchRequest{Scope: scope, ScopeKind: kind, ExpectedDigest: digest, Document: document})
}

// command attaches the caller's command identity to a durable write. A missing or blank namespace or
// ID is refused before dispatch: the client never invents an ID, so Core can reconcile by the caller's
// one, and a blank one (which Core's commandMetaOf refuses too) fails here without a round trip.
func command(ctx context.Context, meta hostapi.IPCCommandMeta) (context.Context, error) {
	if blank(meta.CommandNamespace) || blank(meta.CommandID) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "command namespace and command ID are required")
	}
	return hostclient.WithCommand(ctx, meta), nil
}

// blank is Core's own test of a command identity part (hostapi commandMetaOf): empty after trimming.
func blank(s string) bool { return strings.TrimSpace(s) == "" }

// PatchWithCommand is Patch under an explicit command identity. One call; a CAS refusal is returned as-is.
func (c *Client) PatchWithCommand(ctx context.Context, meta hostapi.IPCCommandMeta, scope *hostapi.Scope, kind, digest string, document json.RawMessage) (hostapi.ConfigPatchResult, error) {
	ctx, err := command(ctx, meta)
	if err != nil {
		return hostapi.ConfigPatchResult{}, err
	}
	return c.Host.ConfigPatch(ctx, hostapi.ConfigPatchRequest{Scope: scope, ScopeKind: kind, ExpectedDigest: digest, Document: document})
}

// SetWorkspaceTrust changes trust in the global config against the caller's expected global digest.
func (c *Client) SetWorkspaceTrust(ctx context.Context, meta hostapi.IPCCommandMeta, req hostapi.ConfigTrustSetRequest) (hostapi.ConfigTrustSetResult, error) {
	ctx, err := command(ctx, meta)
	if err != nil {
		return hostapi.ConfigTrustSetResult{}, err
	}
	return c.Host.ConfigTrustSet(ctx, req)
}

// CredentialsStatus lists stored secret names only; Core never returns values.
func (c *Client) CredentialsStatus(ctx context.Context) (hostapi.CredentialsStatusView, error) {
	return c.Host.CredentialsStatus(ctx)
}

// SetCredential hands a write-only secret to Core's credential store. The value is never echoed back.
func (c *Client) SetCredential(ctx context.Context, meta hostapi.IPCCommandMeta, req hostapi.CredentialsSetRequest) (hostapi.CredentialsMutationResult, error) {
	ctx, err := command(ctx, meta)
	if err != nil {
		return hostapi.CredentialsMutationResult{}, err
	}
	return c.Host.CredentialsSet(ctx, req)
}

// DeleteCredential removes one named secret from Core's credential store.
func (c *Client) DeleteCredential(ctx context.Context, meta hostapi.IPCCommandMeta, req hostapi.CredentialsDeleteRequest) (hostapi.CredentialsMutationResult, error) {
	ctx, err := command(ctx, meta)
	if err != nil {
		return hostapi.CredentialsMutationResult{}, err
	}
	return c.Host.CredentialsDelete(ctx, req)
}

// MCPConfig reads one scope's redacted MCP servers and CAS digest.
func (c *Client) MCPConfig(ctx context.Context, req hostapi.MCPConfigGetRequest) (hostapi.MCPConfigView, error) {
	return c.Host.MCPConfigGet(ctx, req)
}

// UpdateMCPConfig replaces one scope's MCP servers under CAS. A refusal is returned as-is.
func (c *Client) UpdateMCPConfig(ctx context.Context, meta hostapi.IPCCommandMeta, req hostapi.MCPConfigUpdateRequest) (hostapi.MCPConfigView, error) {
	ctx, err := command(ctx, meta)
	if err != nil {
		return hostapi.MCPConfigView{}, err
	}
	return c.Host.MCPConfigUpdate(ctx, req)
}

// UpdatePluginsDesired toggles one plugin's desired state under CAS; Core reconciles open Engines.
func (c *Client) UpdatePluginsDesired(ctx context.Context, meta hostapi.IPCCommandMeta, req hostapi.PluginsDesiredUpdateRequest) (hostapi.PluginsDesiredUpdateResult, error) {
	ctx, err := command(ctx, meta)
	if err != nil {
		return hostapi.PluginsDesiredUpdateResult{}, err
	}
	return c.Host.PluginsDesiredUpdate(ctx, req)
}

// PluginsCatalog reads the daemon's redacted plugin catalog (plugins.catalog.inspect, DT04-CR-04).
func (c *Client) PluginsCatalog(ctx context.Context, req hostapi.WP8PluginsCatalogInspectRequest) (hostapi.WP8PluginsCatalogInspectResponse, error) {
	return c.Host.WP8PluginsCatalogInspect(ctx, req)
}

// WorkspaceStorageHealth reads the daemon's workspace storage and budget projection.
func (c *Client) WorkspaceStorageHealth(ctx context.Context, req hostapi.WP8WorkspaceStorageHealthRequest) (hostapi.WP8WorkspaceStorageHealthResponse, error) {
	return c.Host.WP8WorkspaceStorageHealth(ctx, req)
}

// SessionContextWindow reads the daemon's context window projection for a session.
func (c *Client) SessionContextWindow(ctx context.Context, req hostapi.ContextWindowRequest) (hostapi.ContextWindowView, error) {
	return c.Host.SessionContextWindow(ctx, req)
}

// RecoveryChildPlan reads the daemon's recovery plan for a parent session's children.
func (c *Client) RecoveryChildPlan(ctx context.Context, req hostapi.RecoveryChildPlanRequest) (hostapi.RecoveryChildPlanResult, error) {
	return c.Host.RecoveryChildPlan(ctx, req)
}

// Acknowledge records an explicit decision after inspection of authoritative state/history.
// target is the original workspace (or empty for global commands), namespace and command ID.
func (c *Client) Acknowledge(ctx context.Context, target hostapi.ReceiptRequest) (hostapi.AcknowledgeReceiptResult, error) {
	if blank(target.CommandNamespace) || blank(target.CommandID) {
		return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "original namespace and command ID are required")
	}
	receipt, err := c.Host.CommandReceipt(ctx, target)
	if err != nil {
		return hostapi.AcknowledgeReceiptResult{}, err
	}
	if receipt.DispositionRef == "cleanup_pending" {
		return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodePreconditionFailed, "Core still has pending cleanup; do not resend").WithDetails(map[string]string{"reason": "cleanup_pending"})
	}
	if receipt.Phase != hostapi.PhaseSettled || receipt.Outcome != hostapi.OutcomeUnknown {
		return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodePreconditionFailed, "only a settled outcome_unknown receipt can be acknowledged")
	}
	meta := hostapi.IPCCommandMeta{CommandNamespace: target.CommandNamespace, CommandID: target.CommandID}
	return c.Host.AcknowledgeReceipt(hostclient.WithCommand(ctx, meta), hostapi.AcknowledgeReceiptRequest(target))
}
