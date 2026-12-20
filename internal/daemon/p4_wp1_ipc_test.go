//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
)

// TestP4WP1DaemonIPCContract exercises the full daemon IPC surface end to end: handshake version
// negotiation pins current minor, terminal start/write/output over real UDS NDJSON with a real PTY, grant
// revocation cutting the stream mid-flight, and LSP status attach-only behavior.
func TestP4WP1DaemonIPCContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Setenv("LCX_COGNITION", "0")
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.ProviderFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
			return p3cR2Provider{model: string(m.Ref), complete: func(_ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}, nil
			}}, nil
		}
	})
	wsDir := makeWorkspaceDir(t, base, "p4wp1")
	wsCanonical, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsCanonical, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeLSP := filepath.Join(t.TempDir(), "fake-lsp")
	build := exec.Command("go", "build", "-o", fakeLSP, "../lsp/testdata/fakeserver")
	if raw, err := build.CombinedOutput(); err != nil {
		t.Fatalf("cannot build fake lsp server: %v: %s", err, raw)
	}
	cfgPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName)
	cfgDoc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"model":"test/parent","lsp":{"servers":{"go":{"command":%q,"args":[]}}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"parent":{"modelID":"synthetic-parent"}}}}}`, wsCanonical, fakeLSP)
	if err := os.WriteFile(cfgPath, []byte(cfgDoc), 0600); err != nil {
		t.Fatal(err)
	}
	var grants []string
	for _, cp := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(cp) {
			grants = append(grants, cp)
		}
	}
	_, token, err := d.Clients().Register(RegisterOptions{ClientID: "p4-client", PrincipalName: "p4-client", WorkspaceScopes: []string{"*"}, Grants: grants})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	c, err := hostclient.Dial(ctx, tr, "p4-client", "1")
	if err != nil {
		t.Fatal(err)
	}
	hs := c.Handshake()
	if hs.HostAPI != hostapi.APIVersion {
		t.Fatalf("handshake did not negotiate current minor: %s", hs.HostAPI)
	}
	opened, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "p4-open"}), hostapi.WorkspaceOpenRequest{Path: wsCanonical, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	ws := opened.Workspace.WorkspaceID
	attachment := opened.AttachmentID
	if attachment == "" {
		t.Fatalf("no attachment id in open view: %+v", opened)
	}
	scope := hostapi.Scope{WorkspaceID: ws}

	// terminal.start over IPC.
	started, _, err := c.TerminalStart(ctx, hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "p4-tstart"}, hostapi.TerminalStartRequest{
		Scope: scope, AttachmentID: attachment, Cols: 80, Rows: 24,
	})
	if err != nil {
		t.Fatalf("terminal start over IPC: %v", err)
	}
	if started.Target.TerminalID == "" || started.State == "" {
		t.Fatalf("start view: %+v", started)
	}

	// Open the output stream over UDS NDJSON.
	stream, err := c.TerminalOutput(ctx, hostapi.TerminalOutputRequest{
		Scope: scope, AttachmentID: attachment, Target: started.Target, Offset: "0",
	})
	if err != nil {
		t.Fatalf("open output stream: %v", err)
	}
	defer stream.Close()
	openItem, err := stream.Next(ctx)
	if err != nil {
		t.Fatalf("stream open frame: %v", err)
	}
	if openItem.Kind != "open" || openItem.ObserverID == "" {
		t.Fatalf("open frame: %+v", openItem)
	}

	// Acquire + write through the observer.
	ctrl, _, err := c.TerminalControl(ctx, hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "p4-tacquire"}, hostapi.TerminalControlRequest{
		Scope: scope, AttachmentID: attachment, Target: started.Target,
		ObserverID: openItem.ObserverID, ExpectedControllerGeneration: "0", Action: "acquire",
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	marker := "P4IPC" + strings.ReplaceAll(started.Target.TerminalID, "-", "")[:10]
	// echo off first and emit the marker in two concatenated halves: the typed input echo never
	// forges a contiguous marker, and after exec cat the shell is gone — no future output.
	writePayload := "stty -echo; printf '%s%s' '" + marker[:4] + "' '" + marker[4:] + "'; exec cat\n"
	if _, _, err := c.TerminalWrite(ctx, hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "p4-twrite"}, hostapi.TerminalWriteRequest{
		Scope: scope, AttachmentID: attachment, Target: started.Target,
		ObserverID: openItem.ObserverID, ControllerGeneration: ctrl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte(writePayload)),
	}); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Bytes arrive over real NDJSON frames.
	deadline := time.Now().Add(15 * time.Second)
	seen := ""
	for time.Now().Before(deadline) && !strings.Contains(seen, marker) {
		item, err := stream.Next(ctx)
		if err != nil {
			t.Fatalf("stream recv: %v", err)
		}
		if item.Kind == "data" {
			data, _ := base64.StdEncoding.DecodeString(item.DataBase64)
			seen += string(data)
		}
	}
	if !strings.Contains(seen, marker) {
		t.Fatalf("marker never appeared over IPC stream: %q", seen)
	}

	// lsp.status attach-only: nothing running, no error.
	status, err := c.LSPStatus(ctx, hostapi.LSPStatusRequest{Scope: scope, AttachmentID: attachment})
	if err != nil {
		t.Fatalf("lsp status: %v", err)
	}
	for _, item := range status.Items {
		if item.State == "running" {
			t.Fatalf("attach-only status started a server: %+v", item)
		}
	}

	// terminal.list shows the live terminal.
	list, err := c.TerminalList(ctx, hostapi.TerminalListRequest{Scope: scope, AttachmentID: attachment})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, item := range list.Items {
		if item.Target.TerminalID == started.Target.TerminalID {
			found = true
		}
	}
	if !found {
		t.Fatalf("started terminal not in list: %+v", list.Items)
	}

	// LSP over the same IPC surface: start the hermetic fake server and open the watch stream.
	server, _, err := c.LSPStart(ctx, hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "p4-lstart"}, hostapi.LSPStartRequest{
		Scope: scope, AttachmentID: attachment, Language: "go",
	})
	if err != nil {
		t.Fatalf("lsp start over IPC: %v", err)
	}
	if server.Target == nil {
		t.Fatalf("lsp start view without target: %+v", server)
	}
	watch, err := c.LSPWatch(ctx, hostapi.LSPWatchRequest{
		Scope: scope, AttachmentID: attachment, Target: *server.Target,
	})
	if err != nil {
		t.Fatalf("lsp watch: %v", err)
	}
	defer watch.Close()
	wopen, err := watch.Next(ctx)
	if err != nil {
		t.Fatalf("watch open frame: %v", err)
	}
	if wopen.Kind != "open" || wopen.Server == nil || wopen.Target != *server.Target {
		t.Fatalf("watch open: %+v", wopen)
	}

	// Both connections live, marker seen, LSP open validated: now revoke the exact stream
	// capabilities underneath both streams.
	grants = slices.DeleteFunc(grants, func(c string) bool { return c == hostapi.CapTerminalAttach || c == hostapi.CapLSP })
	if _, err = d.Clients().SetGrants("p4-client", grants); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	// Both streams end promptly with an error and no frame — never a silent timeout pass. The
	// bounded probe context must itself survive: a deadline hit would be a false green.
	for name, next := range map[string]func(context.Context) (string, error){
		"terminal": func(ctx context.Context) (string, error) {
			item, err := stream.Next(ctx)
			return item.Kind, err
		},
		"lsp": func(ctx context.Context) (string, error) {
			item, err := watch.Next(ctx)
			return item.Kind, err
		},
	} {
		rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Second)
		kind, err := next(rctx)
		if ctx.Err() != nil {
			t.Fatalf("%s stream: parent context cancelled", name)
		}
		if rctx.Err() != nil {
			t.Fatalf("%s stream: revocation never arrived within bound (false green)", name)
		}
		if err == nil {
			t.Fatalf("%s stream survived revocation with kind %q", name, kind)
		}
		if kind != "" {
			t.Fatalf("%s stream delivered frame %q after revocation", name, kind)
		}
		rcancel()
	}
}

// TestP4WP1DaemonVersionPinning proves a 1.5 client stays pinned on 1.5 and cannot reach the 1.6
// surface at all.
func TestP4WP1DaemonVersionPinning(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Setenv("LCX_COGNITION", "0")
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.ProviderFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
			return p3cR2Provider{model: string(m.Ref), complete: func(_ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}, nil
			}}, nil
		}
	})
	wsDir := makeWorkspaceDir(t, base, "p4pin")
	wsCanonical, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName)
	cfgDoc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"model":"test/parent","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"parent":{"modelID":"synthetic-parent"}}}}}`, wsCanonical)
	if err := os.WriteFile(cfgPath, []byte(cfgDoc), 0600); err != nil {
		t.Fatal(err)
	}
	_, token, err := d.Clients().Register(RegisterOptions{ClientID: "p4-pin", PrincipalName: "p4-pin", WorkspaceScopes: []string{"*"}, Grants: p4IPCGrants()})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	// A client handshaking at 1.5 is pinned: the server answers 1.5, and 1.6 methods are refused
	// at the transport level without leaking existence.
	raw, err := tr.Call(ctx, hostapi.MethodHandshake, mustRawJSON(t, hostapi.HandshakeRequest{
		ClientName: "p4-pin", ClientVersion: "1", HostAPI: "1.5",
	}))
	if err != nil {
		t.Fatal(err)
	}
	var hs15 hostapi.HandshakeResponse
	if err := json.Unmarshal(raw, &hs15); err != nil {
		t.Fatal(err)
	}
	if hs15.HostAPI != "1.5" {
		t.Fatalf("1.5 client not pinned: %s", hs15.HostAPI)
	}
	// A 1.6 method over the same pinned transport is NOT_SUPPORTED.
	_, err = tr.Call(ctx, hostapi.MethodTerminalList, mustRawJSON(t, hostapi.TerminalListRequest{
		Scope: hostapi.Scope{WorkspaceID: "any"}, AttachmentID: "any",
	}))
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.5 pinned transport reached 1.6 method: %v", err)
	}
}

func mustRawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func p4IPCGrants() []string {
	var out []string
	for _, cp := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(cp) {
			out = append(out, cp)
		}
	}
	return out
}
