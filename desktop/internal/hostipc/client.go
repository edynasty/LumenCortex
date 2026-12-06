// Package hostipc contains the Desktop compatibility client's daemon-only operations.
// The Wails workspace owner stays Embedded; this client never starts a daemon or falls back to Embedded.
package hostipc

import (
	"context"
	"encoding/json"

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

// Acknowledge records an explicit decision after inspection of authoritative state/history.
// target is the original workspace (or empty for global commands), namespace and command ID.
func (c *Client) Acknowledge(ctx context.Context, target hostapi.ReceiptRequest) (hostapi.AcknowledgeReceiptResult, error) {
	if target.CommandNamespace == "" || target.CommandID == "" {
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
