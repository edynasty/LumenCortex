package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// appVersion is the Desktop application version. wails.json `info.productVersion` is the single
// source of truth: scripts/build-macos.sh reads it and passes it here with
// -ldflags "-X main.appVersion=<version>", and Wails writes the same value into the bundle's
// Info.plist. The fallback is what `go run` and `go test` see.
var appVersion = "0.0.0-dev"

// appCommit is the source commit, injected by the build scripts with
// -ldflags "-X main.appCommit=<sha>". Without it the binary reports the Go VCS stamp, if any.
var appCommit = ""

// appBuiltAt is when the build ran, in UTC RFC 3339, injected by scripts/build-macos.sh with
// -ldflags "-X main.appBuiltAt=<time>". Empty in `go run` and `go test` builds.
var appBuiltAt = ""

const coreModulePath = "github.com/edynasty/LumenCortex"

// buildInfo is the JSON `--version` prints: which app, from which commit, over which Core.
type buildInfo struct {
	App                string `json:"app"`
	AppVersion         string `json:"appVersion"`
	Commit             string `json:"commit"`
	CommitSource       string `json:"commitSource"`
	BuiltAt            string `json:"builtAt,omitempty"`
	CoreModule         string `json:"coreModule"`
	CoreVersion        string `json:"coreVersion"`
	CoreLocal          bool   `json:"coreLocal"`
	CoreLocalPath      string `json:"coreLocalPath,omitempty"`
	CoreRuntimeVersion string `json:"coreRuntimeVersion"`
	GoVersion          string `json:"goVersion"`
	GoOS               string `json:"goos"`
	GoArch             string `json:"goarch"`

	Probe bool `json:"probe,omitempty"`
}

// currentBuildInfo reports the versions compiled into this binary. The Core module version comes
// from the build's module graph, so a local `replace` is reported as such instead of pretending to
// be the pinned release.
func currentBuildInfo() buildInfo {
	info := buildInfo{
		App:                "LumenCortex Desktop",
		AppVersion:         appVersion,
		Commit:             appCommit,
		CommitSource:       "ldflags",
		BuiltAt:            appBuiltAt,
		CoreModule:         coreModulePath,
		CoreVersion:        "unknown",
		CoreRuntimeVersion: lcx.GoRuntimePreviewVersion,
		GoVersion:          runtime.Version(),
		GoOS:               runtime.GOOS,
		GoArch:             runtime.GOARCH,
		Probe:              probeBuild,
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		if info.Commit == "" {
			info.Commit, info.CommitSource = "unknown", "unknown"
		}
		return info
	}
	for _, dep := range bi.Deps {
		if dep.Path != coreModulePath {
			continue
		}
		info.CoreVersion = dep.Version
		if dep.Replace != nil {
			info.CoreLocal = true
			info.CoreLocalPath = dep.Replace.Path
			if dep.Replace.Version != "" {
				info.CoreVersion = dep.Replace.Version
			}
		}
		break
	}
	if info.Commit == "" {
		for _, setting := range bi.Settings {
			if setting.Key == "vcs.revision" {
				info.Commit, info.CommitSource = setting.Value, "vcs"
			}
		}
	}
	if info.Commit == "" {
		info.Commit, info.CommitSource = "unknown", "unknown"
	}
	return info
}

// aboutMessage is the macOS About box text. It names the same versions `--version` prints so a
// user reporting a problem can read them without a terminal.
func aboutMessage() string {
	info := currentBuildInfo()
	core := info.CoreVersion
	if info.CoreLocal {
		core += " (local build)"
	}
	return fmt.Sprintf(
		"LumenCortex Desktop %s\n本地优先的编码智能体工作区 · Local-first coding-agent workspace\nCore %s · runtime %s · %s",
		info.AppVersion, core, info.CoreRuntimeVersion, info.GoVersion,
	)
}

// handleDiagnosticArgs serves `--version` and `--self-check` before Wails starts, so neither opens
// a window. It reports whether it handled the invocation and the process exit code. Unknown
// arguments are ignored: Finder passes arguments such as -psn_… to the app.
func handleDiagnosticArgs(args []string, stdout, stderr io.Writer) (handled bool, code int) {
	for _, arg := range args {
		switch arg {
		case "--version", "-version":
			encoder := json.NewEncoder(stdout)
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(currentBuildInfo()); err != nil {
				fmt.Fprintf(stderr, "print version: %v\n", err)
				return true, 1
			}
			return true, 0
		case "--self-check", "-self-check":
			if err := runSelfCheck(stdout); err != nil {
				fmt.Fprintf(stderr, "self-check failed: %v\n", err)
				return true, 1
			}
			return true, 0
		}
	}
	return false, 0
}

// selfCheckResult is what `--self-check` prints: the build identity plus what the check saw of the
// lcx-go daemon it started, asked for its health and stopped.
type selfCheckResult struct {
	OK      bool             `json:"ok"`
	Error   string           `json:"error,omitempty"`
	Version buildInfo        `json:"version"`
	Daemon  *selfCheckDaemon `json:"daemon,omitempty"`
}

