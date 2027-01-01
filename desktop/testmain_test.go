package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/desktop/internal/daemontest"
)

// TestMain gives the package a private HOME and configuration directory, so no test reads or writes the
// developer's files or reaches the user's daemon, and provides the pinned lcx (built when
// LCX_WAVE0_DAEMON is unset): the backend is daemon-only (DT-08).
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "lcx-desktop-app-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	os.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	os.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	removeBinary, err := daemontest.EnsureBinary()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	removeBinary()
	os.RemoveAll(home)
	os.Exit(code)
}

// newTestApp is NewApp over the test's own daemon instance (daemontest.Isolate).
func newTestApp(t testing.TB) *App {
	t.Helper()
	daemontest.Isolate(t)
	return NewApp()
}

// sessionCheckout is the directory a session's tools work in, as Git records it: the open workspace for
// a local session, otherwise the worktree checked out on the session's branch. The Host never hands
// Desktop that path (only files.localTarget for the Finder), so the test asks Git directly.
func sessionCheckout(t *testing.T, app *App, sessionID string) string {
	t.Helper()
	workspace := app.backend.WorkspacePath()
	rt, err := app.backend.SessionRuntime(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Kind != string(backend.RuntimeWorktree) {
		return workspace
	}
	out, err := exec.Command("git", "-C", workspace, "worktree", "list", "--porcelain").Output()
	if err != nil {
		t.Fatal(err)
	}
	path := ""
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
		}
		if line == "branch refs/heads/"+rt.Branch && path != "" {
			return path
		}
	}
	t.Fatalf("no worktree on branch %q of session %s:\n%s", rt.Branch, sessionID, out)
	return ""
}

// trust marks the open project trusted through the bound TrustWorkspace, as the page's trust prompt
// does: the daemon refuses terminals, Hub control, kernels and worktrees in an untrusted project.
func trust(t testing.TB, app *App) {
	t.Helper()
	state, err := app.GetConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.TrustWorkspace(state.GlobalDigest, app.backend.Generation()); err != nil {
		t.Fatal(err)
	}
}

// attached starts a daemon terminal through start and attaches one view to it, as the page's
// ManagedTerminalView does before it writes or resizes: input goes only through an attached view.
func attached(t testing.TB, app *App, start func() (string, error)) string {
	t.Helper()
	id, err := start()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.AttachManagedTerminal(id, "test-view", "0", app.backend.Generation()); err != nil {
		t.Fatal(err)
	}
	return id
}
