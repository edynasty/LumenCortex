//go:build darwin && arm64

package hostclient_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// These are the frozen Wave 0 Mach-O executables, not clients rebuilt against today's SDK.
// The supplied directory contains executable copies; the test never chmods or replaces them.
func p5Inputs(t *testing.T) (string, string) {
	t.Helper()
	artifacts, haveArtifacts := os.LookupEnv("LCX_P5_ARTIFACTS")
	daemon, haveDaemon := os.LookupEnv("LCX_P5_DAEMON")
	if !haveArtifacts && !haveDaemon {
		t.Skip("requires the frozen Darwin arm64 IPC artifacts and the candidate daemon")
	}
	if !filepath.IsAbs(artifacts) || !filepath.IsAbs(daemon) {
		t.Fatal("set both LCX_P5_ARTIFACTS and LCX_P5_DAEMON to absolute paths")
	}
	return artifacts, daemon
}

func p5Digest(t *testing.T, path, want string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprintf("%x", h.Sum(nil))
	if want != "" && got != want {
		t.Fatalf("%s SHA-256 %s, want frozen %s", filepath.Base(path), got, want)
	}
	return got
}

var p5Grants = []string{
	hostapi.CapHandshake, hostapi.CapDaemonDetach, hostapi.CapWorkspace, hostapi.CapConfiguration,
	hostapi.CapReceiptsDurable, hostapi.CapSessionsRead, hostapi.CapSessionsWrite, hostapi.CapMessageViews,
	hostapi.CapEventsHistory, hostapi.CapEventsSubscribeScoped, hostapi.CapExecutionRead,
	hostapi.CapExecutionIntent, hostapi.CapStartRefusals,
}

type p5Daemon struct {
	endpoint struct {
		SocketPath       string `json:"socketPath"`
		ServerInstanceID string `json:"serverInstanceId"`
		HostAPI          string `json:"hostApi"`
		WireProtocol     string `json:"wireProtocol"`
		PID              int    `json:"pid"`
	}
	workspace  string
	env        []string
	token      string
	requests   atomic.Int32
	dispatches atomic.Int32
}

func (d *p5Daemon) log(t *testing.T, event string, fields map[string]any) {
	t.Helper()
	fields["event"], fields["serverInstanceId"] = event, d.endpoint.ServerInstanceID
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("P5WIRE %s", raw)
}

func (d *p5Daemon) command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir, cmd.Env = d.workspace, d.env
	return cmd
}

func p5Start(t *testing.T, bin, digest, version string) (context.Context, *p5Daemon) {
	t.Helper()
	// macOS sun_path is only 104 bytes. Keep even nested go test names out of the system TMPDIR.
	t.Setenv("TMPDIR", "/tmp")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "h")
	t.Setenv("HOME", home)
	d := &p5Daemon{workspace: filepath.Join(base, "w"), env: []string{
		"HOME=" + home, "TMPDIR=" + base, "XDG_CONFIG_HOME=" + home, "XDG_STATE_HOME=" + filepath.Join(home, "state"),
		"PATH=/usr/bin:/bin", "LCX_COGNITION=0", "CGO_ENABLED=1",
	}}
	configDir := filepath.Join(home, "lumencortex")
	for _, path := range []string{configDir, d.workspace} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// This isolated model declares no effort levels. An explicit effort must be refused at
	// admission; even one attempted provider request (including a fallback) fails the test.
	tripwire := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		d.requests.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(func() {
		tripwire.Close()
		if n := d.requests.Load(); n != 0 {
			t.Errorf("observed %d provider requests, want none", n)
		}
	})
	cfg := fmt.Sprintf(`{"model":"test/m0","providers":{"test":{"settings":{"baseURL":%q},"models":{"m0":{"modelID":"m0"}}}}}`, tripwire.URL+"/v1")
	if err := os.WriteFile(filepath.Join(configDir, "lumencortex.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	runtimeDir := filepath.Join(base, "r")
	flags := []string{"--runtime-dir", runtimeDir, "--state-dir", filepath.Join(base, "s")}
	args := []string{"daemon", "client", "register", "--principal", "p5-wire", "--workspaces", d.workspace, "--grants", strings.Join(p5Grants, ",")}
	raw, err := d.command(ctx, bin, append(args, flags...)...).Output()
	if err != nil {
		t.Fatalf("register isolated IPC client: %v", err)
	}
	var registration struct{ Token string }
	if json.Unmarshal(raw, &registration) != nil || registration.Token == "" {
		t.Fatal("daemon client register did not issue a token")
	}
	d.token = registration.Token
	cmd := d.command(ctx, bin, append([]string{"daemon", "serve"}, flags...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Reap the exact child, including on assertion failures. CommandContext bounds the wait.
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Errorf("interrupt daemon: %v", err)
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("daemon shutdown: %v", err)
		}
	})
	if err := json.NewDecoder(stdout).Decode(&d.endpoint); err != nil {
		t.Fatalf("read daemon serve endpoint: %v", err)
	}
	ep := d.endpoint
	if ep.PID != cmd.Process.Pid || ep.ServerInstanceID == "" || ep.SocketPath != filepath.Join(runtimeDir, "daemon.sock") || ep.HostAPI != version || ep.WireProtocol != "1.0" {
		t.Fatalf("unexpected daemon endpoint: %+v", ep)
	}
	d.log(t, "daemon", map[string]any{"binary": filepath.Base(bin), "sha256": digest, "endpoint": ep})
	return ctx, d
}

