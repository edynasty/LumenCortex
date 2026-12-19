//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
)

func p4WP2TrustedDaemon(t *testing.T) (*p2oEnv, string) {
	t.Helper()
	t.Setenv("LCX_DEBUG_CONFIG", "")
	e := p2oNewEnv(t, nil)
	root, err := filepath.EvalSymlinks(e.wsDir)
	if err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"model":"test/b0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"b0":{"modelID":"b0"}}}}}`, root)
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	return e, root
}

func p4WP2Dial(t *testing.T, ctx context.Context, e *p2oEnv, tok string) *hostclient.Client {
	t.Helper()
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: e.d.Endpoint().SocketPath, Token: tok})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	c, err := hostclient.Dial(ctx, tr, "wp2-receipts", "test")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestP4WP2CrashReceipt(t *testing.T) {
	e, root := p4WP2TrustedDaemon(t)
	id, tok := e.register(t, "wp2-receipts", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	dial := func() *hostclient.Client { return p4WP2Dial(t, ctx, e, tok) }
	c := dial()
	ns := c.Handshake().CommandNamespace
	cmd := func(cid string) hostapi.IPCCommandMeta {
		return hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cid}
	}
	open := func(cid string) hostapi.WorkspaceOpenView {
		ws, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, cmd(cid)), hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}
	ws := open("open")
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	session, err := c.CreateSession(hostclient.WithCommand(ctx, cmd("create")), hostapi.CreateSessionRequest{Scope: scope, Goal: "debug fixture"})
	if err != nil {
		t.Fatal(err)
	}
	scope.SessionID = session.SessionID
	const sensitive = "synthetic-agent-input-7285"
	req := hostapi.DebugAgentStartRequest{Scope: scope, AttachmentID: ws.AttachmentID, Intent: hostapi.AgentDebugStartIntent{Mode: "interactive", Input: sensitive}, Debug: hostapi.AgentDebugStartOptions{PauseOnStart: true}}
	ref := cmd("start")
	first, err := c.DebugAgentStart(ctx, ref, req)
	if err != nil || first.RunID == "" || first.Phase != hostapi.PhaseAdmitted {
		t.Fatalf("admission: %+v %v", first, err)
	}
	r, err := c.DebugAgentStart(ctx, ref, req)
	if err != nil || r.RunID != first.RunID || e.qp.calls.Load() != 0 {
		t.Fatalf("duplicate or fallback run: %+v %v", r, err)
	}
	req.Intent.Input += "changed"
	if _, err = c.DebugAgentStart(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("changed intent: %v", err)
	}
	eng := e.d.workspaces.Engines()[scope.WorkspaceID]
	stored, err := eng.GetHostReceipt(ctx, ns, ref.CommandID, id, scope.WorkspaceID)
	if err != nil || stored.Method != hostapi.MethodDebugAgentStart || !strings.HasPrefix(stored.IntentDigest, "hmac-sha256:") || strings.Contains(stored.ResultJSON+stored.ErrorJSON, sensitive) {
		t.Fatalf("unbound or leaking start receipt: %v", err)
	}
	watch, err := c.DebugAgentWatch(ctx, hostapi.DebugAgentWatchRequest{Scope: scope, AttachmentID: ws.AttachmentID, RunID: first.RunID})
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	var paused hostapi.AgentDebugSnapshotView
	for paused.State != "paused" {
		item, err := watch.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		wire, _ := json.Marshal(item)
		if strings.Contains(string(wire), sensitive) || len(wire)+1 > 64<<10 {
			t.Fatal("watch leaked or exceeded frame budget")
		}
		paused = item.Snapshot
	}
	if err := watch.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := c.DebugAgentSnapshot(ctx, hostapi.DebugAgentSnapshotRequest{Scope: scope, AttachmentID: ws.AttachmentID})
	if err != nil || got.State != "paused" || got.RunID != first.RunID || got.Revision != paused.Revision || e.qp.calls.Load() != 0 {
		t.Fatalf("detach disturbed paused run: %+v %v", got, err)
	}
	stop := hostapi.DebugAgentControlRequest{Scope: scope, AttachmentID: ws.AttachmentID, RunID: first.RunID, Revision: paused.Revision, Action: "cancel"}
	if _, rr, err := c.DebugAgentControl(ctx, cmd("cancel"), stop); err != nil || rr == nil || rr.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("cancel: %+v %v", rr, err)
	}
	if _, rr, err := c.DebugAgentControl(ctx, cmd("cancel"), stop); err != nil || rr == nil || rr.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("replayed cancel: %+v %v", rr, err)
	}
	lookup := hostapi.ReceiptRequest{Scope: scope, CommandNamespace: ns, CommandID: "start"}
	r, err = c.CommandReceipt(ctx, lookup)
	if err != nil || r.RunID != first.RunID {
		t.Fatalf("lookup: %+v %v", r, err)
	}
	// Suppress the acknowledgement after a real global CAS. A retry must not toggle again.
	e.d.testPostEffectHook = func(m string) error {
		if m == hostapi.MethodDebugDAPDiscoverySet {
			return errors.New("fixture lost acknowledgement")
		}
		return nil
	}
	gcmd := cmd("discover")
	gcmd.RequiredCapabilities = []string{hostapi.CapSessionsRead}
	pref := hostapi.DebugDAPDiscoverySetRequest{Discover: false}
	if _, _, err := c.DebugDAPDiscoverySet(ctx, gcmd, pref); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("lost response: %v", err)
	}
	g, err := e.d.globalReceipts.Get(ctx, ns, gcmd.CommandID, id)
	if err != nil || !strings.HasPrefix(g.IntentDigest, "hmac-sha256:") || g.Outcome != "outcome_unknown" {
		t.Fatalf("global HMAC and disposition: %v", err)
	}
	onDisk, _, err := p4ReadPreference(e.daemonState)
	if err != nil || onDisk.Revision == "" {
		t.Fatalf("preference not persisted: %v", err)
	}
	e.stop(t)
	e.start(t)
	c = dial()
	ws = open("reopen")
	r, err = c.CommandReceipt(ctx, lookup)
	if err != nil || r.RunID != first.RunID || e.qp.calls.Load() != 0 {
		t.Fatalf("restart lookup or implicit execution: %+v %v", r, err)
	}
	if _, _, err := c.DebugDAPDiscoverySet(ctx, gcmd, pref); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("replayed global unknown: %v", err)
	}
	after, _, err := p4ReadPreference(e.daemonState)
	if err != nil || after != onDisk {
		t.Fatalf("repeated effect after restart: %v", err)
	}
	global := hostapi.ReceiptRequest{CommandNamespace: ns, CommandID: "discover"}
	if r, err = c.CommandReceipt(ctx, global); err != nil || r.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("global lookup: %+v %v", r, err)
	}
	remaining := slices.DeleteFunc(allIPCGrants(), func(s string) bool { return s == hostapi.CapAgentDebugStart || s == hostapi.CapSessionsRead })
	if _, err = e.d.Clients().SetGrants(id, remaining); err != nil {
		t.Fatal(err)
	}
	c = dial()
	for _, q := range []hostapi.ReceiptRequest{global, lookup} {
		if _, err = c.CommandReceipt(ctx, q); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("revoked lookup %s: %v", q.CommandID, err)
		}
	}
	if _, err = c.AcknowledgeReceipt(ctx, hostapi.AcknowledgeReceiptRequest{CommandNamespace: ns, CommandID: "discover"}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("revoked acknowledgment: %v", err)
	}
}

