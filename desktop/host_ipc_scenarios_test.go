package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// HB-S08 consolidated remediation, workspace identity (workpack A): HB-D01 (WS-01 reopen kept the run),
// HB-D10 (a failed open switched nothing), HB-D12 / HBS08-NEON-F02 (Desktop paths stay on the canonical
// project). Each drives the Wails-bound App over the real Core and the in-process Host with the scripted
// local provider; no model request leaves the process. The first two scenarios are the Sol independent
// review's reproducers (bench/evidence/desktop-hb-s08-independent-review-20261202/probes), kept here as
// permanent regressions.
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
	generation := app.backend.Generation()
	if _, err := app.TrustWorkspace(digest, generation); err != nil {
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
	if _, err := app.TrustWorkspace(trusted.GlobalDigest, generation); !errors.Is(err, backend.ErrWorkspaceChanged) {
		t.Fatalf("a trust action from the previous project: %v, want workspace changed", err)
	}
	if again, err := app.GetConfigState(); err != nil || again.Trusted {
		t.Fatalf("the alias's new target is trusted without being trusted: %+v %v", again.Trusted, err)
	}
}

// HB-S08 frozen consumer scenarios (DT04 §15) that the INVARIANT baseline fixtures
// (host_baseline_behavior_test.go, internal/backend/host_baseline_test.go) do not already pin: the
// workspace alias, presentation persistence across an App, the Start receipt and durable history,
// exact versus subtree Stop against a replacement run, and a resume after a real OS process exit. Each
// drives the Wails-bound App methods over the real Core and the in-process Host with the scripted local
// provider; no model request leaves the process.
// history reads a session's durable history through the Host, every page.
func history(t *testing.T, app *App, sessionID string) []backend.HostEvent {
	t.Helper()
	var out []backend.HostEvent
	after := ""
	for {
		page, err := app.backend.EventsHistory(context.Background(), sessionID, after, 200)
		if err != nil {
			t.Fatal(err)
		}
		if page.Reset != "" {
			t.Fatalf("history reset: %s", page.Reset)
		}
		out = append(out, page.Events...)
		if !page.HasMore || page.NextCursor == "" {
			return out
		}
		after = page.NextCursor
	}
}

// runEvents lists "type@runId" of a session's durable run.* and session.* events, in order.
func runEvents(events []backend.HostEvent) []string {
	var out []string
	for _, e := range events {
		if strings.HasPrefix(e.Type, "run.") || strings.HasPrefix(e.Type, "session.") {
			out = append(out, e.Type+"@"+e.RunID)
		}
	}
	return out
}

func hubAgentOf(t *testing.T, app *App, sessionID string) backend.HubViewAgent {
	t.Helper()
	view, err := app.GetHubView(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range view.Agents {
		if agent.SessionID == sessionID {
			return agent
		}
	}
	t.Fatalf("the Hub view of %s has no agent for it: %+v", sessionID, view.Agents)
	return backend.HubViewAgent{}
}

func sessionIDs(sessions []backend.Session) []string {
	out := make([]string, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, s.ID)
	}
	slices.Sort(out)
	return out
}

// WS-01: a project opened through an alias (a symlink) is the canonical project; reopening it, through
// either path, answers the same sessions and no active run, with arrays (never null) on the wire, and
// creates nothing.
func TestHBS08_WS01_AliasOpensTheCanonicalProjectIdempotently(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	baselineHome(t, provider.catalog())
	canonical := canonicalTempDir(t)
	alias := filepath.Join(canonicalTempDir(t), "alias")
	if err := os.Symlink(canonical, alias); err != nil {
		t.Fatal(err)
	}
	app := baselineApp(t, alias)
	state, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Workspace != canonical {
		t.Fatalf("opened through %s, the workspace is %q; want the canonical %q", alias, state.Workspace, canonical)
	}
	for _, goal := range []string{"first", "second"} {
		if _, err := app.CreateSession(goal); err != nil {
			t.Fatal(err)
		}
	}
	before, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{canonical, alias, canonical} {
		reopened, err := app.OpenWorkspace(path)
		if err != nil {
			t.Fatal(err)
		}
		if reopened.Workspace != canonical || !slices.Equal(sessionIDs(reopened.Sessions), sessionIDs(before.Sessions)) {
			t.Fatalf("reopening through %s answered %q with %v; want %q with %v", path, reopened.Workspace, sessionIDs(reopened.Sessions), canonical, sessionIDs(before.Sessions))
		}
		raw, err := json.Marshal(reopened)
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]json.RawMessage
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		if string(wire["activeRuns"]) != "[]" || len(sessionIDs(reopened.Sessions)) != 2 {
			t.Fatalf("reopened through %s: activeRuns %s, %d sessions", path, wire["activeRuns"], len(reopened.Sessions))
		}
	}
}

