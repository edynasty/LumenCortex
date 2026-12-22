//go:build darwin || linux

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

// TestFIHelperDaemonProcess is the real OS child-process entrypoint used by FI-P2-01..10.
// It is a no-op unless LCX_FI_DAEMON_HELPER=1 is set.
func TestFIHelperDaemonProcess(t *testing.T) {
	if os.Getenv("LCX_FI_DAEMON_HELPER") != "1" {
		return
	}
	rtDir := os.Getenv("LCX_FI_RUNTIME_DIR")
	stDir := os.Getenv("LCX_FI_STATE_DIR")
	profile := os.Getenv("LCX_FI_PROFILE")
	delayMS, _ := strconv.Atoi(os.Getenv("LCX_FI_PROVIDER_DELAY_MS"))
	markerFile := os.Getenv("LCX_FI_PROVIDER_STARTED_FILE")
	controlFile := os.Getenv("LCX_FI_REVOKE_TRIGGER_FILE")

	var startOnce sync.Once
	prov := &fiHelperProvider{
		delay: time.Duration(delayMS) * time.Millisecond,
		onStart: func() {
			startOnce.Do(func() {
				if markerFile != "" {
					_ = os.WriteFile(markerFile, []byte("started\n"), 0o600)
				}
			})
		},
	}

	d, err := Start(Config{
		Profile:        profile,
		RuntimeDir:     rtDir,
		StateDir:       stDir,
		ProductVersion: "fi-helper",
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return prov, nil
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "FI_START_ERR:%v\n", err)
		os.Exit(2)
	}

	// If requested, watch controlFile for "<clientID>" to trigger in-process Revoke() for FI-P2-05.
	if controlFile != "" {
		go func() {
			for {
				select {
				case <-d.Done():
					return
				case <-time.After(15 * time.Millisecond):
				}
				raw, err := os.ReadFile(controlFile)
				if err != nil {
					continue
				}
				cid := strings.TrimSpace(string(raw))
				if cid == "" {
					continue
				}
				_ = os.Remove(controlFile)
				t0 := time.Now()
				_ = d.Clients().Revoke(cid)
				elapsedMS := time.Since(t0).Milliseconds()
				_ = os.WriteFile(controlFile+".done", []byte(fmt.Sprintf("%d\n", elapsedMS)), 0o600)
			}
		}()
	}

	// The parent may send SIGTERM as soon as it reads FI_READY.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	ready := map[string]any{
		"pid":              os.Getpid(),
		"socketPath":       d.Endpoint().SocketPath,
		"serverInstanceId": d.Endpoint().ServerInstanceID,
	}
	b, _ := json.Marshal(ready)
	fmt.Printf("FI_READY:%s\n", string(b))

	select {
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = d.Shutdown(ctx)
		cancel()
	case <-d.Done():
	}
	os.Exit(0)
}

type fiHelperProvider struct {
	delay   time.Duration
	onStart func()
}

func (*fiHelperProvider) Model() string { return "fi-helper" }
func (p *fiHelperProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if p.onStart != nil {
		p.onStart()
	}
	if p.delay > 0 {
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		}
	}
	return protocol.ProviderResponse{
		Message:      protocol.Message{Role: "assistant", Content: "fi-helper-ok"},
		FinishReason: "stop",
	}, nil
}

type fiDaemonProc struct {
	cmd              *exec.Cmd
	pid              int
	socketPath       string
	serverInstanceID string
	stderr           *bytes.Buffer
	done             chan error
}

func spawnFIDaemon(t *testing.T, base, rtDir, stDir string, extraEnv ...string) *fiDaemonProc {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestFIHelperDaemonProcess$", "-test.v")
	home := filepath.Join(base, "home")
	xdg := filepath.Join(home, "xdg")
	xdgState := filepath.Join(home, "xdg-state")
	_ = os.MkdirAll(filepath.Join(xdg, "lumencortex"), 0o700)
	_ = os.MkdirAll(xdgState, 0o700)

	// Filter ambient LCX_* env vars so helper uses isolated test config.
	env := make([]string, 0, len(os.Environ())+12)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "LCX_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"HOME="+home,
		"XDG_CONFIG_HOME="+xdg,
		"XDG_STATE_HOME="+xdgState,
		"LCX_FI_DAEMON_HELPER=1",
		"LCX_FI_PROFILE=fi-p2",
		"LCX_FI_RUNTIME_DIR="+rtDir,
		"LCX_FI_STATE_DIR="+stDir,
	)
	env = append(env, extraEnv...)
	cmd.Env = env

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start FI helper daemon: %v", err)
	}

	done := make(chan error, 1)
	readyCh := make(chan map[string]any, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Text()
			if rest, ok := strings.CutPrefix(line, "FI_READY:"); ok {
				var m map[string]any
				if json.Unmarshal([]byte(rest), &m) == nil {
					readyCh <- m
				}
			}
		}
		done <- cmd.Wait()
	}()

	proc := &fiDaemonProc{cmd: cmd, pid: cmd.Process.Pid, stderr: &stderr, done: done}
	t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		_ = cmd.Process.Signal(syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})

	select {
	case m := <-readyCh:
		proc.socketPath, _ = m["socketPath"].(string)
		proc.serverInstanceID, _ = m["serverInstanceId"].(string)
		return proc
	case err := <-done:
		t.Fatalf("FI helper daemon exited before ready: err=%v stderr=%s", err, stderr.String())
		return nil
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Signal(syscall.SIGKILL)
		t.Fatalf("FI helper daemon timed out waiting for ready; stderr=%s", stderr.String())
		return nil
	}
}

