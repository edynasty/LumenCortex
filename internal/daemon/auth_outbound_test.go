//go:build darwin || linux

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

type stubProvider struct{}

func (*stubProvider) Model() string { return "stub" }
func (*stubProvider) Complete(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	return protocol.ProviderResponse{Message: protocol.Message{Content: "ok"}, FinishReason: "stop"}, nil
}

type staticResolver struct {
	mu    sync.RWMutex
	items map[string]struct {
		facade *host.WorkspaceFacade
		path   string
	}
}

func (r *staticResolver) ResolveWorkspace(id string) (*host.WorkspaceFacade, string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.items[id]
	if !ok {
		return nil, "", hostapi.NewError(hostapi.CodeNotFound, "workspace not open")
	}
	return v.facade, v.path, nil
}

type ipcTestHarness struct {
	t        *testing.T
	sockPath string
	stateDir string
	wsDir    string
	facade   *host.WorkspaceFacade
	engine   *runtime.Engine
	sup      *runtime.RunSupervisor
	tracker  *ConnTracker
	clients  *ClientStore
	server   *IPCServer
	httpCli  *http.Client
}

func newIPCTestHarness(t *testing.T, peerVerifier func(net.Conn) (PeerCredentials, error)) *ipcTestHarness {
	t.Helper()
	// Keep Unix socket path short (< 104 bytes on macOS!).
	base, err := os.MkdirTemp("/tmp", "lc-d2-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	home := filepath.Join(base, "h")
	stateDir := filepath.Join(base, "s")
	wsDir := filepath.Join(base, "w")
	for _, d := range []string{filepath.Join(home, "xdg", "lumencortex"), stateDir, wsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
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

	eng, err := runtime.Open(runtime.Options{
		Workspace:       wsDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return &stubProvider{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := runtime.NewRunSupervisor(eng)
	if err != nil {
		_ = eng.Close()
		t.Fatal(err)
	}
	facade, err := host.NewWorkspaceFacade(host.FacadeConfig{
		Engine:         eng,
		Supervisor:     sup,
		ProductVersion: "test-p2",
	})
	if err != nil {
		sup.Close()
		_ = eng.Close()
		t.Fatal(err)
	}

	tracker := NewConnTracker()
	clients, err := OpenClientStore(stateDir, tracker)
	if err != nil {
		_ = facade.Close()
		sup.Close()
		_ = eng.Close()
		t.Fatal(err)
	}

	res := &staticResolver{
		items: map[string]struct {
			facade *host.WorkspaceFacade
			path   string
		}{
			facade.WorkspaceID(): {facade: facade, path: facade.WorkspacePath()},
		},
	}

	srv := NewIPCServer(IPCServerConfig{
		ServerInstanceID:   "srv-test-1",
		ProductVersion:     "test-p2",
		Clients:            clients,
		Tracker:            tracker,
		Workspaces:         res,
		UnaryWriteTimeout:  2 * time.Second,
		StreamWriteTimeout: 2 * time.Second,
		PeerVerifier:       peerVerifier,
		NamespaceForClient: func(clientID, _ string) string {
			ns, err := eng.EnsureActiveHostNamespace(context.Background(), clientID, facade.WorkspaceID())
			if err != nil {
				return ""
			}
			return ns.Namespace
		},
	})

	sockPath := filepath.Join(base, "d.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()

	httpCli := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sockPath)
			},
			Proxy: nil,
		},
		Timeout: 10 * time.Second,
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = ln.Close()
		<-done
		clients.CloseAllGates()
		_ = facade.Close()
		sup.Close()
		_ = eng.Close()
	})

	return &ipcTestHarness{
		t:        t,
		sockPath: sockPath,
		stateDir: stateDir,
		wsDir:    facade.WorkspacePath(),
		facade:   facade,
		engine:   eng,
		sup:      sup,
		tracker:  tracker,
		clients:  clients,
		server:   srv,
		httpCli:  httpCli,
	}
}

func allIPCGrants() []string {
	var out []string
	for _, c := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(c) {
			out = append(out, c)
		}
	}
	return out
}

