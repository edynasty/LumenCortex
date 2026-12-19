//go:build darwin || linux

package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
)

// TestP4WP1TerminalRotation proves receipt rotation protection for P4 terminal commands over real
// UDS: after namespace rotation the same old namespace+id cannot mint a second shell, a fresh id
// in the retired namespace is refused with reconciliation, and the live terminal list stays one.
func TestP4WP1TerminalRotation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	t.Setenv("LCX_COGNITION", "0")
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.ProviderFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
			return p3cR2Provider{model: string(m.Ref), complete: func(_ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}, nil
			}}, nil
		}
	})
	wsDir := makeWorkspaceDir(t, base, "p4rot")
	wsCanonical, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsCanonical, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName)
	cfgDoc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"model":"test/parent","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"parent":{"modelID":"synthetic-parent"}}}}}`, wsCanonical)
	if err := os.WriteFile(cfgPath, []byte(cfgDoc), 0600); err != nil {
		t.Fatal(err)
	}
	var grants []string
	for _, cp := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(cp) {
			grants = append(grants, cp)
		}
	}
	_, token, err := d.Clients().Register(RegisterOptions{ClientID: "p4-rot-client", PrincipalName: "p4-rot-client", WorkspaceScopes: []string{"*"}, Grants: grants})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	c, err := hostclient.Dial(ctx, tr, "p4-rot-client", "1")
	if err != nil {
		t.Fatal(err)
	}
	hs := c.Handshake()
	ns1 := hs.CommandNamespace
	opened, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "rot-open"}), hostapi.WorkspaceOpenRequest{Path: wsCanonical, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: opened.Workspace.WorkspaceID}
	attachment := opened.AttachmentID

	start := hostapi.TerminalStartRequest{Scope: scope, AttachmentID: attachment, Cols: 80, Rows: 24}
	first, _, err := c.TerminalStart(ctx, hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "rot-t1"}, start)
	if err != nil {
		t.Fatalf("initial start: %v", err)
	}

	// Rotate the client namespace.
	cliRec, err := d.Clients().Authenticate(token)
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := d.GlobalReceipts().RotateNamespace(context.Background(), cliRec.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.Namespace == ns1 {
		t.Fatal("rotation did not change the namespace")
	}

	// The SAME old namespace+id after rotation must not create a second shell: either it is
	// refused outright, or it replays the original committed receipt — in which case the returned
	// terminal must BE the original one, never a fresh spawn.
	second, _, replayErr := c.TerminalStart(ctx, hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "rot-t1"}, start)
	if replayErr == nil && second.Target.TerminalID != first.Target.TerminalID {
		t.Fatalf("old namespace+id minted a new terminal after rotation: %s vs %s", second.Target.TerminalID, first.Target.TerminalID)
	}
	// A FRESH id in the retired namespace is refused (reconciliation).
	if _, _, err := c.TerminalStart(ctx, hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "rot-t2"}, start); err == nil {
		t.Fatal("fresh id in retired namespace accepted")
	} else if hostapi.CodeOf(err) != hostapi.CodeReconciliationRequired {
		t.Fatalf("retired namespace error = %v, want RECONCILIATION_REQUIRED", err)
	}
	// Exactly one live terminal exists.
	list, err := c.TerminalList(ctx, hostapi.TerminalListRequest{Scope: scope, AttachmentID: attachment})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("live terminals = %d, want exactly 1", len(list.Items))
	}
}