func (p *fiDaemonProc) killSIGKILL(t *testing.T) {
	t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatalf("SIGKILL pid %d: %v", p.pid, err)
	}
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatalf("pid %d did not exit after SIGKILL", p.pid)
	}
}

func (p *fiDaemonProc) stopSIGTERM(t *testing.T) {
	t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("SIGTERM pid %d: %v", p.pid, err)
	}
	select {
	case err := <-p.done:
		if err != nil {
			t.Fatalf("pid %d exited with error after SIGTERM: %v stderr=%s", p.pid, err, p.stderr.String())
		}
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Signal(syscall.SIGKILL)
		t.Fatalf("pid %d did not exit after SIGTERM", p.pid)
	}
}

func setupFIEnv(t *testing.T) (base, rtDir, stDir, wsDir string) {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "lc-fi-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	rtDir = filepath.Join(base, "run")
	stDir = filepath.Join(base, "state")
	wsDir = filepath.Join(base, "ws")
	home := filepath.Join(base, "home")
	xdg := filepath.Join(home, "xdg")
	xdgState := filepath.Join(home, "xdg-state")
	for _, d := range []string{rtDir, stDir, wsDir, filepath.Join(xdg, "lumencortex"), xdgState} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfgBody := `{"model":"test/m0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0"}}}}}`
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_STATE_HOME", xdgState)
	return base, rtDir, stDir, wsDir
}