// selfCheckDaemon describes the daemon instance the self-check ran. State is the daemon's own health
// answer (daemon.health over its Unix socket); Stopped is true only once its process has exited.
type selfCheckDaemon struct {
	Executable       string `json:"executable"`
	Source           string `json:"source"`
	ServerInstanceID string `json:"serverInstanceId,omitempty"`
	PID              int    `json:"pid,omitempty"`
	HostAPI          string `json:"hostApi,omitempty"`
	WireProtocol     string `json:"wireProtocol,omitempty"`
	ProductVersion   string `json:"productVersion,omitempty"`
	State            string `json:"state,omitempty"`
	Stopped          bool   `json:"stopped"`
}

const (
	// The names the backend reads (internal/backend/daemon.go); the self-check finds lcx-go the same way.
	selfCheckDaemonEnv     = "LCX_WAVE0_DAEMON"
	selfCheckDaemonName    = "lcx-go"
	selfCheckTimeout       = 45 * time.Second
	selfCheckStopTimeout   = 10 * time.Second
	selfCheckClientID      = "lumencortex-desktop-self-check"
	selfCheckClientVersion = "self-check"
)

// selfCheckDaemonExecutable resolves lcx-go in the backend's order: LCX_WAVE0_DAEMON, then the lcx-go
// beside this executable (symlinks resolved; Contents/MacOS/lcx-go in the app bundle), then PATH.
func selfCheckDaemonExecutable() (path, source string, err error) {
	if bin := os.Getenv(selfCheckDaemonEnv); bin != "" {
		return bin, "env", nil
	}
	if self, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(self); err == nil {
			self = resolved
		}
		sibling := filepath.Join(filepath.Dir(self), selfCheckDaemonName)
		if info, err := os.Stat(sibling); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return sibling, "bundle", nil
		}
	}
	if found, err := exec.LookPath(selfCheckDaemonName); err == nil {
		return found, "path", nil
	}
	return "", "", fmt.Errorf("no %s executable (set %s, ship it beside the app or put it on PATH)", selfCheckDaemonName, selfCheckDaemonEnv)
}

// runSelfCheck starts the lcx-go daemon Desktop depends on (DT-08) as a private instance, confirms it
// answers a healthy daemon.health over its Unix socket, then stops it and waits for its process to
// exit. Everything lives in a fresh short directory under /tmp (macOS limits a socket path to 104
// bytes): the daemon's runtime and state directories and an isolated HOME and configuration
// directory, passed only to the lcx-go processes, so the check reads no user configuration, reaches
// no user daemon and leaves nothing behind. This process opens no Core Engine.
func runSelfCheck(stdout io.Writer) error {
	result := selfCheckResult{Version: currentBuildInfo()}
	bin, source, err := selfCheckDaemonExecutable()
	if err != nil {
		return reportSelfCheck(stdout, result, err)
	}
	result.Daemon = &selfCheckDaemon{Executable: bin, Source: source}
	root, err := os.MkdirTemp("/tmp", "lcxsc-")
	if err != nil {
		return reportSelfCheck(stdout, result, fmt.Errorf("create temp root: %w", err))
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	inst := &selfCheckInstance{bin: bin, root: root, run: filepath.Join(root, "r"), state: filepath.Join(root, "s")}
	home := filepath.Join(root, "h")
	for _, dir := range []string{filepath.Join(home, ".config"), filepath.Join(home, ".cache"), filepath.Join(home, ".state")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			_ = os.RemoveAll(root)
			return reportSelfCheck(stdout, result, fmt.Errorf("create %s: %w", dir, err))
		}
	}
	inst.env = selfCheckEnv(home)

	// A signal during the check still stops the daemon it started before the process exits.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		select {
		case <-signals:
			inst.cleanup()
			os.Exit(130)
		case <-done:
		}
	}()
	defer func() {
		signal.Stop(signals)
		close(done)
	}()

	checkErr := inst.check(result.Daemon)
	stopErr := inst.cleanup()
	result.Daemon.Stopped = stopErr == nil
	if checkErr == nil {
		checkErr = stopErr
	}
	result.OK = checkErr == nil
	return reportSelfCheck(stdout, result, checkErr)
}

// selfCheckEnv is the lcx-go processes' environment: this process's, with HOME and the configuration
// directories pointed into the temporary root and no inherited daemon token or instance selection.
func selfCheckEnv(home string) []string {
	drop := map[string]bool{"HOME": true, "XDG_CONFIG_HOME": true, "XDG_CACHE_HOME": true, "XDG_STATE_HOME": true,
		"CFFIXED_USER_HOME": true, "LCX_DAEMON_TOKEN": true}
	env := make([]string, 0, len(os.Environ())+5)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !drop[name] {
			env = append(env, kv)
		}
	}
	return append(env, "HOME="+home, "CFFIXED_USER_HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"), "XDG_STATE_HOME="+filepath.Join(home, ".state"))
}

// selfCheckInstance is the private daemon instance of one self-check.
type selfCheckInstance struct {
	bin, root, run, state string
	env                   []string

	mu      sync.Mutex
	pid     int
	cleaned bool
	stopErr error
}

