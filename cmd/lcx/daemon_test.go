//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/daemon"
)

func TestDaemonCLIEndToEndEnsureClientRegisterAndStop(t *testing.T) {
	base, err := os.MkdirTemp("/tmp", "lc-cli-d4-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	bin := filepath.Join(base, "lcx")
	build := exec.Command("go", "build", "-ldflags", "-X main.commit=fixture-revision", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=1", "GOWORK=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build lcx: %v\n%s", err, out)
	}

	home := filepath.Join(base, "h")
	rtDir := filepath.Join(base, "r")
	stDir := filepath.Join(base, "s")
	wsDir := filepath.Join(base, "ws")
	for _, d := range []string{filepath.Join(home, "xdg", "lumencortex"), wsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfgDoc := `{"model": "test/m0", "providers": {"test": {"settings": {"baseURL": "http://127.0.0.1:9/v1"}, "models": {"m0": {"modelID": "m0"}}}}}`
	if err := os.WriteFile(filepath.Join(home, "xdg", "lumencortex", config.FileName), []byte(cfgDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	runCLI := func(args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(),
			"HOME="+home,
			"XDG_CONFIG_HOME="+filepath.Join(home, "xdg"),
			"XDG_STATE_HOME="+filepath.Join(home, "xdg-state"),
			"LCX_EVAL_ENABLED=1", "LCX_EVAL_PYTHON=", "LCX_EVAL_JAVASCRIPT="+filepath.Join(base, "private-js"),
			"LCX_EVAL_BROKER_SOCKET=", "LCX_EVAL_BROKER_GRANT=", "LCX_EVAL_REQUIRE_BOUNDARY=0",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("lcx %v failed: %v\n%s", args, err, out)
		}
		return out
	}

	// The update command must only touch the default profile, must leave it
	// stopped when idle and must wait for the old instance to exit on restart.
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "default"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("LCX_DAEMON_TOKEN", "")
	pathsDefault, err := daemon.ResolveProfilePaths(daemon.DefaultProfileName, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if notice, err := afterSwap(t.Context(), bin, true); err != nil || notice != "" {
		t.Fatalf("idle: %s %v", notice, err)
	}
	if _, running, err := daemon.IsRunning(pathsDefault); err != nil || running {
		t.Fatalf("started an idle profile: %v", err)
	}
	rawDefault := runCLI("daemon", "ensure")
	t.Cleanup(func() { _ = exec.Command(bin, "daemon", "stop", "--confirm").Run() })
	var discovered struct {
		VerifiedDefault bool                `json:"verifiedDefault"`
		Companion       buildInfo           `json:"companion"`
		Endpoint        daemon.EndpointInfo `json:"endpoint"`
	}
	if err := json.Unmarshal(rawDefault, &discovered); err != nil || !discovered.VerifiedDefault || discovered.Companion.Version == "" ||
		discovered.Companion.Commit != "fixture-revision" || discovered.Endpoint.Commit != discovered.Companion.Commit {
		t.Fatalf("default daemon build discovery: %+v, %v", discovered, err)
	}
	var status struct{ Companion buildInfo }
	if err := json.Unmarshal(runCLI("daemon", "status"), &status); err != nil || status.Companion != discovered.Companion {
		t.Fatalf("status must identify the executable that would perform the restart: %+v, %v", status.Companion, err)
	}
	prior, running, err := daemon.IsRunning(pathsDefault)
	if err != nil || !running {
		t.Fatalf("default profile: %v", err)
	}
	wrong := prior
	wrong.PID++
	if err := daemon.VerifyEndpointPeer(pathsDefault, wrong); err == nil {
		t.Fatal("accepted a stale daemon PID")
	}
	t.Run("legacy endpoint needs the matching held state lock", func(t *testing.T) {
		publish := func(ep daemon.EndpointInfo) {
			t.Helper()
			raw, err := json.Marshal(ep)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(pathsDefault.EndpointPath, raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		defer publish(prior)
		legacy := prior
		legacy.StateDir = ""
		legacy.BuildRevision = daemon.BuildRevision{}
		publish(legacy)
		if !daemon.VerifiedDefault(pathsDefault, legacy) || daemon.VerifiedDefault(pathsDefault, prior) {
			t.Fatal("did not distinguish the live legacy endpoint from a changed rendezvous")
		}
		t.Setenv("XDG_STATE_HOME", filepath.Join(home, "other-default"))
		other, err := daemon.ResolveProfilePaths(daemon.DefaultProfileName, "", "")
		if err != nil || daemon.VerifiedDefault(other, legacy) {
			t.Fatalf("legacy endpoint gave authority over unrelated state: %v", err)
		}
	})
	if notice, err := afterSwap(t.Context(), bin, false); err != nil || !strings.Contains(notice, "Restart") {
		t.Fatalf("notice: %s %v", notice, err)
	}
	if ep, running, err := daemon.IsRunning(pathsDefault); err != nil || !running || ep.ServerInstanceID != prior.ServerInstanceID {
		t.Fatal("restarted without consent")
	}
	if _, err := afterSwap(t.Context(), bin, true); err != nil {
		t.Fatal(err)
	}
	if ep, running, err := daemon.IsRunning(pathsDefault); err != nil || !running || ep.ServerInstanceID == prior.ServerInstanceID {
		t.Fatal("old instance still serving after restart")
	}
	runCLI("daemon", "stop", "--confirm")

	t.Run("custom persistent state", func(t *testing.T) {
		t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "custom"))
		p, err := daemon.ResolveProfilePaths(daemon.DefaultProfileName, "", "")
		if err != nil {
			t.Fatal(err)
		}
		runCLI("daemon", "ensure", "--state-dir", filepath.Join(base, "other-state"))
		t.Cleanup(func() { _ = exec.Command(bin, "daemon", "stop", "--confirm").Run() })
		prior, running, err := daemon.IsRunning(p)
		if err != nil || !running {
			t.Fatal("custom daemon did not start")
		}
		if daemon.VerifiedDefault(p, prior) {
			t.Fatal("default runtime with custom state was eligible for automatic replacement")
		}
		_, err = afterSwap(t.Context(), bin, true)
		live, running, probeErr := daemon.IsRunning(p)
		if err == nil || !strings.Contains(err.Error(), "state directory") || probeErr != nil || !running || live.ServerInstanceID != prior.ServerInstanceID {
			t.Fatalf("custom daemon replaced: %v running=%v probe=%v", err, running, probeErr)
		}
	})
	t.Run("unconfirmed authenticated stop", func(t *testing.T) {
		t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "abandoned"))
		var admin struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(runCLI("daemon", "client", "register", "--principal", "owner", "--grants", "all", "--workspaces", "*"), &admin); err != nil || admin.Token == "" {
			t.Fatal("register admin")
		}
		var started struct {
			Endpoint daemon.EndpointInfo `json:"endpoint"`
		}
		if err := json.Unmarshal(runCLI("daemon", "ensure"), &started); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = exec.Command(bin, "daemon", "stop", "--confirm").Run() })
		tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: started.Endpoint.SocketPath, Token: admin.Token})
		if err != nil {
			t.Fatal(err)
		}
		defer tr.Close()
		client, err := hostclient.Dial(t.Context(), tr, "update-test", "1.0", hostapi.CapDaemonAdmin, hostapi.CapWorkspace)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.WorkspaceOpen(t.Context(), hostapi.WorkspaceOpenRequest{Path: wsDir}); err != nil {
			t.Fatal(err)
		}
		dbs, err := filepath.Glob(filepath.Join(home, "xdg-state", "lumencortex", "workspaces", "*", "lumencortex.db"))
		if err != nil || len(dbs) != 1 {
			t.Fatalf("workspace database paths: %v %v", dbs, err)
		}
		marker := filepath.Join(filepath.Dir(dbs[0]), "checkpoint.pending.tmp")
		if err := os.WriteFile(marker, []byte("pending"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(marker) })
		t.Setenv("LCX_DAEMON_TOKEN", admin.Token)
		if notice, err := afterSwap(t.Context(), bin, true); err == nil || !strings.Contains(err.Error(), "unconfirmed") {
			t.Fatalf("unsafe restart: %q %v", notice, err)
		}
	})

	// 1. Register an admin client via CLI.
	regRaw := runCLI("daemon", "client", "register",
		"--profile", "cli", "--runtime-dir", rtDir, "--state-dir", stDir,
		"--client-id", "cli-admin", "--principal", "owner", "--grants", "all", "--workspaces", "*")
	var regResp struct {
		Client daemon.PublicClientView `json:"client"`
		Token  string                  `json:"token"`
	}
	if err := json.Unmarshal(regRaw, &regResp); err != nil || regResp.Token == "" || regResp.Client.ClientID != "cli-admin" {
		t.Fatalf("register output: %s (err=%v)", regRaw, err)
	}

	// 2. Client list never prints token.
	listRaw := runCLI("daemon", "client", "list", "--profile", "cli", "--runtime-dir", rtDir, "--state-dir", stDir)
	if strings.Contains(string(listRaw), regResp.Token) {
		t.Fatal("daemon client list leaked plaintext token")
	}

	// This reader has the two explicit grants needed for the global query, not workspace access.
	var reader struct {
		Token string `json:"token"`
	}
	rawReader := runCLI("daemon", "client", "register", "--profile", "cli", "--runtime-dir", rtDir, "--state-dir", stDir,
		"--principal", "eval-reader", "--grants", hostapi.CapDaemonDetach+","+hostapi.CapEvalRead)
	if err := json.Unmarshal(rawReader, &reader); err != nil || reader.Token == "" {
		t.Fatal("register eval reader failed")
	}

	// 3. Ensure starts a detached real lcx daemon process!
	ensureRaw := runCLI("daemon", "ensure", "--profile", "cli", "--runtime-dir", rtDir, "--state-dir", stDir, "--wait", "5s")
	var ensureResp struct {
		Started  bool                `json:"started"`
		Endpoint daemon.EndpointInfo `json:"endpoint"`
	}
	if err := json.Unmarshal(ensureRaw, &ensureResp); err != nil || !ensureResp.Started || ensureResp.Endpoint.SocketPath == "" {
		t.Fatalf("daemon ensure output: %s (err=%v)", ensureRaw, err)
	}
	t.Cleanup(func() {
		// Ensure background daemon is terminated even if test fails mid-way.
		_ = exec.Command(bin, "daemon", "stop", "--profile", "cli", "--runtime-dir", rtDir, "--state-dir", stDir, "--confirm").Run()
	})

	// Second ensure is idempotent (started=false, same instance ID).
	ensure2Raw := runCLI("daemon", "ensure", "--profile", "cli", "--runtime-dir", rtDir, "--state-dir", stDir)
	var ensure2Resp struct {
		Started  bool                `json:"started"`
		Endpoint daemon.EndpointInfo `json:"endpoint"`
	}
	if err := json.Unmarshal(ensure2Raw, &ensure2Resp); err != nil || ensure2Resp.Started || ensure2Resp.Endpoint.ServerInstanceID != ensureResp.Endpoint.ServerInstanceID {
		t.Fatalf("second daemon ensure output: %s (err=%v)", ensure2Raw, err)
	}

	// 4. Connect with stdlib-only hostclient.IPCTransport, open workspace, check daemon health!
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{
		SocketPath: ensureResp.Endpoint.SocketPath,
		Token:      regResp.Token,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cli, err := hostclient.Dial(ctx, tr, "cli-e2e", "1.0", hostapi.CapDaemonDetach, hostapi.CapDaemonAdmin)
	if err != nil {
		t.Fatalf("hostclient.Dial to real daemon process failed: %v", err)
	}
	if cli.Capability(hostapi.CapEvalRead).Permitted {
		t.Fatal("--grants all implicitly granted eval.read")
	}
	readerTransport, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: ensureResp.Endpoint.SocketPath, Token: reader.Token})
	if err != nil {
		t.Fatal(err)
	}
	defer readerTransport.Close()
	readClient, err := hostclient.Dial(ctx, readerTransport, "eval-reader", "1.0", hostapi.CapEvalRead)
	if err != nil {
		t.Fatal(err)
	}
	view, err := readClient.EvalConfig(ctx, hostapi.EvalConfigRequest{})
	if err != nil || !view.Enabled || view.PythonExplicit || !view.JavaScriptExplicit {
		t.Fatalf("daemon serve did not project its own eval opt-in: %v", err)
	}
	wsOpen, err := cli.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: wsDir})
	if err != nil || wsOpen.Workspace.WorkspaceID == "" || wsOpen.State != hostapi.WorkspaceStateReady {
		t.Fatalf("WorkspaceOpen failed: %+v err=%v", wsOpen, err)
	}
	health, err := cli.DaemonHealth(ctx)
	if err != nil || health.State != hostapi.DaemonStateReady || health.WorkspaceCount != 1 {
		t.Fatalf("DaemonHealth failed: %+v err=%v", health, err)
	}

	// 5. Stop daemon cleanly via CLI using admin token.
	_ = runCLI("daemon", "stop", "--profile", "cli", "--runtime-dir", rtDir, "--state-dir", stDir, "--token", regResp.Token, "--confirm")

	// Wait for daemon process to release single-instance lock cleanly.
	paths, _ := daemon.ResolveProfilePaths("cli", rtDir, stDir)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, running, _ := daemon.IsRunning(paths)
		if !running {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("daemon was still running 5s after daemon stop")
}