func TestFakeDAPAdapterHelper(t *testing.T) {
	served, err := dapfake.ServeIfSelected()
	if err != nil {
		t.Fatal(err)
	}
	if served {
		os.Exit(0)
	}
}

func TestP4WP2ProgramDAPUDS(t *testing.T) {
	if runtime.GOOS == "linux" && os.Getenv("LC_TEST_SANDBOX_BWRAP") == "" {
		t.Skip("Linux DAP tests need LC_TEST_SANDBOX_BWRAP, a caller-isolated bubblewrap path; the program sandbox refuses an unverified caller")
	}
	e, root := p4WP2TrustedDaemon(t)
	const count = 300
	chunk := strings.Repeat("out!", 256)
	path, err := dapfake.WriteConfig(root, dapfake.Config{Output: chunk, OutputCount: count, StopBeforeConfigureReply: true})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"adapters": []any{map[string]any{"id": "fixture", "command": exe, "args": dapfake.Args(path)}},
		"sandbox":  map[string]any{"BubblewrapPath": os.Getenv("LC_TEST_SANDBOX_BWRAP"), "RequireCallerIsolation": os.Getenv("LC_TEST_SANDBOX_BWRAP") != ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(e.base, "debug.json")
	if err = os.WriteFile(cfg, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_DEBUG_CONFIG", cfg)
	if err = os.WriteFile(filepath.Join(root, "fixture.c"), []byte("int main(void){return 0;}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	clientID, tok := e.register(t, "wp2-dap", nil)
	c := p4WP2Dial(t, ctx, e, tok)
	ref := func(id string) hostapi.IPCCommandMeta {
		return hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: id}
	}
	open := func(id string) hostapi.WorkspaceOpenView {
		t.Helper()
		v, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, ref(id)), hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	ws := open("attach")
	w := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	session, err := c.CreateSession(hostclient.WithCommand(ctx, ref("session")), hostapi.CreateSessionRequest{Scope: w, Goal: "debug test"})
	if err != nil {
		t.Fatal(err)
	}
	scope := w
	scope.SessionID = session.SessionID
	grant, _, err := c.DebugDAPGrantSet(ctx, ref("grant"), hostapi.DebugDAPGrantSetRequest{Scope: scope, AttachmentID: ws.AttachmentID, Enabled: true})
	if err != nil || !grant.Enabled || grant.AllowEvaluate {
		t.Fatalf("grant: %+v %v", grant, err)
	}
	const arg = "synthetic-sample-arg-828"
	req := hostapi.DebugDAPStartRequest{Scope: scope, AttachmentID: ws.AttachmentID, AdapterID: "fixture", Program: "fixture.c", Args: []string{arg}}
	started, receipt, err := c.DebugDAPStart(ctx, ref("start"), req)
	if err != nil || receipt == nil || started.Target.DebugID == "" {
		t.Fatalf("start: %+v %v", started, err)
	}
	replay, _, err := c.DebugDAPStart(ctx, ref("start"), req)
	if err != nil || replay.Target != started.Target {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	eng := e.d.workspaces.Engines()[w.WorkspaceID]
	stored, err := eng.GetHostReceipt(ctx, receipt.CommandNamespace, receipt.CommandID, clientID, w.WorkspaceID)
	if err != nil || !strings.HasPrefix(stored.IntentDigest, "hmac-sha256:") || strings.Contains(stored.ResultJSON+stored.ErrorJSON, arg) {
		t.Errorf("unbound or leaking DAP receipt: %v", err)
	}
	ctrl := hostapi.DebugDAPControlAndWaitRequest{Scope: scope, AttachmentID: ws.AttachmentID, Target: started.Target, Action: "configure", TimeoutMS: 10000}
	stopped, _, err := c.DebugDAPControlAndWait(ctx, ref("configure"), ctrl)
	if err != nil || !stopped.Accepted || stopped.WaitOutcome != "stopped" || stopped.Session.State != "stopped" {
		t.Fatalf("configure: %+v %v", stopped, err)
	}
	output := hostapi.DebugDAPOutputRequest{Scope: scope, AttachmentID: ws.AttachmentID, Target: started.Target, Offset: "0"}
	stream, err := c.DebugDAPOutput(ctx, output)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	next := func(kind string) hostapi.DebugDAPOutputItem {
		t.Helper()
		v, err := stream.Next(ctx)
		b, _ := json.Marshal(v)
		if err != nil || v.Kind != kind || v.Target != started.Target || len(b)+1 > 64<<10 {
			t.Fatalf("expected %s, got kind=%s, size=%d, err=%v", kind, v.Kind, len(b), err)
		}
		return v
	}
	next("open")
	gap := next("gap")
	tail := count * len(chunk)
	pos := tail - 256<<10
	if !gap.OmissionVisible || gap.Offset != "0" || gap.NextOffset != strconv.Itoa(pos) {
		t.Fatalf("gap %+v", gap)
	}
	expected := strings.Repeat(chunk, count)
	for pos < tail {
		data := next("data")
		part, err := base64.StdEncoding.DecodeString(data.DataBase64)
		end := pos + len(part)
		if err != nil || len(part) == 0 || end > tail || string(part) != expected[pos:end] || data.Offset != strconv.Itoa(pos) || data.NextOffset != strconv.Itoa(end) {
			t.Fatalf("incorrect bytes or offsets from %d to %d", pos, end)
		}
		pos = end
	}
	if _, err := c.WorkspaceRelease(hostclient.WithCommand(ctx, ref("leave")), hostapi.WorkspaceReleaseRequest{Scope: w, AttachmentID: ws.AttachmentID}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Next(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("observer stream not revoked: %v", err)
	}
	ws = open("reattach")
	state, err := c.DebugDAPState(ctx, hostapi.DebugDAPStateRequest{Scope: scope, AttachmentID: ws.AttachmentID})
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].Target != started.Target || state.Sessions[0].State != "stopped" ||
		state.Sessions[0].StopEpoch != stopped.Session.StopEpoch || state.Sessions[0].NextOffset != strconv.Itoa(tail) {
		t.Fatalf("detached observer changed target: %+v %v", state, err)
	}
	output.AttachmentID, output.Offset = ws.AttachmentID, strconv.Itoa(tail)
	stream, err = c.DebugDAPOutput(ctx, output)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	next("open")
	stop := hostapi.DebugDAPStopRequest{Scope: scope, AttachmentID: ws.AttachmentID, Target: started.Target, TerminateDebuggee: true}
	if _, _, err := c.DebugDAPStop(ctx, ref("stop"), stop); err != nil {
		t.Fatal(err)
	}
	if end := next("end"); end.Offset != output.Offset || end.State == "" {
		t.Fatalf("end %+v", end)
	}
}

func TestP4WP2R2ReceiptDelivery(t *testing.T) {
	f := newP4MCPConfigFixture(t, "", "")
	f.d.testPostEffectHook = func(method string) error {
		if method == hostapi.MethodMCPConfigRecordUpsert {
			return errors.New("lost fixture response")
		}
		return nil
	}
	for _, method := range []string{hostapi.MethodCommandReceipt, hostapi.MethodAcknowledgeReceipt} {
		for _, change := range []string{"none", "revoke", "workspace"} {
			t.Run(method+"/"+change, func(t *testing.T) {
				cmd := f.cmd("r2-" + method + "-" + change)
				command, disabled := "fixture", true
				upsert := hostapi.MCPConfigRecordUpsertRequest{
					ScopeKind:      "workspace",
					Scope:          f.scope,
					AttachmentID:   f.att,
					ExpectedDigest: f.read(t, "workspace").ScopeDigest,
					Record: hostapi.MCPConfigRecordPatch{
						ServerID: strings.ReplaceAll(cmd.CommandID, ".", "-"),
						Command:  &command,
						Disabled: &disabled,
					},
				}
				_, _, err := f.c.MCPConfigRecordUpsert(f.ctx, cmd, upsert)
				if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
					t.Fatalf("scoped command: %v", err)
				}
				cli := &AuthenticatedClient{ClientID: f.principal, WorkspaceScopes: []string{"*"}, Gate: host.NewGrantGate(hostapi.SupportedCapabilities(), nil)}
				m, _ := hostapi.LookupMethod(method)
				req := hostapi.IPCRequest{}
				if method == hostapi.MethodAcknowledgeReceipt {
					req.Command = &cmd
				}
				w := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(f.ctx, ipcMinorKey{}, 6))
				s := &IPCServer{cfg: IPCServerConfig{Tracker: NewConnTracker(), Workspaces: f.d.Workspaces()}}
				done := make(chan struct{})
				reached := false
				s.serveDaemonHandler(w, r, nil, cli, m, req, func(ctx context.Context, c *AuthenticatedClient, _ hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
					var result any
					var err error
					lookup := hostapi.ReceiptRequest{CommandNamespace: cmd.CommandNamespace, CommandID: cmd.CommandID}
					if method == hostapi.MethodCommandReceipt {
						result, err = f.d.handleGlobalCommandReceipt(ctx, c, lookup)
					} else {
						ack := hostapi.AcknowledgeReceiptRequest{CommandNamespace: cmd.CommandNamespace, CommandID: cmd.CommandID}
						result, err = f.d.handleGlobalReceiptAcknowledge(ctx, c, &cmd, ack)
					}
					if err != nil {
						t.Fatalf("database stage: %v", err)
					}
					reached = true
					switch change {
					case "revoke":
						_, advanced, err := c.Gate.CaptureWatch(m.Capability)
						if err != nil {
							t.Fatal(err)
						}
						go func() {
							c.Gate.SetGrants(slices.DeleteFunc(slices.Clone(hostapi.SupportedCapabilities()), func(cap string) bool { return cap == hostapi.CapConfigMCPWrite }))
							close(done)
						}()
						select {
						case <-advanced:
						case <-ctx.Done():
							t.Fatal(ctx.Err())
						}
					case "workspace":
						c.WorkspaceScopes = nil
					}
					return result, nil, nil
				})
				if !reached {
					t.Fatal("handler not reached")
				}
				if change == "revoke" {
					select {
					case <-done:
					case <-f.ctx.Done():
						t.Fatal("grant hold not released")
					}
				}
				if change == "none" {
					if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), cmd.CommandID) {
						t.Fatalf("missing allowed receipt: %d", w.Code)
					}
					return
				}
				want := hostapi.CodeNotFound
				if change == "revoke" {
					want = hostapi.CodePermissionDenied
				}
				var he hostapi.Error
				if json.Unmarshal(w.Body.Bytes(), &he) != nil || he.Code != want || strings.Contains(w.Body.String(), cmd.CommandID) || strings.Contains(w.Body.String(), cmd.CommandNamespace) || strings.Contains(w.Body.String(), hostapi.MethodMCPConfigRecordUpsert) || strings.Contains(w.Body.String(), `"result"`) {
					t.Errorf("outbound receipt was not withheld: HTTP %d, code %s, want %s", w.Code, he.Code, want)
				}
			})
		}
	}
}