// cli runs one lcx-go subcommand of this instance; the instance flags go right after the subcommand
// words, ahead of the subcommand's own flags.
func (s *selfCheckInstance) cli(ctx context.Context, subcommand []string, args ...string) ([]byte, error) {
	argv := append(append([]string{}, subcommand...), "--runtime-dir", s.run, "--state-dir", s.state)
	cmd := exec.CommandContext(ctx, s.bin, append(argv, args...)...)
	cmd.Env = s.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("lcx-go %s: %w: %s", strings.Join(subcommand, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// check registers a client limited to daemon.detach, starts the daemon (daemon ensure), dials it with
// that token and requires daemon.health to answer "ready" for the instance ensure reported.
func (s *selfCheckInstance) check(view *selfCheckDaemon) error {
	ctx, cancel := context.WithTimeout(context.Background(), selfCheckTimeout)
	defer cancel()
	out, err := s.cli(ctx, []string{"daemon", "client", "register"}, "--principal", "self-check", "--client-id", selfCheckClientID,
		"--grants", hostapi.CapDaemonDetach)
	if err != nil {
		return err
	}
	var registered struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(out, &registered); err != nil || registered.Token == "" {
		return errors.New("daemon client register returned no token")
	}
	out, err = s.cli(ctx, []string{"daemon", "ensure"}, "--wait", "15s")
	var ensured struct {
		Endpoint struct {
			ServerInstanceID string `json:"serverInstanceId"`
			PID              int    `json:"pid"`
			SocketPath       string `json:"socketPath"`
		} `json:"endpoint"`
	}
	if err == nil {
		if jerr := json.Unmarshal(out, &ensured); jerr != nil || ensured.Endpoint.SocketPath == "" || ensured.Endpoint.PID <= 0 {
			err = errors.New("daemon ensure returned no endpoint")
		}
	}
	if ensured.Endpoint.PID > 0 {
		s.mu.Lock()
		s.pid = ensured.Endpoint.PID
		s.mu.Unlock()
		view.PID = ensured.Endpoint.PID
	}
	if err != nil {
		return err
	}
	view.ServerInstanceID = ensured.Endpoint.ServerInstanceID
	transport, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: ensured.Endpoint.SocketPath, Token: registered.Token, CallTimeout: 10 * time.Second})
	if err != nil {
		return fmt.Errorf("daemon transport: %w", err)
	}
	defer transport.Close()
	client, err := hostclient.Dial(ctx, transport, selfCheckClientID, selfCheckClientVersion, hostapi.CapDaemonDetach)
	if err != nil {
		return fmt.Errorf("dial daemon: %w", err)
	}
	health, err := client.DaemonHealth(ctx)
	if err != nil {
		return fmt.Errorf("daemon health: %w", err)
	}
	view.HostAPI, view.WireProtocol, view.ProductVersion, view.State = health.HostAPI, health.WireProtocol, health.ProductVersion, health.State
	if health.State != hostapi.DaemonStateReady {
		return fmt.Errorf("daemon health state %q, want %q", health.State, hostapi.DaemonStateReady)
	}
	if health.ServerInstanceID != ensured.Endpoint.ServerInstanceID {
		return fmt.Errorf("daemon health answered for instance %q, ensure started %q", health.ServerInstanceID, ensured.Endpoint.ServerInstanceID)
	}
	return nil
}

// cleanup stops the daemon (daemon stop --confirm), waits for its process to exit, and removes the
// temporary root. It runs once; a later call returns the first result.
func (s *selfCheckInstance) cleanup() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cleaned {
		return s.stopErr
	}
	s.cleaned = true
	ctx, cancel := context.WithTimeout(context.Background(), selfCheckStopTimeout)
	defer cancel()
	if _, err := os.Stat(filepath.Join(s.run, "daemon.sock")); err == nil || s.pid > 0 {
		if _, err := s.cli(ctx, []string{"daemon", "stop"}, "--confirm"); err != nil {
			s.stopErr = err
		}
	}
	if s.pid > 0 && !waitProcessExit(s.pid, selfCheckStopTimeout) {
		_ = syscall.Kill(s.pid, syscall.SIGKILL)
		if s.stopErr == nil {
			s.stopErr = fmt.Errorf("daemon pid %d did not exit after daemon stop (killed)", s.pid)
		}
	}
	if err := os.RemoveAll(s.root); err != nil && s.stopErr == nil {
		s.stopErr = fmt.Errorf("remove %s: %w", s.root, err)
	}
	return s.stopErr
}

// waitProcessExit reports whether pid is gone within timeout. The daemon is detached from this process
// (lcx-go daemon ensure starts it in its own session), so it is polled rather than waited for.
func waitProcessExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// reportSelfCheck prints the result as one JSON object and returns err so the caller can exit
// non-zero. A failed check still prints a parseable object.
func reportSelfCheck(stdout io.Writer, result selfCheckResult, err error) error {
	if err != nil {
		result.Error = err.Error()
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if encodeErr := encoder.Encode(result); encodeErr != nil {
		return encodeErr
	}
	return err
}
