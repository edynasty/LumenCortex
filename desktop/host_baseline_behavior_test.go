package main

// Desktop behaviour fixtures for the Stable Host Contract migration (docs/desktop-2.0/host-integration/
// BASELINE.md). Each test drives the Wails-bound App methods exactly as the page does - through the
// real Go adapter, the real Core Engine and RunSupervisor, a real SQLite store and a scripted local
// provider (no model request leaves the process) - and asserts what the page observes: return values,
// the runtime events App emits, and the durable state a later call reads.
//
// Two classes, named in each test:
//   - INVARIANT: the Embedded Adapter (HP-P1) and the Daemon Client (HP-P2+) must keep it unchanged.
//   - EMBEDDED_ONLY: today's behaviour while Desktop owns the Engine. HP-02 (Owner decision pending)
//     is expected to change it; the fixture pins it so the change is deliberate and visible.
//
// Run them all with: scripts/with-local-core.sh go test -run 'TestHostBaseline' . ./internal/backend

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
	"time"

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

// pageEvents records the runtime events App emits to the page.
type pageEvents struct {
	mu     sync.Mutex
	events []backend.Event
}

func (p *pageEvents) emit(_ context.Context, event backend.Event, _ uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, event)
}

// types returns the event types the page received for one session, in order.
func (p *pageEvents) types(sessionID string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, event := range p.events {
		if event.SessionID == sessionID {
			out = append(out, event.Type)
		}
	}
	return out
}

func (p *pageEvents) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.events)
}

