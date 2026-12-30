package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestUpdateBindingsRejectUnverifiedInstall(t *testing.T) {
	app := newTestApp(t)
	defer app.shutdown(t.Context())
	before := app.GetUpdateState()
	if before.Phase != "idle" || before.CurrentVersion != appVersion {
		t.Fatalf("unexpected update state: %+v", before)
	}
	for _, action := range []string{"download", "install", "confirm", "https://untrusted.invalid/update.zip"} {
		if _, err := app.UpdateAction(action); err == nil || app.GetUpdateState() != before {
			t.Fatalf("accepted %q without a verified release", action)
		}
	}
}

// These tests drive the Wails-bound App methods, not the backend beneath them: the binding chooses the
// context a call runs under, and a context the binding cancels on return must not end work Core is meant
// to keep running (DFR-01, DFR-02). They use the real Engine, a scripted provider (no model request leaves
// the process) and the host's python3.
// isolatedApp gives the App a private HOME and global catalog plus env, opens a workspace in a temporary
// directory, and stands in for Wails' OnStartup context, which is never cancelled before shutdown.
func isolatedApp(t *testing.T, catalog string, env map[string]string) *App {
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
	for key, value := range env {
		t.Setenv(key, value)
	}
	path := filepath.Join(home, "xdg", "lumencortex", "lumencortex.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
	app := newTestApp(t)
	app.ctx = context.Background()
	// Wails' EventsEmit needs the lifecycle context, which a test does not have: events are recorded
	// instead of emitted.
	app.emitHubEvent = func(context.Context, backend.HubEventNotice) {}
	t.Cleanup(func() { _ = app.backend.Close() })
	if _, err := app.backend.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	trust(t, app)
	return app
}

func replyStream(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", text)
	fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func appActive(t *testing.T, app *App) bool {
	t.Helper()
	state, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	return len(state.ActiveRuns) > 0
}

// TestControlHubStartedRunOutlivesTheCall (formerly TestControlHubRetryRunOutlivesTheCall, DFR-01) drives
// a run-starting Hub verb through the binding: App.ControlHub returns, and the run it started still
// reaches the provider and completes. Since HB-D14 a top-level session's Hub retry is refused, so the
// run is started by the start verb with explicit limits.
func TestControlHubStartedRunOutlivesTheCall(t *testing.T) {
	var requests, cancelled atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		requests.Add(1)
		select {
		case <-release:
			replyStream(w, "done")
		case <-req.Context().Done():
			cancelled.Add(1)
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(releaseAll)
	app := isolatedApp(t, fmt.Sprintf(`{"model": "test/a", "providers": {"test": {"name": "Test", "settings": {"baseURL": %q}, "models": {"a": {"name": "Model A", "modelID": "upstream-a", "limit": {"context": 65536, "output": 8192}}}}}}`, server.URL+"/v1"), nil)

	session, err := app.CreateSession("hub retry through the binding")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{
		Policy: "workspace", MaxSteps: 4, Debug: &lcx.AgentDebugOptions{PauseOnStart: true},
	}); err != nil {
		t.Fatal(err)
	}
	var paused backend.HubViewAgent
	waitFor(t, "the run to pause", func() bool {
		view, err := app.GetHubView(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, agent := range view.Agents {
			if agent.SessionID == session.ID && agent.State == lcx.HubStatePaused {
				paused = agent
				return true
			}
		}
		return false
	})
	if outcome, err := app.ControlHub(backend.HubCommand{
		SessionID: session.ID, CommandID: "app-cancel", ExpectedRevision: paused.Revision, Verb: lcx.HubVerbCancel,
	}); err != nil || outcome.Status != lcx.HubAccepted {
		t.Fatalf("cancel %+v %v", outcome, err)
	}
	waitFor(t, "the cancelled run to stop", func() bool { return !appActive(t, app) })

	// The Hub's start verb with explicit limits: a top-level session's Hub retry is refused (HB-D14).
	outcome, err := app.ControlHub(backend.HubCommand{
		SessionID: session.ID, CommandID: "app-start", Verb: lcx.HubVerbStart,
		Args: json.RawMessage(`{"input":"continue","policy":"workspace","maxSteps":4}`),
	})
	if err != nil || outcome.Status != lcx.HubAccepted {
		t.Fatalf("start %+v %v", outcome, err)
	}
	waitFor(t, "the retried run to reach the provider or stop", func() bool {
		return requests.Load() > 0 || !appActive(t, app)
	})
	if requests.Load() == 0 || cancelled.Load() != 0 {
		current, _ := app.GetSession(session.ID)
		t.Fatalf("the run Retry started ended with App.ControlHub: requests=%d cancelled=%d status=%q",
			requests.Load(), cancelled.Load(), current.Status)
	}
	releaseAll()
	waitFor(t, "the retried run to finish", func() bool { return !appActive(t, app) })
	if current, err := app.GetSession(session.ID); err != nil || current.Status != "completed" {
		t.Fatalf("the retried run ended %q (%v), want completed", current.Status, err)
	}
}

// evalApp opens an App with Core execution explicitly enabled for the host's python3 and creates a
// Python kernel. A host without python3 skips: the point is the real kernel path.
func evalApp(t *testing.T) (*App, string, backend.EvalKernel) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 for the eval kernel")
	}
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`,
		map[string]string{"LCX_EVAL_ENABLED": "1", "LCX_EVAL_PYTHON": python})
	session, err := app.CreateSession("kernel console through the binding")
	if err != nil {
		t.Fatal(err)
	}
	kernel, err := app.CreateEvalKernel(session.ID, "python")
	if err != nil {
		t.Fatal(err)
	}
	return app, session.ID, kernel
}

// TestKernelConsoleCellIsBoundedByCoreNotTheCall runs a cell longer than the binding's 10s inspection
// timeout and well inside Core's default kernel wall budget: it completes and the kernel keeps its state.
func TestKernelConsoleCellIsBoundedByCoreNotTheCall(t *testing.T) {
	// The daemon's kernel view carries no budget; Core's default wall budget is well over the cell's 11s.
	app, sessionID, kernel := evalApp(t)
	if _, err := app.ExecuteEvalKernel(sessionID, kernel.ID, "x = 41", nil, 0); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	result, err := app.ExecuteEvalKernel(sessionID, kernel.ID, "import time\ntime.sleep(11)\nx += 1\nprint(x)", nil, 0)
	if err != nil || result.Status != "completed" || result.Lost || strings.TrimSpace(result.Stdout) != "42" {
		t.Fatalf("an 11s cell ended after %s: err=%v status=%q state=%q error=%q stdout=%q",
			time.Since(started).Round(time.Millisecond), err, result.Status, result.StateStatus, result.Error, result.Stdout)
	}
}

// TestKernelConsoleCellStopsAtShutdown keeps the app-close contract: a cell's binding call returns when
// the app shuts down instead of holding the closing app for the cell's wall budget (the kernel is the
// daemon's, LIFE-02).
func TestKernelConsoleCellStopsAtShutdown(t *testing.T) {
	app, sessionID, kernel := evalApp(t)
	type outcome struct {
		result backend.EvalKernelResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := app.ExecuteEvalKernel(sessionID, kernel.ID, "import time\ntime.sleep(90)", nil, 0)
		done <- outcome{result, err}
	}()
	waitFor(t, "the cell to run", func() bool {
		kernels, err := app.EvalKernels(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range kernels {
			if item.ID == kernel.ID && item.ActiveRequestID != "" {
				return true
			}
		}
		return false
	})
	stopped := time.Now()
	app.shutdown(context.Background())
	select {
	case got := <-done:
		if got.err == nil && got.result.Status == "completed" {
			t.Fatalf("the cell completed through a shutdown: %+v", got.result)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the cell was still running %s after shutdown", time.Since(stopped).Round(time.Second))
	}
}

// hubStreamRunning reports whether the window still holds a Hub stream.
func hubStreamRunning(app *App) bool {
	app.hubMu.Lock()
	defer app.hubMu.Unlock()
	return app.stopHubEvents != nil
}

// TestProjectSwitchStopsTheHubStream pins HB-06: opening a workspace replaces the engine the Hub
// stream was subscribed on, so the window must stop that stream itself. Left to the old engine's
// channel closing, the panel kept a subscription whose deliveries belonged to a workspace that was
// already closed.
func TestProjectSwitchStopsTheHubStream(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	session, err := app.CreateSession("a Hub stream across a project switch")
	if err != nil {
		t.Fatal(err)
	}
	started, err := app.StartHubEvents(session.ID, "")
	if err != nil || started == 0 {
		t.Fatalf("the stream did not start: started=%v err=%v", started, err)
	}
	if !hubStreamRunning(app) {
		t.Fatal("a started stream is not installed on the window")
	}
	if _, err := app.OpenWorkspace(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if hubStreamRunning(app) {
		t.Fatal("the previous project's Hub stream outlived the switch")
	}
	// The same project reopened keeps its engine (WS-01, HB-D01), so its stream is not stopped: it is
	// still subscribed on the engine that is open.
	moved, err := app.CreateSession("a Hub stream in the new project")
	if err != nil {
		t.Fatal(err)
	}
	if started, err := app.StartHubEvents(moved.ID, ""); err != nil || started == 0 {
		t.Fatalf("the stream did not restart: started=%v err=%v", started, err)
	}
	if _, err := app.OpenWorkspace(app.backend.WorkspacePath()); err != nil {
		t.Fatal(err)
	}
	if !hubStreamRunning(app) {
		t.Fatal("reopening the open project stopped its Hub stream")
	}
}

// TestHubStreamWithoutAWindowContextIsRefused pins HB-07: a notice that cannot reach the page must not
// vanish silently. Before the window's context exists (or once it is closed) StartHubEvents refuses, so
// the panel reads the view instead of believing it is live; and a notice that arrives after the context
// closes stops the stream, which the page reports as an end.
func TestHubStreamWithoutAWindowContextIsRefused(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	session, err := app.CreateSession("a Hub stream without a window")
	if err != nil {
		t.Fatal(err)
	}
	window := app.ctx
	app.ctx = nil
	if started, err := app.StartHubEvents(session.ID, ""); err == nil || started != 0 {
		t.Fatalf("a stream started with no window context: started=%v err=%v", started, err)
	}
	closed, cancel := context.WithCancel(context.Background())
	cancel()
	app.ctx = closed
	if started, err := app.StartHubEvents(session.ID, ""); err == nil || started != 0 {
		t.Fatalf("a stream started on a closed window: started=%v err=%v", started, err)
	}

	// A live stream delivers, and one whose window closes ends rather than dropping the notice. The
	// stream itself also delivers (its opening notice), so only the notices sent here are counted.
	var (
		mu        sync.Mutex
		delivered []backend.HubEventNotice
	)
	opened := make(chan struct{})
	var openOnce sync.Once
	app.emitHubEvent = func(_ context.Context, notice backend.HubEventNotice) {
		if notice.SessionID != "manual" {
			if notice.Opened {
				openOnce.Do(func() { close(opened) })
			}
			return
		}
		mu.Lock()
		defer mu.Unlock()
		delivered = append(delivered, notice)
	}
	app.ctx = window
	if started, err := app.StartHubEvents(session.ID, ""); err != nil || started == 0 {
		t.Fatalf("the stream did not start: started=%v err=%v", started, err)
	}
	// The window's context is changed below; the stream's own opening notice reads it, so it is awaited
	// first.
	<-opened
	app.emitHubNotice(backend.HubEventNotice{SessionID: "manual", Cursor: "c1.x"})
	mu.Lock()
	defer mu.Unlock()
	if len(delivered) != 1 || delivered[0].Cursor != "c1.x" {
		t.Fatalf("a deliverable notice did not reach the page: %+v", delivered)
	}
	app.ctx = closed
	mu.Unlock()
	app.emitHubNotice(backend.HubEventNotice{SessionID: "manual", Closed: true})
	// The stop runs off the delivering goroutine (a real notice arrives on the stream's own goroutine,
	// which the stop waits for), so it is awaited rather than assumed.
	waitFor(t, "the stream to stop after an undeliverable notice", func() bool { return !hubStreamRunning(app) })
	mu.Lock()
	if len(delivered) != 1 {
		t.Fatalf("a notice was emitted into a closed window: %+v", delivered)
	}
}

// Every stream StartHubEvents starts gets a new number, and each notice carries the number of the stream
// that produced it (DT04 §12.1): a page that started stream N ignores a late notice of a stream before N.
// The replaced stream delivers nothing after its replacement's first notice, and each stream numbers its
// own notices from 1 so the page can tell one it never received.
func TestHubStreamsAreNumberedAndAReplacedOneGoesQuiet(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	session, err := app.CreateSession("numbered Hub streams")
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu        sync.Mutex
		delivered []backend.HubEventNotice
	)
	app.emitHubEvent = func(_ context.Context, notice backend.HubEventNotice) {
		mu.Lock()
		delivered = append(delivered, notice)
		mu.Unlock()
	}
	notices := func() []backend.HubEventNotice {
		mu.Lock()
		defer mu.Unlock()
		return append([]backend.HubEventNotice(nil), delivered...)
	}
	openedBy := func(stream int64) bool {
		for _, n := range notices() {
			if n.Stream == stream && n.Opened {
				return true
			}
		}
		return false
	}
	first, err := app.StartHubEvents(session.ID, "")
	if err != nil || first == 0 {
		t.Fatalf("first stream: %v %v", first, err)
	}
	waitFor(t, "the first stream to open", func() bool { return openedBy(first) })
	second, err := app.StartHubEvents(session.ID, "")
	if err != nil || second <= first {
		t.Fatalf("second stream %d after %d: %v", second, first, err)
	}
	waitFor(t, "the second stream to open", func() bool { return openedBy(second) })
	if _, err := app.backend.ControlHub(context.Background(), backend.HubCommand{SessionID: session.ID, CommandID: "attach-n", Verb: lcx.HubVerbAttach}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the attach to reach the second stream", func() bool {
		for _, n := range notices() {
			if n.Stream == second && len(n.Events) > 0 {
				return true
			}
		}
		return false
	})
	seen := map[int64]int64{}
	secondStarted := false
	for _, n := range notices() {
		if n.Stream != first && n.Stream != second {
			t.Fatalf("a notice of an unknown stream %d: %+v", n.Stream, n)
		}
		if n.Stream == second {
			secondStarted = true
		} else if secondStarted {
			t.Fatalf("the replaced stream delivered after its replacement: %+v", n)
		}
		if n.Seq != seen[n.Stream]+1 {
			t.Fatalf("stream %d notice %d follows %d", n.Stream, n.Seq, seen[n.Stream])
		}
		seen[n.Stream] = n.Seq
	}
}

// A notice the stream itself delivers into a closed window stops the stream without deadlocking: the
// delivery runs on the stream's goroutine, and stopping waits for that goroutine to leave.
func TestUndeliverableNoticeFromTheStreamStopsIt(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	session, err := app.CreateSession("an undeliverable notice from the stream")
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	var openOnce sync.Once
	app.emitHubEvent = func(_ context.Context, notice backend.HubEventNotice) {
		if notice.Opened {
			openOnce.Do(func() { close(opened) })
		}
	}
	if started, err := app.StartHubEvents(session.ID, ""); err != nil || started == 0 {
		t.Fatalf("the stream did not start: started=%v err=%v", started, err)
	}
	<-opened
	// The window's context ends without the stream's own context ending: the next notice is undeliverable.
	closed, cancel := context.WithCancel(context.Background())
	cancel()
	app.ctx = closed
	if _, err := app.backend.ControlHub(context.Background(), backend.HubCommand{SessionID: session.ID, CommandID: "attach-1", Verb: lcx.HubVerbAttach}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stream to stop after an undeliverable notice", func() bool { return !hubStreamRunning(app) })
	// The stream's goroutine left (a stop that waited for itself would keep it, and its subscription,
	// forever).
	waitFor(t, "the stream's goroutine to leave", func() bool {
		buf := make([]byte, 1<<20)
		return !strings.Contains(string(buf[:runtime.Stack(buf, true)]), "backend.(*hubFeed).run")
	})
}

// R2-SOL-01 / Workpack A1 & A2:
// When OpenWorkspace switches from Workspace A to Workspace B, Runtime publishes B before App runs
// its teardown of A's resources. If B's Hub stream and PTY register before A's cleanup runs, A's
// cleanup MUST close ONLY A's resources (A's old PTY must be closed and not survive across projects)
// and MUST preserve B's Hub stream and B's PTY intact.
func TestR3A1_NewOwnerResourcesSurviveOldCleanupAndOldTerminalCloses(t *testing.T) {
	p := newScriptedProvider(t, "fixture reply")
	baselineHome(t, p.catalog())

	wsA := canonicalTempDir(t)
	wsB := canonicalTempDir(t)
	a := baselineApp(t, wsA)
	quietTerminals(t, a)

	// Open resources owned by Workspace A (generation 1).
	sessA, err := a.CreateSession("A session")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartHubEvents(sessA.ID, ""); err != nil {
		t.Fatal(err)
	}
	termA := attached(t, a, func() (string, error) { return a.TerminalStart("", 80, 24) })
	if err := a.TerminalResize(termA, 90, 25); err != nil {
		t.Fatalf("termA should be alive on A: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var released bool
	releaseOpen := func() {
		if !released {
			released = true
			close(release)
		}
	}
	defer releaseOpen()

	a.afterBackendOpenHook = func(path string) {
		if path == wsB {
			close(entered)
			<-release
		}
	}

	opened := make(chan error, 1)
	go func() {
		_, err := a.OpenWorkspace(wsB)
		opened <- err
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("OpenWorkspace(B) did not reach post-backend-open barrier")
	}

	// Register B's Hub stream and B's PTY after Runtime published B, before A's cleanup runs.
	sessB, err := a.CreateSession("B session")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartHubEvents(sessB.ID, ""); err != nil {
		t.Fatal(err)
	}
	trust(t, a)
	termB := attached(t, a, func() (string, error) { return a.TerminalStart("", 80, 24) })
	if state, err := a.GetState(); err != nil || state.Workspace != wsB || !hubStreamRunning(a) {
		t.Fatalf("B not active before cleanup: ws=%q err=%v hub=%v", state.Workspace, err, hubStreamRunning(a))
	}

	releaseOpen()
	select {
	case err := <-opened:
		if err != nil {
			t.Fatalf("OpenWorkspace(B): %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OpenWorkspace(B) did not complete")
	}

	if !hubStreamRunning(a) {
		t.Fatal("old workspace cleanup closed B's active Hub stream")
	}
	if err := a.TerminalResize(termB, 100, 30); err != nil {
		t.Fatalf("old workspace cleanup closed B's PTY (%s): %v", termB, err)
	}
	if err := a.TerminalResize(termA, 100, 30); err == nil {
		t.Fatalf("old workspace A's PTY (%s) survived cross-workspace switch to B", termA)
	}
}

// Workpack A5:
// If StopHubEvents() runs while an earlier StartHubEvents() is still in flight after SubscribeHubEventsOwned
// returned, the late-returning subscribe MUST NOT become the active Hub stream owner (must close cleanly),
// and MUST NOT disturb a newer generation's active stream.
func TestR3A5_LateSubscribeAfterStopDoesNotRegisterOrDisturbNewOwner(t *testing.T) {
	p := newScriptedProvider(t, "fixture reply")
	baselineHome(t, p.catalog())

	wsA := canonicalTempDir(t)
	wsB := canonicalTempDir(t)
	a := baselineApp(t, wsA)
	quietTerminals(t, a)

	sessA, err := a.CreateSession("A late sub")
	if err != nil {
		t.Fatal(err)
	}

	// Case 1: StopHubEvents runs while StartHubEvents is in flight -> late subscribe must NOT install.
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce bool
	unlock := func() {
		if !releaseOnce {
			releaseOnce = true
			close(release)
		}
	}
	defer unlock()
	a.afterHubSubscribeHook = func(stream int64) {
		if stream == 1 {
			close(entered)
			<-release
		}
	}

	type startRes struct {
		id  int64
		err error
	}
	subDone := make(chan startRes, 1)
	go func() {
		id, err := a.StartHubEvents(sessA.ID, "")
		subDone <- startRes{id: id, err: err}
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("StartHubEvents did not reach afterHubSubscribeHook")
	}

	a.StopHubEvents()
	unlock()

	res := <-subDone
	if res.err == nil || res.id != 0 {
		t.Fatalf("late subscribe installed after StopHubEvents: id=%d err=%v", res.id, res.err)
	}
	if hubStreamRunning(a) {
		t.Fatal("hub stream active after StopHubEvents + late subscribe")
	}

	// Case 2: Late subscribe from generation A finishes after switching to B and opening B's stream ->
	// must NOT register and must NOT stop B's stream.
	entered2 := make(chan struct{})
	release2 := make(chan struct{})
	var rel2Once bool
	unlock2 := func() {
		if !rel2Once {
			rel2Once = true
			close(release2)
		}
	}
	defer unlock2()
	a.afterHubSubscribeHook = func(stream int64) {
		if stream == 2 {
			close(entered2)
			<-release2
		}
	}

	subADone := make(chan startRes, 1)
	go func() {
		id, err := a.StartHubEvents(sessA.ID, "")
		subADone <- startRes{id: id, err: err}
	}()

	select {
	case <-entered2:
	case <-time.After(5 * time.Second):
		t.Fatal("second StartHubEvents did not reach hook")
	}

	if _, err := a.OpenWorkspace(wsB); err != nil {
		unlock2()
		t.Fatalf("OpenWorkspace(wsB): %v", err)
	}
	sessB, err := a.CreateSession("B owner stream")
	if err != nil {
		unlock2()
		t.Fatal(err)
	}
	streamB, err := a.StartHubEvents(sessB.ID, "")
	if err != nil || streamB == 0 {
		unlock2()
		t.Fatalf("B StartHubEvents: stream=%d err=%v", streamB, err)
	}

	unlock2()
	resA := <-subADone
	if resA.err == nil || resA.id != 0 {
		t.Fatalf("late gen-A subscribe succeeded after switch to B: id=%d err=%v", resA.id, resA.err)
	}
	if !hubStreamRunning(a) {
		t.Fatal("late gen-A subscribe stopped gen-B active Hub stream")
	}
	a.hubMu.Lock()
	activeStream := a.hubActiveStream
	activeGen := a.hubOwnerGen
	a.hubMu.Unlock()
	if activeStream != streamB || activeGen != a.backend.Generation() {
		t.Fatalf("active stream/gen corrupted: stream=%d (want %d), gen=%d (want %d)", activeStream, streamB, activeGen, a.backend.Generation())
	}
}

// SR-01: App.OpenWorkspace must serialize workspace-generation ownership across reading previous/generation,
// calling backend.OpenWorkspace, and tearing down / restarting Hub streams, terminals, and the event
// forwarder. Without App-level serialization, an earlier OpenWorkspace(A) that pauses after
// backend.OpenWorkspace can wake up after OpenWorkspace(B) has completed and tear down B's Hub stream
// and terminals.
func TestSR01_AppOpenWorkspaceSerializesCleanupAcrossConcurrentOpens(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	wsA := t.TempDir()
	wsB := t.TempDir()

	hookEntered := make(chan struct{})
	releaseHook := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseHook) }) }
	t.Cleanup(release)

	var hookOnce sync.Once
	app.afterBackendOpenHook = func(path string) {
		if path == wsA {
			hookOnce.Do(func() {
				close(hookEntered)
				<-releaseHook
			})
		}
	}

	openADone := make(chan error, 1)
	go func() {
		_, err := app.OpenWorkspace(wsA)
		openADone <- err
	}()

	select {
	case <-hookEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("OpenWorkspace(A) did not reach post-backend hook")
	}

	openBDone := make(chan error, 1)
	go func() {
		_, err := app.OpenWorkspace(wsB)
		openBDone <- err
	}()

	// If OpenWorkspace is NOT serialized at App level, OpenWorkspace(B) completes while OpenWorkspace(A)
	// is still paused before its cleanup; B opens a Hub stream, and releasing A kills B's Hub stream!
	// If OpenWorkspace IS serialized at App level, OpenWorkspace(B) blocks until A finishes cleanup, then
	// runs cleanly and owns the active workspace and Hub stream.
	select {
	case err := <-openBDone:
		if err != nil {
			release()
			t.Fatalf("OpenWorkspace(B): %v", err)
		}
		// B completed concurrently while A was paused before cleanup! Install a Hub stream on B, then
		// let A resume its stale cleanup to prove the exact race defect.
		sessB, err := app.CreateSession("B stream")
		if err != nil {
			release()
			t.Fatal(err)
		}
		if _, err := app.StartHubEvents(sessB.ID, ""); err != nil {
			release()
			t.Fatal(err)
		}
		if !hubStreamRunning(app) {
			release()
			t.Fatal("B Hub stream not installed")
		}
		release()
		if err := <-openADone; err != nil {
			t.Fatalf("OpenWorkspace(A): %v", err)
		}
		if !hubStreamRunning(app) {
			t.Fatal("stale OpenWorkspace(A) tore down OpenWorkspace(B)'s Hub stream")
		}
		t.Fatal("OpenWorkspace(B) ran concurrently with OpenWorkspace(A)'s uncommitted App cleanup")
	case <-time.After(150 * time.Millisecond):
		// B is properly serialized behind A's lifecycle lock; let A finish, then B completes cleanly.
		release()
		select {
		case err := <-openADone:
			if err != nil {
				t.Fatalf("OpenWorkspace(A): %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("OpenWorkspace(A) did not finish")
		}
		select {
		case err := <-openBDone:
			if err != nil {
				t.Fatalf("OpenWorkspace(B): %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("OpenWorkspace(B) did not finish")
		}
	}

	// Now start a Hub stream on B (the final active workspace) and verify B owns the workspace cleanly.
	sessB, err := app.CreateSession("B active session")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartHubEvents(sessB.ID, ""); err != nil {
		t.Fatal(err)
	}
	if !hubStreamRunning(app) {
		t.Fatal("B Hub stream should be running")
	}
	state, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 1 || state.Sessions[0].ID != sessB.ID {
		t.Fatalf("unexpected final workspace state: %+v", state.Sessions)
	}
}

// SR-01: App.shutdown must serialize against in-flight OpenWorkspace so shutdown never leaves a leaked
// event forwarder, Hub stream, terminal, or reopened Engine, and any OpenWorkspace arriving after
// shutdown is rejected cleanly.
func TestSR01_AppShutdownSerializesWithOpenWorkspaceAndRejectsLateOpen(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	wsA := t.TempDir()

	hookEntered := make(chan struct{})
	releaseHook := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseHook) }) }
	t.Cleanup(release)

	app.afterBackendOpenHook = func(path string) {
		if path == wsA {
			close(hookEntered)
			<-releaseHook
		}
	}

	openDone := make(chan error, 1)
	go func() {
		_, err := app.OpenWorkspace(wsA)
		openDone <- err
	}()

	select {
	case <-hookEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("OpenWorkspace did not reach hook")
	}

	shutdownDone := make(chan struct{})
	go func() {
		app.shutdown(context.Background())
		close(shutdownDone)
	}()

	// Before SR-01 fix, shutdown does not wait for OpenWorkspace's App-level lifecycle lock and returns
	// immediately, after which OpenWorkspace resumes and leaks forwarder/state or runs on a closed app.
	select {
	case <-shutdownDone:
		release()
		<-openDone
		t.Fatal("shutdown returned while OpenWorkspace was still inside App lifecycle transition")
	case <-time.After(150 * time.Millisecond):
		release()
		select {
		case <-openDone:
		case <-time.After(10 * time.Second):
			t.Fatal("OpenWorkspace did not complete")
		}
		select {
		case <-shutdownDone:
		case <-time.After(10 * time.Second):
			t.Fatal("shutdown did not complete after OpenWorkspace finished")
		}
	}

	// Verify everything is torn down after shutdown.
	if app.backend.WorkspacePath() != "" {
		t.Fatalf("backend workspace still open after shutdown: %q", app.backend.WorkspacePath())
	}
	if hubStreamRunning(app) {
		t.Fatal("Hub stream still running after shutdown")
	}
	// A late OpenWorkspace after shutdown must be refused cleanly without opening an Engine.
	if _, err := app.OpenWorkspace(t.TempDir()); err == nil {
		t.Fatal("OpenWorkspace succeeded after shutdown")
	}
	if app.backend.WorkspacePath() != "" {
		t.Fatalf("late OpenWorkspace opened workspace after shutdown: %q", app.backend.WorkspacePath())
	}
	// Ensure StartHubEvents also refuses cleanly after shutdown.
	if started, err := app.StartHubEvents("any", ""); err == nil || started != 0 {
		t.Fatalf("StartHubEvents succeeded after shutdown: started=%d err=%v", started, err)
	}
	_ = backend.ErrNoWorkspace
}
