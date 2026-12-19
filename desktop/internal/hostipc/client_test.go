package hostipc

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Every durable write is refused before dispatch without a caller-owned command identity.
// The client has no Host or transport, so any dispatch would panic.
func TestWritesRequireCommandIdentity(t *testing.T) {
	c := &Client{}
	ctx := context.Background()
	writes := map[string]func(hostapi.IPCCommandMeta) error{
		"PatchWithCommand": func(m hostapi.IPCCommandMeta) error {
			_, err := c.PatchWithCommand(ctx, m, nil, hostapi.ConfigScopeGlobal, "", []byte(`{}`))
			return err
		},
		"SetWorkspaceTrust": func(m hostapi.IPCCommandMeta) error {
			_, err := c.SetWorkspaceTrust(ctx, m, hostapi.ConfigTrustSetRequest{Trusted: true})
			return err
		},
		"SetCredential": func(m hostapi.IPCCommandMeta) error {
			_, err := c.SetCredential(ctx, m, hostapi.CredentialsSetRequest{Name: "A4_UNIT", Value: "unit-value"})
			return err
		},
		"DeleteCredential": func(m hostapi.IPCCommandMeta) error {
			_, err := c.DeleteCredential(ctx, m, hostapi.CredentialsDeleteRequest{Name: "A4_UNIT"})
			return err
		},
		"UpdateMCPConfig": func(m hostapi.IPCCommandMeta) error {
			_, err := c.UpdateMCPConfig(ctx, m, hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, Servers: []byte(`{}`)})
			return err
		},
		"UpdatePluginsDesired": func(m hostapi.IPCCommandMeta) error {
			_, err := c.UpdatePluginsDesired(ctx, m, hostapi.PluginsDesiredUpdateRequest{PluginID: "a4-unit"})
			return err
		},
		"Acknowledge": func(m hostapi.IPCCommandMeta) error {
			_, err := c.Acknowledge(ctx, hostapi.ReceiptRequest{CommandNamespace: m.CommandNamespace, CommandID: m.CommandID})
			return err
		},
	}
	metas := map[string]hostapi.IPCCommandMeta{
		"no namespace": {CommandID: "a4-unit"},
		"no ID":        {CommandNamespace: "a4-unit"},
		// NEON-W1-N03: blank parts are refused here too, without a round trip to Core.
		"blank namespace": {CommandNamespace: " \t", CommandID: "a4-unit"},
		"blank ID":        {CommandNamespace: "a4-unit", CommandID: "\n  "},
	}
	for name, write := range writes {
		for missing, meta := range metas {
			t.Run(name+"/"+missing, func(t *testing.T) {
				requireCode(t, write(meta), hostapi.CodeInvalidArgument)
			})
		}
	}
}
