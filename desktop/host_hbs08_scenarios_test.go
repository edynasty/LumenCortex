package main

// HB-S08 frozen consumer scenarios (DT04 §15) that the INVARIANT baseline fixtures
// (host_baseline_behavior_test.go, internal/backend/host_baseline_test.go) do not already pin: the
// workspace alias, presentation persistence across an App, the Start receipt and durable history,
// exact versus subtree Stop against a replacement run, and a resume after a real OS process exit. Each
// drives the Wails-bound App methods over the real Core and the in-process Host with the scripted local
// provider; no model request leaves the process.

import (
	"context"
	"encoding/json"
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
