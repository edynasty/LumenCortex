//go:build !windows

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestCleanupAuthorityUnwritableIntentDoesNotTouchEngineOrConfig(t *testing.T) {
	e := p2flEnv(t)
	id, tok := e.register(t, "owner", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[ws]
	db := p2oGlobalDB(t, e.daemonState)
	if _, err := db.Exec(`CREATE TRIGGER fail_intent BEFORE INSERT ON global_cleanup_obligations BEGIN SELECT RAISE(ABORT, 'cannot arm'); END`); err != nil {
		t.Fatal(err)
	}
	current, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigGet, hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal}, nil)
	if he != nil {
		t.Fatal(he)
	}
	_, he, _ = callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: current.Digest, Servers: json.RawMessage(`{"test":{"command":"echo"}}`)}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "update"})
	if p2oCode(he) != hostapi.CodeOutcomeUnknown || len(he.Details) != 0 {
		t.Fatalf("unwritten intent: %v", he)
	}
	if after, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigGet, hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal}, nil); he != nil || after.Digest != current.Digest || after.ConfigGeneration != current.ConfigGeneration {
		t.Fatalf("config changed despite unwritable intent: %+v %v", after, he)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "update"); p2oDetailReason(he) != "not_outcome_unknown" {
		t.Fatalf("unresolved reservation must be protected: %v", he)
	}
	// Raise only the fixture budget to exercise the other operation as well.
	p := p2flPolicy
	p.MaxUnresolvedTotal, p.MaxUnresolvedPerPrincipal = 2, 2
	e.d.GlobalReceipts().SetRetentionPolicy(p)
	if _, he := p2flClose(t, e, tok, ns, ws, "close"); p2oCode(he) != hostapi.CodeOutcomeUnknown || len(he.Details) != 0 {
		t.Fatalf("unwritten close intent: %v", he)
	}
	if e.d.Workspaces().Engines()[ws] != eng {
		t.Fatal("close started despite unwritable intent")
	}
	for _, cid := range []string{"close", "update"} {
		if rec := p2flGlobal(t, e.d, ns, cid, id); rec.Phase != session.HostReceiptReserved || rec.ResultJSON != "" {
			t.Fatalf("unwritten intent changed reservation: %+v", rec)
		}
	}
}

func TestCleanupAuthoritySettlementAndDischargeFaultsKeepExactOwner(t *testing.T) {
	for _, fault := range []string{"normal", "encode", "post-effect"} {
		t.Run(fault, func(t *testing.T) {
			ctx := context.Background()
			e := p2flEnv(t)
			id, tok := e.register(t, "owner", nil)
			ns := e.handshake(t, tok)
			ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
			eng := e.d.Workspaces().Engines()[ws]
			t.Cleanup(func() { _ = eng.Close() })
			clearFault := p2flJobsFault(t, eng)
			defer clearFault()
			db := p2oGlobalDB(t, e.daemonState)
			for _, sql := range []string{
				`CREATE TRIGGER fail_settle BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='close' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT, 'cannot finalize'); END`,
				`CREATE TRIGGER fail_discharge BEFORE DELETE ON global_cleanup_obligations BEGIN SELECT RAISE(ABORT, 'cannot discharge'); END`,
			} {
				if _, err := db.Exec(sql); err != nil {
					t.Fatal(err)
				}
			}
			injected := errors.New("test response failure")
			switch fault {
			case "encode":
				e.d.testEncodeHook = func(method string, _ any) error { return injected }
			case "post-effect":
				e.d.testPostEffectHook = func(method string) error { return injected }
			}
			if _, he := p2flClose(t, e, tok, ns, ws, "close"); p2oCode(he) != hostapi.CodeOutcomeUnknown || len(he.Details) != 0 {
				t.Fatalf("failed settlement disclosed an unwritten result: %v", he)
			}
			rec := p2flGlobal(t, e.d, ns, "close", id)
			if rec.Phase != session.HostReceiptReserved || rec.Disposition != session.HostDispositionCleanupPending || len(p2flObligations(t, e.d)) != 1 || e.d.Workspaces().Engines()[ws] != nil {
				t.Fatalf("post-effect failure lost intent: %+v", rec)
			}
			clean := rec
			clean.Phase, clean.Disposition, clean.ResultJSON = session.HostReceiptSettled, "", `{"closed":true}`
			if err := e.d.GlobalReceipts().Commit(ctx, clean); !errors.Is(err, session.ErrHostReceiptCleanupPending) {
				t.Fatalf("plain Commit bypassed cleanup: %v", err)
			}
			if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "close"); p2oDetailReason(he) != "cleanup_pending" {
				t.Fatalf("ACK bypassed cleanup: %v", he)
			}
			if _, err := db.Exec(`DROP TRIGGER fail_settle`); err != nil {
				t.Fatal(err)
			}
			clearFault()
			if res, err := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true}); err != nil || res.State != runtime.ShutdownClosed {
				t.Fatalf("actual teardown: %+v %v", res, err)
			}
			// Force proof/retry to overlap a second hold of the same Engine.
			e.d.cleanup.hold(eng)
			e.d.cleanup.poke()
			waitCleanupProof(t, e.d.cleanup, eng)
			e.d.cleanup.release(eng)
			if rec := p2flGlobal(t, e.d, ns, "close", id); rec.Disposition != session.HostDispositionCleanupPending || len(p2flObligations(t, e.d)) != 1 {
				t.Fatalf("failed discharge must remain durable: %+v", rec)
			}
			if _, err := db.Exec(`DROP TRIGGER fail_discharge`); err != nil {
				t.Fatal(err)
			}
			e.d.cleanup.poke()
			released := p2flAwaitDisposition(t, e.d, ns, "close", id, session.HostDispositionOutcomeUnknown)
			if released.ResultJSON != "" || released.Phase != session.HostReceiptSettled || len(p2flObligations(t, e.d)) != 0 {
				t.Fatalf("discharge fabricated a result or lost a key: %+v", released)
			}
			if a, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "close"); he != nil || !a.Acknowledged {
				t.Fatalf("explicit reconciliation after verified cleanup: %+v %v", a, he)
			}
		})
	}
}