// SES-01: the title and pin the page writes are Core's durable rows: a new App over the project reads
// them back from GetSession and ListSessions. (A new App in the same OS process; SES-04 covers a real
// process exit.)
func TestHBS08_SES01_PresentationPersistsAcrossApps(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	baselineHome(t, provider.catalog())
	workspace := canonicalTempDir(t)
	first := baselineApp(t, workspace)
	session, err := first.CreateSession("a session the page renames")
	if err != nil {
		t.Fatal(err)
	}
	title, pinned := "renamed and pinned", true
	result, err := first.UpdateSessionUI(session.ID, backend.SessionUIPatch{Title: &title, Pinned: &pinned})
	if err != nil || !result.Written {
		t.Fatalf("patch %+v %v", result, err)
	}
	first.shutdown(context.Background())

	second := baselineApp(t, workspace)
	row, err := second.GetSession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	page, err := second.ListSessions(50, "")
	if err != nil {
		t.Fatal(err)
	}
	listed := slices.IndexFunc(page.Sessions, func(s backend.Session) bool { return s.ID == session.ID })
	if row.Title != title || !row.Pinned || listed < 0 || page.Sessions[listed].Title != title || !page.Sessions[listed].Pinned {
		t.Fatalf("after reopening: row %+v, listed at %d in %+v", row, listed, page.Sessions)
	}
}

// SES-02: a Start through the Host answers with its receipt (the run id it admitted); the durable
// history carries run.started, session.complete and run.stopped of that run, in order; the session row
// records the model that answered; the reply is a durable message; no run stays active.
func TestHBS08_SES02_StartReceiptHistoryAndRow(t *testing.T) {
	provider := newScriptedProvider(t, "the scripted reply")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	session, err := app.CreateSession("answer once")
	if err != nil {
		t.Fatal(err)
	}
	started, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "workspace", MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	if started.SessionID != session.ID || started.RunID == "" || started.Phase == "" {
		t.Fatalf("the Start receipt is %+v; want the session, the admitted run and its phase", started)
	}
	waitFor(t, "the run to complete", func() bool {
		return !activeRun(t, app, session.ID) && sessionStatus(t, app, session.ID) == "completed"
	})
	want := []string{"run.started@" + started.RunID, "session.complete@", "run.stopped@" + started.RunID}
	var got []string
	waitFor(t, "run.stopped in the durable history", func() bool {
		got = runEvents(history(t, app, session.ID))
		return slices.Contains(got, want[2])
	})
	// session.complete carries the session, not necessarily the run: match its type only.
	types := make([]string, 0, len(got))
	for _, e := range got {
		if strings.HasPrefix(e, "session.complete@") {
			e = "session.complete@"
		}
		types = append(types, e)
	}
	if !containsInOrder(types, want) {
		t.Fatalf("durable history %v; want %v in order", got, want)
	}
	row, err := app.GetSession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.ModelRef != "test/a" || row.Status != "completed" {
		t.Fatalf("the session row after the run: %+v", row)
	}
	if !strings.Contains(assistantText(t, app, session.ID), "the scripted reply") || provider.requests.Load() != 1 {
		t.Fatalf("reply %q after %d requests", assistantText(t, app, session.ID), provider.requests.Load())
	}
	state, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.ActiveRuns) != 0 {
		t.Fatalf("active runs after completion: %+v", state.ActiveRuns)
	}
}

