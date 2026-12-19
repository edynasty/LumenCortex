package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// TestP4WP1AuthPreflightNoProbe proves the daemon front door validates and authorizes a 1.6
// terminal.start command BEFORE workspace resolution: a caller missing one conjunction capability is refused
// PERMISSION_DENIED even when the named workspace does not exist at all, and malformed wire shapes
// are refused before authorization. Raw HTTP posts only — the SDK is used solely for the handshake
// namespace.
func TestP4WP1AuthPreflightNoProbe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Setenv("LCX_COGNITION", "0")
	d, _, _ := newTestDaemonWithConfig(t, nil)
	// Client with every grant EXCEPT the secondary terminal-control capability; the primary
	// terminal-start capability is present, so the refusal is exactly the missing conjunction
	// member, never the primary.
	var grants []string
	for _, cp := range p4IPCGrants() {
		if cp != hostapi.CapTerminalControl {
			grants = append(grants, cp)
		}
	}
	_, token, err := d.Clients().Register(RegisterOptions{ClientID: "p4-noprobe", PrincipalName: "p4-noprobe", WorkspaceScopes: []string{"*"}, Grants: grants})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	c, err := hostclient.Dial(ctx, tr, "p4-noprobe", "1")
	if err != nil {
		t.Fatal(err)
	}
	ns := c.Handshake().CommandNamespace

	cli := newDurableUnixClient(d.Endpoint().SocketPath)
	defer cli.CloseIdleConnections()
	// post issues one raw IPC RPC and decodes the error envelope of a non-200 response. The
	// token and body are never logged.
	post := func(method string, params json.RawMessage, meta *hostapi.IPCCommandMeta) hostapi.Code {
		t.Helper()
		body := mustRawJSON(t, hostapi.IPCRequest{Params: params, Command: meta})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"http://"+ExpectedIPCHost+"/host/v1/rpc/"+method, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(hostapi.IPCHostAPIVersionHeader, "1.6")
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("post %s: %v", method, err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode == 200 {
			return ""
		}
		var he hostapi.Error
		if err := json.Unmarshal(raw, &he); err != nil {
			t.Fatalf("%s non-200 undecodable status=%d", method, resp.StatusCode)
		}
		return he.Code
	}

	// Well-shaped start against a NONEXISTENT workspace: PERMISSION_DENIED — any NOT_FOUND would
	// prove the workspace was probed before authorization.
	startParams := mustRawJSON(t, hostapi.TerminalStartRequest{
		Scope: hostapi.Scope{WorkspaceID: "ws_nonexistent_probe"}, AttachmentID: "att-x", Cols: 80, Rows: 24,
	})
	if code := post(hostapi.MethodTerminalStart, startParams, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "np-1"}); code != hostapi.CodePermissionDenied {
		t.Fatalf("missing caps against nonexistent workspace: %q", code)
	}
	// Missing command identity: typed wire refusal before any authorization verdict.
	if code := post(hostapi.MethodTerminalStart, startParams, nil); code != hostapi.CodeInvalidArgument {
		t.Fatalf("missing command identity: %q", code)
	}
	// Invalid dimensions: wire validation before authorization even with full identity.
	badCols := mustRawJSON(t, hostapi.TerminalStartRequest{
		Scope: hostapi.Scope{WorkspaceID: "ws_nonexistent_probe"}, AttachmentID: "att-x", Cols: 0, Rows: 24,
	})
	if code := post(hostapi.MethodTerminalStart, badCols, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "np-2"}); code != hostapi.CodeInvalidArgument {
		t.Fatalf("invalid cols: %q", code)
	}
}