func registerFIClient(t *testing.T, stDir, name string) (clientID, token string) {
	t.Helper()
	store, err := OpenClientStore(stDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec, tok, err := store.Register(RegisterOptions{
		PrincipalName:   name,
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
		IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return rec.ClientID, tok
}

// FI-P2-01: Stale socket recovery after SIGKILL + fail-closed refusal on non-socket file.
func TestFI_P2_01_StaleSocketRecoveryAndSafeRefusal(t *testing.T) {
	base, rtDir, stDir, _ := setupFIEnv(t)
	_, tok := registerFIClient(t, stDir, "fi-01")

	p1 := spawnFIDaemon(t, base, rtDir, stDir)
	sockPath := p1.socketPath
	p1.killSIGKILL(t)

	// Stale socket artifact left behind by SIGKILLed process.
	if _, err := os.Lstat(sockPath); err != nil {
		t.Fatalf("expected stale socket after SIGKILL: %v", err)
	}

	// Daemon #2 recovers cleanly by unlinking our own stale socket under the exclusive lock.
	p2 := spawnFIDaemon(t, base, rtDir, stDir)
	cli := newDurableUnixClient(p2.socketPath)
	health, he, _ := callDaemonRPC[hostapi.DaemonHealthView](t, cli, tok, hostapi.MethodDaemonHealth,
		hostapi.DaemonHealthRequest{}, nil)
	if he != nil || health.State != hostapi.DaemonStateReady || health.ServerInstanceID != p2.serverInstanceID {
		t.Fatalf("health after stale socket recovery = %+v err=%v", health, he)
	}
	p2.stopSIGTERM(t)

	// Plant a regular file at daemon.sock: AcquireInstance MUST refuse to unlink non-socket files!
	if err := os.WriteFile(sockPath, []byte("not-a-socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths, err := ResolveProfilePaths("fi-p2", rtDir, stDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireInstance(paths); err == nil {
		t.Fatal("AcquireInstance unlinked a regular file instead of failing closed!")
	}
	if _, err := os.Stat(sockPath); err != nil {
		t.Fatalf("regular file at socketPath was unexpectedly removed: %v", err)
	}
}

// FI-P2-02: Live single-instance lock contention refuses second daemon without harming the first.
func TestFI_P2_02_LiveSingleInstanceLockContention(t *testing.T) {
	base, rtDir, stDir, _ := setupFIEnv(t)
	_, tok := registerFIClient(t, stDir, "fi-02")

	p1 := spawnFIDaemon(t, base, rtDir, stDir)
	defer p1.stopSIGTERM(t)

	// Attempt to start second real process on the exact same runtimeDir.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd2 := exec.Command(exe, "-test.run=^TestFIHelperDaemonProcess$")
	cmd2.Env = append(os.Environ(),
		"LCX_FI_DAEMON_HELPER=1",
		"LCX_FI_PROFILE=fi-p2",
		"LCX_FI_RUNTIME_DIR="+rtDir,
		"LCX_FI_STATE_DIR="+stDir,
	)
	out2, err2 := cmd2.CombinedOutput()
	if err2 == nil {
		t.Fatalf("second daemon unexpectedly succeeded while first was live: %s", string(out2))
	}
	if !strings.Contains(string(out2), ErrDaemonAlreadyRunning.Error()) {
		t.Fatalf("second daemon stderr = %q, want %q", string(out2), ErrDaemonAlreadyRunning.Error())
	}

	// First daemon remains completely healthy and serves requests with its original ServerInstanceID.
	cli := newDurableUnixClient(p1.socketPath)
	health, he, _ := callDaemonRPC[hostapi.DaemonHealthView](t, cli, tok, hostapi.MethodDaemonHealth,
		hostapi.DaemonHealthRequest{}, nil)
	if he != nil || health.ServerInstanceID != p1.serverInstanceID {
		t.Fatalf("first daemon health after contention = %+v err=%v", health, he)
	}
}

// FI-P2-03: Daemon SIGKILL mid-active-run + surviving reserved receipt reconcile cleanly on restart.
func TestFI_P2_03_SIGKILLMidRunAndReservedReconcileOnRestart(t *testing.T) {
	base, rtDir, stDir, wsDir := setupFIEnv(t)
	clientID, tok := registerFIClient(t, stDir, "fi-03")
	marker := filepath.Join(base, "provider-started")

	// Start daemon #1 with a slow provider (30s) so we can SIGKILL mid-execution!
	p1 := spawnFIDaemon(t, base, rtDir, stDir,
		"LCX_FI_PROVIDER_DELAY_MS=30000",
		"LCX_FI_PROVIDER_STARTED_FILE="+marker,
	)
	cli1 := newDurableUnixClient(p1.socketPath)
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli1, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "fi-03", HostAPI: "1.3"}, nil)
	if he != nil {
		t.Fatalf("handshake: %v", he)
	}
	ns := hs.CommandNamespace
	cmd := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
	}

	openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli1, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, cmd("open-1"))
	if he != nil {
		t.Fatalf("workspace.open: %v", he)
	}
	wsID := openV.Workspace.WorkspaceID
	sessV, he, _ := callDaemonRPC[hostapi.SessionView](t, cli1, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "fi-03 crash"},
		cmd("sess-1"))
	if he != nil {
		t.Fatalf("session.create: %v", he)
	}

	startRec, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli1, tok, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			CommandNamespace: ns,
			CommandID:        "start-crash-1",
			Scope:            hostapi.Scope{WorkspaceID: wsID, SessionID: sessV.SessionID},
			Input:            "run until crash",
			Mode:             hostapi.ModeNonInteractive,
			Policy:           hostapi.PolicyReadOnly,
		}, cmd("start-crash-1"))
	if he != nil || startRec.RunID == "" {
		t.Fatalf("startIntent: %+v err=%v", startRec, he)
	}

	// Wait until the slow provider actually started inside daemon #1.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("provider never started before SIGKILL")
	}

	// SIGKILL daemon #1 mid-run!
	p1.killSIGKILL(t)

	// Simulate an orphaned pre-effect 'reserved' receipt in workspace SQLite surviving SIGKILL.
	wsCanon, err := runtime.CanonicalWorkspacePath(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	stPath := filepath.Join(base, "home", "xdg-state", "lumencortex", "workspaces")
	var dbFile string
	_ = filepath.Walk(stPath, func(p string, info os.FileInfo, err error) error {
		if err == nil && info != nil && info.Name() == "lumencortex.db" {
			dbFile = p
		}
		return nil
	})
	if dbFile == "" {
		t.Fatalf("could not locate workspace lumencortex.db under %s (ws=%s)", stPath, wsCanon)
	}
	rawDB, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(dbFile)+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	_, err = rawDB.Exec(`INSERT INTO host_command_receipts(
		namespace, command_id, principal_id, workspace_id, method, intent_digest,
		phase, session_id, run_id, run_epoch, outcome, result_json, error_json, disposition, created_at, updated_at)
		VALUES(?, 'cmd-orphan-reserved', ?, ?, 'session.delete', 'sha256:orphan', 'reserved', ?, NULL, 0, NULL, NULL, NULL, '', '2026-12-02T00:00:00Z', '2026-12-02T00:00:00Z')`,
		ns, clientID, wsID, sessV.SessionID)
	_ = rawDB.Close()
	if err != nil {
		t.Fatalf("seed orphaned reserved receipt: %v", err)
	}

	// Start daemon #2 and re-open workspace: startup reconciliation MUST settle BOTH receipts!
	p2 := spawnFIDaemon(t, base, rtDir, stDir)
	defer p2.stopSIGTERM(t)
	cli2 := newDurableUnixClient(p2.socketPath)

	if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, cmd("open-2")); he != nil {
		t.Fatalf("workspace.open on d2: %v", he)
	}

	// 1) Admitted run interrupted by SIGKILL reconciled durably to settled!
	reconciledRun, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli2, tok, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: ns, CommandID: "start-crash-1"}, nil)
	if he != nil || reconciledRun.Phase != hostapi.PhaseSettled || reconciledRun.RunID != startRec.RunID {
		t.Fatalf("reconciled run receipt after SIGKILL = %+v err=%v", reconciledRun, he)
	}

	// 2) Orphaned 'reserved' receipt reconciled durably to settled + outcome_unknown (replay fenced!).
	reconciledOrphan, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli2, tok, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: ns, CommandID: "cmd-orphan-reserved"}, nil)
	if he != nil || reconciledOrphan.Phase != hostapi.PhaseSettled || reconciledOrphan.DispositionRef != session.HostDispositionOutcomeUnknown {
		t.Fatalf("reconciled orphan receipt = %+v err=%v", reconciledOrphan, he)
	}
}

