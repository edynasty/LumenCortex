//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

func newTestDaemonWithConfig(t *testing.T, mutate func(cfg *Config)) (*Daemon, string, *http.Client) {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "lc-p3wp1-")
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

	cfg := Config{
		Profile:         "test",
		RuntimeDir:      rtDir,
		StateDir:        stDir,
		ProductVersion:  "p3-wp1-test",
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return &stubProvider{}, nil },
		MaxMemoryBytes:  -1,
		IdleTimeout:     -1,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	d, err := Start(cfg)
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
	return d, base, cli
}

func registerAdminClient(t *testing.T, d *Daemon, clientID string) string {
	t.Helper()
	_, tok, err := d.Clients().Register(RegisterOptions{
		ClientID:        clientID,
		PrincipalName:   clientID,
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatalf("register client %s: %v", clientID, err)
	}
	return tok
}

func makeWorkspaceDir(t *testing.T, base, name string) string {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func callDaemonRPCRawVersion(t *testing.T, cli *http.Client, token, apiVersion, method string, params any, cmd *hostapi.IPCCommandMeta) ([]byte, *hostapi.Error, int) {
	t.Helper()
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
	req.Header.Set(hostapi.IPCHostAPIVersionHeader, apiVersion)
	req.Close = true

	doClient := cli
	if tr, ok := cli.Transport.(*http.Transport); ok && tr != nil {
		trCopy := tr.Clone()
		trCopy.DisableKeepAlives = true
		doClient = &http.Client{Transport: trCopy, Timeout: cli.Timeout}
	}

	resp, err := doClient.Do(req)
	if err != nil {
		t.Fatalf("RPC %s (%s) transport error: %v", method, apiVersion, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		var he hostapi.Error
		_ = json.Unmarshal(raw, &he)
		return raw, &he, resp.StatusCode
	}
	return raw, nil, resp.StatusCode
}

func TestP3WP1DaemonWorkspaceCapBackpressureAndIndependentReclamation(t *testing.T) {
	var clock atomic.Int64
	clock.Store(100)
	d, base, cli := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.MaxWorkspaces = 2
		cfg.Clock = func() time.Time { return time.Unix(clock.Load(), 0) }
		cfg.IdleTimeout = time.Minute
		cfg.IdleSweepInterval = time.Hour
	})
	tok := registerAdminClient(t, d, "c1")
	hs, herr, status := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName:    "c1",
		ClientVersion: "1.0",
		HostAPI:       hostapi.APIVersion,
	}, nil)
	if herr != nil || status != http.StatusOK {
		t.Fatalf("handshake failed: status=%d err=%+v", status, herr)
	}
	ns := hs.CommandNamespace

	ws1 := makeWorkspaceDir(t, base, "ws1")
	ws2 := makeWorkspaceDir(t, base, "ws2")
	ws3 := makeWorkspaceDir(t, base, "ws3")
	ws4 := makeWorkspaceDir(t, base, "ws4")

	open1, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1, KeepOpen: true},
		&hostapi.IPCCommandMeta{CommandID: "open-1", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("open ws1: %+v", herr)
	}
	open2, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws2},
		&hostapi.IPCCommandMeta{CommandID: "open-2", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("open ws2: %+v", herr)
	}

	// Cap reached with both workspaces attached: opening ws3 must fail pre-effect with CAPACITY_EXCEEDED
	// and settle its durable receipt as rejected (never outcome_unknown).
	_, herr, status = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws3},
		&hostapi.IPCCommandMeta{CommandID: "open-3-cap", CommandNamespace: ns})
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("open ws3 at cap: status=%d err=%+v, want CAPACITY_EXCEEDED", status, herr)
	}
	receipt, rerr, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{CommandID: "open-3-cap", CommandNamespace: ns}, nil)
	if rerr != nil || receipt.Phase != hostapi.PhaseRejected {
		t.Fatalf("open-3-cap receipt = %+v err=%+v, want phase=rejected", receipt, rerr)
	}

	// Re-attaching to an already open workspace at capacity must still succeed.
	reattach1, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1},
		&hostapi.IPCCommandMeta{CommandID: "open-1-reattach", CommandNamespace: ns})
	if herr != nil || reattach1.Workspace.WorkspaceID != open1.Workspace.WorkspaceID || reattach1.AttachmentID == open1.AttachmentID {
		t.Fatalf("reattach ws1 at cap: view=%+v err=%+v", reattach1, herr)
	}

	// Release makes ws2 a reclamation candidate, not a side effect of Open.
	rel2, herr, _ := callDaemonRPC[hostapi.WorkspaceReleaseResult](t, cli, tok, hostapi.MethodWorkspaceRelease,
		hostapi.WorkspaceReleaseRequest{
			Scope:        hostapi.Scope{WorkspaceID: open2.Workspace.WorkspaceID},
			AttachmentID: open2.AttachmentID,
		},
		&hostapi.IPCCommandMeta{CommandID: "rel-2", CommandNamespace: ns})
	if herr != nil || rel2.RemainingAttachments != 0 {
		t.Fatalf("release ws2: res=%+v err=%+v", rel2, herr)
	}
	// Fresh refusal with a released workspace must also preserve that workspace.
	_, herr, _ = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws3}, &hostapi.IPCCommandMeta{CommandID: "open-3-released", CommandNamespace: ns})
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("fresh refusal after release: %+v", herr)
	}
	receipt, rerr, _ = callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{CommandID: "open-3-released", CommandNamespace: ns}, nil)
	if rerr != nil || receipt.Phase != hostapi.PhaseRejected {
		t.Fatalf("fresh capacity receipt: %+v, %v", receipt, rerr)
	}
	_, herr, _ = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws3}, &hostapi.IPCCommandMeta{CommandID: "open-3-released", CommandNamespace: ns})
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("fresh command's replay: %+v", herr)
	}
	_, herr, _ = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws3},
		&hostapi.IPCCommandMeta{CommandID: "open-3-cap", CommandNamespace: ns})
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("capacity replay changed after release: %+v", herr)
	}
	if _, _, err := d.Workspaces().ResolveWorkspace(open2.Workspace.WorkspaceID); err != nil {
		t.Fatalf("capacity refusal affected released workspace: %v", err)
	}
	clock.Store(220)
	if n := d.Workspaces().SweepIdle(context.Background()); n != 1 {
		t.Fatalf("independent idle sweep closed %d workspaces, want 1", n)
	}
	open3, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws3},
		&hostapi.IPCCommandMeta{CommandID: "open-3-after-sweep", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("open ws3 after releasing ws2: %+v", herr)
	}
	if stats := d.Workspaces().BudgetStats(); stats.ActiveWorkspaces != 2 || stats.IdleClosedCount < 1 {
		t.Fatalf("unexpected budget stats after eviction: %+v", stats)
	}

	// Release both attachments on ws1 (which has keepOpen=true): ws1 MUST NOT be evicted!
	for i, attID := range []string{open1.AttachmentID, reattach1.AttachmentID} {
		_, herr, _ = callDaemonRPC[hostapi.WorkspaceReleaseResult](t, cli, tok, hostapi.MethodWorkspaceRelease,
			hostapi.WorkspaceReleaseRequest{
				Scope:        hostapi.Scope{WorkspaceID: open1.Workspace.WorkspaceID},
				AttachmentID: attID,
			},
			&hostapi.IPCCommandMeta{CommandID: fmt.Sprintf("rel-1-%d", i), CommandNamespace: ns})
		if herr != nil {
			t.Fatalf("release ws1 attachment %d: %+v", i, herr)
		}
	}
	// ws1 has keepOpen=true, ws3 is still attached -> ws4 must be refused with CAPACITY_EXCEEDED.
	_, herr, _ = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws4},
		&hostapi.IPCCommandMeta{CommandID: "open-4-keepopen-blocks", CommandNamespace: ns})
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("open ws4 while ws1 is keepOpen and ws3 attached: err=%+v, want CAPACITY_EXCEEDED", herr)
	}
	_ = open3
}