// TestP4WP1R2GrantDiskReload proves grant mutations written through a second independent store
// handle are picked up by the live daemon store: the SAME live gate starts permitting the newly
// granted capabilities with an advanced generation, and the persisted file reloads them.
func TestP4WP1R2GrantDiskReload(t *testing.T) {
	t.Setenv("LCX_COGNITION", "0")
	d, _, _ := newTestDaemonWithConfig(t, nil)
	// Registered WITHOUT any 1.6 explicit capability.
	var base []string
	for _, cp := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(cp) && !hostapi.IsV16ExplicitCapability(cp) {
			base = append(base, cp)
		}
	}
	if _, _, err := d.Clients().Register(RegisterOptions{ClientID: "p4-reload", PrincipalName: "p4-reload", WorkspaceScopes: []string{"*"}, Grants: base}); err != nil {
		t.Fatal(err)
	}
	gate := d.Clients().Gate("p4-reload")
	if gate == nil {
		t.Fatal("no live gate for registered client")
	}
	genBefore := gate.Generation()
	explicit := []string{hostapi.CapTerminalStart, hostapi.CapTerminalControl, hostapi.CapTerminalAttach, hostapi.CapLSP, hostapi.CapLSPManage}
	for _, cp := range explicit {
		if gate.Permitted(cp) {
			t.Fatalf("capability %s already permitted before reload", cp)
		}
	}
	// A second independent writer over the same state dir applies the mutation on disk.
	writer, err := OpenClientStore(d.Clients().stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.SetGrants("p4-reload", append(append([]string{}, base...), explicit...)); err != nil {
		t.Fatalf("second-writer SetGrants: %v", err)
	}
	// The live store picks the mutation up; the same gate object now permits all five.
	if err := d.Clients().SyncFromDisk(); err != nil {
		t.Fatalf("sync: %v", err)
	}
	for _, cp := range explicit {
		if !gate.Permitted(cp) {
			t.Fatalf("capability %s not permitted after disk reload", cp)
		}
	}
	if gate.Generation() <= genBefore {
		t.Fatalf("gate generation did not advance: before=%d after=%d", genBefore, gate.Generation())
	}
	// An independently reopened store sees the persisted grants.
	reopened, err := OpenClientStore(d.Clients().stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	g2 := reopened.Gate("p4-reload")
	if g2 == nil {
		t.Fatal("reopened store lost the client")
	}
	for _, cp := range explicit {
		if !g2.Permitted(cp) {
			t.Fatalf("reopened store missing persisted capability %s", cp)
		}
	}
}

// TestP4WP1AuthNormalizeGrants proves the daemon client registry accepts all five explicit 1.6
// capabilities as grants (they are daemon-grantable, not embedded-only).
func TestP4WP1AuthNormalizeGrants(t *testing.T) {
	all := []string{
		hostapi.CapTerminalStart, hostapi.CapTerminalControl, hostapi.CapTerminalAttach,
		hostapi.CapLSP, hostapi.CapLSPManage,
	}
	out, err := normalizeGrants(all)
	if err != nil {
		t.Fatalf("normalizeGrants refused explicit 1.6 capabilities: %v", err)
	}
	if len(out) != 5 {
		t.Fatalf("normalizeGrants dropped capabilities: %v", out)
	}
}

// TestP4WP1AuthRawIPCNoAutogen proves the raw IPC transport NEVER generates a command id for a
// 1.6 mutation: no caller-chosen id means a typed refusal before any packet is sent.
func TestP4WP1AuthRawIPCNoAutogen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Setenv("LCX_COGNITION", "0")
	d, _, _ := newTestDaemonWithConfig(t, nil)
	var grants []string
	for _, cp := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(cp) {
			grants = append(grants, cp)
		}
	}
	_, token, err := d.Clients().Register(RegisterOptions{ClientID: "p4-raw", PrincipalName: "p4-raw", WorkspaceScopes: []string{"*"}, Grants: grants})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	// Complete the handshake so the transport is negotiated, then issue a raw mutation call
	// without any command identity.
	if _, err := hostclient.Dial(ctx, tr, "p4-raw", "1"); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	raw, _ := json.Marshal(hostapi.TerminalStartRequest{
		Scope: hostapi.Scope{WorkspaceID: "ws_x"}, AttachmentID: "att", Cols: 80, Rows: 24,
	})
	// Namespace present but no caller-chosen commandId: the transport refuses before any packet.
	noID := hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: "ns-raw"})
	_, _, err = tr.CallWithReceipt(noID, hostapi.MethodTerminalStart, raw)
	if err == nil || !strings.Contains(err.Error(), "commandId") {
		t.Fatalf("raw mutation without commandId: %v", err)
	}
	// CommandId present but no caller-chosen namespace: same typed refusal, no fallback.
	noNS := hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "cid-raw"})
	_, _, err = tr.CallWithReceipt(noNS, hostapi.MethodTerminalStart, raw)
	if err == nil || !strings.Contains(err.Error(), "commandNamespace") {
		t.Fatalf("raw mutation without commandNamespace: %v", err)
	}
}