func (d *p5Daemon) transport(t *testing.T) *hostclient.IPCTransport {
	t.Helper()
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.endpoint.SocketPath, Token: d.token})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr
}

// The daemon handshake is intentionally not bound to a workspace. Use the public scoped wire
// request for reads whose SDK convenience methods only take a session ID.
func p5Call(t *testing.T, ctx context.Context, tr *hostclient.IPCTransport, method string, req, result any) {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tr.Call(ctx, method, raw)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if err := json.Unmarshal(out, result); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func (d *p5Daemon) handshake(t *testing.T, hs hostapi.HandshakeResponse, offered, selected string) {
	t.Helper()
	if hs.ServerInstanceID != d.endpoint.ServerInstanceID || hs.HostAPI != selected || hs.Transport != hostapi.TransportDaemon || hs.WireProtocol != d.endpoint.WireProtocol || hs.CommandNamespace == "" {
		t.Fatalf("invalid handshake: transport=%s server=%s API=%s wire=%s", hs.Transport, hs.ServerInstanceID, hs.HostAPI, hs.WireProtocol)
	}
	caps := make(map[string]hostapi.CapabilityStatus, len(hs.Capabilities))
	for _, c := range hs.Capabilities {
		if _, dup := caps[c.Name]; dup {
			t.Fatalf("duplicate capability %s", c.Name)
		}
		if selected == "1.3" && (c.Name == hostapi.CapExternalHarness || hostapi.IsV14AddedCapability(c.Name) || hostapi.IsV15AddedCapability(c.Name) || hostapi.IsV16AddedCapability(c.Name) || hostapi.IsV18AddedCapability(c.Name) || (hostapi.IsV17ExplicitCapability(c.Name) && c.Name != hostapi.CapTaskStateEdit)) {
			t.Fatalf("1.3 handshake leaked newer capability %s", c.Name)
		}
		caps[c.Name] = c
	}
	var usable, unsupported []string
	for _, name := range p5Grants {
		if !caps[name].Usable() {
			t.Fatalf("missing or unusable %s: %+v", name, caps[name])
		}
		usable = append(usable, caps[name].Name)
	}
	if selected == "1.3" {
		for _, name := range []string{hostapi.CapFilesWriteCAS, hostapi.CapRecoveryChild, hostapi.CapTerminalAttach, hostapi.CapLSP, hostapi.CapDebugDAP, hostapi.CapPluginsManage, hostapi.CapPluginsDeclarative} {
			c, ok := caps[name]
			if !ok || c.Supported || c.Available || c.Permitted {
				t.Fatalf("expected explicit unsupported 1.3 placeholder %s, got %+v", name, c)
			}
			unsupported = append(unsupported, c.Name)
		}
	}
	d.log(t, "handshake", map[string]any{
		"source": "current SDK probe", "offered": offered, "selected": hs.HostAPI,
		"transport": hs.Transport, "wire": hs.WireProtocol, "reported": len(caps),
		"usable": usable, "unsupported": unsupported,
	})
}

const p5Goal = "P5 offline wire fixture"

func (d *p5Daemon) session(t *testing.T, ctx context.Context, tr *hostclient.IPCTransport) (*hostclient.Client, hostapi.Scope, string) {
	t.Helper()
	observed := &p5Transport{IPCTransport: tr, calls: &d.dispatches}
	c, err := hostclient.Dial(ctx, observed, "p5-wire", "1", p5Grants...)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if observed.offer != hostapi.APIVersion {
		t.Fatalf("current SDK offered %q, want %s", observed.offer, hostapi.APIVersion)
	}
	d.handshake(t, c.Handshake(), observed.offer, d.endpoint.HostAPI)
	open, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "p5-open"}), hostapi.WorkspaceOpenRequest{Path: d.workspace})
	if err != nil || open.State != hostapi.WorkspaceStateReady || open.Workspace.Path != d.workspace || open.Workspace.WorkspaceID == "" || open.AttachmentID == "" {
		t.Fatalf("workspace.open state=%q: %v", open.State, err)
	}
	ws := hostclient.WorkspaceScope(open.Workspace.WorkspaceID)
	var receipt *hostapi.CommandReceipt
	create := hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "p5-create"})
	req := hostapi.CreateSessionRequest{Scope: ws, Goal: p5Goal}
	s, err := c.CreateSession(hostclient.WithReceiptSink(create, func(r *hostapi.CommandReceipt) { receipt = r }), req)
	if err != nil || s.SessionID == "" || s.Status != hostapi.SessionCreated || s.Goal != p5Goal ||
		receipt == nil || receipt.SessionID != s.SessionID || receipt.CommandID != "p5-create" ||
		receipt.CommandNamespace != c.Handshake().CommandNamespace || receipt.Durability != hostapi.ReceiptDurabilityDurable ||
		receipt.Phase != hostapi.PhaseSettled || receipt.Outcome != hostapi.OutcomeSucceeded || receipt.Error != nil {
		t.Fatalf("session.create: invalid session or durable receipt: %v", err)
	}
	replayed, err := c.CreateSession(create, req)
	if err != nil || replayed.SessionID != s.SessionID {
		t.Fatalf("session.create replay changed session: %v", err)
	}
	read, err := c.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: ws, CommandID: receipt.CommandID})
	if err != nil || !reflect.DeepEqual(read, *receipt) {
		t.Fatalf("execution.receipt did not reconcile the returned create receipt: %v", err)
	}
	scope := hostclient.SessionScope(ws.WorkspaceID, s.SessionID)
	d.log(t, "fixture", map[string]any{
		"source": "current SDK", "workspace.open": open.State, "scope": scope, "session.create": s.Status,
		"replaySessionId": replayed.SessionID, "execution.receipt": read.CommandID, "phase": read.Phase,
		"durability": read.Durability, "outcome": read.Outcome,
	})
	return c, scope, open.AttachmentID
}