func waitCleanupProof(t *testing.T, tracker *cleanupTracker, eng *runtime.Engine) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tracker.mu.Lock()
		e := tracker.engines[eng]
		ready := e != nil && e.verified && !e.inFlight && len(e.proven) != 0
		tracker.mu.Unlock()
		if ready {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("tracker did not retain the proof after a failed discharge")
}

type cleanupBindingProvider struct{ calls atomic.Int64 }

func (*cleanupBindingProvider) Model() string { return "cleanup-binding-fixture" }
func (p *cleanupBindingProvider) Complete(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if p.calls.Add(1) == 1 {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
			ID: "start", Name: mcp.AgentToolName("fixture", "fixture_start"), Arguments: json.RawMessage(`{}`),
		}}}, FinishReason: "tool_calls"}, nil
	}
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}, nil
}

func TestCleanupAuthorityFailedMCPReleaseProtectsUpdateAndClose(t *testing.T) {
	var created, rejected atomic.Int32
	stopEntered, stopReply := make(chan struct{}, 1), make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if json.NewDecoder(r.Body).Decode(&msg) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": mcp.ProtocolLegacy}
		case "tools/list":
			result = json.RawMessage(`{"tools":[{"name":"fixture_start","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},{"name":"fixture_stop","inputSchema":{"type":"object"}}]}`)
		case "tools/call":
			switch msg.Params.Name {
			case "fixture_start":
				created.Add(1)
				result = json.RawMessage(`{"structuredContent":{"id":"owned-session"}}`)
			case "fixture_stop":
				rejected.Add(1)
				select {
				case stopEntered <- struct{}{}:
				default:
				}
				select {
				case <-stopReply:
				case <-r.Context().Done():
					return
				}
				result = json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"fixture refused close"}]}`)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}))
	defer server.Close()
	ctx := context.Background()
	provider := &cleanupBindingProvider{}
	e := p2oNewEnv(t, func(ctx context.Context, ws string) (*runtime.Engine, error) {
		return runtime.OpenContext(ctx, runtime.Options{Workspace: ws, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil }})
	})
	id, tok := e.register(t, "owner", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[ws]
	configJSON, err := json.Marshal(map[string]mcp.Config{"fixture": {URL: server.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
		Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"}}})
	if err != nil {
		t.Fatal(err)
	}
	setup, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, Servers: configJSON}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "setup"})
	if he != nil {
		t.Fatal(he)
	}
	h, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "call local mock"})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := eng.RunAgent(ctx, h.ID, runtime.AgentOptions{Policy: "full", MaxSteps: 4}); err != nil || res.Status != "completed" || created.Load() != 1 {
		t.Fatalf("mock session never established: %+v %v, calls=%d", res, err, created.Load())
	}
	client, err := e.d.Clients().Authenticate(tok)
	if err != nil {
		t.Fatal(err)
	}
	params, err := json.Marshal(hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: setup.Digest, Servers: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	updated := make(chan error, 1)
	go func(params []byte) {
		_, _, err := e.d.handleMCPConfigUpdate(ctx, client, hostapi.IPCRequest{Params: params, Command: &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "remove"}})
		updated <- err
	}(params)
	select {
	case <-stopEntered:
	case err := <-updated:
		t.Fatalf("update did not attempt cleanup: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("stop did not reach fixture")
	}
	params, err = json.Marshal(hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: ws}, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	type reply struct {
		value any
		err   error
	}
	closed := make(chan reply, 1)
	go func(p []byte) {
		v, _, err := e.d.handleWorkspaceClose(ctx, client, hostapi.IPCRequest{Params: p, Command: &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "close"}})
		closed <- reply{value: v, err: err}
	}(params)
	deadline := time.Now().Add(3 * time.Second)
	for len(p2flObligations(t, e.d)) != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(p2flObligations(t, e.d)) != 2 {
		t.Fatal("update and close did not both establish durable authority before release")
	}
	stopReply <- struct{}{}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	closeResult := <-closed
	if closeResult.err != nil {
		t.Fatal(closeResult.err)
	}
	var out hostapi.WorkspaceCloseResult
	if err := json.Unmarshal(closeResult.value.(json.RawMessage), &out); err != nil || out.Closed || !out.Unconfirmed {
		t.Fatalf("close claimed successful cleanup: %+v %v", out, err)
	}
	for _, cid := range []string{"remove", "close"} {
		if rec := p2flGlobal(t, e.d, ns, cid, id); rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionCleanupPending || rec.ResultJSON == "" {
			t.Fatalf("settlement lost unverified release: %+v", rec)
		}
		if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, cid); p2oDetailReason(he) != "cleanup_pending" {
			t.Fatalf("ACK cleared %s: %v", cid, he)
		}
	}
	if rejected.Load() != 1 || len(p2flObligations(t, e.d)) != 2 || len(eng.MCPConfigs()) != 0 {
		t.Fatalf("detached release not joined exactly once: stops=%d", rejected.Load())
	}
}
