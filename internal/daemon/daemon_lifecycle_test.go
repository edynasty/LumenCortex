//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

type blockingProvider struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (*blockingProvider) Model() string { return "blocking" }
func (p *blockingProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.once.Do(func() { close(p.started) })
	select {
	case <-p.release:
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
	case <-ctx.Done():
		return protocol.ProviderResponse{}, ctx.Err()
	}
}

func newTestDaemonEnv(t *testing.T, prov protocol.Provider) (*Daemon, string, string, *http.Client) {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "lc-d3-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	home := filepath.Join(base, "h")
	rtDir := filepath.Join(base, "r")
	stDir := filepath.Join(base, "s")
	if err := os.MkdirAll(filepath.Join(home, "xdg", "lumencortex"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	cfgDoc := `{"model": "test/m0", "providers": {"test": {"settings": {"baseURL": "http://127.0.0.1:9/v1"}, "models": {"m0": {"modelID": "m0"}}}}}`
	if err := os.WriteFile(filepath.Join(home, "xdg", "lumencortex", config.FileName), []byte(cfgDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if prov == nil {
		prov = &stubProvider{}
	}
	d, err := Start(Config{
		Profile:         "test",
		RuntimeDir:      rtDir,
		StateDir:        stDir,
		ProductVersion:  "p2-c3-test",
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return prov, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.Shutdown(ctx)
	})

	cli := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", d.Endpoint().SocketPath)
			},
			Proxy: nil,
		},
		Timeout: 10 * time.Second,
	}
	return d, base, rtDir, cli
}

func callDaemonRPC[T any](t *testing.T, cli *http.Client, token, method string, params any, cmd *hostapi.IPCCommandMeta) (T, *hostapi.Error, int) {
	t.Helper()
	var zero T
	pRaw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(hostapi.IPCRequest{Params: pRaw, Command: cmd})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/rpc/"+method, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = ExpectedIPCHost
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	doClient := cli
	if method == hostapi.MethodHandshake {
		// This matrix helper makes independent offers; binding across requests is
		// exercised separately on a single keep-alive socket. Use a fresh one-shot
		// transport so we do not reuse an idle socket already pinned to a different minor.
		req.Close = true
		if tr, ok := cli.Transport.(*http.Transport); ok && tr != nil {
			trCopy := tr.Clone()
			trCopy.DisableKeepAlives = true
			doClient = &http.Client{Transport: trCopy, Timeout: cli.Timeout}
		}
	} else {
		req.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)
	}
	resp, err := doClient.Do(req)
	if err != nil {
		t.Fatalf("RPC %s transport error: %v", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		var he hostapi.Error
		_ = json.Unmarshal(raw, &he)
		return zero, &he, resp.StatusCode
	}
	var env hostapi.IPCResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode IPCResponse for %s: %v (raw=%s)", method, err, raw)
	}
	var out T
	if err := json.Unmarshal(env.Result, &out); err != nil {
		t.Fatalf("decode result for %s: %v (raw=%s)", method, err, env.Result)
	}
	return out, nil, resp.StatusCode
}

