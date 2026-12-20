package main

// Desktop behaviour fixtures for the Stable Host Contract migration (docs/desktop-2.0/host-integration/
// BASELINE.md). Each test drives the Wails-bound App methods exactly as the page does - through the
// real Go adapter, the test's own managed lcx-go daemon (DT-08) and a scripted local provider (no model
// request leaves the machine) - and asserts what the page observes: return values and the durable state
// (rows and Host event history) a later call reads.
//
// Two classes, named in each test:
//   - INVARIANT: kept unchanged from the Embedded Adapter (HP-P1) through the Daemon Client (DT-08).
//   - DAEMON (HP-02 A): behaviour that changed deliberately with the daemon: a project switch or a quit
//     only detaches the window, and what the daemon admitted keeps running (LIFE-01/02).
//
// Run them all with: go test -run 'TestHostBaseline' . ./internal/backend

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
)

// scriptedProvider is an OpenAI-compatible endpoint: it answers the n-th request with the n-th reply (the
// last one repeats), or holds every request until released or until the caller cancels it.
type scriptedProvider struct {
	server    *httptest.Server
	hold      atomic.Bool
	requests  atomic.Int32
	cancelled atomic.Int32
	release   chan struct{}
	once      sync.Once
}

func newScriptedProvider(t *testing.T, replies ...string) *scriptedProvider {
	t.Helper()
	p := &scriptedProvider{release: make(chan struct{})}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		n := int(p.requests.Add(1))
		if p.hold.Load() {
			select {
			case <-p.release:
			case <-req.Context().Done():
				p.cancelled.Add(1)
				return
			}
		}
		replyStream(w, replies[min(n, len(replies))-1])
	}))
	t.Cleanup(p.server.Close)
	t.Cleanup(p.releaseAll)
	return p
}

func (p *scriptedProvider) releaseAll() { p.once.Do(func() { close(p.release) }) }

func (p *scriptedProvider) catalog() string {
	return fmt.Sprintf(`{"model": "test/a", "providers": {"test": {"name": "Test", "settings": {"baseURL": %q}, "models": {"a": {"name": "Model A", "modelID": "upstream-a", "limit": {"context": 65536, "output": 8192}}}}}}`, p.server.URL+"/v1")
}

