package main

// These tests drive the Wails-bound App methods, not the backend beneath them: the binding chooses the
// context a call runs under, and a context the binding cancels on return must not end work Core is meant
// to keep running (DFR-01, DFR-02). They use the real Engine, a scripted provider (no model request leaves
// the process) and the host's python3.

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

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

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
	app := NewApp()
	app.ctx = context.Background()
	// Wails' EventsEmit needs the lifecycle context, which a test does not have: events are recorded
	// instead of emitted.
	app.emitHubEvent = func(context.Context, backend.HubEventNotice) {}
	app.emitRuntimeEvent = func(context.Context, backend.Event, uint64) {}
	t.Cleanup(func() { _ = app.backend.Close() })
	if _, err := app.backend.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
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
// timeout and well inside the kernel's wall budget: it completes and the kernel keeps its state.
func TestKernelConsoleCellIsBoundedByCoreNotTheCall(t *testing.T) {
	app, sessionID, kernel := evalApp(t)
	if kernel.Budget.WallSeconds < 30 {
		t.Fatalf("kernel wall budget %vs leaves no room for the cell", kernel.Budget.WallSeconds)
	}
	if _, err := app.ExecuteEvalKernel(sessionID, kernel.ID, "x = 41", nil, 0); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	result, err := app.ExecuteEvalKernel(sessionID, kernel.ID, "import time\ntime.sleep(11)\nx += 1\nprint(x)", nil, 0)
	if err != nil || result.Status != "completed" || result.Lost || strings.TrimSpace(result.Stdout) != "42" {
		t.Fatalf("an 11s cell inside a %vs wall budget ended after %s: err=%v status=%q state=%q error=%q stdout=%q",
			kernel.Budget.WallSeconds, time.Since(started).Round(time.Millisecond), err, result.Status, result.StateStatus, result.Error, result.Stdout)
	}
}

// TestKernelConsoleCellStopsAtShutdown keeps the app-close contract: a cell running through the binding is
// stopped when the app shuts down, not left to its wall budget.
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