func TestSingleInstanceLockSunPathCheckAndStaleSocketRecovery(t *testing.T) {
	// 1. sun_path too long fails explicitly with ErrSocketPathTooLong (no TCP fallback).
	longDir := filepath.Join("/tmp", strings.Repeat("a", 120))
	paths, err := ResolveProfilePaths("long", longDir, filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireInstance(paths); !errors.Is(err, ErrSocketPathTooLong) {
		t.Fatalf("long socket path: got %v, want ErrSocketPathTooLong", err)
	}

	// 2. Single-instance lock prevents second daemon on same profile.
	d, base, rtDir, _ := newTestDaemonEnv(t, nil)
	if _, err := Start(Config{
		Profile:    "test",
		RuntimeDir: rtDir,
		StateDir:   filepath.Join(base, "s"),
	}); !errors.Is(err, ErrDaemonAlreadyRunning) {
		t.Fatalf("second daemon start: got %v, want ErrDaemonAlreadyRunning", err)
	}

	// Endpoint metadata exists with 0600 permissions while running.
	ep, running, err := IsRunning(d.Paths())
	if err != nil || !running || ep.ServerInstanceID != d.Endpoint().ServerInstanceID {
		t.Fatalf("IsRunning = (%+v, %v, %v)", ep, running, err)
	}
	fi, err := os.Stat(d.Paths().SocketPath)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket perms = %o, err=%v", fi.Mode().Perm(), err)
	}

	// 3. Stale Unix socket left after unclean death is safely cleaned once lock is free, whereas
	// a non-socket file at socketPath is refused (never unlinked blindly).
	staleBase, err := os.MkdirTemp("/tmp", "lc-stale-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(staleBase) })
	staleRT := filepath.Join(staleBase, "r")
	staleST := filepath.Join(staleBase, "s")
	if err := os.MkdirAll(staleRT, 0o700); err != nil {
		t.Fatal(err)
	}
	// Plant a real stale Unix socket and abandon it without removing the path.
	sockPath := filepath.Join(staleRT, socketFileName)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	// Closing a UnixListener unlinks the socket in Go unless SetUnlinkOnClose(false).
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()

	stalePaths, err := ResolveProfilePaths("stale", staleRT, staleST)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := AcquireInstance(stalePaths)
	if err != nil {
		t.Fatalf("AcquireInstance failed to recover stale socket: %v", err)
	}
	_ = inst.Close()

	// Plant a regular file at socketPath -> MUST refuse (ErrInsecureRuntimePath), never unlink!
	if err := os.WriteFile(sockPath, []byte("not-a-socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireInstance(stalePaths); !errors.Is(err, ErrInsecureRuntimePath) {
		t.Fatalf("regular file at socket path: got %v, want ErrInsecureRuntimePath", err)
	}
	if _, err := os.Stat(sockPath); err != nil {
		t.Fatalf("regular file at socket path was unexpectedly deleted: %v", err)
	}
}

func TestWorkspaceSingleFlightFaultIsolationAttachmentsAndQuiesceClose(t *testing.T) {
	bp := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	defer close(bp.release)
	d, base, _, cli := newTestDaemonEnv(t, bp)

	_, tok, err := d.Clients().Register(RegisterOptions{
		ClientID:        "admin-1",
		PrincipalName:   "admin",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create canonical workspace A + symlink alias A_link.
	wsA := filepath.Join(base, "wsA")
	wsALink := filepath.Join(base, "wsA-link")
	if err := os.MkdirAll(wsA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(wsA, wsALink); err != nil {
		t.Fatal(err)
	}

	// Obtain a durable command namespace via host.handshake before issuing mutations.
	hs, hsErr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "lifecycle-test", HostAPI: "1.3"}, nil)
	if hsErr != nil || hs.CommandNamespace == "" {
		t.Fatalf("handshake failed: %+v err=%v", hs, hsErr)
	}
	ns := hs.CommandNamespace

	// Concurrent workspace.open across canonical path and symlink alias must single-flight to ONE workspaceId.
	var wg sync.WaitGroup
	results := make([]hostapi.WorkspaceOpenView, 2)
	errs := make([]*hostapi.Error, 2)
	for i, p := range []string{wsA, wsALink} {
		wg.Add(1)
		go func(idx int, path string) {
			defer wg.Done()
			v, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
				hostapi.WorkspaceOpenRequest{Path: path},
				&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-" + path})
			results[idx] = v
			errs[idx] = he
		}(i, p)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("concurrent open errors: %v, %v", errs[0], errs[1])
	}
	if results[0].Workspace.WorkspaceID != results[1].Workspace.WorkspaceID || results[0].AttachmentID == results[1].AttachmentID {
		t.Fatalf("symlink alias did not share one workspace with distinct attachments: %+v vs %+v", results[0], results[1])
	}
	wsAID := results[0].Workspace.WorkspaceID

	// Create workspace B with a schema version newer than this binary (PRAGMA user_version = 9999)
	// to prove workspace fault isolation (degraded daemon, healthy workspace A unaffected!).
	wsB := filepath.Join(base, "wsB-future")
	if err := os.MkdirAll(filepath.Join(wsB, ".lumencortex"), 0o700); err != nil {
		t.Fatal(err)
	}
	dbB, err := sql.Open("sqlite3", filepath.Join(wsB, ".lumencortex", "lumencortex.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dbB.Exec(`PRAGMA user_version = 9999; CREATE TABLE dummy(x INT);`); err != nil {
		t.Fatal(err)
	}
	_ = dbB.Close()

	_, heB, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsB},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-wsB"})
	if heB == nil || heB.Code != hostapi.CodeSchemaTooNew {
		t.Fatalf("opening future-schema workspace B: got %v, want SCHEMA_TOO_NEW", heB)
	}

	// Daemon health reports degraded (1 faulted), while workspace A remains ready and usable!
	health, he, _ := callDaemonRPC[hostapi.DaemonHealthView](t, cli, tok, hostapi.MethodDaemonHealth, hostapi.DaemonHealthRequest{}, nil)
	if he != nil || health.State != hostapi.DaemonStateDegraded || health.DegradedCount != 1 {
		t.Fatalf("daemon health after wsB fault: %+v err=%v", health, he)
	}

	// Release one attachment on workspace A: workspace stays open and healthy.
	rel, he, _ := callDaemonRPC[hostapi.WorkspaceReleaseResult](t, cli, tok, hostapi.MethodWorkspaceRelease,
		hostapi.WorkspaceReleaseRequest{Scope: hostapi.Scope{WorkspaceID: wsAID}, AttachmentID: results[0].AttachmentID},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "rel-1"})
	if he != nil || rel.RemainingAttachments != 1 {
		t.Fatalf("workspace.release: %+v err=%v", rel, he)
	}

	// Start a real blocking Run on workspace A, then prove:
	// (1) workspace.close without confirm enters reversible quiescing and reports the active run;
	// (2) while quiescing, new session.create is refused with SERVER_DRAINING;
	// (3) daemon.drain cancel_quiesce restores ready;
	// (4) workspace.close with confirm=true tears down cleanly and releases db.lock!
	sess, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsAID}, Goal: "active-work"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "sess-1"})
	if he != nil {
		t.Fatalf("createSession on wsA: %v", he)
	}
	engA := d.Workspaces().Engines()[wsAID]
	if engA == nil {
		t.Fatal("missing engine for wsA")
	}
	stateDirA := engA.StateInfo().Path
	facadeA, _, err := d.Workspaces().ResolveWorkspace(wsAID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := facadeA.Supervisor().Start(context.Background(), sess.SessionID, runtime.AgentOptions{Input: "block", Policy: "read-only"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-bp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("blocking run did not start")
	}

	closeUnconf, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose,
		hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsAID}, Confirm: false},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "close-unconf"})
	if he != nil || closeUnconf.Closed || !closeUnconf.Unconfirmed || closeUnconf.State != hostapi.WorkspaceStateQuiescing || len(closeUnconf.Inventory.ActiveRunSessions) == 0 {
		t.Fatalf("unconfirmed close with active run: %+v err=%v", closeUnconf, he)
	}

	// Quiesce blocks new session creation.
	_, heCreate, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsAID}, Goal: "blocked-by-quiesce"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "sess-blocked"})
	if heCreate == nil || heCreate.Code != hostapi.CodeServerDraining {
		t.Fatalf("createSession while quiescing: got %v, want SERVER_DRAINING", heCreate)
	}

	// Reversible cancel_quiesce restores ready!
	drainRes, he, _ := callDaemonRPC[hostapi.DaemonDrainResult](t, cli, tok, hostapi.MethodDaemonDrain,
		hostapi.DaemonDrainRequest{Action: hostapi.DrainActionCancelQuiesce},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "cancel-q"})
	if he != nil || drainRes.State == hostapi.DaemonStateQuiescing {
		t.Fatalf("cancel_quiesce failed: %+v err=%v", drainRes, he)
	}
	if _, he2, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsAID}, Goal: "after-unquiesce"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "sess-after-q"}); he2 != nil {
		t.Fatalf("createSession after cancel_quiesce failed: %v", he2)
	}

	// Confirmed close tears down Engine and releases db.lock cleanly!
	closeConf, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose,
		hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsAID}, Confirm: true},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "close-conf"})
	if he != nil || !closeConf.Closed || closeConf.State != hostapi.WorkspaceStateClosed {
		t.Fatalf("confirmed workspace close: %+v err=%v", closeConf, he)
	}

	// Verify db.lock is released so an exclusive DB migration/upgrade lock can be acquired immediately!
	dbLock, err := runlock.TryAcquire(stateDirA, "db")
	if err != nil {
		t.Fatalf("db.lock was not released after workspace.close: %v", err)
	}
	_ = dbLock.Release()
}