// baselineHome isolates HOME and the global catalog for every App the test opens.
func baselineHome(t *testing.T, catalog string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home,
		"XDG_CONFIG_HOME": filepath.Join(home, "xdg"), "XDG_CACHE_HOME": filepath.Join(home, "cache"),
		"XDG_STATE_HOME": filepath.Join(home, "state"),
	} {
		t.Setenv(key, value)
	}
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT",
		"LCX_DEBUG_CONFIG", "LCX_EVAL_ENABLED", "LCX_EVAL_PYTHON", "LCX_EVAL_JAVASCRIPT"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	path := filepath.Join(home, "xdg", "lumencortex", "lumencortex.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// historyTypes lists the types of a session's durable run.* and session.* events, in order: what the
// page reads back from the Host (there is no in-process runtime event stream in the daemon session).
func historyTypes(t *testing.T, app *App, sessionID string) []string {
	t.Helper()
	var out []string
	for _, event := range runEvents(history(t, app, sessionID)) {
		out = append(out, event[:strings.IndexByte(event, '@')])
	}
	return out
}

// baselineApp is an App as Wails runs it: a lifecycle context that lives until shutdown, and the
// workspace opened through the bound OpenWorkspace.
func baselineApp(t *testing.T, workspace string) *App {
	t.Helper()
	app := newTestApp(t)
	app.ctx = context.Background()
	app.emitHubEvent = func(context.Context, backend.HubEventNotice) {}
	t.Cleanup(func() { app.shutdown(context.Background()) })
	if _, err := app.OpenWorkspace(workspace); err != nil {
		t.Fatal(err)
	}
	trust(t, app)
	return app
}

func activeRun(t *testing.T, app *App, sessionID string) bool {
	t.Helper()
	state, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(state.ActiveRuns, func(run backend.ActiveRun) bool { return run.SessionID == sessionID })
}

func sessionStatus(t *testing.T, app *App, sessionID string) string {
	t.Helper()
	session, err := app.GetSession(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return session.Status
}

func errorKind(t *testing.T, session backend.Session) string {
	t.Helper()
	if session.Cause == nil {
		return ""
	}
	return session.Cause.Kind
}

func messageText(t *testing.T, app *App, sessionID string) string {
	t.Helper()
	page, err := app.MessagePage(sessionID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, message := range page.Messages {
		all.Write(message.JSON)
		all.WriteByte('\n')
	}
	return all.String()
}

// assistantText is the text of the assistant rows of a session's history, so a reply is not found in
// the user's own message.
func assistantText(t *testing.T, app *App, sessionID string) string {
	t.Helper()
	page, err := app.MessagePage(sessionID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, message := range page.Messages {
		if message.Role == "assistant" {
			all.Write(message.JSON)
			all.WriteByte('\n')
		}
	}
	return all.String()
}

// containsInOrder reports whether want appears in got as a subsequence.
func containsInOrder(got, want []string) bool {
	next := 0
	for _, value := range got {
		if next < len(want) && value == want[next] {
			next++
		}
	}
	return next == len(want)
}

// startHeldRun starts a run whose model request the provider holds, and waits until it is in flight.
func startHeldRun(t *testing.T, app *App, provider *scriptedProvider, goal string) backend.Session {
	t.Helper()
	provider.hold.Store(true)
	session, err := app.CreateSession(goal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the model request to be in flight", func() bool { return provider.requests.Load() > 0 })
	if !activeRun(t, app, session.ID) {
		t.Fatal("a run with a model request in flight is not in GetState().activeRuns")
	}
	return session
}

// TestHostBaseline_WS01_OpenWorkspaceState (INVARIANT): opening a project answers with its canonical
// path and JSON arrays, never null, for sessions and active runs; GetState answers the same.
func TestHostBaseline_WS01_OpenWorkspaceState(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	baselineHome(t, provider.catalog())
	workspace := canonicalTempDir(t)
	app := baselineApp(t, workspace)

	state, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Workspace != workspace {
		t.Fatalf("workspace %q, want %q", state.Workspace, workspace)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"sessions", "activeRuns"} {
		if string(wire[key]) != "[]" {
			t.Errorf("%s is %s on the wire, want []", key, wire[key])
		}
	}
	reopened, err := app.OpenWorkspace(workspace)
	if err != nil || reopened.Workspace != workspace {
		t.Fatalf("reopening the same project answered %q, %v", reopened.Workspace, err)
	}
}

// TestHostBaseline_SES01_SessionCreateListReadPatch (INVARIANT): a created session is listed, reads back
// as created, and keeps a UI metadata patch.
func TestHostBaseline_SES01_SessionCreateListReadPatch(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))

	session, err := app.CreateSession("a baseline session")
	if err != nil {
		t.Fatal(err)
	}
	if session.ID == "" || session.Status != "created" || session.Goal != "a baseline session" {
		t.Fatalf("created session %+v", session)
	}
	page, err := app.ListSessions(50, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(page.Sessions, func(s backend.Session) bool { return s.ID == session.ID }) {
		t.Fatalf("ListSessions does not list %s", session.ID)
	}
	title := "renamed by the page"
	patched, err := app.UpdateSessionUI(session.ID, backend.SessionUIPatch{Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	reread, err := app.GetSession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !patched.Written || patched.Session == nil || patched.Session.Title != title || reread.Title != title {
		t.Fatalf("the UI patch did not persist: patched %+v, reread %+v", patched, reread)
	}
}

// TestHostBaseline_SES02_RunEventsAndReply (INVARIANT): a run started through the binding outlives the
// call, reaches the provider, and the Host history carries the events the page branches on (run.started,
// session.complete, run.stopped, in that order); afterwards the reply is in the durable history, the
// session is completed and no run is active. The reply text arrives with the message re-read after
// session.complete, not as text deltas (M2-L18).
func TestHostBaseline_SES02_RunEventsAndReply(t *testing.T) {
	provider := newScriptedProvider(t, "baseline reply")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))

	session, err := app.CreateSession("answer the page")
	if err != nil {
		t.Fatal(err)
	}
	started, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "workspace", MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	if started.SessionID != session.ID || started.RunID == "" {
		t.Fatalf("StartAgent answered %+v", started)
	}
	waitFor(t, "the run to complete", func() bool {
		return !activeRun(t, app, session.ID) && sessionStatus(t, app, session.ID) == "completed"
	})
	waitFor(t, "run.stopped in the history", func() bool {
		return slices.Contains(historyTypes(t, app, session.ID), "run.stopped")
	})
	if got := historyTypes(t, app, session.ID); !containsInOrder(got, []string{"run.started", "session.complete", "run.stopped"}) {
		t.Fatalf("the history holds %v, want run.started, session.complete, run.stopped in order", got)
	}
	if text := assistantText(t, app, session.ID); !strings.Contains(text, "baseline reply") {
		t.Fatalf("the reply is not in the history: %s", messageText(t, app, session.ID))
	}
	if provider.requests.Load() == 0 {
		t.Fatal("the run completed without a model request")
	}
}

// TestHostBaseline_SES03_CancelInterrupts (INVARIANT): the page's Stop (CancelSubtree) ends the run: the
// model request is cancelled, no run stays active, the session is interrupted with the cause kind
// "cancelled", and the history carries session.interrupted then run.stopped.
func TestHostBaseline_SES03_CancelInterrupts(t *testing.T) {
	provider := newScriptedProvider(t, "never sent")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	session := startHeldRun(t, app, provider, "a run the page stops")

	outcome, err := app.CancelSubtree(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(outcome.Requested, session.ID) {
		t.Fatalf("CancelSubtree answered %+v, which does not name the session as requested", outcome)
	}
	waitFor(t, "the run to stop", func() bool { return !activeRun(t, app, session.ID) })
	waitFor(t, "the model request to be cancelled", func() bool { return provider.cancelled.Load() > 0 })
	current, err := app.GetSession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != "interrupted" || errorKind(t, current) != "cancelled" {
		t.Fatalf("a stopped run left status %q, cause %+v; want interrupted / cancelled", current.Status, current.Cause)
	}
	waitFor(t, "run.stopped in the history", func() bool { return slices.Contains(historyTypes(t, app, session.ID), "run.stopped") })
	if got := historyTypes(t, app, session.ID); !containsInOrder(got, []string{"run.started", "session.interrupted", "run.stopped"}) {
		t.Fatalf("the history holds %v, want run.started, session.interrupted, run.stopped in order", got)
	}
}

// TestHostBaseline_SES04_ResumeInANewApp (INVARIANT): a session and its history survive the app; a
// new App over the same project lists it with the same status and reply, and continues it with a second
// turn whose reply joins the same history. Both Apps run in this OS process; the resume after a real
// process exit is TestHBS08_SES04_ResumeAfterAProcessExit.
func TestHostBaseline_SES04_ResumeInANewApp(t *testing.T) {
	provider := newScriptedProvider(t, "first reply", "second reply")
	baselineHome(t, provider.catalog())
	workspace := canonicalTempDir(t)
	first := baselineApp(t, workspace)
	session, err := first.CreateSession("a session that outlives the app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.StartAgent(session.ID, backend.AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first turn to complete", func() bool {
		return sessionStatus(t, first, session.ID) == "completed" && !activeRun(t, first, session.ID)
	})
	first.shutdown(context.Background())

	second := baselineApp(t, workspace)
	stoppedBefore := strings.Count(strings.Join(historyTypes(t, second, session.ID), " "), "run.stopped")
	listedPage, err := second.ListSessions(50, "")
	if err != nil {
		t.Fatal(err)
	}
	listed := listedPage.Sessions
	if !slices.ContainsFunc(listed, func(s backend.Session) bool { return s.ID == session.ID && s.Status == "completed" }) {
		t.Fatalf("the reopened project does not list %s as completed: %+v", session.ID, listed)
	}
	if text := assistantText(t, second, session.ID); !strings.Contains(text, "first reply") {
		t.Fatalf("the history did not survive the app: %s", text)
	}
	if _, err := second.ContinueAgent(session.ID, "and once more", backend.AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the continued turn to complete", func() bool {
		return strings.Count(strings.Join(historyTypes(t, second, session.ID), " "), "run.stopped") > stoppedBefore && !activeRun(t, second, session.ID)
	})
	text := messageText(t, second, session.ID)
	replies := assistantText(t, second, session.ID)
	if sessionStatus(t, second, session.ID) != "completed" || !strings.Contains(text, "and once more") ||
		!strings.Contains(replies, "first reply") || !strings.Contains(replies, "second reply") {
		t.Fatalf("the continued turn: status %q, requests %d, history %s", sessionStatus(t, second, session.ID), provider.requests.Load(), text)
	}
}

// keepsRunning asserts that a held run of the project survived what the window did: back on the project,
// the run is still active with its one model request uncancelled, and once the provider answers it
// completes in the daemon with that reply.
func keepsRunning(t *testing.T, app *App, provider *scriptedProvider, sessionID string) {
	t.Helper()
	if !activeRun(t, app, sessionID) || provider.cancelled.Load() != 0 || provider.requests.Load() != 1 {
		t.Fatalf("the run did not survive: active=%v, status %q, %d requests, %d cancelled",
			activeRun(t, app, sessionID), sessionStatus(t, app, sessionID), provider.requests.Load(), provider.cancelled.Load())
	}
	provider.releaseAll()
	waitFor(t, "the kept run to complete", func() bool {
		return sessionStatus(t, app, sessionID) == "completed" && !activeRun(t, app, sessionID)
	})
	if text := assistantText(t, app, sessionID); !strings.Contains(text, "reply after the detach") || provider.cancelled.Load() != 0 {
		t.Fatalf("the kept run's history %s, %d cancelled requests", text, provider.cancelled.Load())
	}
}

// TestHostBaseline_LIFE01_ProjectSwitchKeepsTheRun (DAEMON, HP-02 A): switching project only releases the
// window's attachment; the daemon keeps the previous project's run, and reopening that project shows it
// still running until it completes normally.
func TestHostBaseline_LIFE01_ProjectSwitchKeepsTheRun(t *testing.T) {
	provider := newScriptedProvider(t, "reply after the detach")
	baselineHome(t, provider.catalog())
	first := canonicalTempDir(t)
	app := baselineApp(t, first)
	session := startHeldRun(t, app, provider, "a run across a project switch")

	state, err := app.OpenWorkspace(canonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.ActiveRuns) != 0 {
		t.Fatalf("the other project reports runs: %+v", state.ActiveRuns)
	}
	if _, err := app.OpenWorkspace(first); err != nil {
		t.Fatal(err)
	}
	keepsRunning(t, app, provider, session.ID)
}

// TestHostBaseline_LIFE02_QuitKeepsTheRun (DAEMON, HP-02 A): quitting the app only releases its
// attachment; nothing asks first, and the next app over the project finds the run still running in the
// daemon until it completes normally.
func TestHostBaseline_LIFE02_QuitKeepsTheRun(t *testing.T) {
	provider := newScriptedProvider(t, "reply after the detach")
	baselineHome(t, provider.catalog())
	workspace := canonicalTempDir(t)
	app := baselineApp(t, workspace)
	session := startHeldRun(t, app, provider, "a run across a quit")

	app.shutdown(context.Background())
	if app.backend.WorkspacePath() != "" {
		t.Fatalf("the quit left the workspace attached: %q", app.backend.WorkspacePath())
	}
	keepsRunning(t, baselineApp(t, workspace), provider, session.ID)
}
