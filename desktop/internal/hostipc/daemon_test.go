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
	"github.com/edynasty/LumenCortex/desktop/internal/daemontest"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// fixtureSecret is stored before the daemon starts; no response may ever contain it.
const fixtureSecret = "wave0-fixture-not-a-real-credential"

// pinnedDaemon is a served pinned Core executable in a private fixture root.
type pinnedDaemon struct {
	root, ws, socket string
	tokens           []string // in registration order
	dials            atomic.Int32
	open             func(token string) *Client
}

// daemonGrants lists daemon capabilities explicitly: "all" excludes the opt-in 1.5 capabilities.
// These fixtures do not request Cognitive experience.
func daemonGrants() string {
	var grants []string
	for _, cap := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(cap) && cap != hostapi.CapSessionContextExperience {
			grants = append(grants, cap)
		}
	}
	return strings.Join(grants, ",")
}

// startPinnedDaemon registers principals (name, grants) and then serves the pinned Core executable.
// Cleanups close clients, stop the daemon, remove the root and cancel ctx, in that order.
func startPinnedDaemon(t *testing.T, principals ...[2]string) (context.Context, *pinnedDaemon) {
	t.Helper()
	binary := os.Getenv("LCX_WAVE0_DAEMON")
	if binary == "" {
		t.Skip("set LCX_WAVE0_DAEMON to the pinned Core executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	// macOS limits UDS paths to 104 bytes. Use a short, private fixture root.
	root, err := daemontest.NewRoot("lcx-w0-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "user-state"))
	d := &pinnedDaemon{root: root, ws: filepath.Join(root, "project")}
	if err = os.Mkdir(d.ws, 0700); err != nil {
		t.Fatal(err)
	}
	path, err := config.DefaultCredentialStorePath()
	if err != nil {
		t.Fatal(err)
	}
	if err = config.NewFileCredentialStore(path).Set("WAVE0_FIXTURE", fixtureSecret); err != nil {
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
	for _, p := range principals {
		var view struct {
			Token string `json:"token"`
		}
		if e := json.Unmarshal(cli("daemon", "client", "register", "--principal", p[0], "--grants", p[1]), &view); e != nil || view.Token == "" {
			t.Fatal("registration failed")
		}
		d.tokens = append(d.tokens, view.Token)
	}
	cmd := exec.CommandContext(ctx, binary, append([]string{"daemon", "serve"}, flags...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() })
	var endpoint struct {
		Socket string `json:"socketPath"`
	}
	if err = json.NewDecoder(bufio.NewReader(stdout)).Decode(&endpoint); err != nil || endpoint.Socket == "" {
		t.Fatalf("daemon endpoint: %v", err)
	}
	d.socket = endpoint.Socket
	d.open = func(token string) *Client {
		t.Helper()
		c, e := Open(ctx, hostclient.IPCConfig{SocketPath: d.socket, Token: token, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d.dials.Add(1)
			return (&net.Dialer{}).DialContext(ctx, "unix", d.socket)
		}})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(c.Close)
		return c
	}
	return ctx, d
}

// The opt-in acceptance test uses the pinned Core executable, not a substitute HTTP endpoint.
func TestPinnedDaemonConsumer(t *testing.T) {
	ctx, d := startPinnedDaemon(t, [2]string{"wave0-owner", daemonGrants()}, [2]string{"wave0-reader", hostapi.CapSessionsRead})
	root, ws, open, token, reader := d.root, d.ws, d.open, d.tokens[0], d.tokens[1]
	c := open(token)
	hs := c.Host.Handshake()
	if hs.HostAPI != hostapi.APIVersion {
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
	if err != nil || persisted.GlobalDigest != patch.Digest || strings.Contains(string(encoded), fixtureSecret) || !strings.Contains(string(persisted.GlobalDocument), "WAVE0_FIXTURE") {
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
	older, e := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.socket, Token: token})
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
	before := d.dials.Load()
	c.transport.Close() // Force a new socket without renegotiating.
	if page, e := c.Host.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: scope}); e != nil || len(page.Sessions) != 1 || page.Sessions[0].SessionID != s.SessionID || d.dials.Load() <= before {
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
			client := exec.CommandContext(ctx, bin, d.socket, scope.WorkspaceID, s.SessionID)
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

// The "all" principal negotiates 1.5 but cannot use its explicit-only capabilities.
func TestPinnedDaemonHost15Reads(t *testing.T) {
	ctx, d := startPinnedDaemon(t, [2]string{"v15-owner", daemonGrants()}, [2]string{"v15-all", "all"})
	owner, legacyGrants := d.open(d.tokens[0]), d.open(d.tokens[1])
	for _, client := range []*Client{owner, legacyGrants} {
		if got := client.Host.Handshake().HostAPI; got != hostapi.APIVersion {
			t.Fatalf("selected %q, want %s", got, hostapi.APIVersion)
		}
	}
	w, err := owner.Host.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: d.ws})
	if err != nil {
		t.Fatal(err)
	}
	ws := hostapi.Scope{WorkspaceID: w.Workspace.WorkspaceID}
	ns := owner.Host.Handshake().CommandNamespace
	// WP6 and D-10 require workspace trust in addition to their grants.
	_, cfg, err := owner.Config(ctx, &ws)
	if err != nil {
		t.Fatal(err)
	}
	_, err = owner.SetWorkspaceTrust(ctx, hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "v15-trust"}, hostapi.ConfigTrustSetRequest{
		Scope: ws, Trusted: true, ExpectedGlobalDigest: cfg.GlobalDigest,
	})
	if err != nil {
		t.Fatal(err)
	}
	meta := hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "v15-create"}
	s, err := owner.Host.CreateSession(hostclient.WithCommand(ctx, meta), hostapi.CreateSessionRequest{Scope: ws, Goal: "Host 1.5 IPC fixture"})
	if err != nil {
		t.Fatal(err)
	}
	session := hostapi.Scope{WorkspaceID: ws.WorkspaceID, SessionID: s.SessionID}

	refused := func(t *testing.T, method string, req any, err error) {
		t.Helper()
		requireCode(t, err, hostapi.CodePermissionDenied)
		// Check the daemon's gate as well as the typed client's handshake gate.
		params, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		_, err = legacyGrants.transport.Call(ctx, method, params)
		requireCode(t, err, hostapi.CodePermissionDenied)
	}
	t.Run(hostapi.MethodWP8WorkspaceStorageHealth, func(t *testing.T) {
		req := hostapi.WP8WorkspaceStorageHealthRequest{Scope: ws}
		health, err := owner.WorkspaceStorageHealth(ctx, req)
		if err != nil || health.Database.Kind != "workspace_store" {
			t.Fatalf("workspace storage health: %+v %v", health, err)
		}
		_, err = legacyGrants.WorkspaceStorageHealth(ctx, req)
		refused(t, hostapi.MethodWP8WorkspaceStorageHealth, req, err)
	})
	t.Run(hostapi.MethodWP8PluginsCatalogInspect, func(t *testing.T) {
		req := hostapi.WP8PluginsCatalogInspectRequest{Scope: ws}
		catalog, err := owner.PluginsCatalog(ctx, req)
		if err != nil || catalog.PluginAPIVersion < 1 || catalog.Plugins == nil || !catalog.StateReadable || catalog.StateError != "" {
			t.Fatalf("plugin catalog: %+v %v", catalog, err)
		}
		if catalog.StatePath != nil && catalog.StatePath.Kind != "global_plugins_file" {
			t.Fatalf("plugin state location: %+v", catalog.StatePath)
		}
		// The redacted projection carries symbolic locations only: no fixture root or home path.
		wire, err := json.Marshal(catalog)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{d.ws, filepath.Dir(d.ws), "plugins.json", "defaultRoot"} {
			if strings.Contains(string(wire), private) {
				t.Fatalf("plugin catalog discloses %q: %s", private, wire)
			}
		}
		_, err = legacyGrants.PluginsCatalog(ctx, req)
		refused(t, hostapi.MethodWP8PluginsCatalogInspect, req, err)
	})
	t.Run(hostapi.MethodSessionContextWindow, func(t *testing.T) {
		req := hostapi.ContextWindowRequest{Scope: session}
		window, err := owner.SessionContextWindow(ctx, req)
		if err != nil || window.Scope != session || window.ObservationID == "" {
			t.Fatalf("session context window: %+v %v", window, err)
		}
		_, err = legacyGrants.SessionContextWindow(ctx, req)
		refused(t, hostapi.MethodSessionContextWindow, req, err)
	})
	t.Run(hostapi.MethodRecoveryChildPlan, func(t *testing.T) {
		req := hostapi.RecoveryChildPlanRequest{Scope: session}
		plan, err := owner.RecoveryChildPlan(ctx, req)
		if err != nil || plan.Entries == nil || len(plan.Entries) != 0 || plan.Next != "" {
			t.Fatalf("recovery plan for childless session: %+v %v", plan, err)
		}
		_, err = legacyGrants.RecoveryChildPlan(ctx, req)
		refused(t, hostapi.MethodRecoveryChildPlan, req, err)
	})
}

