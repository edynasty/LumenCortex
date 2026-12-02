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