// SES-03: an exact Stop (the Hub's cancel, naming the run and the revision the page read) interrupts
// that run: its model request is cancelled, the session records the cancellation, and the durable
// history ends the run. The same exact Stop formed against the stopped run, sent while a replacement run
// of the same session is live, is refused and leaves the replacement running. The subtree Stop then
// answers with its StopOutcome and ends the replacement.
func TestHBS08_SES03_ExactStopNeverStopsAReplacementRun(t *testing.T) {
	provider := newScriptedProvider(t, "never sent")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	session := startHeldRun(t, app, provider, "a run stopped exactly")
	first := hubAgentOf(t, app, session.ID)
	if !first.Live || first.RunID == "" {
		t.Fatalf("the held run is not live in the Hub view: %+v", first)
	}
	stopped, err := app.ControlHub(backend.HubCommand{SessionID: session.ID, RunID: first.RunID, CommandID: "exact-stop-1", ExpectedRevision: first.Revision, Verb: lcx.HubVerbCancel})
	if err != nil || stopped.Status != lcx.HubAccepted {
		t.Fatalf("exact stop: %+v %v", stopped, err)
	}
	waitFor(t, "the first run to stop", func() bool { return !activeRun(t, app, session.ID) })
	waitFor(t, "the first request to be cancelled", func() bool { return provider.cancelled.Load() == 1 })
	current, err := app.GetSession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != "interrupted" || errorKind(t, current) != "cancelled" {
		t.Fatalf("after the exact stop: status %q, cause %+v", current.Status, current.Cause)
	}
	waitFor(t, "run.stopped of the first run in the durable history", func() bool {
		return slices.Contains(runEvents(history(t, app, session.ID)), "run.stopped@"+first.RunID)
	})

	// A replacement run of the same session.
	requests := provider.requests.Load()
	if _, err := app.ContinueAgent(session.ID, "go on", backend.AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the replacement's request to be in flight", func() bool { return provider.requests.Load() > requests })
	replacement := hubAgentOf(t, app, session.ID)
	if !replacement.Live || replacement.RunID == "" || replacement.RunID == first.RunID {
		t.Fatalf("the replacement run: %+v (first %s)", replacement, first.RunID)
	}
	stale, err := app.ControlHub(backend.HubCommand{SessionID: session.ID, RunID: first.RunID, CommandID: "exact-stop-stale", ExpectedRevision: replacement.Revision, Verb: lcx.HubVerbCancel})
	if err != nil {
		t.Fatalf("a stale exact stop failed the bridge instead of returning an outcome: %v", err)
	}
	if stale.Status != lcx.HubRejected || stale.Code != backend.HubOutcomeStaleRevision {
		t.Fatalf("an exact stop of the stopped run reached the replacement: %+v", stale)
	}
	if !activeRun(t, app, session.ID) || provider.cancelled.Load() != 1 {
		t.Fatalf("the replacement was stopped by a stop formed against another run (cancelled requests %d)", provider.cancelled.Load())
	}

	outcome, err := app.CancelSubtree(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(outcome.Requested, session.ID) || len(outcome.Unknown) != 0 || outcome.Truncated {
		t.Fatalf("subtree StopOutcome %+v", outcome)
	}
	waitFor(t, "the replacement to stop", func() bool { return !activeRun(t, app, session.ID) })
	waitFor(t, "the replacement's request to be cancelled", func() bool { return provider.cancelled.Load() == 2 })
	waitFor(t, "run.stopped of the replacement", func() bool {
		return slices.Contains(runEvents(history(t, app, session.ID)), "run.stopped@"+replacement.RunID)
	})
	if got := historyTypes(t, app, session.ID); !containsInOrder(got, []string{"run.started", "session.interrupted", "run.stopped", "run.started", "session.interrupted", "run.stopped"}) {
		t.Fatalf("the history holds %v, want both complete stop sequences", got)
	}
}

const ses04Env = "LCX_HBS08_SES04_WORKSPACE"

// The first OS process of SES-04: it runs only when TestHBS08_SES04_ResumeAfterAProcessExit starts this
// test binary again with the workspace in the environment.
func TestHBS08_SES04_FirstProcess(t *testing.T) {
	workspace := os.Getenv(ses04Env)
	if workspace == "" {
		t.Skip("the first process of TestHBS08_SES04_ResumeAfterAProcessExit")
	}
	// TestMain gave this process its own HOME; the daemon it starts must read the parent's catalog.
	home := os.Getenv("LCX_HBS08_SES04_HOME")
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home,
		"XDG_CONFIG_HOME": filepath.Join(home, "xdg"), "XDG_CACHE_HOME": filepath.Join(home, "cache"),
		"XDG_STATE_HOME": filepath.Join(home, "state"),
	} {
		t.Setenv(key, value)
	}
	app := newTestApp(t)
	app.ctx = context.Background()
	app.emitHubEvent = func(context.Context, backend.HubEventNotice) {}
	if _, err := app.OpenWorkspace(workspace); err != nil {
		t.Fatal(err)
	}
	session, err := app.CreateSession("a session that outlives its process")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first turn to complete", func() bool {
		return sessionStatus(t, app, session.ID) == "completed" && !activeRun(t, app, session.ID)
	})
	app.shutdown(context.Background())
	out := session.ID + "\n" + strconv.Itoa(os.Getpid()) + "\n"
	if err := os.WriteFile(os.Getenv("LCX_HBS08_SES04_OUT"), []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
}