func (h *ipcTestHarness) doRaw(method, path, hostHdr, token, contentType string, extraHdr map[string]string, body []byte) (*http.Response, []byte) {
	h.t.Helper()
	req, err := http.NewRequest(method, "http://"+ExpectedIPCHost+path, bytes.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Host = hostHdr
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if path != "/host/handshake" {
		req.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)
	}
	for k, v := range extraHdr {
		req.Header.Set(k, v)
	}
	resp, err := h.httpCli.Do(req)
	if err != nil {
		h.t.Fatalf("HTTP %s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return resp, raw
}

func TestClientStorePermissionsPersistenceAndRevocationSurvivesReopen(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	tracker := NewConnTracker()
	store, err := OpenClientStore(stateDir, tracker)
	if err != nil {
		t.Fatal(err)
	}

	// Reject embedded-only capability in IPC grants.
	if _, _, err := store.Register(RegisterOptions{
		PrincipalName:   "bad-grant",
		Grants:          []string{hostapi.CapExecutionCancel},
		WorkspaceScopes: []string{"*"},
	}); err == nil {
		t.Fatal("expected embedded-only capability to be rejected for IPC client")
	}

	// Reject empty workspace scopes.
	if _, _, err := store.Register(RegisterOptions{
		PrincipalName: "no-scope",
		Grants:        []string{hostapi.CapSessionsRead},
	}); err == nil {
		t.Fatal("expected empty workspace scopes to be rejected")
	}

	view, token, err := store.Register(RegisterOptions{
		ClientID:        "desktop-1",
		PrincipalName:   "desktop",
		Grants:          []string{hostapi.CapSessionsRead, hostapi.CapSessionsWrite},
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if token == "" || view.ClientID != "desktop-1" {
		t.Fatalf("unexpected register output: view=%+v tokenEmpty=%v", view, token == "")
	}

	// Verify strict 0700 dir and 0600 file perms, and zero plaintext token leakage on disk.
	dirFI, err := os.Stat(stateDir)
	if err != nil || dirFI.Mode().Perm() != 0o700 {
		t.Fatalf("stateDir mode = %o, want 0700 (err=%v)", dirFI.Mode().Perm(), err)
	}
	filePath := filepath.Join(stateDir, clientsFileName)
	fileFI, err := os.Stat(filePath)
	if err != nil || fileFI.Mode().Perm() != 0o600 {
		t.Fatalf("clients.json mode = %o, want 0600 (err=%v)", fileFI.Mode().Perm(), err)
	}
	diskRaw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskRaw), token) {
		t.Fatal("plaintext bearer token leaked into clients.json")
	}

	// Authenticate succeeds before revocation.
	cli, err := store.Authenticate(token)
	if err != nil || cli.ClientID != "desktop-1" {
		t.Fatalf("Authenticate failed: cli=%+v err=%v", cli, err)
	}
	// Explicit non-nil grants: ungranted capability must be denied (never nil=all).
	if cli.Gate.Permitted(hostapi.CapDaemonAdmin) {
		t.Fatal("ungranted CapDaemonAdmin was permitted")
	}

	// Revoke persists across full ClientStore reopen (crash/restart simulation).
	if err := store.Revoke("desktop-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(token); !errors.Is(err, ErrClientRevoked) {
		t.Fatalf("Authenticate after Revoke: got %v, want ErrClientRevoked", err)
	}

	reopened, err := OpenClientStore(stateDir, NewConnTracker())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Authenticate(token); !errors.Is(err, ErrClientRevoked) {
		t.Fatalf("Authenticate after reopen of revoked client: got %v, want ErrClientRevoked", err)
	}
}

func TestIPCHardeningPeerCredHeadersAllowlistAndScopes(t *testing.T) {
	h := newIPCTestHarness(t, nil) // Real OS LOCAL_PEERCRED / SO_PEERCRED!

	_, tokAll, err := h.clients.Register(RegisterOptions{
		ClientID:        "full-cli",
		PrincipalName:   "owner",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{h.facade.WorkspaceID()},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, tokOtherWS, err := h.clients.Register(RegisterOptions{
		ClientID:        "other-ws-cli",
		PrincipalName:   "other",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"ws_00000000000000000000000000000000"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Handshake over real UDS with OS PeerCred succeeds.
	hsBody, _ := json.Marshal(hostapi.IPCRequest{Params: json.RawMessage(`{"clientName":"test-cli","hostApi":"1.3"}`)})
	resp, raw := h.doRaw(http.MethodPost, "/host/handshake", ExpectedIPCHost, tokAll, "application/json", nil, hsBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("handshake status=%d body=%s", resp.StatusCode, raw)
	}
	var ipcResp hostapi.IPCResponse
	if err := json.Unmarshal(raw, &ipcResp); err != nil {
		t.Fatal(err)
	}
	var hs hostapi.HandshakeResponse
	if err := json.Unmarshal(ipcResp.Result, &hs); err != nil || hs.HostAPI != "1.3" || hs.Transport != hostapi.TransportDaemon {
		t.Fatalf("handshake result: %+v err=%v", hs, err)
	}

	// 2. Non-POST, bad Host, Origin/X-Forwarded-*, bad Content-Type, missing/bad auth, oversized body.
	resp, _ = h.doRaw(http.MethodGet, "/host/handshake", ExpectedIPCHost, tokAll, "application/json", nil, hsBody)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("GET status=%d, want 400", resp.StatusCode)
	}
	resp, _ = h.doRaw(http.MethodPost, "/host/handshake", "evil.example", tokAll, "application/json", nil, hsBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad Host status=%d, want 403", resp.StatusCode)
	}
	for _, hdr := range []string{"Origin", "Referer", "X-Forwarded-For", "X-Forwarded-Host", "Forwarded"} {
		resp, _ = h.doRaw(http.MethodPost, "/host/handshake", ExpectedIPCHost, tokAll, "application/json", map[string]string{hdr: "https://evil.test"}, hsBody)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("forbidden header %s status=%d, want 403", hdr, resp.StatusCode)
		}
	}
	resp, _ = h.doRaw(http.MethodPost, "/host/handshake", ExpectedIPCHost, tokAll, "text/plain", nil, hsBody)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad Content-Type status=%d, want 400", resp.StatusCode)
	}
	resp, _ = h.doRaw(http.MethodPost, "/host/handshake", ExpectedIPCHost, "lcx_tok_wrong", "application/json", nil, hsBody)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token status=%d, want 401", resp.StatusCode)
	}
	oversized := bytes.Repeat([]byte("a"), hostapi.MaxRequestBytes+32)
	resp, raw = h.doRaw(http.MethodPost, "/host/handshake", ExpectedIPCHost, tokAll, "application/json", nil, oversized)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status=%d body=%s, want 413", resp.StatusCode, raw)
	}

	// 3. Unknown JSON field in strict IPCRequest rejected.
	resp, _ = h.doRaw(http.MethodPost, "/host/handshake", ExpectedIPCHost, tokAll, "application/json", nil, []byte(`{"params":{"clientName":"test-cli","hostApi":"1.3"},"extra":true}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field in IPCRequest status=%d, want 400", resp.StatusCode)
	}

	// 4. ALL 7 embedded-only methods MUST return HTTP 501 NOT_SUPPORTED on daemon IPC.
	excluded := 0
	for _, m := range hostapi.EmbeddedOnlyMethods() {
		excluded++
		route := "/host/v1/rpc/" + m.Name
		if m.Kind == hostapi.KindStream {
			route = "/host/v1/stream/" + m.Name
		}
		resp, raw = h.doRaw(http.MethodPost, route, ExpectedIPCHost, tokAll, "application/json", nil, []byte(`{"params":{}}`))
		var he hostapi.Error
		_ = json.Unmarshal(raw, &he)
		if resp.StatusCode != http.StatusNotImplemented || he.Code != hostapi.CodeNotSupported {
			t.Fatalf("embedded-only %s: status=%d code=%q, want 501 NOT_SUPPORTED", m.Name, resp.StatusCode, he.Code)
		}
	}
	if excluded != 7 {
		t.Fatalf("tested %d embedded-only methods, want 7", excluded)
	}

	// 5. IPC mutation without Command metadata is rejected (P2-ENG-01/P2-ENG-02).
	createParams, _ := json.Marshal(hostapi.CreateSessionRequest{
		Scope: hostapi.Scope{WorkspaceID: h.facade.WorkspaceID()},
		Goal:  "ipc-create",
	})
	noCmdBody, _ := json.Marshal(hostapi.IPCRequest{Params: createParams})
	resp, raw = h.doRaw(http.MethodPost, "/host/v1/rpc/"+hostapi.MethodCreateSession, ExpectedIPCHost, tokAll, "application/json", nil, noCmdBody)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("mutation without command meta: status=%d body=%s, want 400", resp.StatusCode, raw)
	}

	// With Command metadata it succeeds!
	withCmdBody, _ := json.Marshal(hostapi.IPCRequest{
		Params:  createParams,
		Command: &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "cmd-create-1"},
	})
	resp, raw = h.doRaw(http.MethodPost, "/host/v1/rpc/"+hostapi.MethodCreateSession, ExpectedIPCHost, tokAll, "application/json", nil, withCmdBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mutation with command meta: status=%d body=%s, want 200", resp.StatusCode, raw)
	}

	// 6. Client lacking workspace scope is denied with 403 PERMISSION_DENIED.
	listBody, _ := json.Marshal(hostapi.IPCRequest{
		Params: json.RawMessage(fmt.Sprintf(`{"scope":{"workspaceId":%q}}`, h.facade.WorkspaceID())),
	})
	resp, raw = h.doRaw(http.MethodPost, "/host/v1/rpc/"+hostapi.MethodListSessions, ExpectedIPCHost, tokOtherWS, "application/json", nil, listBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-workspace client: status=%d body=%s, want 403", resp.StatusCode, raw)
	}
}

func TestPeerCredMismatchClosesConnectionBeforeHTTP(t *testing.T) {
	h := newIPCTestHarness(t, func(net.Conn) (PeerCredentials, error) {
		return PeerCredentials{}, ErrPeerMismatch
	})
	_, tok, err := h.clients.Register(RegisterOptions{
		ClientID:        "denied-peer",
		PrincipalName:   "peer",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/handshake", strings.NewReader(`{"params":{"clientName":"test-cli","hostApi":"1.3"}}`))
	req.Host = ExpectedIPCHost
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	if resp, err := h.httpCli.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected peer-cred rejected connection to fail at transport layer, got HTTP %d", resp.StatusCode)
	}
}

// P2-ENG-03: Revoking or replacing a client's grants severs even a completely stalled UDS stream
// socket in < 1s without blocking GrantGate.mu or starving other clients.
func TestStalledSocketRevocationCompletesUnderOneSecond(t *testing.T) {
	h := newIPCTestHarness(t, nil)

	s, err := h.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "stalled-stream"})
	if err != nil {
		t.Fatal(err)
	}

	_, tokA, err := h.clients.Register(RegisterOptions{
		ClientID:        "stalled-a",
		PrincipalName:   "alice",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{h.facade.WorkspaceID()},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, tokB, err := h.clients.Register(RegisterOptions{
		ClientID:        "healthy-b",
		PrincipalName:   "bob",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{h.facade.WorkspaceID()},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Open a raw Unix socket stream for client A, read the opening header + first item, then STOP
	// reading completely to simulate a stalled slow reader!
	rawConn, err := net.Dial("unix", h.sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawConn.Close()

	streamReqBody, _ := json.Marshal(hostapi.IPCRequest{
		Params: json.RawMessage(fmt.Sprintf(`{"scope":{"workspaceId":%q,"sessionId":%q}}`, h.facade.WorkspaceID(), s.ID)),
	})
	httpReq := fmt.Sprintf("POST /host/v1/stream/%s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nAuthorization: Bearer %s\r\nContent-Length: %d\r\n\r\n%s",
		hostapi.MethodSubscribeEventsScoped, ExpectedIPCHost, tokA, len(streamReqBody), streamReqBody)
	if _, err := rawConn.Write([]byte(httpReq)); err != nil {
		t.Fatal(err)
	}

	reader := bufio.NewReader(rawConn)
	statusLine, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "200") {
		t.Fatalf("stream status line = %q, err=%v", statusLine, err)
	}
	// Consume HTTP headers until blank line.
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}

	// Wait until server registers active stream.
	deadline := time.Now().Add(2 * time.Second)
	for h.tracker.ActiveStreams() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h.tracker.ActiveStreams() < 1 {
		t.Fatal("stream was not tracked as active")
	}

	// Now intentionally DO NOT read from rawConn; revoke client A's grants and measure bounded time!
	t0 := time.Now()
	if _, err := h.clients.SetGrants("stalled-a", []string{hostapi.CapSessionsRead}); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(t0)
	if elapsed >= time.Second {
		t.Fatalf("SetGrants on stalled socket took %v, want < 1s (P2-ENG-03)", elapsed)
	}

	// Verify the stalled socket is genuinely severed (NOT merely read-timed-out!) and that the
	// server drops the active stream cleanly (P2-ENG-03 / M-P2-02 oracle).
	_ = rawConn.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 4096)
	severed := false
	for range 16 {
		if _, err := reader.Read(buf); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				t.Fatalf("stalled stream socket timed out instead of being severed on grant replacement: %v", err)
			}
			severed = true
			break
		}
	}
	if !severed {
		t.Fatal("stalled stream socket remained open after grant replacement")
	}
	drainDeadline := time.Now().Add(time.Second)
	for h.tracker.ActiveStreams() > 0 && time.Now().Before(drainDeadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := h.tracker.ActiveStreams(); got != 0 {
		t.Fatalf("active streams after stalled-socket grant replacement = %d, want 0", got)
	}

	// Client B remains completely healthy and unaffected!
	listBody, _ := json.Marshal(hostapi.IPCRequest{
		Params: json.RawMessage(fmt.Sprintf(`{"scope":{"workspaceId":%q}}`, h.facade.WorkspaceID())),
	})
	resp, raw := h.doRaw(http.MethodPost, "/host/v1/rpc/"+hostapi.MethodListSessions, ExpectedIPCHost, tokB, "application/json", nil, listBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthy client B after A severed: status=%d body=%s", resp.StatusCode, raw)
	}
}

// P2-ENG-03 / HP1C-ACC-F02 IPC Stress: concurrent UDS RPCs, grant replacements, and revocation across
// two clients sharing one WorkspaceFacade must never deadlock or trigger race conditions.
func TestIPCConcurrentGrantChangesAndRPCStress(t *testing.T) {
	h := newIPCTestHarness(t, nil)
	_, tokA, err := h.clients.Register(RegisterOptions{
		ClientID:        "stress-a",
		PrincipalName:   "stress-a",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{h.facade.WorkspaceID()},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, tokB, err := h.clients.Register(RegisterOptions{
		ClientID:        "stress-b",
		PrincipalName:   "stress-b",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{h.facade.WorkspaceID()},
	})
	if err != nil {
		t.Fatal(err)
	}

	listBody, _ := json.Marshal(hostapi.IPCRequest{
		Params: json.RawMessage(fmt.Sprintf(`{"scope":{"workspaceId":%q}}`, h.facade.WorkspaceID())),
	})

	done := make(chan struct{})
	var wg sync.WaitGroup
	// Client A callers competing with grant churn.
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				req, _ := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/rpc/"+hostapi.MethodListSessions, bytes.NewReader(listBody))
				req.Host = ExpectedIPCHost
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+tokA)
				if resp, err := h.httpCli.Do(req); err == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
			}
		}()
	}
	// Grant churner on client A.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 10 {
			if i%2 == 0 {
				_, _ = h.clients.SetGrants("stress-a", []string{hostapi.CapSessionsRead})
			} else {
				_, _ = h.clients.SetGrants("stress-a", []string{})
			}
		}
	}()
	// Client B must succeed on every single call despite A's churn.
	var bErrMu sync.Mutex
	var bErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 15 {
			req, _ := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/rpc/"+hostapi.MethodListSessions, bytes.NewReader(listBody))
			req.Host = ExpectedIPCHost
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+tokB)
			resp, err := h.httpCli.Do(req)
			if err != nil {
				bErrMu.Lock()
				bErr = err
				bErrMu.Unlock()
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				bErrMu.Lock()
				bErr = fmt.Errorf("client B got HTTP %d", resp.StatusCode)
				bErrMu.Unlock()
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("IPC grant-churn stress deadlocked")
	}
	if bErr != nil {
		t.Fatalf("healthy client B failed during client A grant churn: %v", bErr)
	}
}
