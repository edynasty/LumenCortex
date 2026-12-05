//go:build darwin || linux

package daemon

// Shared harness for the Opus P2 incremental remediation regression tests (P2INC-OPUS-F02..F05).
// Identifiers are prefixed p2o so the original review probes can be compiled alongside unchanged.

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

type p2oProvider struct{ calls atomic.Int64 }

func (p *p2oProvider) Model() string { return "p2o-count" }
func (p *p2oProvider) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.calls.Add(1)
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"}, nil
}

type p2oEnv struct {
	base, wsDir, daemonState string
	qp                       *p2oProvider
	openEngine               func(context.Context, string) (*runtime.Engine, error)
	// cleanupRetry is passed to Config.CleanupRetry on the next start.
	cleanupRetry time.Duration
	d            *Daemon
	cli          *http.Client
}

func p2oNewEnv(t *testing.T, openEngine func(context.Context, string) (*runtime.Engine, error)) *p2oEnv {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "lc-p2o-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	home := filepath.Join(base, "home")
	xdg := filepath.Join(home, "xdg")
	if err := os.MkdirAll(filepath.Join(xdg, "lumencortex"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	cfg := `{"model":"test/b0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"b0":{"modelID":"b0"}}}}}`
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &p2oEnv{base: base, wsDir: filepath.Join(base, "ws"), daemonState: filepath.Join(base, "state"), qp: &p2oProvider{}, openEngine: openEngine}
	if err := os.MkdirAll(e.wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.start(t)
	t.Cleanup(func() {
		if e.d != nil {
			_ = e.d.Shutdown(context.Background())
		}
	})
	return e
}

func (e *p2oEnv) start(t *testing.T) {
	t.Helper()
	d, err := Start(Config{
		Profile:         "p2o",
		RuntimeDir:      filepath.Join(e.base, "run"),
		StateDir:        e.daemonState,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return e.qp, nil },
		OpenEngine:      e.openEngine,
		CleanupRetry:    e.cleanupRetry,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.d = d
	e.cli = newDurableUnixClient(d.Endpoint().SocketPath)
}

func (e *p2oEnv) stop(t *testing.T) {
	t.Helper()
	if e.d != nil {
		if err := e.d.Shutdown(context.Background()); err != nil {
			t.Fatal(err)
		}
		e.d = nil
	}
}

func (e *p2oEnv) register(t *testing.T, name string, grants []string) (string, string) {
	t.Helper()
	if grants == nil {
		grants = allIPCGrants()
	}
	rec, tok, err := e.d.Clients().Register(RegisterOptions{
		PrincipalName: name, Grants: grants, WorkspaceScopes: []string{"*"},
		IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return rec.ClientID, tok
}

func (e *p2oEnv) handshake(t *testing.T, tok string) string {
	t.Helper()
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, e.cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "p2o", HostAPI: "1.3"}, nil)
	if he != nil {
		t.Fatalf("handshake: %v", he)
	}
	return hs.CommandNamespace
}

func (e *p2oEnv) openWS(t *testing.T, tok, ns, id string) (hostapi.WorkspaceOpenView, *hostapi.Error) {
	t.Helper()
	v, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, e.cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: e.wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
	return v, he
}

func (e *p2oEnv) mustOpen(t *testing.T, tok, ns, id string) hostapi.WorkspaceOpenView {
	t.Helper()
	v, he := e.openWS(t, tok, ns, id)
	if he != nil {
		t.Fatalf("open %s: %v", id, he)
	}
	return v
}

func (e *p2oEnv) create(t *testing.T, tok, wsID, ns, id string) (hostapi.SessionView, *hostapi.Error) {
	t.Helper()
	v, he, _ := callDaemonRPC[hostapi.SessionView](t, e.cli, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "p2o"}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
	return v, he
}

func (e *p2oEnv) startIntent(t *testing.T, tok string, scope hostapi.Scope, ns, id string) (hostapi.CommandReceipt, *hostapi.Error) {
	t.Helper()
	req := hostapi.StartIntentRequest{CommandNamespace: ns, CommandID: id, Scope: scope, Input: "hi", Mode: hostapi.ModeNonInteractive, Policy: hostapi.PolicyReadOnly}
	r, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, e.cli, tok, hostapi.MethodStartIntent, req, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
	return r, he
}

func (e *p2oEnv) receipt(t *testing.T, tok string, scope hostapi.Scope, ns, id string) (hostapi.CommandReceipt, *hostapi.Error) {
	t.Helper()
	r, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, e.cli, tok, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{Scope: scope, CommandNamespace: ns, CommandID: id}, nil)
	return r, he
}

func (e *p2oEnv) settle(t *testing.T, tok string, scope hostapi.Scope, ns, id string) hostapi.CommandReceipt {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last hostapi.CommandReceipt
	for time.Now().Before(deadline) {
		r, rerr := e.receipt(t, tok, scope, ns, id)
		if rerr == nil && r.Phase == hostapi.PhaseSettled {
			return r
		}
		last = r
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("receipt %s never settled: %+v", id, last)
	return last
}

// p2oGlobalDB opens a second raw SQLite handle on global_receipts.db for fault injection and
// direct inspection (never used to write receipts).
func p2oGlobalDB(t *testing.T, stateDir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(stateDir, globalReceiptsDBFile)+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func p2oCode(he *hostapi.Error) hostapi.Code {
	if he == nil {
		return ""
	}
	return he.Code
}

func p2oRealEngine(e **p2oEnv) func(context.Context, string) (*runtime.Engine, error) {
	return func(ctx context.Context, canonical string) (*runtime.Engine, error) {
		return runtime.OpenContext(ctx, runtime.Options{Workspace: canonical, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return (*e).qp, nil }})
	}
}
