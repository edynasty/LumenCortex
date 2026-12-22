package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
)

// The inspector's shell starts in the workspace and nowhere else: a cwd outside it (a relative
// escape or an absolute path) is refused before any pty exists.
func TestTerminalStartConfinesToTheWorkspace(t *testing.T) {
	root := t.TempDir()
	app := newTestApp(t)
	app.terminals.shell = "/bin/sh"
	if _, err := app.OpenWorkspace(root); err != nil {
		t.Fatal(err)
	}
	trust(t, app)
	defer app.shutdown(context.Background())

	for _, cwd := range []string{"..", filepath.Dir(root), "/etc", "missing-dir"} {
		if _, err := app.TerminalStart(cwd, 80, 24); err == nil {
			t.Fatalf("TerminalStart(%q) should be refused", cwd)
		}
	}
	id := attached(t, app, func() (string, error) { return app.TerminalStart("", 80, 24) })
	if err := app.TerminalResize(id, 100, 30); err != nil {
		t.Fatal(err)
	}
	if err := app.TerminalWrite(id, "echo ready\n"); err != nil {
		t.Fatal(err)
	}
	if err := app.TerminalClose(id); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalStartNeedsAWorkspace(t *testing.T) {
	app := newTestApp(t)
	if _, err := app.TerminalStart("", 80, 24); err == nil {
		t.Fatal("a terminal without a workspace should be refused")
	}
}

// A terminal for the IDE tethered to a worktree starts in the worktree, which is outside the
// workspace; the page names a session, never a directory.
func TestSessionTerminalStartsInTheSessionCheckout(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "T"}, {"commit", "--allow-empty", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	sink := newEventSink()
	app := newTestApp(t)
	app.terminals = newTerminalManager(sink.emit)
	app.terminals.shell = "/bin/sh"
	if _, err := app.OpenWorkspace(root); err != nil {
		t.Fatal(err)
	}
	trust(t, app)
	defer app.shutdown(context.Background())
	session, err := app.CreateSessionWithRuntime("isolated", nil, string(backend.RuntimeWorktree), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	checkout := sessionCheckout(t, app, session.ID)
	worktree, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if worktree == root {
		t.Fatal("the worktree must be another directory")
	}
	id := attached(t, app, func() (string, error) { return app.SessionTerminalStart(session.ID, 80, 24) })
	if err := app.TerminalWrite(id, "pwd\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pwd in the worktree", func() bool { return strings.Contains(sink.output(id), worktree) })
	if _, err := app.SessionTerminalStart("no-such-session", 80, 24); err == nil {
		t.Fatal("an unknown session has no checkout to start in")
	}
}