func TestP3WP1DaemonMemoryCapAdmissionBackpressure(t *testing.T) {
	var fakeMem atomic.Uint64
	fakeMem.Store(210 << 20) // 210 MiB used

	d, base, cli := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.MaxWorkspaces = 8
		cfg.MaxMemoryBytes = 256 << 20         // 256 MiB cap
		cfg.PerWorkspaceMemoryBytes = 64 << 20 // 64 MiB headroom per new workspace
		cfg.MemoryUsage = func() uint64 { return fakeMem.Load() }
	})
	tok := registerAdminClient(t, d, "c1")
	hs, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "c1", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("handshake: %+v", herr)
	}
	ns := hs.CommandNamespace

	ws1 := makeWorkspaceDir(t, base, "ws1")
	ws2 := makeWorkspaceDir(t, base, "ws2")

	// 210 + 64 = 274 MiB > 256 MiB -> refused pre-effect with CAPACITY_EXCEEDED.
	_, herr, _ = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1},
		&hostapi.IPCCommandMeta{CommandID: "mem-refuse", CommandNamespace: ns})
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("expected CAPACITY_EXCEEDED under memory pressure, got %+v", herr)
	}

	// Drop memory to 100 MiB -> ws1 opens cleanly.
	fakeMem.Store(100 << 20)
	open1, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1},
		&hostapi.IPCCommandMeta{CommandID: "mem-open-1", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("open ws1 under budget: %+v", herr)
	}

	// Raise memory back to 220 MiB -> re-attach to ws1 still succeeds, new ws2 is refused.
	fakeMem.Store(220 << 20)
	reattach1, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1},
		&hostapi.IPCCommandMeta{CommandID: "mem-reattach-1", CommandNamespace: ns})
	if herr != nil || reattach1.Workspace.WorkspaceID != open1.Workspace.WorkspaceID {
		t.Fatalf("reattach ws1 under memory pressure: view=%+v err=%+v", reattach1, herr)
	}
	_, herr, _ = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws2},
		&hostapi.IPCCommandMeta{CommandID: "mem-open-2-refuse", CommandNamespace: ns})
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("open ws2 under memory pressure: err=%+v, want CAPACITY_EXCEEDED", herr)
	}
}