func TestP5FrozenSDKsToCurrentDaemon(t *testing.T) {
	artifacts, candidate := p5Inputs(t)
	ctx, d := p5Start(t, candidate, p5Digest(t, candidate, ""), hostapi.APIVersion)
	_, scope, _ := d.session(t, ctx, d.transport(t))
	// Observe the same principal's legacy capability projection separately. Neither this probe
	// nor the current fixture setup is evidence of the frozen programs' own negotiations below.
	var legacy hostapi.HandshakeResponse
	legacyTransport := d.transport(t)
	p5Call(t, ctx, legacyTransport, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "p5-legacy-probe", HostAPI: "1.3", RequiredCapabilities: p5Grants}, &legacy)
	d.handshake(t, legacy, "1.3", "1.3")
	// The historical programs have no mutation entry point. Exercise the older
	// command shape on its own 1.3-pinned transport, never attributing it to them.
	title := "1.3 reconnect"
	var patch hostapi.SessionPresentationPatched
	var receipt *hostapi.CommandReceipt
	write := hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "p5-projection"})
	write = hostclient.WithReceiptSink(write, func(r *hostapi.CommandReceipt) { receipt = r })
	p5Call(t, write, legacyTransport, hostapi.MethodPatchPresentation, hostapi.UpdateSessionUIRequest{Scope: scope, Title: &title}, &patch)
	if patch.SessionID != scope.SessionID || receipt == nil || receipt.CommandID != "p5-projection" || receipt.CommandNamespace != legacy.CommandNamespace || receipt.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("1.3 patch response: %+v %+v", patch, receipt)
	}
	legacyTransport.Close()
	var page hostapi.SessionPage
	p5Call(t, ctx, legacyTransport, hostapi.MethodListSessions, hostapi.ListSessionsRequest{Scope: hostclient.WorkspaceScope(scope.WorkspaceID)}, &page)
	if len(page.Sessions) != 1 || page.Sessions[0].Title != title || page.Sessions[0].ResourceRevision != "" {
		t.Fatalf("1.3 projection: %+v", page)
	}
	d.log(t, "legacy-command", map[string]any{"source": "current transport pinned to 1.3", "method": hostapi.MethodPatchPresentation, "outcome": receipt.Outcome, "commandId": receipt.CommandID, "reconnected": true, "resourceRevision": page.Sessions[0].ResourceRevision})
	for _, tc := range []struct{ name, revision, digest string }{
		{"prior-ipc", "1ea03c0015af", "ff96e8f45be1e1f2c2ea0133cc0454574581e9788ecb193e21e9a066968edd59"},
		{"supported-ipc", "4f3acecd5004", "811040423d33d16861a2da72c346620d97c81212326b6a65593207c92022533c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(artifacts, tc.name)
			digest := p5Digest(t, bin, tc.digest)
			cmd := d.command(ctx, bin, d.endpoint.SocketPath, scope.WorkspaceID, scope.SessionID)
			cmd.Env = append(cmd.Env, "LCX_WAVE0_TOKEN="+d.token)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("frozen IPC program: %v", err)
			}
			// These exact programs report one line after ListSessions, reconnect and stream.Open.
			line := strings.TrimSpace(string(out))
			versions, ok := strings.CutPrefix(line, "frozen IPC SDK offered ")
			offered, rest, selectedOK := strings.Cut(versions, ", selected ")
			selected, report, reportOK := strings.Cut(rest, "; ")
			if !ok || !selectedOK || !reportOK || offered != "1.3" || selected != "1.3" || report != "pooled/reconnected queries and scoped stream passed" {
				t.Fatal("missing or unexpected frozen client negotiation/operations report")
			}
			d.log(t, "frozen-client", map[string]any{
				"binary": tc.name, "sha256": digest, "sdk": tc.revision, "pid": cmd.Process.Pid,
				"exit": cmd.ProcessState.ExitCode(), "endpoint": d.endpoint.SocketPath, "scope": scope,
				"offered": offered, "selected": selected, "report": line,
				"operations": []string{hostapi.MethodHandshake, hostapi.MethodListSessions, hostapi.MethodSubscribeEventsScoped},
			})
		})
	}
}