// FI-P2-04: Client disconnect mid-mutation does NOT auto-retry with a new commandId; reconciling
// with the original commandId preserves single execution.
func TestFI_P2_04_ClientDisconnectMidMutationNoDuplicateRetry(t *testing.T) {
	base, rtDir, stDir, wsDir := setupFIEnv(t)
	_, tok := registerFIClient(t, stDir, "fi-04")
	p := spawnFIDaemon(t, base, rtDir, stDir)
	defer p.stopSIGTERM(t)

	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{
		SocketPath: p.socketPath,
		Token:      tok,
	})
	if err != nil {
		t.Fatalf("NewIPCTransport: %v", err)
	}
	defer tr.Close()

	rawHS, err := tr.Call(context.Background(), hostapi.MethodHandshake, mustMarshalJSON(t, hostapi.HandshakeRequest{ClientName: "fi-04-ipc", HostAPI: "1.3"}))
	if err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	var hs hostapi.HandshakeResponse
	_ = json.Unmarshal(rawHS, &hs)
	openCtx := hostclient.WithCommand(context.Background(), hostapi.IPCCommandMeta{
		CommandNamespace: hs.CommandNamespace, CommandID: "open-fi04",
	})
	rawOpen, err := tr.Call(openCtx, hostapi.MethodWorkspaceOpen, mustMarshalJSON(t, hostapi.WorkspaceOpenRequest{Path: wsDir}))
	if err != nil {
		t.Fatalf("WorkspaceOpen: %v", err)
	}
	var openV hostapi.WorkspaceOpenView
	_ = json.Unmarshal(rawOpen, &openV)
	wsID := openV.Workspace.WorkspaceID
	wsScope := hostapi.Scope{WorkspaceID: wsID}

	// Abort a mutation with an already-cancelled context: hostclient MUST NOT retry or emit a second commandId.
	cctx, cancel := context.WithCancel(hostclient.WithCommand(context.Background(), hostapi.IPCCommandMeta{
		CommandNamespace: hs.CommandNamespace, CommandID: "fi04-cancelled-cmd",
	}))
	cancel()
	_, err = tr.Call(cctx, hostapi.MethodCreateSession, mustMarshalJSON(t, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "aborted-call"}))
	if err == nil {
		t.Fatal("expected error for cancelled CreateSession")
	}
	code := hostapi.CodeOf(err)
	if code != hostapi.CodeCancelled && code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("cancelled mutation error = %v (code=%s), want CANCELLED or OUTCOME_UNKNOWN", err, code)
	}

	// Explicitly call CreateSession twice with the same commandId: durable dedup returns the exact same sessionId!
	dedupCtx := hostclient.WithCommand(context.Background(), hostapi.IPCCommandMeta{
		CommandNamespace: hs.CommandNamespace, CommandID: "fi04-dedup-cmd",
	})
	rawS1, err := tr.Call(dedupCtx, hostapi.MethodCreateSession, mustMarshalJSON(t, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "single-effect"}))
	if err != nil {
		t.Fatalf("first CreateSession: %v", err)
	}
	var s1 hostapi.SessionView
	_ = json.Unmarshal(rawS1, &s1)
	rawS2, err := tr.Call(dedupCtx, hostapi.MethodCreateSession, mustMarshalJSON(t, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "single-effect"}))
	if err != nil {
		t.Fatalf("replay CreateSession: %v", err)
	}
	var s2 hostapi.SessionView
	_ = json.Unmarshal(rawS2, &s2)
	if s1.SessionID == "" || s1.SessionID != s2.SessionID {
		t.Fatalf("replayed CreateSession created duplicate: s1=%q s2=%q (ns=%s)", s1.SessionID, s2.SessionID, hs.CommandNamespace)
	}
}

