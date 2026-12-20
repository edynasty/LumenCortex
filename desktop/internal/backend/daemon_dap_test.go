package backend

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func TestDaemonDAPHostDiscoveryAndGrant(t *testing.T) {
	f := newDaemonFixture(t)
	cfg := filepath.Join(f.root, "dap.json")
	// Configure an available adapter but never launch it; no executable discovery is required.
	if err := os.WriteFile(cfg, []byte(`{"adapters":[{"id":"fixture","language":"go","command":"/bin/echo"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_DEBUG_CONFIG", cfg)
	ctx := t.Context()
	r := f.r
	global, err := r.ReadProgramDebugHost(ctx)
	if err != nil || global.Revision == nil || !global.Environment || global.Discover || global.Source != DebugSourceEnvironment {
		t.Fatalf("initial daemon configuration: %+v %v", global, err)
	}
	f.open(t)
	session, err := r.CreateSession(ctx, "DAP grant fixture")
	if err != nil {
		t.Fatal(err)
	}
	grant := ProgramDebugGrant{Enabled: true, AllowAttach: true, AllowEvaluate: true}
	if err := r.ProgramDebugGrant(ctx, session.ID, grant); hostapi.CodeOf(err) != hostapi.CodeWorkspaceUntrusted {
		t.Fatalf("untrusted grant: %v", err)
	}
	f.trust(t)
	scoped, err := r.ReadProgramDebugHost(ctx)
	if err != nil || scoped.Revision == nil || len(scoped.Adapters) != 1 || scoped.Adapters[0].ID != "fixture" {
		t.Fatalf("scoped host configuration: %+v %v", scoped, err)
	}
	saved, err := r.SetDaemonProgramDebugDiscovery(ctx, true, *scoped.Revision)
	if err != nil || !saved.Discover || saved.Revision == nil || *saved.Revision == *scoped.Revision || saved.Source != scoped.Source {
		t.Fatalf("save discovery without re-opening: %+v %v", saved, err)
	}
	if _, err := r.SetDaemonProgramDebugDiscovery(ctx, false, *scoped.Revision); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("stale discovery revision: %v", err)
	}
	r.SetProgramDebugDiscovery(false) // the Embedded pre-open handoff does not overwrite the daemon
	observed, err := r.ReadProgramDebugHost(ctx)
	if err != nil || !observed.Discover || observed.Revision == nil || *observed.Revision != *saved.Revision {
		t.Fatalf("refused write/pre-open changed daemon discovery: %+v %v", observed, err)
	}
	if _, err := r.ProgramDebugState(ctx, "absent-session"); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("absent conversation state: %v", err)
	}
	if err := r.ProgramDebugGrant(ctx, session.ID, grant); err != nil {
		t.Fatal(err)
	}
	state, err := r.ProgramDebugState(ctx, session.ID)
	if err != nil || state.Grant != grant || len(state.Sessions) != 0 || len(state.Adapters) != 1 {
		t.Fatalf("grant set/read without a DAP session: %+v %v", state, err)
	}
	if err := r.ProgramDebugGrant(ctx, session.ID, ProgramDebugGrant{}); err != nil {
		t.Fatal(err)
	}
	state, err = r.ProgramDebugState(ctx, session.ID)
	if err != nil || state.Grant != (ProgramDebugGrant{}) || len(state.Sessions) != 0 {
		t.Fatalf("grant revocation: %+v %v", state, err)
	}
}

func TestDaemonDAPStartRefusal(t *testing.T) {
	f := newDaemonFixture(t)
	t.Setenv("LCX_DEBUG_CONFIG", "")
	if err := os.WriteFile(filepath.Join(f.ws, "program"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "DAP without an adapter or grant")
	if err != nil {
		t.Fatal(err)
	}
	h, attachment, err := f.r.dapAttachment()
	if err != nil {
		t.Fatal(err)
	}
	_, _, want := h.client.DebugDAPStart(ctx, h.command("fixture-start"), hostapi.DebugDAPStartRequest{
		Scope: h.client.Session(session.ID), AttachmentID: attachment, Program: "program", AdapterID: "missing",
	})
	_, got := f.r.ProgramDebugStart(ctx, ProgramDebugStart{SessionID: session.ID, Program: "program", AdapterID: "missing"})
	if hostapi.CodeOf(want) != hostapi.CodePermissionDenied || !reflect.DeepEqual(got, want) {
		t.Fatalf("start refusal: got %T %v; Host %T %v", got, got, want, want)
	}
	if f.r.engine != nil {
		t.Fatal("daemon refusal created an Embedded Engine")
	}
}

func TestDaemonDAPWireKeepsTargetWaitAndRefusal(t *testing.T) {
	// Use values a JavaScript number cannot represent exactly and a server distinct from the
	// attachment's server. Even stale identities must be sent unchanged, not repaired by Desktop.
	target := hostapi.DebugDAPRef{ServerInstanceID: "original-daemon", DebugID: "debug-one", ControlEpoch: "9007199254740993"}
	stopEpoch := "9007199254740995"
	scope := hostapi.Scope{WorkspaceID: "workspace", SessionID: "conversation"}
	const attachment = "attachment"
	methods := []string{hostapi.MethodDebugDAPState, hostapi.MethodDebugDAPControlAndWait, hostapi.MethodDebugDAPInspect,
		hostapi.MethodDebugDAPEvaluate, hostapi.MethodDebugDAPOutput}
	caps := make(map[string]hostapi.CapabilityStatus)
	for _, method := range methods {
		for _, cap := range hostapi.V16RequiredCapabilities(method, true, true) {
			caps[cap] = hostapi.CapabilityStatus{Name: cap, Available: true, Supported: true, Permitted: true}
		}
	}
	handshake := hostapi.HandshakeResponse{HostAPI: "1.6", Transport: hostapi.TransportDaemon, CommandNamespace: "test-namespace",
		Workspace: hostapi.WorkspaceView{WorkspaceID: scope.WorkspaceID}}
	for _, cap := range caps {
		handshake.Capabilities = append(handshake.Capabilities, cap)
	}
	snapshot := hostapi.DebugDAPSessionView{Target: target, State: "running", Owner: "human", StopEpoch: stopEpoch, FirstOffset: "12", NextOffset: "15"}
	type call struct {
		method string
		req    hostapi.IPCRequest
	}
	calls := make(chan call, 16)
	refusal := hostapi.NewError(hostapi.CodeStaleEpoch, "the recorded refusal")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		encoder := json.NewEncoder(w)
		answer := func(payload any, receipt *hostapi.CommandReceipt) {
			raw, _ := json.Marshal(payload)
			_ = encoder.Encode(hostapi.IPCResponse{Result: raw, Receipt: receipt})
		}
		if req.URL.Path == "/host/handshake" {
			answer(handshake, nil)
			return
		}
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		var wire hostapi.IPCRequest
		if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls <- call{method, wire}
		var receipt *hostapi.CommandReceipt
		if wire.Command != nil {
			receipt = &hostapi.CommandReceipt{CommandNamespace: wire.Command.CommandNamespace, CommandID: wire.Command.CommandID,
				Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded}
		}
		switch method {
		case hostapi.MethodDebugDAPState:
			answer(hostapi.DebugDAPStateView{Sessions: []hostapi.DebugDAPSessionView{snapshot}}, nil)
		case hostapi.MethodDebugDAPControlAndWait:
			answer(hostapi.DebugDAPControlWaitResult{Session: snapshot, Accepted: true, WaitOutcome: "timeout"}, receipt)
		case hostapi.MethodDebugDAPInspect:
			answer(hostapi.DebugDAPInspectView{StopEpoch: stopEpoch}, nil)
		case hostapi.MethodDebugDAPEvaluate:
			if receipt == nil {
				t.Error("evaluation omitted its durable identity")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			receipt.Phase, receipt.Error = hostapi.PhaseRejected, refusal
			answer(nil, receipt)
		case hostapi.MethodDebugDAPOutput:
			w.Header().Set("Content-Type", "application/x-ndjson")
			for _, frame := range []hostapi.DebugDAPOutputItem{
				{Kind: "open", Target: target, Offset: "0", NextOffset: "0"},
				{Kind: "gap", Target: target, Offset: "0", NextOffset: "12", OmissionVisible: true},
				{Kind: "data", Target: target, Offset: "12", NextOffset: "15", DataBase64: "YWJj"},
				{Kind: "end", Target: target, Offset: "15", NextOffset: "15", State: "closed"},
			} {
				_ = encoder.Encode(frame)
			}
		default:
			t.Errorf("unexpected RPC %s", method)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{Token: "fixture", DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dial net.Dialer
		return dial.DialContext(ctx, "tcp", server.Listener.Addr().String())
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	client, err := hostclient.Dial(ctx, tr, "dap-test", "0")
	if err != nil {
		t.Fatal(err)
	}
	r := &Runtime{daemonRequested: true, daemon: &daemonConn{}, host: &hostAdapter{client: client},
		attachment: daemonAttachment{AttachmentID: attachment, ServerInstanceID: "different-server"}}
	state, err := r.ProgramDebugState(ctx, scope.SessionID)
	if err != nil || len(state.Sessions) != 1 {
		t.Fatalf("state: %+v %v", state, err)
	}
	row := state.Sessions[0]
	if row.Target == nil || hostapi.DebugDAPRef(*row.Target) != target || row.HostStopEpoch != stopEpoch {
		t.Fatalf("state rounded or replaced identities: %+v", row)
	}
	c := ProgramDebugControl{SessionID: row.SessionID, DebugID: "not-the-target", Epoch: 1,
		Target: row.Target, HostStopEpoch: row.HostStopEpoch, Action: "step_over", ThreadID: 9}
	wait, err := r.ProgramDebugControlWait(ctx, c, ProgramDebugWait{Timeout: 50 * time.Millisecond}, false)
	if err != nil || wait.Accepted == nil || !*wait.Accepted || wait.WaitOutcome != "timeout" || wait.Session.State != "running" {
		t.Fatalf("wait outcome: %+v %v", wait, err)
	}
	if _, err := r.ProgramDebugView(ctx, c, "scopes", 42, 0, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ProgramDebugEvaluate(ctx, c, 42, "value", false); !reflect.DeepEqual(err, refusal) {
		t.Fatalf("stale refusal changed: got %T %v; want %v", err, err, refusal)
	}
	batch, err := r.ReadProgramDebugOutput(ctx, c, "0")
	if err != nil || len(batch.Items) != 3 || batch.Items[0].Kind != "gap" || !batch.Items[0].OmissionVisible || batch.Items[1].DataBase64 != "YWJj" || batch.Items[2].Kind != "end" {
		t.Fatalf("output frames: %+v %v", batch, err)
	}
	if len(calls) != len(methods) {
		t.Fatalf("got %d calls, want exactly %d (including no commands on stream close)", len(calls), len(methods))
	}
	ids := make(map[string]bool)
	for _, method := range methods {
		got := <-calls
		if got.method != method {
			t.Fatalf("method %q, want %q", got.method, method)
		}
		var p struct {
			Scope        hostapi.Scope       `json:"scope"`
			AttachmentID string              `json:"attachmentId"`
			Target       hostapi.DebugDAPRef `json:"target"`
			StopEpoch    string              `json:"stopEpoch"`
			Action       string              `json:"action"`
			TimeoutMS    int                 `json:"timeoutMs"`
			Terminate    *bool               `json:"terminateDebuggee"`
		}
		if err := json.Unmarshal(got.req.Params, &p); err != nil {
			t.Fatal(err)
		}
		if p.Scope != scope || p.AttachmentID != attachment || (method != hostapi.MethodDebugDAPState && p.Target != target) {
			t.Fatalf("%s changed the scope or target: %s", method, got.req.Params)
		}
		if method == hostapi.MethodDebugDAPInspect || method == hostapi.MethodDebugDAPEvaluate {
			if p.StopEpoch != stopEpoch {
				t.Fatalf("%s changed stop epoch: %s", method, got.req.Params)
			}
		}
		if method == hostapi.MethodDebugDAPControlAndWait && (p.Action != c.Action || p.TimeoutMS != 50 || p.Terminate != nil) {
			t.Fatalf("not the requested bounded step: %s", got.req.Params)
		}
		meta := got.req.Command
		if method == hostapi.MethodDebugDAPControlAndWait || method == hostapi.MethodDebugDAPEvaluate {
			if meta == nil || meta.CommandNamespace != handshake.CommandNamespace || meta.CommandID == "" || ids[meta.CommandID] {
				t.Fatalf("%s got the wrong durable identity: %+v", method, meta)
			}
			ids[meta.CommandID] = true
		} else if meta != nil {
			t.Fatalf("%s unexpectedly carried a command identity", method)
		}
	}
}
