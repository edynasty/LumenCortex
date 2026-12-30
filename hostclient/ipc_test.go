package hostclient_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func newUnixTestServer(t *testing.T, handler http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "lc-hc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = ln.Close()
	})
	return sock
}

func TestBotIPCRequiresExplicitCommandAndUsesNegotiatedEnvelope(t *testing.T) {
	var mutations atomic.Int32
	sock := newUnixTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env hostapi.IPCRequest
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			t.Error(err)
			return
		}
		switch r.URL.Path {
		case "/host/handshake":
			hs, _ := json.Marshal(hostapi.HandshakeResponse{
				HostAPI: "1.15", WireProtocol: hostapi.WireProtocolVersion, Transport: hostapi.TransportDaemon,
				CommandNamespace: "ns", Capabilities: []hostapi.CapabilityStatus{
					{Name: hostapi.CapBotInteract, Supported: true, Available: true, Permitted: true},
					{Name: hostapi.CapBotMemoryRead, Supported: true, Available: true, Permitted: true},
				},
			})
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: hs})
		case "/host/v1/rpc/" + hostapi.MethodBotTurnStart:
			mutations.Add(1)
			if r.Header.Get(hostapi.IPCHostAPIVersionHeader) != "1.15" || env.Command == nil || env.Command.CommandNamespace != "ns" || env.Command.CommandID != "chosen" || string(env.Params) != `{"botId":"muse","input":"Hello","bindingId":"b"}` {
				t.Error("turn lost negotiated version, explicit identity, or binding")
			}
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{
				Result:  json.RawMessage(`{"turnId":"turn-1","state":"running"}`),
				Receipt: &hostapi.CommandReceipt{CommandNamespace: "ns", CommandID: "chosen", Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded},
			})
		case "/host/v1/rpc/" + hostapi.MethodBotTurnGet:
			if env.Command != nil || string(env.Params) != `{"botId":"muse","turnId":"turn-1"}` {
				t.Error("turn query carried authority or lost its target")
			}
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: json.RawMessage(`{"botId":"muse","turnId":"turn-1","state":"completed","text":"answer"}`)})
		default:
			t.Error("unexpected bot route")
			http.NotFound(w, r)
		}
	}))
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: sock, Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	ctx := t.Context()
	ref := hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "chosen"}
	if _, err := tr.Call(hostclient.WithCommand(ctx, ref), hostapi.MethodBotTurnStart, nil); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("unnegotiated transport: %v", err)
	}
	client, err := hostclient.Dial(ctx, tr, "test", "1", hostapi.CapBotInteract)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Call(hostclient.WithCommand(ctx, ref), hostapi.MethodGoalPause, nil); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.15 transport accepted a Goal command: %v", err)
	}
	if _, err := tr.Call(ctx, hostapi.MethodSessionContinuousGet, nil); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.15 transport accepted a Goal policy query: %v", err)
	}
	if _, err := tr.Call(ctx, hostapi.MethodBotChatHistory, nil); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.15 transport accepted chat history despite negotiating only the existing grants: %v", err)
	}
	if _, err := tr.Call(hostclient.WithCommand(ctx, ref), hostapi.MethodBotSkillPut, nil); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.15 transport accepted a private skill write: %v", err)
	}
	for _, invalid := range []context.Context{ctx, hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "chosen"}), hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: "ns"})} {
		if _, err := tr.Call(invalid, hostapi.MethodBotTurnStart, json.RawMessage(`{"commandId":"chosen","commandNamespace":"ns"}`)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("transport synthesized identity: %v", err)
		}
	}
	turn, receipt, err := client.BotTurnStart(ctx, ref, hostapi.BotTurnStartRequest{BotID: "muse", BindingID: "b", Input: "Hello"})
	if err != nil || receipt == nil || turn.TurnID != "turn-1" || mutations.Load() != 1 {
		t.Fatalf("turn admission: %+v %v (mutations %d)", turn, err, mutations.Load())
	}
	view, err := client.BotTurnGet(ctx, hostapi.BotTurnGetRequest{BotID: "muse", TurnID: turn.TurnID})
	if err != nil || view.State != "completed" || view.Text != "answer" {
		t.Fatalf("turn result: %+v %v", view, err)
	}
}