// FI-P2-05: Stalled-socket revocation completes in < 1s and severs live connections (P2-ENG-03).
func TestFI_P2_05_StalledSocketRevocationUnderOneSecond(t *testing.T) {
	base, rtDir, stDir, wsDir := setupFIEnv(t)
	clientID, tok := registerFIClient(t, stDir, "fi-05-stalled")
	ctrlFile := filepath.Join(base, "revoke-trigger")

	p := spawnFIDaemon(t, base, rtDir, stDir, "LCX_FI_REVOKE_TRIGGER_FILE="+ctrlFile)
	defer p.stopSIGTERM(t)

	cli := newDurableUnixClient(p.socketPath)
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "fi-05", HostAPI: "1.3"}, nil)
	if he != nil {
		t.Fatalf("handshake: %v", he)
	}
	openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "open-fi05"})
	if he != nil {
		t.Fatalf("open: %v", he)
	}
	sessV, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: openV.Workspace.WorkspaceID}, Goal: "fi-05 stream"},
		&hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "sess-fi05"})
	if he != nil {
		t.Fatalf("session.create: %v", he)
	}

	// Open a live scoped NDJSON stream and STOP reading from it (stalled socket!).
	streamBody := mustMarshalJSON(t, hostapi.IPCRequest{
		Params: mustMarshalJSON(t, hostapi.SubscribeEventsScopedRequest{
			Scope: hostapi.Scope{WorkspaceID: openV.Workspace.WorkspaceID, SessionID: sessV.SessionID},
		}),
	})
	req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/stream/"+hostapi.MethodSubscribeEventsScoped, bytes.NewReader(streamBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = ExpectedIPCHost
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)

	streamCli := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", p.socketPath)
			},
		},
	}
	resp, err := streamCli.Do(req)
	if err != nil {
		t.Fatalf("open stalled SSE stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
	}

	// Trigger live revocation inside the helper daemon while the stream socket is stalled!
	if err := os.WriteFile(ctrlFile, []byte(clientID+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	donePath := ctrlFile + ".done"
	deadline := time.Now().Add(3 * time.Second)
	var revokeMS int64 = -1
	for time.Now().Before(deadline) {
		raw, rerr := os.ReadFile(donePath)
		if rerr == nil {
			revokeMS, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if revokeMS < 0 || revokeMS >= 1000 {
		t.Fatalf("stalled-socket Revoke elapsed = %d ms, want < 1000 ms", revokeMS)
	}

	// Verify stalled stream terminates promptly and subsequent RPC fails NOT_AUTHENTICATED.
	readDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, resp.Body)
		readDone <- err
	}()
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
		t.Fatal("stalled SSE stream did not close after revocation")
	}

	_, authErr, _ := callDaemonRPC[hostapi.DaemonHealthView](t, cli, tok, hostapi.MethodDaemonHealth,
		hostapi.DaemonHealthRequest{}, nil)
	if authErr == nil || authErr.Code != hostapi.CodeNotAuthenticated {
		t.Fatalf("post-revoke RPC: got %v, want NOT_AUTHENTICATED", authErr)
	}
}

// FI-P2-06: Multi-workspace fault isolation — one schema-too-new workspace does not break a healthy workspace.
func TestFI_P2_06_MultiWorkspaceFaultIsolation(t *testing.T) {
	base, rtDir, stDir, wsGood := setupFIEnv(t)
	_, tok := registerFIClient(t, stDir, "fi-06")

	// Create wsBad and pre-seed its external SQLite DB with schema_version=999 (SCHEMA_TOO_NEW).
	wsBad := filepath.Join(base, "ws-bad")
	if err := os.MkdirAll(wsBad, 0o700); err != nil {
		t.Fatal(err)
	}
	engBad, err := runtime.Open(runtime.Options{Workspace: wsBad})
	if err != nil {
		t.Fatal(err)
	}
	badDBPath := filepath.Join(engBad.StateInfo().Path, "lumencortex.db")
	_ = engBad.Close()
	rawDB, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(badDBPath)+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`PRAGMA user_version = 999`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed future user_version 999: %v", err)
	}
	_ = rawDB.Close()

	p := spawnFIDaemon(t, base, rtDir, stDir)
	defer p.stopSIGTERM(t)
	cli := newDurableUnixClient(p.socketPath)
	hs, _, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "fi-06", HostAPI: "1.3"}, nil)
	cmd := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: id}
	}

	// Open wsGood -> ready.
	goodV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsGood}, cmd("open-good"))
	if he != nil || goodV.State != hostapi.WorkspaceStateReady {
		t.Fatalf("open wsGood = %+v err=%v", goodV, he)
	}

	// Open wsBad -> SCHEMA_TOO_NEW!
	_, badErr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsBad}, cmd("open-bad"))
	if badErr == nil || badErr.Code != hostapi.CodeSchemaTooNew {
		t.Fatalf("open wsBad = %v, want SCHEMA_TOO_NEW", badErr)
	}

	// daemon.health reports degraded while wsGood continues accepting mutations cleanly!
	health, he, _ := callDaemonRPC[hostapi.DaemonHealthView](t, cli, tok, hostapi.MethodDaemonHealth,
		hostapi.DaemonHealthRequest{}, nil)
	if he != nil || health.State != hostapi.DaemonStateDegraded || health.DegradedCount != 1 {
		t.Fatalf("daemon.health with 1 faulted workspace = %+v err=%v", health, he)
	}
	sessGood, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: goodV.Workspace.WorkspaceID}, Goal: "isolated-good"},
		cmd("sess-good"))
	if he != nil || sessGood.SessionID == "" {
		t.Fatalf("wsGood session.create affected by wsBad fault: %+v err=%v", sessGood, he)
	}
}