// One optional refresh can advance the applied cursor. A later required
// unknown must not overwrite it, even after redelivery on reconnect.
func TestP5UnknownEventsOnReconnect(t *testing.T) {
	tracker := hostclient.NewTracker(func(string) bool { return false })
	optional := envelope("optional", "tool.start", hostapi.ReliabilityDurable, "c1.opt", "r")
	if a := tracker.ObserveHistory(optional); a != hostclient.ActionRefresh {
		t.Fatalf("optional: %s", a)
	}
	tracker.MarkApplied(optional)
	required := envelope("required", "run.stopped", hostapi.ReliabilityDurable, "c1.req", "r")
	required.SchemaVersion++
	for i := 0; i < 2; i++ {
		if a := tracker.ObserveHistory(required); a != hostclient.ActionResync || !tracker.ReadOnly() {
			t.Fatalf("required %d: %s, readOnly=%t", i, a, tracker.ReadOnly())
		}
		tracker.MarkApplied(required)
		if got := tracker.After(); got != optional.Cursor {
			t.Fatalf("unknown event advanced cursor: %q", got)
		}
	}
}

func TestP5CurrentSDKToPinnedDaemon(t *testing.T) {
	artifacts, _ := p5Inputs(t)
	// The filename and digest belong to the frozen Wave 0 fixture. Only
	// LCX_P5_DAEMON points to the current cmd/lcx build.
	bin := filepath.Join(artifacts, "pinned-lcx-go")
	digest := p5Digest(t, bin, "dfccc5c0eff4809cb8afa40a239ea80e76bc429ca4df693bc3a84c4f7b246073")
	ctx, d := p5Start(t, bin, digest, "1.3")
	tr := d.transport(t)
	c, scope, attachment := d.session(t, ctx, tr)
	ws := hostclient.WorkspaceScope(scope.WorkspaceID)
	health, err := c.DaemonHealth(ctx)
	if err != nil || health.State != hostapi.DaemonStateReady || health.ServerInstanceID != d.endpoint.ServerInstanceID || health.HostAPI != d.endpoint.HostAPI || health.WorkspaceCount != 1 {
		t.Fatalf("daemon.health: %+v %v", health, err)
	}
	schema, err := c.ConfigSchema(ctx)
	if err != nil || !strings.HasPrefix(schema.Digest, "sha256:") || !json.Valid(schema.Schema) {
		t.Fatalf("config.schema: %v", err)
	}
	title, pinned := "P5 presentation", true
	patch, err := c.PatchPresentation(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "p5-patch"}), hostapi.UpdateSessionUIRequest{Scope: scope, Title: &title, Pinned: &pinned})
	if err != nil || patch.SessionID != scope.SessionID {
		t.Fatalf("session.presentation.patch: %+v %v", patch, err)
	}
	d.log(t, "supported", map[string]any{"daemon.health": health.State, "config.schema": schema.Digest, "session.presentation.patch": patch.SessionID})
	for _, pooled := range []bool{true, false} {
		if !pooled {
			tr.Close() // discard idle sockets; the SDK must preserve the negotiated minor
		}
		var reused, versionHeader atomic.Bool
		trace := &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) },
			WroteHeaderField: func(key string, values []string) {
				if strings.EqualFold(key, hostapi.IPCHostAPIVersionHeader) {
					versionHeader.Store(len(values) == 1 && values[0] == "1.3")
				}
			},
		}
		page, err := c.ListSessions(httptrace.WithClientTrace(ctx, trace), hostapi.ListSessionsRequest{Scope: ws})
		if err != nil || len(page.Sessions) != 1 || page.NextPageToken != "" || reused.Load() != pooled || !versionHeader.Load() {
			t.Fatalf("session.list: expected pooled=%t, got pooled=%t header1.3=%t rows=%d: %v", pooled, reused.Load(), versionHeader.Load(), len(page.Sessions), err)
		}
		s := page.Sessions[0]
		if s.SessionID != scope.SessionID || s.Status != hostapi.SessionCreated || s.Goal != p5Goal || s.Title != title || !s.Pinned || s.ResourceRevision != "" {
			t.Fatalf("session.list lost committed state or projected a 1.4 field: %+v", s)
		}
		d.log(t, hostapi.MethodListSessions, map[string]any{"reused": reused.Load(), "header1.3": versionHeader.Load(), "sessionId": s.SessionID, "status": s.Status, "title": s.Title, "pinned": s.Pinned, "rows": len(page.Sessions)})
	}
	sub, err := c.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{Scope: scope})
	if err != nil {
		t.Fatalf("events.subscribeScoped: %v", err)
	}
	defer sub.Close()
	binding, err := sub.Open(ctx)
	if err != nil || binding.SessionID != scope.SessionID || binding.Instance == "" || binding.CursorSchema != hostapi.CursorSchemaV11 {
		t.Fatalf("scoped stream binding: %+v %v", binding, err)
	}
	page, err := c.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: scope})
	if err != nil || page.Instance != binding.Instance || page.Filter != binding.Filter || page.CursorSchema != binding.CursorSchema || page.HasMore || page.NextCursor == "" {
		t.Fatalf("events.history did not bind to the open stream: %v", err)
	}
	var started string
	for _, event := range page.Events {
		if event.SessionID != scope.SessionID || event.Reliability != hostapi.ReliabilityDurable || event.Cursor == "" {
			t.Fatalf("invalid history event %s", event.ID)
		}
		if event.Type == "session.start" {
			started = event.ID
		}
	}
	if started == "" {
		t.Fatal("missing durable session.start")
	}
	if err := sub.Close(); err != nil {
		t.Fatalf("close scoped stream: %v", err)
	}
	d.log(t, "events", map[string]any{"events.subscribeScoped": binding, "events.history": len(page.Events), "session.start": started})
	d.rejectNewMethods(t, ctx, c, scope, attachment)
	d.rejectConstraints(t, ctx, tr, c, scope)
	var run hostapi.RunView
	p5Call(t, ctx, tr, hostapi.MethodGetExecution, hostapi.GetExecutionRequest{Scope: scope}, &run)
	if run.SessionID != scope.SessionID || run.Status != hostapi.SessionCreated || run.ActiveHere || run.RunID != "" || run.SessionEpoch != "" {
		t.Fatalf("refused request admitted a run: %+v", run)
	}
	messages, err := c.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: scope})
	if err != nil || messages.HasMore || len(messages.Messages) != 1 || messages.Messages[0].Kind != hostapi.MessageKindUserInput || messages.Messages[0].Text != p5Goal {
		t.Fatalf("refusals changed the initial transcript: %d messages, %v", len(messages.Messages), err)
	}
	tail, err := c.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: scope, After: page.NextCursor})
	if err != nil || tail.Instance != binding.Instance || tail.HasMore || len(tail.Events) != 0 || tail.HighWatermark != page.HighWatermark {
		t.Fatalf("history changed after refused calls: events=%d %v", len(tail.Events), err)
	}
	if _, err := os.Lstat(filepath.Join(d.workspace, "p5-write")); !os.IsNotExist(err) {
		t.Fatalf("refused write left a file or could not be checked: %v", err)
	}
	d.log(t, "effects", map[string]any{"execution.get": run, "session.messageViews": len(messages.Messages), "newEvents": len(tail.Events), "providerRequests": d.requests.Load(), "fileCreated": false})
	released, err := c.WorkspaceRelease(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "p5-release"}), hostapi.WorkspaceReleaseRequest{Scope: ws, AttachmentID: attachment})
	if err != nil || released.WorkspaceID != ws.WorkspaceID || released.AttachmentID != attachment || released.RemainingAttachments != 0 {
		t.Fatalf("workspace.release did not release the original attachment: %v", err)
	}
	d.log(t, hostapi.MethodWorkspaceRelease, map[string]any{"workspaceId": released.WorkspaceID, "remainingAttachments": released.RemainingAttachments})
}