// SES-04: a session and its history survive a real OS process exit. A separate process (this test binary
// run again) creates the session, completes the first turn with the first scripted reply and exits; this
// process then opens the same project, reads the session row and history, and continues through a Start
// whose different reply joins the same history.
func TestHBS08_SES04_ResumeAfterAProcessExit(t *testing.T) {
	if os.Getenv(ses04Env) != "" {
		t.Skip("inside the first process")
	}
	provider := newScriptedProvider(t, "reply of the first process", "reply after the restart")
	baselineHome(t, provider.catalog())
	workspace := canonicalTempDir(t)
	out := filepath.Join(t.TempDir(), "first-process.txt")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHBS08_SES04_FirstProcess$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), ses04Env+"="+workspace, "LCX_HBS08_SES04_OUT="+out, "LCX_HBS08_SES04_HOME="+os.Getenv("HOME"))
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "--- PASS: TestHBS08_SES04_FirstProcess") {
		t.Fatalf("the first process failed (%v):\n%s", err, output)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(raw))
	if len(lines) != 2 || lines[1] == strconv.Itoa(os.Getpid()) || !cmd.ProcessState.Exited() {
		t.Fatalf("the first process did not report a separate, exited process: %q (this pid %d)", raw, os.Getpid())
	}
	sessionID := lines[0]
	if provider.requests.Load() != 1 {
		t.Fatalf("the first process made %d model requests, want 1", provider.requests.Load())
	}

	app := baselineApp(t, workspace)
	listed, err := app.ListSessions(50, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(listed.Sessions, func(s backend.Session) bool { return s.ID == sessionID && s.Status == "completed" }) {
		t.Fatalf("the reopened project does not list %s as completed: %+v", sessionID, listed.Sessions)
	}
	before := assistantText(t, app, sessionID)
	if !strings.Contains(before, "reply of the first process") || strings.Contains(before, "reply after the restart") {
		t.Fatalf("the history read after the restart: %s", before)
	}
	firstRuns := runEvents(history(t, app, sessionID))
	if _, err := app.ContinueAgent(sessionID, "continue after the restart", backend.AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second turn to complete", func() bool {
		return len(runEvents(history(t, app, sessionID))) > len(firstRuns) && slices.Contains(historyTypes(t, app, sessionID)[len(firstRuns):], "run.stopped") && !activeRun(t, app, sessionID)
	})
	after := assistantText(t, app, sessionID)
	first, second := strings.Index(after, "reply of the first process"), strings.Index(after, "reply after the restart")
	if sessionStatus(t, app, sessionID) != "completed" || first < 0 || second < first || provider.requests.Load() != 2 {
		t.Fatalf("after the second turn: status %q, %d requests, replies %s", sessionStatus(t, app, sessionID), provider.requests.Load(), after)
	}
	if runs := runEvents(history(t, app, sessionID)); len(runs) <= len(firstRuns) || !slices.Equal(runs[:len(firstRuns)], firstRuns) {
		t.Fatalf("the second turn rewrote the first process's history: before %v, after %v", firstRuns, runs)
	}
}