// FI-P2-07: Irreversible workspace.close releases db.lock so another OS process can open the workspace immediately.
func TestFI_P2_07_WorkspaceCloseReleasesDBLock(t *testing.T) {
	base, rtDir, stDir, wsDir := setupFIEnv(t)
	_, tok := registerFIClient(t, stDir, "fi-07")
	p := spawnFIDaemon(t, base, rtDir, stDir)
	defer p.stopSIGTERM(t)

	cli := newDurableUnixClient(p.socketPath)
	hs, _, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "fi-07", HostAPI: "1.3"}, nil)
	cmd := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: id}
	}

	openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, cmd("open-fi07"))
	if he != nil {
		t.Fatalf("open: %v", he)
	}

	closeRes, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose,
		hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: openV.Workspace.WorkspaceID}, Confirm: true},
		cmd("close-fi07"))
	if he != nil || !closeRes.Closed {
		t.Fatalf("workspace.close = %+v err=%v", closeRes, he)
	}

	// Another OS process (this test process!) MUST now be able to open the workspace and acquire db.lock cleanly!
	eng, err := runtime.Open(runtime.Options{Workspace: wsDir})
	if err != nil {
		t.Fatalf("other OS process failed to open workspace after workspace.close (db.lock leaked?): %v", err)
	}
	_ = eng.Close()
}

// FI-P2-08: Detached daemon started by real `lcx-go daemon ensure` survives parent exit and stops cleanly.
func TestFI_P2_08_DetachedDaemonSurvivesParentExit(t *testing.T) {
	base, rtDir, stDir, _ := setupFIEnv(t)

	binPath := filepath.Join(base, "lcx-go")
	build := exec.Command("go", "build", "-o", binPath, "../../cmd/lcx-go")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build lcx-go: %v\n%s", err, string(out))
	}

	home := filepath.Join(base, "home")
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, "xdg"),
		"XDG_STATE_HOME=" + filepath.Join(home, "xdg-state"),
		"TMPDIR=" + os.TempDir(),
	}

	// Run short-lived parent `lcx-go daemon ensure`: spawns detached daemon and exits 0.
	ensureCmd := exec.Command(binPath, "daemon", "ensure", "--profile", "fi08", "--runtime-dir", rtDir, "--state-dir", stDir)
	ensureCmd.Env = env
	ensureOut, err := ensureCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lcx-go daemon ensure failed: %v\n%s", err, string(ensureOut))
	}
	var ensureRes struct {
		Endpoint struct {
			PID        int    `json:"pid"`
			SocketPath string `json:"socketPath"`
		} `json:"endpoint"`
		Started bool `json:"started"`
	}
	if err := json.Unmarshal(ensureOut, &ensureRes); err != nil || ensureRes.Endpoint.PID <= 0 {
		t.Fatalf("parse ensure output %q: err=%v", string(ensureOut), err)
	}
	daemonPID := ensureRes.Endpoint.PID
	daemonSock := ensureRes.Endpoint.SocketPath
	t.Cleanup(func() {
		if daemonPID > 0 {
			_ = syscall.Kill(daemonPID, syscall.SIGKILL)
		}
	})

	// Parent `ensureCmd` has exited. Detached daemon MUST still be alive and pass `daemon status`!
	if err := syscall.Kill(daemonPID, 0); err != nil {
		t.Fatalf("detached daemon pid %d died when parent ensure exited: %v", daemonPID, err)
	}
	statusCmd := exec.Command(binPath, "daemon", "status", "--profile", "fi08", "--runtime-dir", rtDir, "--state-dir", stDir)
	statusCmd.Env = env
	statusOut, err := statusCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(statusOut), `"running": true`) {
		t.Fatalf("lcx-go daemon status after parent exit: err=%v out=%s", err, string(statusOut))
	}

	// Cleanly stop detached daemon via `lcx-go daemon stop --confirm`!
	stopCmd := exec.Command(binPath, "daemon", "stop", "--profile", "fi08", "--runtime-dir", rtDir, "--state-dir", stDir, "--confirm")
	stopCmd.Env = env
	if stopOut, err := stopCmd.CombinedOutput(); err != nil {
		t.Fatalf("lcx-go daemon stop --confirm failed: %v\n%s", err, string(stopOut))
	}
	// Verify process exited and socket was cleaned up.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(daemonPID, 0); err != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := syscall.Kill(daemonPID, 0); err == nil {
		t.Fatalf("detached daemon pid %d still alive after daemon stop", daemonPID)
	}
	if _, err := os.Stat(daemonSock); !os.IsNotExist(err) {
		t.Fatalf("socket %s was not removed after daemon stop", daemonSock)
	}
}