func TestP3WP1DaemonStreamCapBackpressure(t *testing.T) {
	d, base, cli := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.MaxActiveStreams = 2
	})
	tok := registerAdminClient(t, d, "c1")
	hs, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "c1", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("handshake: %+v", herr)
	}
	wsDir := makeWorkspaceDir(t, base, "ws-stream")
	openView, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandID: "open-stream-ws", CommandNamespace: hs.CommandNamespace})
	if herr != nil {
		t.Fatalf("open ws: %+v", herr)
	}
	sess, herr, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID}, Goal: "stream-cap"},
		&hostapi.IPCCommandMeta{CommandID: "sess-stream", CommandNamespace: hs.CommandNamespace})
	if herr != nil {
		t.Fatalf("create session: %+v", herr)
	}

	openStream := func(ctx context.Context) (*http.Response, *hostapi.Error) {
		pRaw, _ := json.Marshal(hostapi.SubscribeEventsScopedRequest{
			Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID, SessionID: sess.SessionID},
		})
		body, _ := json.Marshal(hostapi.IPCRequest{Params: pRaw})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/stream/"+hostapi.MethodSubscribeEventsScoped, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = ExpectedIPCHost
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)
		streamCli := &http.Client{
			Transport: &http.Transport{
				DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
					var dialer net.Dialer
					return dialer.DialContext(dctx, "unix", d.Endpoint().SocketPath)
				},
				Proxy: nil,
			},
		}
		resp, err := streamCli.Do(req)
		if err != nil {
			t.Fatalf("stream request failed: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			var he hostapi.Error
			_ = json.Unmarshal(raw, &he)
			return nil, &he
		}
		return resp, nil
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	resp1, herr := openStream(ctx1)
	if herr != nil {
		t.Fatalf("stream 1 failed: %+v", herr)
	}
	defer resp1.Body.Close()

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	resp2, herr := openStream(ctx2)
	if herr != nil {
		t.Fatalf("stream 2 failed: %+v", herr)
	}
	defer resp2.Body.Close()

	// 3rd concurrent stream exceeds MaxActiveStreams=2 -> CAPACITY_EXCEEDED.
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	resp3, herr := openStream(ctx3)
	if resp3 != nil {
		_ = resp3.Body.Close()
		t.Fatal("expected 3rd stream to be rejected by MaxActiveStreams cap")
	}
	if herr == nil || herr.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("3rd stream err = %+v, want CAPACITY_EXCEEDED", herr)
	}

	// Close stream 1 and wait briefly for server to release the slot -> stream 4 succeeds.
	cancel1()
	_ = resp1.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		ctx4, cancel4 := context.WithCancel(context.Background())
		resp4, err4 := openStream(ctx4)
		if err4 == nil {
			cancel4()
			_ = resp4.Body.Close()
			break
		}
		cancel4()
		if time.Now().After(deadline) {
			t.Fatalf("stream slot did not free after cancelling stream 1: last err=%+v", err4)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestP3WP1IdleWorkspaceAutoCloseRespectsKeepOpenAndActiveWork(t *testing.T) {
	testIdleWorkspaceAutoClose(t, true)
}

func TestP3WP1IdleSweepPolicy(t *testing.T) {
	testIdleWorkspaceAutoClose(t, false)
}

// The integration case relies only on the real ticker. The policy case parks the
// ticker and drives the same fixture at precise boundaries, including cancellation.
func testIdleWorkspaceAutoClose(t *testing.T, background bool) {
	const timeout = 5 * time.Minute
	var mu sync.Mutex
	curTime := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return curTime
	}
	advance := func(dt time.Duration) {
		mu.Lock()
		curTime = curTime.Add(dt)
		mu.Unlock()
	}

	bp := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	d, base, cli := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.IdleTimeout = timeout
		cfg.IdleSweepInterval = time.Hour
		if background {
			cfg.IdleSweepInterval = 20 * time.Millisecond
		}
		cfg.Clock = nowFn
		cfg.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return bp, nil }
	})
	release := sync.OnceFunc(func() { close(bp.release) })
	t.Cleanup(release)

	tok := registerAdminClient(t, d, "c1")
	hs, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "c1", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("handshake: %+v", herr)
	}
	ns := hs.CommandNamespace

	wsIdle := makeWorkspaceDir(t, base, "ws-idle")
	wsKeep := makeWorkspaceDir(t, base, "ws-keep")
	wsBusy := makeWorkspaceDir(t, base, "ws-busy")

	openIdle, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsIdle}, &hostapi.IPCCommandMeta{CommandID: "open-idle", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("open idle: %+v", herr)
	}
	openKeep, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsKeep, KeepOpen: true}, &hostapi.IPCCommandMeta{CommandID: "open-keep", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("open keep: %+v", herr)
	}
	openBusy, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsBusy}, &hostapi.IPCCommandMeta{CommandID: "open-busy", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("open busy: %+v", herr)
	}

	idleID, keepID, busyID := openIdle.Workspace.WorkspaceID, openKeep.Workspace.WorkspaceID, openBusy.Workspace.WorkspaceID
	wm := d.Workspaces()
	type decision struct {
		id  string
		res runtime.ShutdownResult
		err error
	}
	// Buffered so the sweep can finish in either candidate order, even when
	// driven synchronously. Never block shutdown on a failed assertion.
	observed := make(chan decision, 3)
	wm.mu.Lock()
	eng, sup := wm.byID[busyID].engine, wm.byID[busyID].supervisor
	wm.observeIdleShutdown = func(id string, res runtime.ShutdownResult, err error) {
		select {
		case observed <- decision{id, res, err}:
		default:
			t.Errorf("unexpected extra idle decision for %s: %s, %v", id, res.State, err)
		}
	}
	wm.mu.Unlock()

	// Start a real blocking run in wsBusy.
	sess, herr, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: openBusy.Workspace.WorkspaceID}, Goal: "busy"},
		&hostapi.IPCCommandMeta{CommandID: "sess-busy", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("create busy session: %+v", herr)
	}
	_, herr, _ = callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			CommandNamespace: ns,
			CommandID:        "run-busy",
			Scope:            hostapi.Scope{WorkspaceID: openBusy.Workspace.WorkspaceID, SessionID: sess.SessionID},
			Input:            "hold",
			Mode:             hostapi.ModeNonInteractive,
			Policy:           hostapi.PolicyReadOnly,
		},
		&hostapi.IPCCommandMeta{CommandID: "run-busy", CommandNamespace: ns})
	if herr != nil {
		t.Fatalf("start busy run: %+v", herr)
	}
	select {
	case <-bp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("blocking run did not start")
	}

	// Release attachments on all three workspaces.
	for i, item := range []hostapi.WorkspaceOpenView{openIdle, openKeep, openBusy} {
		_, herr, _ = callDaemonRPC[hostapi.WorkspaceReleaseResult](t, cli, tok, hostapi.MethodWorkspaceRelease,
			hostapi.WorkspaceReleaseRequest{
				Scope:        hostapi.Scope{WorkspaceID: item.Workspace.WorkspaceID},
				AttachmentID: item.AttachmentID,
			},
			&hostapi.IPCCommandMeta{CommandID: fmt.Sprintf("rel-%d", i), CommandNamespace: ns})
		if herr != nil {
			t.Fatalf("release %d: %+v", i, herr)
		}
	}

	requireWaiting := func(id string, since time.Time) {
		t.Helper()
		wm.mu.Lock()
		defer wm.mu.Unlock()
		e := wm.byID[id]
		if e == nil || e.state != hostapi.WorkspaceStateReady || len(e.attachments) != 0 ||
			e.idleChecking || e.idleClosing || e.keepOpen != (id == keepID) || !e.idleSince.Equal(since) {
			t.Fatalf("workspace %s: want ready, unattached, idle since %v (keepOpen=%v)", id, since, id == keepID)
		}
	}
	requireList := func(wantBusy bool) {
		t.Helper()
		list, err, _ := callDaemonRPC[hostapi.WorkspaceListView](t, cli, tok, hostapi.MethodWorkspaceList, hostapi.WorkspaceListRequest{}, nil)
		if err != nil {
			t.Fatalf("workspace.list: %+v", err)
		}
		present := map[string]bool{}
		for _, w := range list.Workspaces {
			present[w.Workspace.WorkspaceID] = true
		}
		if present[idleID] || !present[keepID] || present[busyID] != wantBusy {
			t.Fatalf("workspace.list: idle=%v keep=%v busy=%v, want false true %v", present[idleID], present[keepID], present[busyID], wantBusy)
		}
		t.Logf("workspace.list: idle=false keep=true busy=%v", wantBusy)
	}
	// Each callback follows the manager's decision and unlock. In particular,
	// disappearance of ws-idle does not mean ws-busy has left Stopping.
	awaitDecisions := func(want map[string]string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for len(want) > 0 {
			select {
			case got := <-observed:
				state, ok := want[got.id]
				if !ok || got.err != nil || got.res.State != state ||
					(state == runtime.ShutdownConfirmationRequired && !slices.Contains(got.res.Inventory.SessionIDs, sess.SessionID)) {
					t.Fatalf("sweep ShutdownIdle(%s): state=%q err=%v sessions=%v; want %v (held session %s)", got.id,
						got.res.State, got.err, got.res.Inventory.SessionIDs, want, sess.SessionID)
				}
				t.Logf("sweep ShutdownIdle(%s): state=%q err=%v sessions=%v", got.id, got.res.State, got.err, got.res.Inventory.SessionIDs)
				delete(want, got.id)
			case <-deadline:
				t.Fatalf("missing sweep ShutdownIdle decisions: %v", want)
			}
		}
	}

	t0 := nowFn()
	for _, id := range []string{idleID, keepID, busyID} {
		requireWaiting(id, t0)
	}
	var closed int
	if !background {
		advance(timeout - time.Second)
		if n := wm.SweepIdle(context.Background()); n != 0 || len(observed) != 0 {
			t.Fatalf("sweep before timeout: closed=%d decisions=%d", n, len(observed))
		}
		advance(time.Second)
		done, cancel := context.WithCancel(context.Background())
		cancel()
		if n := wm.SweepIdle(done); n != 0 || len(observed) != 0 {
			t.Fatalf("sweep under done context: closed=%d decisions=%d", n, len(observed))
		}
		for _, id := range []string{idleID, keepID, busyID} {
			requireWaiting(id, t0)
		}
		closed = wm.SweepIdle(context.Background())
	} else {
		advance(timeout)
	}
	awaitDecisions(map[string]string{idleID: runtime.ShutdownClosed, busyID: runtime.ShutdownConfirmationRequired})
	if !background && closed != 1 {
		t.Fatalf("expiring sweep closed %d, want 1", closed)
	}
	requireWaiting(busyID, nowFn())
	requireWaiting(keepID, t0)
	requireList(true)
	if !sup.Active(sess.SessionID) || !slices.Contains(eng.ResourceInventory(context.Background()).ActiveRunSessions, sess.SessionID) {
		t.Fatal("busy run lost ownership before provider release")
	}
	if stats := wm.BudgetStats(); stats.IdleClosedCount != 1 || stats.ActiveWorkspaces != 2 {
		t.Fatalf("after active refusal: %+v", stats)
	}

	// Keep the clock frozen until the Engine and Supervisor have both
	// relinquished ownership. A durable terminal status can precede either.
	release()
	drain, cancelDrain := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelDrain()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		inv := eng.ResourceInventory(drain)
		active := sup.Active(sess.SessionID)
		if !inv.HasActiveExecutionWork() && !active && drain.Err() == nil {
			break
		}
		select {
		case <-drain.Done():
			t.Fatalf("busy run did not drain: inventory=%+v supervisor active=%v", inv, active)
		case <-tick.C:
		}
	}
	rv, rerr, _ := callDaemonRPC[hostapi.RunView](t, cli, tok, hostapi.MethodGetExecution,
		hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: busyID, SessionID: sess.SessionID}}, nil)
	if rerr != nil {
		t.Fatalf("execution.get: %+v", rerr)
	}
	if rv.SessionID != sess.SessionID || rv.ActiveHere || rv.Status != hostapi.SessionCompleted {
		t.Fatalf("execution.get after drain: %+v, want held session completed and inactive", rv)
	}
	t.Logf("drained: no tracked work; execution.get: session=%s activeHere=%v status=%s", rv.SessionID, rv.ActiveHere, rv.Status)

	if !background {
		advance(timeout - time.Second)
		if n := wm.SweepIdle(context.Background()); n != 0 || len(observed) != 0 {
			t.Fatalf("sweep before renewed timeout: closed=%d decisions=%d", n, len(observed))
		}
		requireWaiting(busyID, t0.Add(timeout))
		advance(time.Second)
		if n := wm.SweepIdle(context.Background()); n != 1 {
			t.Fatalf("sweep at renewed timeout closed %d, want 1", n)
		}
	} else {
		advance(timeout)
	}
	awaitDecisions(map[string]string{busyID: runtime.ShutdownClosed})
	requireWaiting(keepID, t0)
	requireList(false)
	if stats := wm.BudgetStats(); stats.IdleClosedCount != 2 || stats.ActiveWorkspaces != 1 {
		t.Fatalf("after busy close: %+v", stats)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Shutdown(ctx); err != nil {
		t.Fatalf("daemon shutdown: %v", err)
	}
	select {
	case <-wm.reaperDone:
	default:
		t.Fatal("idle reaper still running after daemon shutdown")
	}
	if stats := wm.BudgetStats(); stats.IdleClosedCount != 2 || stats.ActiveWorkspaces != 0 || len(observed) != 0 {
		t.Fatalf("after daemon shutdown: stats=%+v extra decisions=%d", stats, len(observed))
	}
	t.Log("daemon shutdown joined idle reaper; two idle closes")
}

