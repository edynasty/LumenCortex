package hostipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// The opt-in acceptance test uses the pinned Core executable, not a substitute HTTP endpoint.
func TestPinnedDaemonConsumer(t *testing.T) {
	binary := os.Getenv("LCX_WAVE0_DAEMON")
	if binary == "" {
		t.Skip("set LCX_WAVE0_DAEMON to the pinned Core executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// macOS limits UDS paths to 104 bytes. Use a short, private fixture root.
	root, err := os.MkdirTemp("/tmp", "lcx-w0-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "user-state"))
	ws := filepath.Join(root, "project")
	if err = os.Mkdir(ws, 0700); err != nil {
		t.Fatal(err)
	}
	path, err := config.DefaultCredentialStorePath()
	if err != nil {
		t.Fatal(err)
	}
	const marker = "wave0-fixture-not-a-real-credential"
	if err = config.NewFileCredentialStore(path).Set("WAVE0_FIXTURE", marker); err != nil {
		t.Fatal(err)
	}
	flags := []string{"--runtime-dir", filepath.Join(root, "run"), "--state-dir", filepath.Join(root, "state")}
	cli := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, append(args, flags...)...)
		out, e := cmd.Output()
		if e != nil {
			t.Fatalf("daemon CLI %v: %v", args, e)
		}
		return out
	}
	register := func(name, grants string) string {
		var view struct {
			Token string `json:"token"`
		}
		if e := json.Unmarshal(cli("daemon", "client", "register", "--principal", name, "--grants", grants), &view); e != nil || view.Token == "" {
			t.Fatal("registration failed")
		}
		return view.Token
	}
	token := register("wave0-owner", "all")
	reader := register("wave0-reader", hostapi.CapSessionsRead)
	cmd := exec.CommandContext(ctx, binary, append([]string{"daemon", "serve"}, flags...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() }()
	var endpoint struct {
		Socket string `json:"socketPath"`
	}
	if err = json.NewDecoder(bufio.NewReader(stdout)).Decode(&endpoint); err != nil || endpoint.Socket == "" {
		t.Fatalf("daemon endpoint: %v", err)
	}
	var dials atomic.Int32
	open := func(token string) *Client {
		t.Helper()
		c, e := Open(ctx, hostclient.IPCConfig{SocketPath: endpoint.Socket, Token: token, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dials.Add(1)
			return (&net.Dialer{}).DialContext(ctx, "unix", endpoint.Socket)
		}})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(c.Close)
		return c
	}
	c := open(token)
	hs := c.Host.Handshake()
	if hs.HostAPI != "1.3" {
		t.Fatalf("selected %q", hs.HostAPI)
	}
	schema, initial, err := c.Config(ctx, nil)
	if err != nil || schema.Digest != config.SchemaDigest() || schema.Digest != initial.SchemaDigest || len(schema.Schema) == 0 {
		t.Fatalf("canonical schema/config: %v", err)
	}
	creds, err := c.Host.CredentialsStatus(ctx)
	if err != nil || len(creds.Credentials) != 1 || creds.Credentials[0].Name != "WAVE0_FIXTURE" || !creds.Credentials[0].Configured {
		t.Fatal("credential names unavailable")
	}
	body := json.RawMessage(`{"providers":{"dummy":{"settings":{"apiKey":"{secret:WAVE0_FIXTURE}"},"models":{"a":{"modelID":"a"}}}}}`)
	patch, err := c.Patch(ctx, nil, hostapi.ConfigScopeGlobal, initial.GlobalDigest, body)
	if err != nil || patch.Digest == initial.GlobalDigest {
		t.Fatalf("CAS write: %v", err)
	}
	_, err = c.Patch(ctx, nil, hostapi.ConfigScopeGlobal, initial.GlobalDigest, json.RawMessage(`{}`))
	requireCode(t, err, hostapi.CodePreconditionFailed)
	_, persisted, err := c.Config(ctx, nil)
	encoded, _ := json.Marshal(struct {
		View        hostapi.ConfigView
		Credentials hostapi.CredentialsStatusView
	}{persisted, creds})
	if err != nil || persisted.GlobalDigest != patch.Digest || strings.Contains(string(encoded), marker) || !strings.Contains(string(persisted.GlobalDocument), "WAVE0_FIXTURE") {
		t.Fatal("CAS or redaction regression")
	}
	denied := open(reader)
	_, _, err = denied.Config(ctx, nil)
	requireCode(t, err, hostapi.CodePermissionDenied)
	w, err := c.Host.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: ws})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: w.Workspace.WorkspaceID}
	target := hostapi.ReceiptRequest{Scope: scope, CommandNamespace: hs.CommandNamespace, CommandID: "wave0-create"}
	s, err := c.Host.CreateSession(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: target.CommandNamespace, CommandID: target.CommandID}), hostapi.CreateSessionRequest{Scope: scope, Goal: "IPC compatibility fixture"})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := c.Host.CommandReceipt(ctx, target)
	if err != nil || receipt.Outcome != hostapi.OutcomeSucceeded || receipt.CommandID != target.CommandID {
		t.Fatalf("persisted receipt: %+v %v", receipt, err)
	}
	_, err = c.Acknowledge(ctx, target)
	requireCode(t, err, hostapi.CodePreconditionFailed)
	// An invalid MCP document fails genuine Core preparation after the state store opens.
	// This generates a real settled-unknown receipt without internal fault hooks or DB edits.
	bad := filepath.Join(root, "invalid-project")
	if e := os.MkdirAll(filepath.Join(bad, ".lumencortex"), 0700); e != nil {
		t.Fatal(e)
	}
	mcp := filepath.Join(bad, ".lumencortex", "mcp.json")
	if e := os.WriteFile(mcp, []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	unknown := hostapi.ReceiptRequest{CommandNamespace: hs.CommandNamespace, CommandID: "wave0-open-unresolved"}
	command := hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: unknown.CommandNamespace, CommandID: unknown.CommandID})
	_, err = c.Host.WorkspaceOpen(command, hostapi.WorkspaceOpenRequest{Path: bad})
	requireCode(t, err, hostapi.CodeOutcomeUnknown)
	readback, err := c.Host.CommandReceipt(ctx, unknown)
	if err != nil || readback.Phase != hostapi.PhaseSettled || readback.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("unknown receipt: %+v %v", readback, err)
	}
	view, err := c.Host.WorkspaceList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ready, failed := 0, 0
	for _, item := range view.Workspaces {
		switch {
		case item.Workspace.WorkspaceID == scope.WorkspaceID && item.State == "ready":
			ready++
		case item.State == "open_failed" && item.Attachments == 0:
			failed++
		}
	}
	if ready != 1 || failed != 1 || len(view.Workspaces) != 2 {
		t.Fatalf("authoritative workspace list: %+v", view)
	}
	for attempt := range 2 {
		ack, e := c.Acknowledge(ctx, unknown)
		if e != nil || ack.Acknowledged != (attempt == 0) || ack.AlreadyAcknowledged != (attempt == 1) || ack.Receipt.Outcome != hostapi.OutcomeUnknown || ack.Receipt.DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged {
			t.Fatalf("ACK %d: %+v %v", attempt, ack, e)
		}
	}
	t.Log("real settled-unknown receipt reconciled from authoritative workspace state and ACKed twice; original outcome stayed unknown")
	sessionScope := hostapi.Scope{WorkspaceID: scope.WorkspaceID, SessionID: s.SessionID}
	// Negotiate a lower minor on a separate socket pool; no fake server or rewritten reply.
	older, e := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: endpoint.Socket, Token: token})
	if e != nil {
		t.Fatal(e)
	}
	defer older.Close()
	negotiate := func(tr *hostclient.IPCTransport, offer string) (hostapi.HandshakeResponse, error) {
		body, _ := json.Marshal(hostapi.HandshakeRequest{HostAPI: offer, ClientName: "wave0-version-check"})
		raw, err := tr.Call(ctx, hostapi.MethodHandshake, body)
		if err != nil {
			return hostapi.HandshakeResponse{}, err
		}
		var response hostapi.HandshakeResponse
		return response, json.Unmarshal(raw, &response)
	}
	legacy, e := negotiate(older, "1.2")
	if e != nil || legacy.HostAPI != "1.2" {
		t.Fatalf("legacy minor=%q: %v", legacy.HostAPI, e)
	}
	_, e = negotiate(c.transport, "1.2")
	requireCode(t, e, hostapi.CodeVersionIncompatible)
	_, e = negotiate(older, "2.0")
	requireCode(t, e, hostapi.CodeVersionIncompatible)
	legacyQuery, _ := json.Marshal(hostapi.ListSessionsRequest{Scope: scope})
	for range 2 {
		if _, e = older.Call(ctx, hostapi.MethodListSessions, legacyQuery); e != nil {
			t.Fatal(e)
		}
	}
	older.Close()
	if _, e = older.Call(ctx, hostapi.MethodListSessions, legacyQuery); e != nil {
		t.Fatal(e)
	}
	t.Logf("selected 1.2 on separate transport; switched minor and incompatible major refused; 1.2 pooled and reconnected reads worked")
	before := dials.Load()
	c.transport.Close() // Force a new socket without renegotiating.
	if page, e := c.Host.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: scope}); e != nil || len(page.Sessions) != 1 || page.Sessions[0].SessionID != s.SessionID || dials.Load() <= before {
		t.Fatalf("reconnect query: %v", e)
	}
	stream, err := c.Host.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{Scope: sessionScope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Open(ctx); err != nil {
		t.Fatal(err)
	}
	_ = stream.Close()
	for _, key := range []string{"LCX_WAVE0_PRIOR_IPC", "LCX_WAVE0_SUPPORTED_IPC"} {
		if bin := os.Getenv(key); bin != "" {
			client := exec.CommandContext(ctx, bin, endpoint.Socket, scope.WorkspaceID, s.SessionID)
			client.Env = append(os.Environ(), "LCX_WAVE0_TOKEN="+token)
			out, e := client.Output()
			if e != nil {
				t.Fatalf("%s client: %v", key, e)
			}
			t.Logf("%s: %s", key, strings.TrimSpace(string(out)))
		}
	}
	t.Logf("selected=%s schema=%s redacted CAS and names-only credential status; reconnect and scoped stream; clean receipt=%s rejected by ACK", hs.HostAPI, schema.Digest, receipt.CommandID)
}

func requireCode(t *testing.T, err error, code hostapi.Code) {
	t.Helper()
	if !errors.Is(err, &hostapi.Error{Code: code}) {
		t.Fatalf("want %s, got %v", code, err)
	}
}