// FI-P2-09: Real cross-process daemon restart preserves db_incarnation event cursors, while DB
// rebuild invalidates old cursors with CURSOR_EXPIRED (instance_changed).
func TestFI_P2_09_DBIncarnationCursorAcrossRealProcessRestartAndRebuild(t *testing.T) {
	base, rtDir, stDir, wsDir := setupFIEnv(t)
	_, tok := registerFIClient(t, stDir, "fi-09")

	p1 := spawnFIDaemon(t, base, rtDir, stDir)
	cli1 := newDurableUnixClient(p1.socketPath)
	hs, _, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli1, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "fi-09", HostAPI: "1.3"}, nil)
	cmd := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: id}
	}

	open1, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli1, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, cmd("open-1"))
	if he != nil {
		t.Fatal(he)
	}
	wsID := open1.Workspace.WorkspaceID
	sess, he, _ := callDaemonRPC[hostapi.SessionView](t, cli1, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "cursor-proc"}, cmd("sess-1"))
	if he != nil {
		t.Fatal(he)
	}
	sessScope := hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}
	_, he, _ = callDaemonRPC[hostapi.CommandReceipt](t, cli1, tok, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			CommandNamespace: hs.CommandNamespace, CommandID: "start-1",
			Scope: sessScope, Input: "hello", Mode: hostapi.ModeNonInteractive, Policy: hostapi.PolicyReadOnly,
		}, cmd("start-1"))
	if he != nil {
		t.Fatal(he)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r, rerr, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli1, tok, hostapi.MethodCommandReceipt,
			hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: hs.CommandNamespace, CommandID: "start-1"}, nil)
		if rerr == nil && r.Phase == hostapi.PhaseSettled {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	page1, he, _ := callDaemonRPC[hostapi.EventPage](t, cli1, tok, hostapi.MethodEventsHistory,
		hostapi.EventsHistoryRequest{Scope: sessScope, Limit: 50}, nil)
	if he != nil || page1.NextCursor == "" {
		t.Fatalf("events.history before restart: %+v err=%v", page1, he)
	}
	p1.stopSIGTERM(t)

	// Start brand-new OS process p2: same db_incarnation -> cursor continues!
	p2 := spawnFIDaemon(t, base, rtDir, stDir)
	defer p2.stopSIGTERM(t)
	cli2 := newDurableUnixClient(p2.socketPath)
	open2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, cmd("open-2"))
	if he != nil || open2.DBIncarnation != open1.DBIncarnation {
		t.Fatalf("db_incarnation changed across clean process restart: got %q want %q err=%v", open2.DBIncarnation, open1.DBIncarnation, he)
	}
	if _, he, _ := callDaemonRPC[hostapi.EventPage](t, cli2, tok, hostapi.MethodEventsHistory,
		hostapi.EventsHistoryRequest{Scope: sessScope, After: page1.NextCursor, Limit: 50}, nil); he != nil {
		t.Fatalf("cursor failed across clean process restart: %v", he)
	}

	// Close workspace, delete DB, re-open -> new db_incarnation -> CURSOR_EXPIRED (instance_changed)!
	if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli2, tok, hostapi.MethodWorkspaceClose,
		hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Confirm: true}, cmd("close-rebuild")); he != nil {
		t.Fatal(he)
	}
	wsStateRoot := filepath.Join(base, "home", "xdg-state", "lumencortex", "workspaces")
	_ = filepath.Walk(wsStateRoot, func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && strings.HasPrefix(info.Name(), "lumencortex.db") {
			_ = os.Remove(path)
		}
		return nil
	})
	open3, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, cmd("open-3"))
	if he != nil || open3.DBIncarnation == open1.DBIncarnation {
		t.Fatalf("rebuilt DB kept old db_incarnation %q (err=%v)", open3.DBIncarnation, he)
	}
	_, curErr, _ := callDaemonRPC[hostapi.EventPage](t, cli2, tok, hostapi.MethodEventsHistory,
		hostapi.EventsHistoryRequest{Scope: sessScope, After: page1.NextCursor, Limit: 10}, nil)
	if curErr == nil || curErr.Code != hostapi.CodeCursorExpired {
		t.Fatalf("old cursor on rebuilt DB: got %v, want CURSOR_EXPIRED", curErr)
	}
}