func TestP3WP1ForeignOwnerLiveRunObservationAndV13Projection(t *testing.T) {
	d, base, cli := newTestDaemonWithConfig(t, nil)
	tok := registerAdminClient(t, d, "c1")
	hs, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "c1", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("handshake: %+v", herr)
	}
	wsDir := makeWorkspaceDir(t, base, "ws-foreign")
	openView, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandID: "open-foreign", CommandNamespace: hs.CommandNamespace})
	if herr != nil {
		t.Fatalf("open ws: %+v", herr)
	}

	// Open a genuine second Engine + RunSupervisor directly against the same workspace directory
	// (simulating a separate CLI / foreign Core process sharing the same canonical SQLite store).
	bp := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	foreignEng, err := runtime.Open(runtime.Options{
		Workspace:       wsDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return bp, nil },
		DeferScheduler:  true,
	})
	if err != nil {
		t.Fatalf("open foreign engine: %v", err)
	}
	defer foreignEng.Close()
	foreignSup, err := runtime.NewRunSupervisor(foreignEng)
	if err != nil {
		t.Fatalf("new foreign supervisor: %v", err)
	}
	defer foreignSup.Close()

	ctx := context.Background()
	foreignSess, err := foreignEng.NewSession(ctx, runtime.SessionOptions{Goal: "foreign live run"})
	if err != nil {
		t.Fatalf("create foreign session: %v", err)
	}
	if _, err := foreignSup.Start(ctx, foreignSess.ID, runtime.AgentOptions{
		Input:  "hold foreign run",
		Policy: "read-only",
	}); err != nil {
		t.Fatalf("start foreign run: %v", err)
	}
	select {
	case <-bp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("foreign run did not enter provider")
	}
	foreignActive, ok := foreignSup.ActiveRun(foreignSess.ID)
	if !ok || foreignActive.RunID == "" {
		t.Fatalf("foreign active run not visible on foreign supervisor: ok=%v run=%+v", ok, foreignActive)
	}

	// 1. Over Host API 1.4: execution.get reports Status=running, ActiveHere=false, Owner="foreign".
	rv14, herr, _ := callDaemonRPC[hostapi.RunView](t, cli, tok, hostapi.MethodGetExecution,
		hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID, SessionID: foreignSess.ID}}, nil)
	if herr != nil {
		t.Fatalf("1.4 execution.get: %+v", herr)
	}
	if rv14.Status != hostapi.SessionRunning || rv14.ActiveHere || rv14.Owner != hostapi.RunOwnerForeign || rv14.RunID != foreignActive.RunID {
		t.Fatalf("1.4 foreign RunView = %+v, want status=running activeHere=false owner=foreign runId=%s", rv14, foreignActive.RunID)
	}

	// 2. Over Host API 1.4: workspace.activeRuns surfaces the foreign-owned live run truthfully.
	ar14, herr, _ := callDaemonRPC[hostapi.ActiveRunsView](t, cli, tok, hostapi.MethodActiveRuns,
		hostapi.ActiveRunsRequest{Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID}}, nil)
	if herr != nil {
		t.Fatalf("1.4 workspace.activeRuns: %+v", herr)
	}
	foundForeign := false
	for _, r := range ar14.Runs {
		if r.SessionID == foreignSess.ID {
			foundForeign = true
			if r.Owner != hostapi.RunOwnerForeign || r.ActiveHere == nil || *r.ActiveHere {
				t.Fatalf("1.4 foreign ObservedRun = %+v, want owner=foreign activeHere=false", r)
			}
		}
	}
	if !foundForeign {
		t.Fatalf("1.4 workspace.activeRuns did not include foreign live run %s: %+v", foreignSess.ID, ar14.Runs)
	}

	// 3. Over Host API 1.3: v1.4 additive fields (owner, activeHere) MUST NOT leak on the wire!
	rawExec13, herr13, status13 := callDaemonRPCRawVersion(t, cli, tok, "1.3", hostapi.MethodGetExecution,
		hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID, SessionID: foreignSess.ID}}, nil)
	if herr13 != nil || status13 != http.StatusOK {
		t.Fatalf("1.3 execution.get failed: status=%d err=%+v", status13, herr13)
	}
	if bytes.Contains(rawExec13, []byte(`"owner"`)) {
		t.Fatalf("Host API 1.3 execution.get leaked v1.4 owner field: %s", rawExec13)
	}
	rawAR13, herrAR13, statusAR13 := callDaemonRPCRawVersion(t, cli, tok, "1.3", hostapi.MethodActiveRuns,
		hostapi.ActiveRunsRequest{Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID}}, nil)
	if herrAR13 != nil || statusAR13 != http.StatusOK {
		t.Fatalf("1.3 workspace.activeRuns failed: status=%d err=%+v", statusAR13, herrAR13)
	}
	if bytes.Contains(rawAR13, []byte(`"owner"`)) || bytes.Contains(rawAR13, []byte(`"activeHere"`)) {
		t.Fatalf("Host API 1.3 workspace.activeRuns leaked v1.4 fields: %s", rawAR13)
	}

	// 4. Stale/crashed unheld running row in SQLite reports Owner="unknown" (never falsely idle).
	staleSess, err := foreignEng.NewSession(ctx, runtime.SessionOptions{Goal: "stale crashed run"})
	if err != nil {
		t.Fatalf("create stale session: %v", err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(foreignEng.StateInfo().Path, "lumencortex.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(`UPDATE sessions SET status = 'running', current_run_id = 'crashed-run-1', run_epoch = 3 WHERE id = ?`, staleSess.ID); err != nil {
		_ = db.Close()
		t.Fatalf("seed stale running row: %v", err)
	}
	_ = db.Close()

	staleRV, herr, _ := callDaemonRPC[hostapi.RunView](t, cli, tok, hostapi.MethodGetExecution,
		hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID, SessionID: staleSess.ID}}, nil)
	if herr != nil {
		t.Fatalf("1.4 stale execution.get: %+v", herr)
	}
	if staleRV.Status != hostapi.SessionRunning || staleRV.ActiveHere || staleRV.Owner != hostapi.RunOwnerUnknown {
		t.Fatalf("stale unheld RunView = %+v, want status=running activeHere=false owner=unknown", staleRV)
	}

	// Release foreign run and confirm convergence to non-running.
	close(bp.release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		rvAfter, rerr, _ := callDaemonRPC[hostapi.RunView](t, cli, tok, hostapi.MethodGetExecution,
			hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: openView.Workspace.WorkspaceID, SessionID: foreignSess.ID}}, nil)
		if rerr != nil {
			t.Fatalf("execution.get after release: %+v", rerr)
		}
		if rvAfter.Status != hostapi.SessionRunning && rvAfter.Owner == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("foreign run did not settle after release: %+v", rvAfter)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestP3WP1MultiWorkspaceStressBudgets(t *testing.T) {
	const maxWS = 3
	d, base, cli := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.MaxWorkspaces = maxWS
		cfg.IdleTimeout = 50 * time.Millisecond
		cfg.IdleSweepInterval = 15 * time.Millisecond
	})
	tok := registerAdminClient(t, d, "c1")
	hs, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "c1", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("handshake: %+v", herr)
	}
	ns := hs.CommandNamespace

	dirs := make([]string, 6)
	for i := range dirs {
		dirs[i] = makeWorkspaceDir(t, base, fmt.Sprintf("stress-%d", i))
	}

	var (
		wg          sync.WaitGroup
		cmdSeq      atomic.Int64
		openOK      atomic.Int64
		capExceeded atomic.Int64
	)
	for w := 0; w < 6; w++ {
		dir := dirs[w]
		wg.Add(1)
		go func(worker int, wsPath string) {
			defer wg.Done()
			for iter := 0; iter < 5; iter++ {
				id := cmdSeq.Add(1)
				view, errOpen, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
					hostapi.WorkspaceOpenRequest{Path: wsPath},
					&hostapi.IPCCommandMeta{CommandID: fmt.Sprintf("stress-open-%d", id), CommandNamespace: ns})
				if stats := d.Workspaces().BudgetStats(); stats.ActiveWorkspaces > maxWS {
					t.Errorf("active workspaces %d exceeded max %d", stats.ActiveWorkspaces, maxWS)
				}
				if errOpen != nil {
					if errOpen.Code == hostapi.CodeCapacityExceeded || errOpen.Code == hostapi.CodeServerDraining {
						capExceeded.Add(1)
						time.Sleep(10 * time.Millisecond)
						continue
					}
					t.Errorf("worker %d unexpected open error: %+v", worker, errOpen)
					return
				}
				openOK.Add(1)
				time.Sleep(5 * time.Millisecond)
				relID := cmdSeq.Add(1)
				_, _, _ = callDaemonRPC[hostapi.WorkspaceReleaseResult](t, cli, tok, hostapi.MethodWorkspaceRelease,
					hostapi.WorkspaceReleaseRequest{
						Scope:        hostapi.Scope{WorkspaceID: view.Workspace.WorkspaceID},
						AttachmentID: view.AttachmentID,
					},
					&hostapi.IPCCommandMeta{CommandID: fmt.Sprintf("stress-rel-%d", relID), CommandNamespace: ns})
			}
		}(w, dir)
	}
	wg.Wait()

	if openOK.Load() == 0 {
		t.Fatal("stress test completed zero successful workspace opens")
	}
	// After all attachments are released, idle reaper should bring active workspaces down to 0.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if d.Workspaces().BudgetStats().ActiveWorkspaces == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("workspaces did not drain to 0 after stress test: %+v", d.Workspaces().BudgetStats())
		}
		time.Sleep(25 * time.Millisecond)
	}
}