// Count calls at the SDK boundary, not just new sockets: a fallback can reuse an idle
// connection. All three paths still go to the real daemon, without changing messages.
type p5Transport struct {
	*hostclient.IPCTransport
	calls *atomic.Int32
	offer string
}

func (tr *p5Transport) Call(ctx context.Context, method string, req json.RawMessage) (json.RawMessage, error) {
	tr.calls.Add(1)
	if method == hostapi.MethodHandshake {
		var hs hostapi.HandshakeRequest
		if err := json.Unmarshal(req, &hs); err != nil {
			return nil, err
		}
		tr.offer = hs.HostAPI
	}
	return tr.IPCTransport.Call(ctx, method, req)
}

func (tr *p5Transport) CallWithReceipt(ctx context.Context, method string, req json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	tr.calls.Add(1)
	return tr.IPCTransport.CallWithReceipt(ctx, method, req)
}

func (tr *p5Transport) Stream(ctx context.Context, method string, req json.RawMessage) (hostapi.Stream, error) {
	tr.calls.Add(1)
	return tr.IPCTransport.Stream(ctx, method, req)
}

func p5NotSupported(t *testing.T, method string, err error) *hostapi.Error {
	t.Helper()
	he, ok := hostapi.AsError(err)
	if !ok || he.Code != hostapi.CodeNotSupported || he.Retry != hostapi.RetryNever {
		t.Fatalf("%s: want NOT_SUPPORTED/never, got %v", method, err)
	}
	return he
}