func TestGoalIPCRequiresExplicitIdentityAndPreservesPolicy(t *testing.T) {
	var mutations atomic.Int32
	ref := hostapi.IPCCommandMeta{CommandNamespace: "issued", CommandID: "policy-off", RequiredCapabilities: []string{hostapi.CapGoalInspect}}
	sock := newUnixTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env hostapi.IPCRequest
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/host/handshake" && r.Header.Get(hostapi.IPCHostAPIVersionHeader) != "1.16" {
			t.Error("missing negotiated Goal API version")
		}
		switch r.URL.Path {
		case "/host/handshake":
			hs, _ := json.Marshal(hostapi.HandshakeResponse{
				HostAPI: "1.16", WireProtocol: hostapi.WireProtocolVersion, Transport: hostapi.TransportDaemon,
				CommandNamespace: "default", Capabilities: []hostapi.CapabilityStatus{
					{Name: hostapi.CapGoalManage, Supported: true, Available: true, Permitted: true},
					{Name: hostapi.CapGoalInspect, Supported: true, Available: true, Permitted: true},
				},
			})
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: hs})
		case "/host/v1/rpc/session.continuous.set":
			mutations.Add(1)
			if env.Command == nil || env.Command.CommandNamespace != ref.CommandNamespace || env.Command.CommandID != ref.CommandID || len(env.Command.RequiredCapabilities) != 1 || env.Command.RequiredCapabilities[0] != hostapi.CapGoalInspect {
				t.Error("lost explicit Goal command identity or capability constraint")
			}
			var policy struct {
				BotID    string `json:"botId"`
				GoalID   string `json:"goalId"`
				Revision int64  `json:"revision"`
				Enabled  *bool  `json:"enabled"`
			}
			if err := json.Unmarshal(env.Params, &policy); err != nil || policy.BotID != "muse" || policy.GoalID != "g" || policy.Revision != 7 || policy.Enabled == nil || *policy.Enabled {
				t.Error("lost policy target, revision or explicit false")
			}
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{
				Result:  json.RawMessage(`{"botId":"muse","goalId":"g","revision":8,"state":"paused"}`),
				Receipt: &hostapi.CommandReceipt{CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID, Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded},
			})
		case "/host/v1/rpc/session.continuous.get":
			var target hostapi.GoalGetRequest
			if env.Command != nil || json.Unmarshal(env.Params, &target) != nil || target.BotID != "muse" || target.GoalID != "g" {
				t.Error("policy query carried command identity or lost its Goal")
			}
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: json.RawMessage(`{"sessionId":"control","revision":4,"enabled":false}`)})
		default:
			t.Error("unexpected Goal route")
			http.NotFound(w, r)
		}
	}))
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: sock, Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	ctx := t.Context()
	c, err := hostclient.Dial(ctx, tr, "test", "1", hostapi.CapGoalManage, hostapi.CapGoalInspect)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.GoalAuthorize(ctx, ref, hostapi.GoalControlRequest{BotID: "muse", GoalID: "g", Revision: 7}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("manage and inspect implicitly granted authorization: %v", err)
	}
	for _, invalid := range []context.Context{ctx, hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: ref.CommandID}), hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: ref.CommandNamespace})} {
		if _, err := tr.Call(invalid, hostapi.MethodSessionContinuousSet, json.RawMessage(`{"commandId":"chosen","commandNamespace":"ns"}`)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("transport synthesized policy command identity: %v", err)
		}
	}
	if _, err := tr.Call(hostclient.WithCommand(ctx, ref), hostapi.MethodSessionContinuousGet, nil); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("transport accepted a command on a policy query: %v", err)
	}
	result, receipt, err := c.SessionContinuousSet(ctx, ref, hostapi.GoalPolicyRequest{BotID: "muse", GoalID: "g", Revision: 7, Enabled: false})
	if err != nil || receipt == nil || result.GoalID != "g" || result.Revision != 8 || result.State != "paused" || mutations.Load() != 1 {
		t.Fatalf("policy update: %+v %v (mutations %d)", result, err, mutations.Load())
	}
	view, err := c.SessionContinuousGet(ctx, hostapi.GoalGetRequest{BotID: "muse", GoalID: result.GoalID})
	if err != nil || view.SessionID != "control" || view.Enabled || view.Revision != 4 {
		t.Fatalf("policy query: %+v %v", view, err)
	}
}

