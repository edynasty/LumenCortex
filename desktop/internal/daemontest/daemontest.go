// Package daemontest is test support for Desktop's daemon-only backend (DT-08): it provides the
// pinned lcx executable to a test binary and gives each test a private daemon instance. It is
// imported only by _test.go files and is never part of the application binary.
package daemontest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// The environment names the backend reads (internal/backend/daemon.go).
const (
	BinaryEnv     = "LCX_WAVE0_DAEMON"
	runtimeDirEnv = "LCX_DESKTOP_DAEMON_RUNTIME_DIR"
	stateDirEnv   = "LCX_DESKTOP_DAEMON_STATE_DIR"
	clientFileEnv = "LCX_DESKTOP_DAEMON_CLIENT_FILE"
	tokenEnv      = "LCX_DAEMON_TOKEN"
	corePackage   = "github.com/edynasty/LumenCortex/cmd/lcx"
)

// EnsureBinary makes LCX_WAVE0_DAEMON name an lcx executable. When it is unset, the pinned Core
// module's cmd/lcx is built (go build, the module graph of the calling test, -mod=readonly) into a
// temporary directory, so `go test ./...` exercises the daemon instead of skipping. The returned
// function removes what was built.
func EnsureBinary() (func(), error) {
	if os.Getenv(BinaryEnv) != "" {
		return func() {}, nil
	}
	dir, err := os.MkdirTemp("", "lcx-bin-")
	if err != nil {
		return func() {}, err
	}
	bin := filepath.Join(dir, "lcx")
	cmd := exec.Command("go", "build", "-mod=readonly", "-o", bin, corePackage)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(dir)
		return func() {}, fmt.Errorf("build %s: %v\n%s", corePackage, err, out)
	}
	if err := os.Setenv(BinaryEnv, bin); err != nil {
		_ = os.RemoveAll(dir)
		return func() {}, err
	}
	return func() { _ = os.RemoveAll(dir) }, nil
}

// NewRoot keeps Unix socket paths short. Under the Desktop runner, the parent
// can also stop detached daemons when a test exits without running cleanups.
func NewRoot(pattern string) (string, error) {
	parent := os.Getenv("LCX_DESKTOP_TEST_ROOT")
	if parent == "" {
		parent = "/tmp"
	}
	return os.MkdirTemp(parent, pattern)
}

// roots records the tests that already have their own daemon instance.
var roots sync.Map // testing.TB -> string

// Isolate gives t its own daemon instance: a short private root under /tmp (macOS limits a Unix
// socket path to 104 bytes) holding the daemon's runtime and state directories and Desktop's client
// identity file. The daemon itself is started lazily by the Runtime (daemon ensure) and inherits the
// environment of that moment, HOME and the configuration directories included. Cleanup stops that
// daemon and removes the root. A second call for the same t is a no-op and returns the same root.
func Isolate(t testing.TB) string {
	t.Helper()
	if root, ok := roots.Load(t); ok {
		return root.(string)
	}
	root, err := NewRoot("lcxt-")
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	runDir, stateDir := filepath.Join(root, "run"), filepath.Join(root, "state")
	t.Setenv(runtimeDirEnv, runDir)
	t.Setenv(stateDirEnv, stateDir)
	t.Setenv(clientFileEnv, filepath.Join(root, "desktop-client.json"))
	t.Setenv(tokenEnv, "")
	roots.Store(t, root)
	t.Cleanup(func() {
		roots.Delete(t)
		Stop(runDir, stateDir)
		_ = os.RemoveAll(root)
	})
	return root
}

// Stop stops the daemon instance of runDir/stateDir, if one runs.
func Stop(runDir, stateDir string) {
	bin := os.Getenv(BinaryEnv)
	if bin == "" {
		return
	}
	if _, err := os.Stat(filepath.Join(runDir, "daemon.sock")); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, bin, "daemon", "stop", "--confirm", "--runtime-dir", runDir, "--state-dir", stateDir).Run()
}