func (d *p5Daemon) rejectNewMethods(t *testing.T, ctx context.Context, c *hostclient.Client, scope hostapi.Scope, attachment string) {
	t.Helper()
	// Each post-1.3 catalog request has exactly one typed SDK entry point. Match by DTO,
	// not by a spelling convention (e.g. session.confirmMembership). This exercises every
	// query, mutation and stream against the actual downgraded client. The version gate
	// must run before payload validation, even for requests with no live target to name.
	sdk := reflect.ValueOf(c)
	byRequest := make(map[string]reflect.Value)
	for i := range sdk.NumMethod() {
		fn := sdk.Method(i)
		if n := fn.Type().NumIn(); n >= 2 {
			byRequest[fn.Type().In(n-1).Name()] = fn
		}
	}
	before := d.dispatches.Load()
	catalog := hostapi.Catalog()
	for _, version := range []string{"1.4", "1.5", "1.6", "1.7", "1.8", "1.10"} {
		var refused []string
		for _, m := range catalog {
			if m.Since != version {
				continue
			}
			fn, ok := byRequest[m.Request]
			if !ok {
				t.Fatalf("no typed client method taking %s for %s", m.Request, m.Name)
			}
			req := reflect.Zero(fn.Type().In(fn.Type().NumIn() - 1))
			switch m.Name {
			case hostapi.MethodWriteFileCAS:
				req = reflect.ValueOf(hostapi.WriteFileCASRequest{Scope: scope, Path: "p5-write", Content: "must not be written", CreateIfMissing: true})
			case hostapi.MethodSessionConfirmMembership:
				req = reflect.ValueOf(hostapi.SessionMembershipConfirmRequest{Scope: hostclient.WorkspaceScope(scope.WorkspaceID), SessionIDs: []string{scope.SessionID}})
			case hostapi.MethodRecoveryChildRecover:
				req = reflect.ValueOf(hostapi.RecoveryChildRecoverRequest{Scope: scope, Action: "resume"})
			case hostapi.MethodTerminalStart:
				req = reflect.ValueOf(hostapi.TerminalStartRequest{Scope: scope, AttachmentID: attachment, Rows: 24, Cols: 80})
			case hostapi.MethodDebugAgentStart:
				req = reflect.ValueOf(hostapi.DebugAgentStartRequest{Scope: scope, AttachmentID: attachment, Intent: hostapi.AgentDebugStartIntent{Mode: hostapi.ModeInteractive}, Debug: hostapi.AgentDebugStartOptions{PauseOnStart: true}})
			case hostapi.MethodEvalKernelExecute:
				req = reflect.ValueOf(hostapi.EvalKernelExecuteRequest{Scope: scope, AttachmentID: attachment, KernelID: "k", ExpectedGeneration: "2", Code: "1"})
			}
			args := []reflect.Value{reflect.ValueOf(ctx)}
			if fn.Type().NumIn() == 3 {
				ns, id := c.Handshake().CommandNamespace, "p5-"+m.Name
				if version == "1.5" {
					args = append(args, reflect.ValueOf(hostapi.RecoveryCommandRef{CommandNamespace: ns, CommandID: id}))
				} else {
					args = append(args, reflect.ValueOf(hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}))
				}
			}
			out := fn.Call(append(args, req))
			err, _ := out[len(out)-1].Interface().(error)
			p5NotSupported(t, m.Name, err)
			for _, result := range out[:len(out)-1] {
				if !result.IsZero() {
					t.Fatalf("%s returned data, a stream or a command receipt on refusal", m.Name)
				}
			}
			if d.dispatches.Load() != before {
				t.Fatalf("%s dispatched despite the 1.3 handshake", m.Name)
			}
			refused = append(refused, m.Name)
		}
		if len(refused) == 0 {
			t.Fatalf("no Host API %s methods exercised", version)
		}
		// Keep each record below go test -json's line-fragment threshold.
		for len(refused) > 0 {
			n := min(16, len(refused))
			d.log(t, "sdk-refusals", map[string]any{"since": version, "NOT_SUPPORTED": refused[:n], "dispatched": d.dispatches.Load() - before})
			refused = refused[n:]
		}
	}
	// Separately verify actual on-wire refusals. The typed SDK never sends these requests.
	for _, probe := range []struct {
		method, capability string
		request            any
	}{
		{hostapi.MethodGitDiffPair, hostapi.CapGitDiffPair, hostapi.GitDiffPairRequest{Scope: scope, Path: "p5-write", Mode: hostapi.GitDiffPairUnstaged}},
		{hostapi.MethodSessionContextWindow, hostapi.CapSessionContextWindow, hostapi.ContextWindowRequest{Scope: scope}},
		{hostapi.MethodTerminalList, hostapi.CapTerminalAttach, hostapi.TerminalListRequest{Scope: scope, AttachmentID: attachment}},
	} {
		tr := d.transport(t)
		_, err := hostclient.Dial(ctx, tr, "p5-required", "1", probe.capability)
		refusal := p5NotSupported(t, probe.capability, err)
		if _, err := hostclient.Dial(ctx, tr, "p5-wire-probe", "1"); err != nil {
			t.Fatalf("handshake after typed refusal: %v", err)
		}
		raw, err := json.Marshal(probe.request)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tr.Call(ctx, probe.method, raw)
		methodErr := p5NotSupported(t, probe.method, err)
		d.log(t, "wire-refusals", map[string]any{"required": probe.capability, "handshake": refusal.Code, "method": probe.method, "response": methodErr.Code})
	}
}