// FI-P2-10: Multi-Engine Config, Credentials (zero secret leak), and Plugin Desired State survive real process restart.
func TestFI_P2_10_ConfigCredentialsAndPluginsSurviveProcessRestart(t *testing.T) {
	base, rtDir, stDir, ws1 := setupFIEnv(t)
	ws2 := filepath.Join(base, "ws2")
	if err := os.MkdirAll(ws2, 0o700); err != nil {
		t.Fatal(err)
	}
	_, tok := registerFIClient(t, stDir, "fi-10")

	p1 := spawnFIDaemon(t, base, rtDir, stDir)
	cli1 := newDurableUnixClient(p1.socketPath)
	hs, _, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli1, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "fi-10", HostAPI: "1.3"}, nil)
	cmd := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: id}
	}

	open1, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli1, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1}, cmd("open-w1"))
	if he != nil {
		t.Fatal(he)
	}
	open2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli1, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws2}, cmd("open-w2"))
	if he != nil {
		t.Fatal(he)
	}

	cat1, he, _ := callDaemonRPC[hostapi.PluginCatalogView](t, cli1, tok, hostapi.MethodPlugins,
		hostapi.PluginsRequest{Scope: hostapi.Scope{WorkspaceID: open1.Workspace.WorkspaceID}}, nil)
	if he != nil || len(cat1.Plugins) == 0 {
		t.Fatalf("plugins.list on p1: %+v err=%v", cat1, he)
	}
	builtinPluginID := cat1.Plugins[0].ID

	secret := "FI10_NEVER_LEAK_SECRET_VALUE_777"
	if _, he, _ := callDaemonRPC[hostapi.CredentialsMutationResult](t, cli1, tok, hostapi.MethodCredentialsSet,
		hostapi.CredentialsSetRequest{Name: "FI10_KEY", Value: secret}, cmd("cred-fi10")); he != nil {
		t.Fatalf("credentials.set: %v", he)
	}
	plugRes, he, _ := callDaemonRPC[hostapi.PluginsDesiredUpdateResult](t, cli1, tok, hostapi.MethodPluginsDesiredUpdate,
		hostapi.PluginsDesiredUpdateRequest{PluginID: builtinPluginID, Enabled: false, ExpectedDigest: ""},
		cmd("plug-fi10"))
	if he != nil || len(plugRes.Workspaces) != 2 || plugRes.Enabled {
		t.Fatalf("plugins.desired.update on p1: %+v err=%v", plugRes, he)
	}
	p1.stopSIGTERM(t)

	// Start p2: credentials status, disabled plugin across both reopened workspaces, and receipt replay all hold!
	p2 := spawnFIDaemon(t, base, rtDir, stDir)
	defer p2.stopSIGTERM(t)
	cli2 := newDurableUnixClient(p2.socketPath)

	if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1}, cmd("open-w1-p2")); he != nil {
		t.Fatal(he)
	}
	if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws2}, cmd("open-w2-p2")); he != nil {
		t.Fatal(he)
	}

	credSt, he, _ := callDaemonRPC[hostapi.CredentialsStatusView](t, cli2, tok, hostapi.MethodCredentialsStatus,
		hostapi.CredentialsStatusRequest{}, nil)
	if he != nil || !credSt.StoreAvailable || len(credSt.Credentials) != 1 || credSt.Credentials[0].Name != "FI10_KEY" {
		t.Fatalf("credentials.status on p2 = %+v err=%v", credSt, he)
	}
	// Verify plugins.list in BOTH reopened workspaces reports builtinPluginID disabled!
	for _, wsID := range []string{open1.Workspace.WorkspaceID, open2.Workspace.WorkspaceID} {
		cat, he, _ := callDaemonRPC[hostapi.PluginCatalogView](t, cli2, tok, hostapi.MethodPlugins,
			hostapi.PluginsRequest{Scope: hostapi.Scope{WorkspaceID: wsID}}, nil)
		if he != nil {
			t.Fatalf("plugins.list(%s) on p2: %v", wsID, he)
		}
		foundDisabled := false
		for _, pl := range cat.Plugins {
			if pl.ID == builtinPluginID && !pl.Enabled {
				foundDisabled = true
			}
		}
		if !foundDisabled {
			t.Fatalf("workspace %s did not persist %s disabled across restart: %+v", wsID, builtinPluginID, cat.Plugins)
		}
	}
	// Durable receipt replay for cred-fi10 succeeds without leaking secret anywhere on disk!
	credRec, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli2, tok, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{CommandNamespace: hs.CommandNamespace, CommandID: "cred-fi10"}, nil)
	if he != nil || credRec.Phase != hostapi.PhaseSettled || credRec.Durability != hostapi.ReceiptDurabilityDurable {
		t.Fatalf("cred-fi10 receipt after restart = %+v err=%v", credRec, he)
	}
	for _, fn := range []string{"global_receipts.db", "global_receipts.db-wal"} {
		raw, rerr := os.ReadFile(filepath.Join(stDir, fn))
		if rerr == nil && bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("SECRET LEAKED into %s after process restart!", fn)
		}
	}
}

func mustMarshalJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