// baselineApp is an App as Wails runs it: a lifecycle context that lives until shutdown, and the
// workspace opened through the bound OpenWorkspace, which also starts the page's event forwarder.
func baselineApp(t *testing.T, workspace string) (*App, *pageEvents) {
	t.Helper()
	page := &pageEvents{}
	app := NewApp()
	app.ctx = context.Background()
	app.emitHubEvent = func(context.Context, backend.HubEventNotice) {}
	app.emitRuntimeEvent = page.emit
	t.Cleanup(func() { app.shutdown(context.Background()) })
	if _, err := app.OpenWorkspace(workspace); err != nil {
		t.Fatal(err)
	}
	return app, page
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

// settledCount is the page's event count once no event has arrived for 100ms (at most 2s).
func settledCount(page *pageEvents) int {
	count := page.count()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		next := page.count()
		if next == count {
			return count
		}
		count = next
	}
	return count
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
	app, _ := baselineApp(t, workspace)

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
	app, _ := baselineApp(t, canonicalTempDir(t))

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
// call, reaches the provider, and the page receives the runtime events it branches on (run.started,
// session.complete, run.stopped, in that order); afterwards the reply is in the durable history, the
// session is completed and no run is active. The reply text arrives with the message re-read after
// session.complete, not as text deltas (M2-L18).
func TestHostBaseline_SES02_RunEventsAndReply(t *testing.T) {
	provider := newScriptedProvider(t, "baseline reply")
	baselineHome(t, provider.catalog())
	app, page := baselineApp(t, canonicalTempDir(t))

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
	waitFor(t, "run.stopped to reach the page", func() bool {
		return slices.Contains(page.types(session.ID), "run.stopped")
	})
	if got := page.types(session.ID); !containsInOrder(got, []string{"run.started", "session.complete", "run.stopped"}) {
		t.Fatalf("the page received %v, want run.started, session.complete, run.stopped in order", got)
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
// "cancelled", and the page receives session.interrupted then run.stopped.
func TestHostBaseline_SES03_CancelInterrupts(t *testing.T) {
	provider := newScriptedProvider(t, "never sent")
	baselineHome(t, provider.catalog())
	app, page := baselineApp(t, canonicalTempDir(t))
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
	waitFor(t, "run.stopped to reach the page", func() bool { return slices.Contains(page.types(session.ID), "run.stopped") })
	if got := page.types(session.ID); !containsInOrder(got, []string{"run.started", "session.interrupted", "run.stopped"}) {
		t.Fatalf("the page received %v, want run.started, session.interrupted, run.stopped in order", got)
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
	first, _ := baselineApp(t, workspace)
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

	second, page := baselineApp(t, workspace)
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
		return slices.Contains(page.types(session.ID), "run.stopped") && !activeRun(t, second, session.ID)
	})
	text := messageText(t, second, session.ID)
	replies := assistantText(t, second, session.ID)
	if sessionStatus(t, second, session.ID) != "completed" || !strings.Contains(text, "and once more") ||
		!strings.Contains(replies, "first reply") || !strings.Contains(replies, "second reply") {
		t.Fatalf("the continued turn: status %q, requests %d, history %s", sessionStatus(t, second, session.ID), provider.requests.Load(), text)
	}
}

// TestHostBaseline_LIFE01_ProjectSwitchStopsTheRun (EMBEDDED_ONLY, HP-02): switching project replaces the
// Engine, so a run of the previous project is cancelled with it. Reopening that project shows the
// session interrupted with the cause kind "cancelled", and no active run. Under HP-02 option A a switch
// only detaches the view and the run continues in the daemon; this fixture then changes deliberately.
func TestHostBaseline_LIFE01_ProjectSwitchStopsTheRun(t *testing.T) {
	provider := newScriptedProvider(t, "never sent")
	baselineHome(t, provider.catalog())
	first := canonicalTempDir(t)
	app, _ := baselineApp(t, first)
	session := startHeldRun(t, app, provider, "a run across a project switch")

	if _, err := app.OpenWorkspace(canonicalTempDir(t)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the model request to be cancelled", func() bool { return provider.cancelled.Load() > 0 })
	if _, err := app.OpenWorkspace(first); err != nil {
		t.Fatal(err)
	}
	current, err := app.GetSession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if activeRun(t, app, session.ID) || current.Status != "interrupted" || errorKind(t, current) != "cancelled" {
		t.Fatalf("after a project switch the run's session is %q, cause %+v (active=%v); the Embedded host interrupts it as cancelled",
			current.Status, current.Cause, activeRun(t, app, session.ID))
	}
}

// TestHostBaseline_LIFE02_ShutdownStopsTheRun (EMBEDDED_ONLY, HP-02): quitting the app (the quit prompt
// warns about it, quit.go) cancels a run in flight; the next app over the project shows it interrupted
// with the cause kind "cancelled", and the closed window receives no further events. Under HP-02 option A an admitted run belongs to the daemon and survives Desktop exit.
func TestHostBaseline_LIFE02_ShutdownStopsTheRun(t *testing.T) {
	provider := newScriptedProvider(t, "never sent")
	baselineHome(t, provider.catalog())
	workspace := canonicalTempDir(t)
	app, page := baselineApp(t, workspace)
	session := startHeldRun(t, app, provider, "a run across a quit")
	if got := app.countActiveRuns(); got != 1 {
		t.Fatalf("the quit prompt would count %d runs, want 1", got)
	}

	// Counted before the quit, once what the held run already sent has arrived: a closed window must not
	// receive what the run emits while it is torn down.
	delivered := settledCount(page)
	app.shutdown(context.Background())
	waitFor(t, "the model request to be cancelled", func() bool { return provider.cancelled.Load() > 0 })

	next, _ := baselineApp(t, workspace)
	current, err := next.GetSession(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if activeRun(t, next, session.ID) || current.Status != "interrupted" || errorKind(t, current) != "cancelled" {
		t.Fatalf("after a quit the run's session is %q, cause %+v (active=%v); the Embedded host interrupts it as cancelled",
			current.Status, current.Cause, activeRun(t, next, session.ID))
	}
	if page.count() != delivered {
		t.Fatal("the closed window's page received events after shutdown")
	}
}