func requireCode(t *testing.T, err error, code hostapi.Code) {
	t.Helper()
	if !errors.Is(err, &hostapi.Error{Code: code}) {
		t.Fatalf("want %s, got %v", code, err)
	}
}

// Host API 1.3 write primitives against the pinned Core executable: caller-owned command identity,
// CAS refusals returned as-is, names-only credentials and capability refusals.
func TestPinnedDaemonHost13Primitives(t *testing.T) {
	ctx, d := startPinnedDaemon(t,
		[2]string{"a4-owner", daemonGrants()},
		[2]string{"a4-reader", hostapi.CapSessionsRead},
		[2]string{"a4-config", hostapi.CapConfiguration})
	c := d.open(d.tokens[0])
	ns := c.Host.Handshake().CommandNamespace
	meta := func(id string) hostapi.IPCCommandMeta {
		return hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
	}
	receipt := func(id string) hostapi.CommandReceipt {
		t.Helper()
		r, err := c.Host.CommandReceipt(ctx, hostapi.ReceiptRequest{CommandNamespace: ns, CommandID: id})
		if err != nil || r.CommandID != id || r.CommandNamespace != ns {
			t.Fatalf("receipt %s: %+v %v", id, r, err)
		}
		return r
	}
	const secret = "a4-fixture-secret-not-a-real-credential"
	var responses []any // every response and receipt; none may carry a secret value

	// Plugins first: with no open Engine Core skips the registration check, and a missing
	// plugins.json has the empty digest.
	var sunk *hostapi.CommandReceipt
	sink := hostclient.WithReceiptSink(ctx, func(r *hostapi.CommandReceipt) { sunk = r })
	plugin, err := c.UpdatePluginsDesired(sink, meta("a4-plugins"), hostapi.PluginsDesiredUpdateRequest{PluginID: "a4-fixture"})
	if err != nil || plugin.Enabled || plugin.Digest == "" || len(plugin.Workspaces) != 0 || sunk == nil || sunk.CommandID != "a4-plugins" || sunk.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("plugins desired: %+v %+v %v", plugin, sunk, err)
	}
	_, err = c.UpdatePluginsDesired(ctx, meta("a4-plugins-stale"), hostapi.PluginsDesiredUpdateRequest{PluginID: "a4-fixture", Enabled: true})
	requireCode(t, err, hostapi.CodePreconditionFailed)
	responses = append(responses, plugin, receipt("a4-plugins"), receipt("a4-plugins-stale"))

	_, initial, err := c.Config(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"providers":{"dummy":{"settings":{"apiKey":"{secret:WAVE0_FIXTURE}"},"models":{"a":{"modelID":"a"}}}}}`)
	patch, err := c.PatchWithCommand(ctx, meta("a4-patch"), nil, hostapi.ConfigScopeGlobal, initial.GlobalDigest, body)
	if err != nil || patch.Digest == initial.GlobalDigest || receipt("a4-patch").Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("CAS write: %+v %v", patch, err)
	}
	_, err = c.PatchWithCommand(ctx, meta("a4-patch-stale"), nil, hostapi.ConfigScopeGlobal, initial.GlobalDigest, json.RawMessage(`{}`))
	requireCode(t, err, hostapi.CodePreconditionFailed)
	// Core settles the CAS refusal as a rejected receipt under the caller's command ID.
	stale := receipt("a4-patch-stale")
	if stale.Phase != hostapi.PhaseRejected || stale.Error == nil || stale.Error.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale receipt: %+v", stale)
	}
	responses = append(responses, patch, stale)

	set, err := c.SetCredential(ctx, meta("a4-cred-set"), hostapi.CredentialsSetRequest{Name: "A4_FIXTURE", Value: secret})
	if err != nil || set.Name != "A4_FIXTURE" || !set.Configured {
		t.Fatalf("credential set: %+v %v", set, err)
	}
	names := func() map[string]bool {
		t.Helper()
		status, e := c.CredentialsStatus(ctx)
		if e != nil || !status.StoreAvailable {
			t.Fatalf("credential status: %v", e)
		}
		responses = append(responses, status)
		out := map[string]bool{}
		for _, item := range status.Credentials {
			out[item.Name] = item.Configured
		}
		return out
	}
	if got := names(); !got["A4_FIXTURE"] || !got["WAVE0_FIXTURE"] {
		t.Fatalf("names after set: %v", got)
	}
	del, err := c.DeleteCredential(ctx, meta("a4-cred-delete"), hostapi.CredentialsDeleteRequest{Name: "A4_FIXTURE"})
	if err != nil || del.Name != "A4_FIXTURE" || del.Configured {
		t.Fatalf("credential delete: %+v %v", del, err)
	}
	if got := names(); len(got) != 1 || !got["WAVE0_FIXTURE"] {
		t.Fatalf("names after delete: %v", got)
	}
	responses = append(responses, set, del, receipt("a4-cred-set"), receipt("a4-cred-delete"))

	w, err := c.Host.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: d.ws})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: w.Workspace.WorkspaceID}
	_, before, err := c.Config(ctx, &scope)
	if err != nil || before.Trusted || before.GlobalDigest != patch.Digest {
		t.Fatalf("workspace config: %v", err)
	}
	trust, err := c.SetWorkspaceTrust(ctx, meta("a4-trust"), hostapi.ConfigTrustSetRequest{Scope: scope, Trusted: true, ExpectedGlobalDigest: before.GlobalDigest})
	if err != nil || !trust.Trusted || trust.WorkspaceID != scope.WorkspaceID || trust.GlobalDigest == before.GlobalDigest {
		t.Fatalf("trust set: %+v %v", trust, err)
	}
	if _, after, e := c.Config(ctx, &scope); e != nil || !after.Trusted || after.GlobalDigest != trust.GlobalDigest {
		t.Fatalf("trust readback: %v", e)
	}
	_, err = c.SetWorkspaceTrust(ctx, meta("a4-trust-stale"), hostapi.ConfigTrustSetRequest{Scope: scope, ExpectedGlobalDigest: before.GlobalDigest})
	requireCode(t, err, hostapi.CodePreconditionFailed)
	responses = append(responses, trust)

	// A missing global mcp.json reads as no servers with the empty digest. The literal env value
	// must come back redacted.
	empty, err := c.MCPConfig(ctx, hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal})
	if err != nil || empty.Digest != "" {
		t.Fatalf("MCP read: %+v %v", empty, err)
	}
	servers := json.RawMessage(`{"a4":{"command":"/usr/bin/true","disabled":true,"env":{"A4_LITERAL":"` + secret + `"}}}`)
	mcp, err := c.UpdateMCPConfig(ctx, meta("a4-mcp"), hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, Servers: servers})
	if err != nil || mcp.Digest == "" || !strings.Contains(string(mcp.Servers), `"a4"`) {
		t.Fatalf("MCP update: %+v %v", mcp, err)
	}
	if read, e := c.MCPConfig(ctx, hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal}); e != nil || read.Digest != mcp.Digest {
		t.Fatalf("MCP readback: %+v %v", read, e)
	} else {
		responses = append(responses, read)
	}
	_, err = c.UpdateMCPConfig(ctx, meta("a4-mcp-stale"), hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, Servers: json.RawMessage(`{}`)})
	requireCode(t, err, hostapi.CodePreconditionFailed)
	responses = append(responses, mcp, receipt("a4-mcp"), receipt("a4-mcp-stale"))

	// With an Engine open, Core refuses a plugin no open Engine registers before any write.
	_, err = c.UpdatePluginsDesired(ctx, meta("a4-plugins-unregistered"), hostapi.PluginsDesiredUpdateRequest{PluginID: "a4-fixture", Enabled: true, ExpectedDigest: plugin.Digest})
	requireCode(t, err, hostapi.CodeNotFound)

	encoded, _ := json.Marshal(responses)
	if strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), fixtureSecret) {
		t.Fatal("a secret value leaked into a response or receipt")
	}

	// Missing command identity is refused before dispatch: nothing is written and no receipt exists.
	_, err = c.SetCredential(ctx, hostapi.IPCCommandMeta{CommandNamespace: ns}, hostapi.CredentialsSetRequest{Name: "A4_NO_ID", Value: secret})
	requireCode(t, err, hostapi.CodeInvalidArgument)
	_, err = c.SetCredential(ctx, hostapi.IPCCommandMeta{CommandID: "a4-no-namespace"}, hostapi.CredentialsSetRequest{Name: "A4_NO_ID", Value: secret})
	requireCode(t, err, hostapi.CodeInvalidArgument)
	if got := names(); got["A4_NO_ID"] {
		t.Fatal("a write without command identity reached Core")
	}
	_, err = c.Host.CommandReceipt(ctx, hostapi.ReceiptRequest{CommandNamespace: ns, CommandID: "a4-no-namespace"})
	requireCode(t, err, hostapi.CodeNotFound)

	// hostclient refuses ungranted capabilities from the handshake grants before sending.
	writes := func(denied *Client, id string) map[string]error {
		m := hostapi.IPCCommandMeta{CommandNamespace: denied.Host.Handshake().CommandNamespace, CommandID: id}
		out := map[string]error{}
		_, out["trust"] = denied.SetWorkspaceTrust(ctx, m, hostapi.ConfigTrustSetRequest{Scope: scope, ExpectedGlobalDigest: trust.GlobalDigest})
		_, out["credential set"] = denied.SetCredential(ctx, m, hostapi.CredentialsSetRequest{Name: "A4_DENIED", Value: secret})
		_, out["credential delete"] = denied.DeleteCredential(ctx, m, hostapi.CredentialsDeleteRequest{Name: "WAVE0_FIXTURE"})
		_, out["mcp"] = denied.UpdateMCPConfig(ctx, m, hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: mcp.Digest, Servers: json.RawMessage(`{}`)})
		_, out["plugins"] = denied.UpdatePluginsDesired(ctx, m, hostapi.PluginsDesiredUpdateRequest{PluginID: "a4-fixture", ExpectedDigest: plugin.Digest})
		_, out["credential status"] = denied.CredentialsStatus(ctx)
		return out
	}
	reader, configOnly := d.open(d.tokens[1]), d.open(d.tokens[2])
	readerErrs := writes(reader, "a4-denied-reader")
	_, readerErrs["patch"] = reader.PatchWithCommand(ctx, meta("a4-denied-reader-patch"), nil, hostapi.ConfigScopeGlobal, trust.GlobalDigest, json.RawMessage(`{}`))
	_, readerErrs["mcp read"] = reader.MCPConfig(ctx, hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal})
	for name, e := range readerErrs {
		t.Run("reader/"+name, func(t *testing.T) { requireCode(t, e, hostapi.CodePermissionDenied) })
	}
	for name, e := range writes(configOnly, "a4-denied-config") {
		t.Run("configuration-only/"+name, func(t *testing.T) { requireCode(t, e, hostapi.CodePermissionDenied) })
	}
	// The daemon enforces the same grant when the local check is bypassed on the raw transport.
	params, _ := json.Marshal(hostapi.CredentialsSetRequest{Name: "A4_DENIED", Value: secret})
	_, err = configOnly.transport.Call(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: configOnly.Host.Handshake().CommandNamespace, CommandID: "a4-denied-raw"}), hostapi.MethodCredentialsSet, params)
	requireCode(t, err, hostapi.CodePermissionDenied)
	if got := names(); len(got) != 1 || !got["WAVE0_FIXTURE"] {
		t.Fatalf("names after denied writes: %v", got)
	}
	t.Logf("namespace=%s plugins/config/trust/MCP CAS writes committed then stale digests refused; credential set/delete names-only; unregistered plugin NOT_FOUND with an open Engine; missing identity and ungranted capabilities refused", ns)
}

// Host API 1.10 adds the three external execution methods behind a daemon-only, explicitly granted
// capability; 1.11 adds the ordinary live reply stream; 1.12 adds the opt-in registry read.
// 1.13 adds a native Start option without changing grants; 1.14 adds two opt-in Git reads.
func TestHostHarnessCatalogAndExplicitGrants(t *testing.T) {
	// Check the negotiated 1.14 surface, not the size of a newer server's catalog.
	v17, available := 0, 0
	for _, m := range hostapi.Catalog() {
		if hostapi.IsV17Method(m.Name) && hostapi.MethodAvailableAt(m, 7) {
			v17++
		}
		if hostapi.MethodAvailableAt(m, 14) {
			available++
		}
	}
	if hostapi.APIMajor != 1 || hostapi.APIMinor < 14 || available != 215 {
		t.Fatalf("Host API %s exposes %d methods at 1.14, want 215", hostapi.APIVersion, available)
	}
	if v17 != 29 {
		t.Fatalf("%d 1.7 methods, want 29", v17)
	}
	for _, name := range []string{hostapi.MethodGoalBudgetUpdateV2, hostapi.MethodDelegationPrepare, hostapi.MethodDelegationAuthorize, hostapi.MethodDelegationRevoke, hostapi.MethodDelegationList, hostapi.MethodWorktreesDispatchHolds, hostapi.MethodWorktreesResolveDispatchHold, hostapi.MethodHubRespawnDriftedTask} {
		m, ok := hostapi.LookupMethod(name)
		if !ok || hostapi.MethodAvailableAt(m, 22) || !hostapi.MethodAvailableAt(m, 23) {
			t.Fatalf("%s must first be available at Host API 1.23", name)
		}
	}
	for _, name := range []string{
		hostapi.MethodGoalCreateDelivery, hostapi.MethodDispatchMerge, hostapi.MethodDispatchMerges,
		hostapi.MethodDispatchCancelMerge, hostapi.MethodDispatchResolveMerge,
		hostapi.MethodWorktreesVerifyAndApply, hostapi.MethodWorktreesResolveApply,
	} {
		m, ok := hostapi.LookupMethod(name)
		if !ok || hostapi.MethodAvailableAt(m, 21) || !hostapi.MethodAvailableAt(m, 22) || hostapi.APIMinor < 22 {
			t.Fatalf("%s must first be available at Host API 1.22 (client %s)", name, hostapi.APIVersion)
		}
	}
	granted := map[string]bool{}
	for _, c := range strings.Split(daemonGrants(), ",") {
		granted[c] = true
	}
	if !hostapi.IsDaemonOnlyCapability(hostapi.CapExternalHarness) || !granted[hostapi.CapExternalHarness] {
		t.Fatal("external harness must be explicitly granted to the Desktop daemon client")
	}
	if !granted[hostapi.CapGitHistory] {
		t.Fatal("Git history must be explicitly granted to the Desktop daemon client")
	}
	explicit, added := 0, 0
	for _, c := range hostapi.SupportedCapabilities() {
		if !hostapi.IsV16ExplicitCapability(c) {
			continue
		}
		explicit++
		if hostapi.IsV16AddedCapability(c) {
			added++
		}
		if !hostapi.IsDaemonOnlyCapability(c) || hostapi.IsEmbeddedOnlyCapability(c) || !granted[c] {
			t.Errorf("%s: daemon-only=%v embedded-only=%v granted=%v", c, hostapi.IsDaemonOnlyCapability(c), hostapi.IsEmbeddedOnlyCapability(c), granted[c])
		}
	}
	if explicit != 25 || added != 20 {
		t.Fatalf("%d explicit 1.6 capabilities (%d added), want 25 (20 added)", explicit, added)
	}
	v17Explicit := 0
	for _, c := range hostapi.SupportedCapabilities() {
		if !hostapi.IsV17ExplicitCapability(c) {
			continue
		}
		v17Explicit++
		if !hostapi.IsDaemonOnlyCapability(c) || hostapi.IsEmbeddedOnlyCapability(c) || !granted[c] {
			t.Errorf("%s: daemon-only=%v embedded-only=%v granted=%v", c, hostapi.IsDaemonOnlyCapability(c), hostapi.IsEmbeddedOnlyCapability(c), granted[c])
		}
	}
	if v17Explicit != 10 {
		t.Fatalf("%d explicit 1.7 capabilities, want 10", v17Explicit)
	}
}

// explicitCapability is any capability "--grants all" withholds.
func explicitCapability(c string) bool {
	return hostapi.IsBotCapability(c) || hostapi.IsV15AddedCapability(c) || hostapi.IsV16ExplicitCapability(c) || hostapi.IsV17ExplicitCapability(c) || c == hostapi.CapExternalHarness || c == hostapi.CapGitHistory
}

// The explicit principal is permitted every explicit capability (the Cognitive experience aside),
// and "--grants all" negotiates the current Host version without any of them.
// The 1.8 provider probe and the 1.11 live reply are ordinary capabilities: both have them.
func TestPinnedDaemonHarnessAllExcludesExplicit(t *testing.T) {
	ctx, d := startPinnedDaemon(t, [2]string{"v17-owner", daemonGrants()}, [2]string{"v17-all", "all"})
	owner, all := d.open(d.tokens[0]), d.open(d.tokens[1])
	for _, c := range hostapi.SupportedCapabilities() {
		if !explicitCapability(c) || c == hostapi.CapSessionContextExperience {
			continue
		}
		if s := owner.Host.Capability(c); !s.Supported || !s.Permitted {
			t.Errorf("owner %s: %+v", c, s)
		}
		if s := all.Host.Capability(c); s.Permitted {
			t.Errorf("all %s permitted: %+v", c, s)
		}
	}
	if s := all.Host.Capability(hostapi.CapSessionContextExperience); s.Permitted {
		t.Errorf("all %s permitted: %+v", hostapi.CapSessionContextExperience, s)
	}
	for _, c := range []*Client{owner, all} {
		for _, name := range []string{hostapi.CapProvidersProbe, hostapi.CapReplyWatch} {
			if s := c.Host.Capability(name); !s.Supported || !s.Permitted {
				t.Errorf("%s: %+v", name, s)
			}
		}
	}
	if owner.Host.Handshake().HostAPI != hostapi.APIVersion || all.Host.Handshake().HostAPI != hostapi.APIVersion {
		t.Fatalf("handshake did not select %s", hostapi.APIVersion)
	}
	w, err := owner.Host.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: d.ws})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: w.Workspace.WorkspaceID}
	registry, err := owner.Host.ListHarnesses(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	builtins := map[string]bool{"omp": true, "agy": true, "opencode": true}
	for _, entry := range registry {
		if !builtins[entry.ID] || entry.Label == "" {
			t.Fatalf("unexpected untrusted workspace registry entry: %+v", entry)
		}
		delete(builtins, entry.ID)
	}
	if len(builtins) != 0 {
		t.Fatalf("missing builtins: %v", builtins)
	}
	_, err = all.Host.ListHarnesses(ctx, scope)
	requireCode(t, err, hostapi.CodePermissionDenied)
	params, err := json.Marshal(hostapi.ListHarnessesRequest{Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	_, err = all.transport.Call(ctx, hostapi.MethodListHarnesses, params)
	requireCode(t, err, hostapi.CodePermissionDenied)
	catalog := hostapi.HarnessCatalogRequest{Scope: scope}
	if entries, err := owner.Host.HarnessCatalog(ctx, catalog); err != nil || len(entries) != 0 {
		t.Fatalf("untrusted catalog: %+v, %v", entries, err)
	}
	_, err = all.Host.HarnessCatalog(ctx, catalog)
	requireCode(t, err, hostapi.CodePermissionDenied)
	_, err = all.transport.Call(ctx, hostapi.MethodHarnessCatalog, params)
	requireCode(t, err, hostapi.CodePermissionDenied)
}
