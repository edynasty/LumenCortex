//go:build !windows

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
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
	switch p.calls.Add(1) {
	case 1:
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
			ID: "select", Name: "select_mcp", Arguments: json.RawMessage(`{"query":"mcp__fixture__fixture_start"}`),
		}}}, FinishReason: "tool_calls"}, nil
	case 2:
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

// TestHP2OBS02DaemonSiblingCommandNotPoisonedByEarlierCleanupFailure proves end-to-end through the
// daemon coordinator that a failed MCP server cleanup keeps its originating command and subsequent
// workspace close unverified (cleanup_pending), while a later command mutating only an unrelated
// sibling server in the same global scope settles cleanly and can be ACKed.
func TestHP2OBS02DaemonSiblingCommandNotPoisonedByEarlierCleanupFailure(t *testing.T) {
	var badCreated, badRejected, goodStopped atomic.Int32
	newFixture := func(failStop bool, created, stopped *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var msg struct {
				ID     any             `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&msg)
			var result any = map[string]any{}
			switch msg.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": mcp.ProtocolLegacy, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fixture", "version": "1"}}
			case "tools/list":
				result = map[string]any{"tools": []map[string]any{
					{"name": "fixture_start", "inputSchema": map[string]any{"type": "object"}},
					{"name": "fixture_stop", "inputSchema": map[string]any{"type": "object"}},
				}}
			case "tools/call":
				var p struct {
					Name string `json:"name"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				switch p.Name {
				case "fixture_start":
					if created != nil {
						created.Add(1)
					}
					result = map[string]any{"structuredContent": map[string]any{"id": "sid-1"}}
				case "fixture_stop":
					if stopped != nil {
						stopped.Add(1)
					}
					if failStop {
						result = json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"bad fixture refused close"}]}`)
					} else {
						result = map[string]any{"structuredContent": map[string]any{"closed": true}}
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		}))
	}
	badSrv := newFixture(true, &badCreated, &badRejected)
	defer badSrv.Close()
	goodSrv := newFixture(false, nil, &goodStopped)
	defer goodSrv.Close()

	ctx := context.Background()
	provider := &cleanupBindingProvider{}
	e := p2oNewEnv(t, func(ctx context.Context, ws string) (*runtime.Engine, error) {
		return runtime.OpenContext(ctx, runtime.Options{Workspace: ws, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil }})
	})
	id, tok := e.register(t, "owner", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[ws]

	badCfg := mcp.Config{
		URL: badSrv.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
		Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"},
	}
	goodCfg := mcp.Config{
		URL: goodSrv.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
		Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"},
	}
	bothJSON, err := json.Marshal(map[string]mcp.Config{"fixture": badCfg, "sibling": goodCfg})
	if err != nil {
		t.Fatal(err)
	}
	setup, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind: hostapi.ConfigScopeGlobal,
		Servers:   bothJSON,
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "setup-both"})
	if he != nil {
		t.Fatal(he)
	}

	h, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "establish fixture session"})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := eng.RunAgent(ctx, h.ID, runtime.AgentOptions{Policy: "full", MaxSteps: 4}); err != nil || res.Status != "completed" || badCreated.Load() != 1 {
		t.Fatalf("bad fixture session never established: %+v %v created=%d", res, err, badCreated.Load())
	}

	// cmd1 removes failing server "fixture" while keeping "sibling" intact.
	onlySiblingJSON, err := json.Marshal(map[string]mcp.Config{"sibling": goodCfg})
	if err != nil {
		t.Fatal(err)
	}
	afterBad, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: setup.Digest,
		Servers:        onlySiblingJSON,
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "remove-bad"})
	if he != nil {
		t.Fatal(he)
	}
	if rec := p2flGlobal(t, e.d, ns, "remove-bad", id); rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionCleanupPending {
		t.Fatalf("remove-bad receipt = %+v, want settled+cleanup_pending", rec)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "remove-bad"); p2oDetailReason(he) != "cleanup_pending" {
		t.Fatalf("ACK cleared remove-bad despite unverified release: %v", he)
	}

	// cmd2 mutates/removes unrelated "sibling" in the same global scope: must settle cleanly and allow ACK.
	_, he, _ = callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: afterBad.Digest,
		Servers:        json.RawMessage(`{}`),
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "remove-good"})
	if he != nil {
		t.Fatal(he)
	}
	if rec := p2flGlobal(t, e.d, ns, "remove-good", id); rec.Phase != session.HostReceiptSettled || rec.Disposition != "" || rec.ResultJSON == "" {
		t.Fatalf("remove-good receipt was poisoned by earlier bad server failure: %+v", rec)
	}
	if obs := p2flObligations(t, e.d); len(obs) != 1 || obs[0].CommandID != "remove-bad" {
		t.Fatalf("cleanup obligations after remove-good = %+v, want only remove-bad", obs)
	}

	// Workspace close remains authoritative and must still report Unconfirmed + cleanup_pending.
	closeView, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, e.cli, tok, hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{
		Scope:   hostapi.Scope{WorkspaceID: ws},
		Confirm: true,
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "close-ws"})
	if he != nil {
		t.Fatal(he)
	}
	if closeView.Closed || !closeView.Unconfirmed {
		t.Fatalf("workspace close lost authority over earlier failed release: %+v", closeView)
	}
	if rec := p2flGlobal(t, e.d, ns, "close-ws", id); rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionCleanupPending {
		t.Fatalf("close-ws receipt = %+v, want settled+cleanup_pending", rec)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "close-ws"); p2oDetailReason(he) != "cleanup_pending" {
		t.Fatalf("ACK cleared close-ws despite retained unverified release: %v", he)
	}
	if obs := p2flObligations(t, e.d); len(obs) != 2 {
		t.Fatalf("cleanup obligations after close-ws = %+v, want remove-bad and close-ws only", obs)
	}
	if badRejected.Load() != 1 {
		t.Fatalf("bad fixture stop calls = %d, want 1", badRejected.Load())
	}
}

type hp2Obs02CapMultiBindProvider struct {
	mu    sync.Mutex
	calls int
	batch []string
}

func (*hp2Obs02CapMultiBindProvider) Model() string { return "hp2-obs02-cap-multi-bind" }

// This fixture needs all 64 session starts in one batch. Grant the exact
// native names rather than depending on the default discovery page size.
func (p *hp2Obs02CapMultiBindProvider) SetBatch(serverIDs []string) runtime.AgentOptions {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = 0
	p.batch = make([]string, len(serverIDs))
	for i, id := range serverIDs {
		p.batch[i] = mcp.AgentToolName(id, "fixture_start")
	}
	return runtime.AgentOptions{Policy: "full", MaxSteps: 4, ToolAllowlist: p.batch}
}

func (p *hp2Obs02CapMultiBindProvider) Complete(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	batch := p.batch
	p.mu.Unlock()
	if call == 1 && len(batch) > 0 {
		tcs := make([]protocol.ToolCall, 0, len(batch))
		for i, name := range batch {
			tcs = append(tcs, protocol.ToolCall{
				ID:        fmt.Sprintf("call-%d", i),
				Name:      name,
				Arguments: json.RawMessage(`{}`),
			})
		}
		return protocol.ProviderResponse{
			Message:      protocol.Message{Role: "assistant", ToolCalls: tcs},
			FinishReason: "tool_calls",
		}, nil
	}
	return protocol.ProviderResponse{
		Message:      protocol.Message{Role: "assistant", Content: "done"},
		FinishReason: "stop",
	}, nil
}

// TestHP2OBS02DaemonCapRetainsCleanupPendingAcrossRestart verifies SOL-BATCH-OBS02-CAP-01 end-to-end
// through the real Daemon coordinator, Engine, MCP Registry, SQLite receipts, and restart path:
//  1. Saturating the 64-entry failure cap still preserves cleanup_pending on a later command that
//     inherits an in-flight failed MCPStop on its target server.
//  2. An unrelated clean sibling command above cap still settles cleanly and is ACKable.
//  3. Restarting the Daemon never discharges the unverified cleanup_pending receipt or obligation.
func TestHP2OBS02DaemonCapRetainsCleanupPendingAcrossRestart(t *testing.T) {
	var targetStops atomic.Int32
	targetStopEntered := make(chan struct{}, 1)
	targetStopRelease := make(chan struct{})
	releaseTargetStop := sync.OnceFunc(func() { close(targetStopRelease) })
	defer releaseTargetStop()

	newFixture := func(failStop, blockStop bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
					result = json.RawMessage(`{"structuredContent":{"id":"owned-session"}}`)
				case "fixture_stop":
					if blockStop {
						targetStops.Add(1)
						select {
						case targetStopEntered <- struct{}{}:
						default:
						}
						select {
						case <-targetStopRelease:
						case <-r.Context().Done():
							return
						}
					}
					if failStop {
						result = json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"fixture refused close"}]}`)
					} else {
						result = json.RawMessage(`{"structuredContent":{"closed":true}}`)
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		}))
	}

	fillerHTTP := newFixture(true, false)
	defer fillerHTTP.Close()
	targetHTTP := newFixture(true, true)
	defer targetHTTP.Close()
	cleanHTTP := newFixture(false, false)
	defer cleanHTTP.Close()

	ctx := context.Background()
	provider := &hp2Obs02CapMultiBindProvider{}
	e := p2oNewEnv(t, func(ctx context.Context, ws string) (*runtime.Engine, error) {
		return runtime.OpenContext(ctx, runtime.Options{
			Workspace:       ws,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil },
		})
	})
	id, tok := e.register(t, "owner", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[ws]

	// Saturate all 64 diagnostic failure entries via one real 64-server removal.
	const capSize = 64
	fillerConfigs := make(map[string]mcp.Config, capSize)
	fillerIDs := make([]string, 0, capSize)
	for i := 0; i < capSize; i++ {
		sid := fmt.Sprintf("filler-%02d", i)
		fillerIDs = append(fillerIDs, sid)
		fillerConfigs[sid] = mcp.Config{
			URL: fillerHTTP.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
			Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"},
		}
	}
	fillerRaw, err := json.Marshal(fillerConfigs)
	if err != nil {
		t.Fatal(err)
	}
	view1, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind: hostapi.ConfigScopeGlobal,
		Servers:   fillerRaw,
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "setup-fillers"})
	if he != nil {
		t.Fatalf("setup-fillers: %v", he)
	}
	h1, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "bind 64 fillers"})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := eng.RunAgent(ctx, h1.ID, provider.SetBatch(fillerIDs)); err != nil || res.Status != "completed" || res.Spend.ToolCalls != capSize {
		t.Fatalf("filler bind run failed: %+v %v", res, err)
	}
	view2, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: view1.Digest,
		Servers:        json.RawMessage(`{}`),
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "remove-fillers"})
	if he != nil {
		t.Fatalf("remove-fillers: %v", he)
	}
	if rec := p2flGlobal(t, e.d, ns, "remove-fillers", id); rec.Disposition != session.HostDispositionCleanupPending {
		t.Fatalf("remove-fillers = %+v, want cleanup_pending", rec)
	}

	// Install target (failing in-flight stop) + clean sibling (succeeds) while cap is saturated.
	pairRaw, err := json.Marshal(map[string]mcp.Config{
		"target": {
			URL: targetHTTP.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
			Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"},
		},
		"clean": {
			URL: cleanHTTP.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
			Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	view3, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: view2.Digest,
		Servers:        pairRaw,
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "setup-pair"})
	if he != nil {
		t.Fatalf("setup-pair: %v", he)
	}
	h2, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "bind target and clean"})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := eng.RunAgent(ctx, h2.ID, provider.SetBatch([]string{"target", "clean"})); err != nil || res.Status != "completed" || res.Spend.ToolCalls != 2 {
		t.Fatalf("pair bind run failed: %+v %v", res, err)
	}

	// Start in-flight command-less MCPStop on target, hold it inside fixture_stop while
	// MethodMCPConfigUpdate removes target (keeping clean intact).
	stopDone := make(chan error, 1)
	go func() { stopDone <- eng.MCPStop(ctx, h2.ID, "target") }()
	select {
	case <-targetStopEntered:
	case err := <-stopDone:
		t.Fatalf("MCPStop returned early: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("MCPStop never reached fixture_stop")
	}

	onlyCleanRaw, err := json.Marshal(map[string]mcp.Config{
		"clean": {
			URL: cleanHTTP.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
			Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := e.d.Clients().Authenticate(tok)
	if err != nil {
		t.Fatal(err)
	}
	removeTargetParams, err := json.Marshal(hostapi.MCPConfigUpdateRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: view3.Digest,
		Servers:        onlyCleanRaw,
	})
	if err != nil {
		t.Fatal(err)
	}
	type updateResp struct {
		val any
		err error
	}
	updateDone := make(chan updateResp, 1)
	go func() {
		v, _, err := e.d.handleMCPConfigUpdate(ctx, client, hostapi.IPCRequest{
			Params:  removeTargetParams,
			Command: &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "remove-target-after-cap"},
		})
		updateDone <- updateResp{val: v, err: err}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for (len(p2flObligations(t, e.d)) < 2 || len(eng.MCPConfigs()) != 1) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if obs := p2flObligations(t, e.d); len(obs) < 2 || len(eng.MCPConfigs()) != 1 {
		t.Fatalf("remove-target-after-cap did not prepare reload while MCPStop was in flight: obs=%+v configs=%d", obs, len(eng.MCPConfigs()))
	}

	releaseTargetStop()
	if err := <-stopDone; err == nil {
		t.Fatal("MCPStop unexpectedly succeeded")
	}
	resp := <-updateDone
	if resp.err != nil {
		t.Fatalf("handleMCPConfigUpdate: %v", resp.err)
	}
	var view4 hostapi.MCPConfigView
	if err := json.Unmarshal(resp.val.(json.RawMessage), &view4); err != nil {
		t.Fatalf("unmarshal view4: %v", err)
	}

	// remove-target-after-cap MUST stay settled+cleanup_pending and reject ACK.
	rec := p2flGlobal(t, e.d, ns, "remove-target-after-cap", id)
	if rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionCleanupPending {
		t.Fatalf("remove-target-after-cap = %+v, want settled+cleanup_pending (targetStops=%d)", rec, targetStops.Load())
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "remove-target-after-cap"); p2oDetailReason(he) != "cleanup_pending" {
		t.Fatalf("ACK cleared remove-target-after-cap: %v", he)
	}

	// Unrelated clean sibling removal above cap MUST settle cleanly (not poisoned) and allow ACK.
	_, he, _ = callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: view4.Digest,
		Servers:        json.RawMessage(`{}`),
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "remove-clean-after-cap"})
	if he != nil {
		t.Fatalf("remove-clean-after-cap: %v", he)
	}
	if cleanRec := p2flGlobal(t, e.d, ns, "remove-clean-after-cap", id); cleanRec.Phase != session.HostReceiptSettled || cleanRec.Disposition != "" {
		t.Fatalf("remove-clean-after-cap was poisoned above cap: %+v", cleanRec)
	}

	// Restart the real Daemon: unverified cleanup_pending receipt & obligation MUST survive restart
	// and must NEVER be inferred complete by restart or ACK.
	e.stop(t)
	e.start(t)
	afterRestart := p2flGlobal(t, e.d, ns, "remove-target-after-cap", id)
	if afterRestart.Phase != session.HostReceiptSettled || afterRestart.Disposition != session.HostDispositionCleanupPending {
		t.Fatalf("after daemon restart, remove-target-after-cap lost cleanup_pending: %+v", afterRestart)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "remove-target-after-cap"); p2oDetailReason(he) != "cleanup_pending" {
		t.Fatalf("after daemon restart, ACK bypassed cleanup_pending: %v", he)
	}
	foundObligation := false
	for _, ob := range p2flObligations(t, e.d) {
		if ob.CommandID == "remove-target-after-cap" {
			foundObligation = true
			break
		}
	}
	if !foundObligation {
		t.Fatalf("after daemon restart, durable cleanup obligation for remove-target-after-cap disappeared: %+v", p2flObligations(t, e.d))
	}
}