func (d *p5Daemon) rejectConstraints(t *testing.T, ctx context.Context, tr *hostclient.IPCTransport, c *hostclient.Client, scope hostapi.Scope) {
	t.Helper()
	ws := hostclient.WorkspaceScope(scope.WorkspaceID)
	steps := 1
	req := hostapi.StartIntentRequest{
		Scope: scope, Mode: hostapi.ModeNonInteractive, Policy: hostapi.PolicyReadOnly,
		CommandID: "p5-required", Input: "must not enter the transcript", Effort: "high",
		Limits: &hostapi.ExecutionLimits{MaxSteps: &steps}, DeniedToolIDs: []string{"write_file"},
		RequiredCapabilities: []string{hostapi.CapAgentDebugStart},
	}
	before := d.dispatches.Load()
	_, err := c.StartIntent(ctx, req)
	local := p5NotSupported(t, hostapi.MethodStartIntent, err)
	_, err = c.StartExecution(ctx, hostapi.StartExecutionRequest{Scope: scope, CommandID: "p5-legacy", RequiredCapabilities: req.RequiredCapabilities})
	legacy := p5NotSupported(t, hostapi.MethodStartExecution, err)
	if d.dispatches.Load() != before {
		t.Fatal("SDK stripped a missing requirement or attempted a fallback")
	}
	// The independent IPC command envelope must enforce requirements too, even if the
	// request DTO has none. A weaker send would reach the effort check and lose this detail.
	meta := hostapi.IPCCommandMeta{CommandID: "p5-envelope", RequiredCapabilities: req.RequiredCapabilities}
	req.CommandID, req.RequiredCapabilities = meta.CommandID, nil
	_, err = c.StartIntent(hostclient.WithCommand(ctx, meta), req)
	wire := p5NotSupported(t, hostapi.MethodStartIntent, err)
	var missing struct{ Capabilities []string }
	if json.Unmarshal(wire.Details, &missing) != nil || !reflect.DeepEqual(missing.Capabilities, meta.RequiredCapabilities) || d.dispatches.Load() != before+1 {
		t.Fatal("daemon did not identify the unsupported command requirement")
	}
	absent := make(map[string]hostapi.Code)
	for _, id := range []string{"p5-required", "p5-legacy", meta.CommandID} {
		_, err := c.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: ws, CommandID: id})
		if hostapi.CodeOf(err) != hostapi.CodeNotFound {
			t.Fatalf("preflight %s left a receipt: %v", id, err)
		}
		absent[id] = hostapi.CodeOf(err)
	}
	d.log(t, "constraint", map[string]any{
		"required": missing.Capabilities, "execution.startIntent": local.Code, "execution.start": legacy.Code,
		"envelope": wire.Code, "receipts": absent,
	})

	// This request uses supported 1.3 fields and genuinely reaches model-free admission.
	// No level was declared for the isolated provider. A valid but unrepresentable level
	// must be refused explicitly, not ignored in favor of a default or an unbounded run.
	req.CommandID = "p5-effort"
	req.RequiredCapabilities = []string{hostapi.CapStartRefusals}
	_, err = c.StartIntent(ctx, req)
	he := p5NotSupported(t, hostapi.MethodStartIntent, err)
	var detail hostapi.StartRefusalDetails
	if json.Unmarshal(he.Details, &detail) != nil || detail.Reason != hostapi.StartIntentUnsupported {
		t.Fatal("missing intent_constraint_unsupported detail")
	}
	tr.Close()
	receipt, err := c.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: ws, CommandID: req.CommandID})
	if err != nil || receipt.CommandNamespace != c.Handshake().CommandNamespace || receipt.CommandID != req.CommandID ||
		receipt.SessionID != scope.SessionID || receipt.Phase != hostapi.PhaseRejected || receipt.Durability != hostapi.ReceiptDurabilityDurable ||
		receipt.RunID != "" || receipt.SessionEpoch != "" || receipt.Error == nil || receipt.Error.Code != he.Code {
		t.Fatalf("unrepresentable constraint did not leave a durable pre-admission refusal: %v", err)
	}
	// Prove the limit and deny-list reached the daemon independently: changing either
	// must conflict with the original command, not replay its NOT_SUPPORTED outcome.
	changed := 2
	limit := req
	limit.Limits = &hostapi.ExecutionLimits{MaxSteps: &changed}
	deny := req
	deny.DeniedToolIDs = []string{"write_file", "read_file"}
	var conflicts []hostapi.Code
	for _, altered := range []hostapi.StartIntentRequest{limit, deny} {
		_, err := c.StartIntent(ctx, altered)
		if hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
			t.Fatalf("changed execution constraint was not bound to the original command: %v", err)
		}
		conflicts = append(conflicts, hostapi.CodeOf(err))
	}
	d.log(t, "constraint", map[string]any{
		"method": hostapi.MethodStartIntent, "commandId": receipt.CommandID, "effort": req.Effort,
		"limits": req.Limits, "deniedToolIds": req.DeniedToolIDs, "response": he.Code, "reason": detail.Reason,
		"phase": receipt.Phase, "durability": receipt.Durability, "changedLimit": conflicts[0], "changedDenylist": conflicts[1],
	})
}