func TestIPCTransportEnvelopeProxyImmunityNoAutoRetryAndStream(t *testing.T) {
	// Even if HTTP_PROXY/HTTPS_PROXY is set in the environment, local IPC must bypass it completely.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	var createCalls atomic.Int32
	var seenHost, seenAuth string
	var seenCmd hostapi.IPCCommandMeta

	sock := newUnixTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		seenAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/host/handshake":
			caps := make([]hostapi.CapabilityStatus, 0)
			for _, c := range hostapi.SupportedCapabilities() {
				caps = append(caps, hostapi.CapabilityStatus{Name: c, Supported: true, Available: true, Permitted: true})
			}
			hs, _ := json.Marshal(hostapi.HandshakeResponse{
				HostAPI:          "1.3",
				WireProtocol:     hostapi.WireProtocolVersion,
				ProductVersion:   "test",
				Transport:        hostapi.TransportDaemon,
				ServerInstanceID: "dmn_test",
				CommandNamespace: "ns_durable_1",
				Capabilities:     caps,
			})
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: hs})

		case "/host/v1/rpc/" + hostapi.MethodCreateSession:
			n := createCalls.Add(1)
			var req hostapi.IPCRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if req.Command != nil {
				seenCmd = *req.Command
			}
			if n == 1 {
				// Simulate abrupt connection drop mid-mutation (server committed or crashed):
				// client MUST NOT auto-retry and MUST return RetryAfterReconcile!
				hj, ok := w.(http.Hijacker)
				if ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
				return
			}
			res, _ := json.Marshal(hostapi.SessionView{SessionID: "sess-1", Status: hostapi.SessionCreated})
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{
				Result: res,
				Receipt: &hostapi.CommandReceipt{
					CommandNamespace: seenCmd.CommandNamespace,
					CommandID:        seenCmd.CommandID,
					Phase:            hostapi.PhaseSettled,
					SessionID:        "sess-1",
				},
			})

		case "/host/v1/stream/" + hostapi.MethodSubscribeEventsScoped:
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			item, _ := json.Marshal(hostapi.ScopedStreamItem{
				Kind: hostapi.StreamOpen,
				Open: &hostapi.ScopedStreamOpen{SessionID: "sess-1", Instance: "inst-1", CursorSchema: hostapi.CursorSchemaV11},
			})
			_, _ = fmt.Fprintf(w, "%s\n", item)
			if fl != nil {
				fl.Flush()
			}
			errFrame, _ := json.Marshal(map[string]any{
				"error": hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed"),
			})
			_, _ = fmt.Fprintf(w, "%s\n", errFrame)
			if fl != nil {
				fl.Flush()
			}

		default:
			w.WriteHeader(http.StatusNotImplemented)
			_ = json.NewEncoder(w).Encode(hostapi.NewError(hostapi.CodeNotSupported, "not supported"))
		}
	}))

	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{
		SocketPath:  sock,
		Token:       "lcx_tok_secret_unit",
		CallTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	ctx := context.Background()
	cli, err := hostclient.Dial(ctx, tr, "ipc-unit", "1.0", hostapi.CapDaemonDetach)
	if err != nil {
		t.Fatalf("Dial over UDS failed: %v", err)
	}
	if seenHost != "lumencortex.local" || seenAuth != "Bearer lcx_tok_secret_unit" {
		t.Fatalf("unexpected headers: Host=%q Auth=%q", seenHost, seenAuth)
	}
	if cli.Handshake().CommandNamespace != "ns_durable_1" {
		t.Fatalf("handshake namespace = %q", cli.Handshake().CommandNamespace)
	}

	// Mutation disconnect MUST NOT auto-retry and MUST carry RetryAfterReconcile.
	cmdCtx := hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "fixed-cmd-1"})
	_, err = cli.CreateSession(cmdCtx, hostapi.CreateSessionRequest{
		Scope: hostclient.WorkspaceScope("ws_test"),
		Goal:  "drop-test",
	})
	he, ok := hostapi.AsError(err)
	if !ok || he.Code != hostapi.CodeUnavailable || he.Retry != hostapi.RetryAfterReconcile {
		t.Fatalf("disconnected mutation: got %+v, want UNAVAILABLE + after_reconcile", he)
	}
	if createCalls.Load() != 1 {
		t.Fatalf("client auto-retried mutation %d times; want exactly 1", createCalls.Load())
	}

	// Explicit caller replay with SAME commandId succeeds and delivers Receipt via WithReceiptSink.
	var gotReceipt *hostapi.CommandReceipt
	replayCtx := hostclient.WithReceiptSink(cmdCtx, func(r *hostapi.CommandReceipt) { gotReceipt = r })
	sess, err := cli.CreateSession(replayCtx, hostapi.CreateSessionRequest{
		Scope: hostclient.WorkspaceScope("ws_test"),
		Goal:  "drop-test",
	})
	if err != nil || sess.SessionID != "sess-1" {
		t.Fatalf("explicit replay failed: sess=%+v err=%v", sess, err)
	}
	if seenCmd.CommandNamespace != "ns_durable_1" || seenCmd.CommandID != "fixed-cmd-1" {
		t.Fatalf("command meta = %+v", seenCmd)
	}
	if gotReceipt == nil || gotReceipt.Phase != hostapi.PhaseSettled || gotReceipt.CommandID != "fixed-cmd-1" {
		t.Fatalf("receipt sink = %+v", gotReceipt)
	}

	// NDJSON stream reads opening item then surfaces typed PERMISSION_DENIED terminal error frame.
	sub, err := cli.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{
		Scope: hostclient.SessionScope("ws_test", "sess-1"),
	})
	if err != nil {
		t.Fatalf("SubscribeEventsScoped failed: %v", err)
	}
	defer sub.Close()
	first, err := sub.Next(ctx)
	if err != nil || first.Kind != hostapi.StreamOpen {
		t.Fatalf("first stream item = %+v err=%v", first, err)
	}
	if _, err := sub.Next(ctx); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("terminal stream error = %v, want PERMISSION_DENIED", err)
	}
}

