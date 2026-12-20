package main

// HB-S08 consolidated remediation, workspace identity (workpack A): HB-D01 (WS-01 reopen kept the run),
// HB-D10 (a failed open switched nothing), HB-D12 / HBS08-NEON-F02 (Desktop paths stay on the canonical
// project). Each drives the Wails-bound App over the real Core and the in-process Host with the scripted
// local provider; no model request leaves the process. The first two scenarios are the Sol independent
// review's reproducers (bench/evidence/desktop-hb-s08-independent-review-20261202/probes), kept here as
// permanent regressions.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// aliasOf makes a symlink to dir in its own temporary directory.
func aliasOf(t *testing.T, dir string) string {
	t.Helper()
	alias := filepath.Join(canonicalTempDir(t), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	return alias
}

// quietTerminals gives the app a terminal manager whose events go to a test sink instead of Wails.
func quietTerminals(t *testing.T, app *App) {
	t.Helper()
	manager, _ := testTerminalManager(t)
	app.terminals = manager
}

func retarget(t *testing.T, alias, dir string) {
	t.Helper()
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
}

// HB-D01, NEON-F02 (WS-01): reopening the open project through an alias or its canonical path keeps its
// Engine: the in-flight run (same run id, one model request), the Hub stream, the event forwarder and a
// terminal opened in it all survive, and the run then completes normally.
func TestHBS08R_WS01_ReopenKeepsTheRunStreamAndTerminal(t *testing.T) {
	p := newScriptedProvider(t, "reply after the reopen")
	baselineHome(t, p.catalog())
	workspace := canonicalTempDir(t)
	alias := aliasOf(t, workspace)
	app := baselineApp(t, alias)
	s := startHeldRun(t, app, p, "keep this run active")
	before := hubAgentOf(t, app, s.ID)
	if stream, err := app.StartHubEvents(s.ID, ""); err != nil || stream == 0 {
		t.Fatalf("open the Hub stream: %d %v", stream, err)
	}
	quietTerminals(t, app)
	term := attached(t, app, func() (string, error) { return app.TerminalStart("", 80, 24) })
	generation := app.backend.Generation()
	for _, path := range []string{alias, workspace, alias} {
		after, err := app.OpenWorkspace(path)
		if err != nil || after.Workspace != workspace {
			t.Fatalf("reopen through %s: %q, %v", path, after.Workspace, err)
		}
		if !activeRun(t, app, s.ID) {
			t.Fatalf("reopening through %s stopped the in-flight run (status %s)", path, sessionStatus(t, app, s.ID))
		}
		if run := hubAgentOf(t, app, s.ID); run.RunID != before.RunID {
			t.Fatalf("reopening through %s replaced the run %s with %s", path, before.RunID, run.RunID)
		}
		if !hubStreamRunning(app) {
			t.Fatalf("reopening through %s stopped the Hub stream", path)
		}
		if err := app.TerminalResize(term, 100, 30); err != nil {
			t.Fatalf("reopening through %s closed the terminal: %v", path, err)
		}
	}
	if app.backend.Generation() != generation {
		t.Fatal("reopening the open project installed a new engine")
	}
	p.releaseAll()
	waitFor(t, "the kept run to complete", func() bool { return sessionStatus(t, app, s.ID) == "completed" })
	if got := p.requests.Load(); got != 1 {
		t.Fatalf("the kept run made %d model requests, want 1", got)
	}
	if got := historyTypes(t, app, s.ID); !containsInOrder(got, []string{"run.started", "session.complete"}) {
		t.Fatalf("the kept run's history %v", got)
	}
}

// LIFE-01 under the daemon (HP-02 A): opening another project releases the window's attachment, its Hub
// stream and its terminal observers, while the daemon keeps the previous project's run; back on that
// project the run is still the same one and completes normally.
func TestHBS08R_SwitchToAnotherProjectDetachesTheWindow(t *testing.T) {
	p := newScriptedProvider(t, "reply after the switch")
	baselineHome(t, p.catalog())
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	app := baselineApp(t, first)
	s := startHeldRun(t, app, p, "kept across the switch")
	before := hubAgentOf(t, app, s.ID)
	if _, err := app.StartHubEvents(s.ID, ""); err != nil {
		t.Fatal(err)
	}
	quietTerminals(t, app)
	term := attached(t, app, func() (string, error) { return app.TerminalStart("", 80, 24) })
	generation := app.backend.Generation()
	state, err := app.OpenWorkspace(second)
	if err != nil || state.Workspace != second {
		t.Fatalf("switch: %q %v", state.Workspace, err)
	}
	if app.backend.Generation() == generation {
		t.Fatal("a switch to another project kept the attachment")
	}
	if hubStreamRunning(app) {
		t.Fatal("the previous project's Hub stream outlived the switch")
	}
	if err := app.TerminalResize(term, 100, 30); err == nil {
		t.Fatal("the previous project's terminal observer outlived the switch")
	}
	if len(state.ActiveRuns) != 0 {
		t.Fatalf("the new project reports runs: %+v", state.ActiveRuns)
	}
	if _, err := app.OpenWorkspace(first); err != nil {
		t.Fatal(err)
	}
	if !activeRun(t, app, s.ID) || p.cancelled.Load() != 0 {
		t.Fatalf("the switch stopped the run: status %q, %d cancelled", sessionStatus(t, app, s.ID), p.cancelled.Load())
	}
	if run := hubAgentOf(t, app, s.ID); run.RunID != before.RunID {
		t.Fatalf("back on the project the run %s was replaced by %s", before.RunID, run.RunID)
	}
	p.releaseAll()
	waitFor(t, "the kept run to complete", func() bool { return sessionStatus(t, app, s.ID) == "completed" })
	if got := p.requests.Load(); got != 1 {
		t.Fatalf("the kept run made %d model requests, want 1", got)
	}
}

// seedUnreadableState gives workspace a state database Core cannot read. Host API 1.5 omits oversized
// session fields instead of failing the page (V12-04), so an oversized row no longer makes an open fail;
// a database that is not one does, under any Core version.
func seedUnreadableState(t *testing.T, workspace string) {
	t.Helper()
	engine, err := lcx.Open(lcx.Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	dir := engine.StateInfo().Path
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(filepath.Join(dir, "lumencortex.db"+suffix)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "lumencortex.db"), []byte(strings.Repeat("not a database ", 512)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// HB-D10: opening a project whose state cannot be read fails without switching. The open project, its
// rows, its run and its terminal stay; only the candidate is released (the bad project can be opened
// again later and fails the same way, so nothing of it was left half-open).
func TestHBS08R_FailedOpenKeepsTheOpenProject(t *testing.T) {
	p := newScriptedProvider(t, "reply after the failed open")
	baselineHome(t, p.catalog())
	bad, good := canonicalTempDir(t), canonicalTempDir(t)
	seedUnreadableState(t, bad)
	app := baselineApp(t, good)
	control, err := app.CreateSession("a row of the open project")
	if err != nil {
		t.Fatal(err)
	}
	s := startHeldRun(t, app, p, "a run of the open project")
	if _, err := app.StartHubEvents(s.ID, ""); err != nil {
		t.Fatal(err)
	}
	quietTerminals(t, app)
	term := attached(t, app, func() (string, error) { return app.TerminalStart("", 80, 24) })
	generation := app.backend.Generation()
	var first error
	for i := range 2 {
		_, err := app.OpenWorkspace(bad)
		if err == nil {
			t.Fatal("open of the unreadable project succeeded")
		}
		if i == 0 {
			first = err
		} else if err.Error() != first.Error() {
			t.Fatalf("the second open failed differently: %v, first %v", err, first)
		}
	}
	if app.backend.Generation() != generation || app.backend.WorkspacePath() != good {
		t.Fatalf("a failed open switched the workspace to %q", app.backend.WorkspacePath())
	}
	state, err := app.GetState()
	if err != nil || state.Workspace != good {
		t.Fatalf("state after the failed open: %q %v", state.Workspace, err)
	}
	if _, err := app.GetSession(control.ID); err != nil {
		t.Fatalf("the open project's row after the failed open: %v", err)
	}
	if !activeRun(t, app, s.ID) || !hubStreamRunning(app) {
		t.Fatal("the failed open stopped the open project's run or Hub stream")
	}
	if err := app.TerminalResize(term, 100, 30); err != nil {
		t.Fatalf("the failed open closed the terminal: %v", err)
	}
	p.releaseAll()
	waitFor(t, "the run to complete", func() bool { return sessionStatus(t, app, s.ID) == "completed" })
}

// HB-D12, NEON-F02: opened through an alias that later points at another project, every Desktop-side
// path stays on the project Core opened: the workspace path, configuration, trust, context attachments,
// a local session's checkout and terminals. Opening the alias again is what moves to its new target.
func TestHBS08R_AliasRetargetKeepsDesktopPathsOnTheOpenProject(t *testing.T) {
	p := newScriptedProvider(t, "unused")
	baselineHome(t, p.catalog())
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	for dir, name := range map[string]string{first: "a-only.txt", second: "b-only.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alias := aliasOf(t, first)
	app := baselineApp(t, alias)
	row, err := app.CreateSession("local thread")
	if err != nil {
		t.Fatal(err)
	}
	if app.backend.WorkspacePath() != first {
		t.Fatalf("the open workspace is %q, want Core's canonical %q", app.backend.WorkspacePath(), first)
	}
	retarget(t, alias, second)

	if got := app.backend.WorkspacePath(); got != first {
		t.Fatalf("after the retarget the workspace path is %q", got)
	}
	config, err := app.GetConfigState()
	if err != nil || config.Workspace != first {
		t.Fatalf("configuration reads %q (%v), want %q", config.Workspace, err, first)
	}
	if paths, err := app.backend.NormalizeContextPaths([]string{"a-only.txt"}); err != nil || len(paths) != 1 {
		t.Fatalf("a file of the open project was refused as context: %v %v", paths, err)
	}
	if _, err := app.backend.NormalizeContextPaths([]string{"b-only.txt"}); err == nil {
		t.Fatal("a file of the alias's new target was accepted as context")
	}
	root := sessionCheckout(t, app, row.ID)
	if real, err := filepath.EvalSymlinks(root); err != nil || real != first {
		t.Fatalf("the local checkout resolves to %q (%v), want %q", real, err, first)
	}
	quietTerminals(t, app)
	if _, err := app.TerminalStart("", 80, 24); err != nil {
		t.Fatalf("a terminal in the open project: %v", err)
	}
	digest := config.GlobalDigest
	if _, err := app.TrustWorkspace(digest); err != nil {
		t.Fatal(err)
	}
	trusted, err := app.GetConfigState()
	if err != nil || !trusted.Trusted || trusted.Workspace != first {
		t.Fatalf("trust after the retarget: trusted=%v workspace=%q %v", trusted.Trusted, trusted.Workspace, err)
	}

	// Opening the alias again is a real switch to its new target.
	moved, err := app.OpenWorkspace(alias)
	if err != nil || moved.Workspace != second || app.backend.WorkspacePath() != second {
		t.Fatalf("reopening the retargeted alias: %q / %q, %v", moved.Workspace, app.backend.WorkspacePath(), err)
	}
	if again, err := app.GetConfigState(); err != nil || again.Trusted {
		t.Fatalf("the alias's new target is trusted without being trusted: %+v %v", again.Trusted, err)
	}
}