func TestV13ClientMethodsRequireHostAPI13(t *testing.T) {
	// Server advertising Host API 1.2 refuses v1.3 daemon/config client calls cleanly client-side.
	sock := newUnixTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/handshake") {
			hs, _ := json.Marshal(hostapi.HandshakeResponse{
				HostAPI:          "1.2",
				Transport:        hostapi.TransportDaemon,
				ServerInstanceID: "old-12",
				CommandNamespace: "ns-old",
				Capabilities: []hostapi.CapabilityStatus{
					{Name: hostapi.CapDaemonDetach, Supported: true, Available: true, Permitted: true},
				},
			})
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: hs})
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: sock, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	cli, err := hostclient.Dial(context.Background(), tr, "old-check", "1.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.DaemonHealth(context.Background()); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("DaemonHealth on 1.2 server: %v, want NOT_SUPPORTED", err)
	}
	if _, err := cli.ConfigSchema(context.Background()); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("ConfigSchema on 1.2 server: %v, want NOT_SUPPORTED", err)
	}
}

func TestIPCTransportPinsNegotiatedVersionAndRefreshesNamespace(t *testing.T) {
	const versionHeader = hostapi.IPCHostAPIVersionHeader
	var handshakes atomic.Int32
	sock := newUnixTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get(versionHeader)
		switch r.URL.Path {
		case "/host/handshake":
			var version, namespace, wantHeader string
			switch handshakes.Add(1) {
			case 1:
				version, namespace = "1.2", "first"
			case 2:
				version, namespace, wantHeader = "1.2", "rotated", "1.2"
			case 3:
				version, namespace, wantHeader = "1.3", "wrong", "1.2"
			}
			if header != wantHeader {
				t.Errorf("handshake version header = %q, want %q", header, wantHeader)
			}
			result, _ := json.Marshal(hostapi.HandshakeResponse{HostAPI: version, CommandNamespace: namespace})
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: result})
		case "/host/v1/rpc/" + hostapi.MethodDescribeWorkspace:
			if header != "" {
				t.Errorf("legacy request carried a version header: %q", header)
			}
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: json.RawMessage(`{}`)})
		case "/host/v1/rpc/" + hostapi.MethodCreateSession:
			var req hostapi.IPCRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("cannot decode mutation: %v", err)
			}
			if header != "1.2" || req.Command == nil || req.Command.CommandNamespace != "rotated" {
				t.Errorf("mutation version header = %q, command = %+v; want 1.2 and rotated namespace", header, req.Command)
			}
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: json.RawMessage(`{}`)})
		case "/host/v1/stream/" + hostapi.MethodSubscribeEventsScoped:
			if header != "1.2" {
				t.Errorf("stream version header = %q, want 1.2", header)
			}
			_, _ = fmt.Fprintln(w, `{"kind":"open"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: sock, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	ctx := context.Background()
	if _, err := tr.Call(ctx, hostapi.MethodDescribeWorkspace, nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := hostclient.Dial(ctx, tr, "version-test", "1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := hostclient.Dial(ctx, tr, "version-test", "1"); hostapi.CodeOf(err) != hostapi.CodeVersionIncompatible {
		t.Fatalf("unexpected handshake with changed version: %v", err)
	}
	if _, err := tr.Call(ctx, hostapi.MethodCreateSession, nil); err != nil {
		t.Fatal(err)
	}
	stream, err := tr.Stream(ctx, hostapi.MethodSubscribeEventsScoped, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.Recv(ctx); err != nil {
		t.Fatal(err)
	}
}
