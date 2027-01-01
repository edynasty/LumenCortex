package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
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

// The watched thread's run reaches the page as runtime:event, stamped with the owning generation; a
// workspace switch stops the stream so nothing of the departed project reaches the page.
func TestWatchSessionEventsForwardsTheThreadsRunAndStopsOnSwitch(t *testing.T) {
	provider := newScriptedProvider(t, "watched reply")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	var mu sync.Mutex
	var got []runtimeEvent
	app.emitRuntimeEvent = func(_ context.Context, event runtimeEvent) {
		mu.Lock()
		got = append(got, event)
		mu.Unlock()
	}
	events := func() []runtimeEvent {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
	session, err := app.CreateSession("a watched thread")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.WatchSessionEvents(session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	generation := app.backend.Generation()
	waitFor(t, "the run's completion on runtime:event", func() bool {
		return slices.ContainsFunc(events(), func(e runtimeEvent) bool { return e.Type == "session.complete" })
	})
	var last int64
	for _, event := range events() {
		if event.SessionID != session.ID || event.WorkspaceGeneration != generation || event.Seq <= last || event.At == "" {
			t.Fatalf("forwarded event %+v (generation %d, previous seq %d)", event, generation, last)
		}
		last = event.Seq
	}

	if _, err := app.OpenWorkspace(canonicalTempDir(t)); err != nil {
		t.Fatal(err)
	}
	app.watch.mu.Lock()
	running := app.watch.stop != nil
	app.watch.mu.Unlock()
	if running {
		t.Fatal("the departed project's session stream is still installed")
	}
}

func TestWatchSessionEventsReplacesEndedStreamAndIgnoresLateClose(t *testing.T) {
	provider := newScriptedProvider(t, "after reset")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	events := recordRuntimeEvents(app)
	session, err := app.CreateSession("recover a watch")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.WatchSessionEvents(session.ID); err != nil {
		t.Fatal(err)
	}
	app.watch.mu.Lock()
	stream, gen := app.watch.active, app.watch.ownerGen
	app.watch.mu.Unlock()
	ended := backend.HubEventNotice{SessionID: session.ID, Closed: true, Reset: true, End: backend.HubEndResync}
	app.emitWatched(t.Context(), stream, gen, ended)
	if !hasRuntimeEvent(events(), session.ID, "watch.resync") {
		t.Fatal("the page was not told to rebuild from Core")
	}
	if err := app.WatchSessionEvents(session.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "recovery tail", func() bool { return hasRuntimeEvent(events(), session.ID, "watch.refresh") })
	app.emitWatched(t.Context(), stream, gen, ended)
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "run on replacement stream", func() bool { return hasRuntimeEvent(events(), session.ID, "run.stopped") })
}

// recordRuntimeEvents collects what the App forwards as runtime:event.
func recordRuntimeEvents(app *App) func() []runtimeEvent {
	var mu sync.Mutex
	var got []runtimeEvent
	app.emitRuntimeEvent = func(_ context.Context, event runtimeEvent) {
		mu.Lock()
		got = append(got, event)
		mu.Unlock()
	}
	return func() []runtimeEvent {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// holdSessionSubscribe parks WatchSessionEvents(sessionID) after its subscribe returns and before it
// installs: parked is closed once it waits, release lets it go on.
func holdSessionSubscribe(t *testing.T, sessionID string) (parked <-chan struct{}, release func()) {
	t.Helper()
	reached, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	afterSessionSubscribeHook = func(id string) {
		if id == sessionID {
			close(reached)
			<-gate
		}
	}
	t.Cleanup(func() { release(); afterSessionSubscribeHook = nil })
	return reached, release
}

func hasRuntimeEvent(events []runtimeEvent, sessionID, eventType string) bool {
	return slices.ContainsFunc(events, func(e runtimeEvent) bool { return e.SessionID == sessionID && e.Type == eventType })
}

func watchState(app *App) (session string, installed bool) {
	app.watch.mu.Lock()
	defer app.watch.mu.Unlock()
	return app.watch.session, app.watch.stop != nil
}

// runUnwatched runs an agent turn on sessionID and waits until the daemon has recorded its completion.
func runUnwatched(t *testing.T, app *App, sessionID string) {
	t.Helper()
	if _, err := app.StartAgent(sessionID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the unwatched run's completion in history", func() bool {
		return slices.Contains(historyTypes(t, app, sessionID), "session.complete")
	})
}

// A switch to a session the daemon refuses leaves the installed stream delivering, and switching back
// to it keeps it (NEON-W3S3-01 A).
func TestWatchSessionEventsFailedSwitchKeepsTheInstalledStream(t *testing.T) {
	provider := newScriptedProvider(t, "still watched")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	events := recordRuntimeEvents(app)
	s1, err := app.CreateSession("watched through a failed switch")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.WatchSessionEvents(s1.ID); err != nil {
		t.Fatal(err)
	}
	if err := app.WatchSessionEvents("ses_missing_neon_w3s3_01"); err == nil {
		t.Fatal("watching a missing session succeeded")
	}
	if err := app.WatchSessionEvents(s1.ID); err != nil {
		t.Fatalf("switching back to the watched session: %v", err)
	}
	if _, err := app.StartAgent(s1.ID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the watched run's end on runtime:event", func() bool {
		return hasRuntimeEvent(events(), s1.ID, "run.stopped")
	})
	var forwarded []string
	for _, event := range events() {
		if event.SessionID != s1.ID {
			t.Fatalf("forwarded another session's event %+v", event)
		}
		if strings.HasPrefix(event.Type, "run.") || strings.HasPrefix(event.Type, "session.") {
			forwarded = append(forwarded, event.Type)
		}
	}
	// Everything the daemon recorded from the run's start on reached the page (session.start predates the watch).
	recorded := historyTypes(t, app, s1.ID)
	if start := slices.Index(recorded, "run.started"); start < 0 || !slices.Equal(forwarded, recorded[start:]) {
		t.Fatalf("forwarded %v, the daemon recorded %v", forwarded, recorded)
	}
}

// S1 -> S2 (still subscribing) -> S1: the late S2 subscribe is superseded and S1 stays the watched
// stream (NEON-W3S3-01 B).
func TestWatchSessionEventsSwitchBackSupersedesAnInFlightSwitch(t *testing.T) {
	provider := newScriptedProvider(t, "s1 or s2")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	events := recordRuntimeEvents(app)
	s1, err := app.CreateSession("s1")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := app.CreateSession("s2")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.WatchSessionEvents(s1.ID); err != nil {
		t.Fatal(err)
	}
	parked, release := holdSessionSubscribe(t, s2.ID)
	late := make(chan error, 1)
	go func() { late <- app.WatchSessionEvents(s2.ID) }()
	<-parked
	if err := app.WatchSessionEvents(s1.ID); err != nil {
		t.Fatalf("switching back to s1: %v", err)
	}
	release()
	if err := <-late; err == nil {
		t.Fatal("the late s2 subscribe installed after the switch back to s1")
	}
	if session, installed := watchState(app); session != s1.ID || !installed {
		t.Fatalf("watched %q (installed %v), want %q", session, installed, s1.ID)
	}
	runUnwatched(t, app, s2.ID)
	if _, err := app.StartAgent(s1.ID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "s1's completion on runtime:event", func() bool {
		return hasRuntimeEvent(events(), s1.ID, "session.complete")
	})
	for _, event := range events() {
		if event.SessionID != s1.ID {
			t.Fatalf("forwarded %+v while s1 is watched", event)
		}
	}
}

// WatchSessionEvents("") while an S2 subscribe is in flight: the late S2 does not install
// (NEON-W3S3-01 C).
func TestWatchSessionEventsStopSupersedesAnInFlightSwitch(t *testing.T) {
	provider := newScriptedProvider(t, "nobody watches")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	events := recordRuntimeEvents(app)
	s1, err := app.CreateSession("s1")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := app.CreateSession("s2")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.WatchSessionEvents(s1.ID); err != nil {
		t.Fatal(err)
	}
	parked, release := holdSessionSubscribe(t, s2.ID)
	late := make(chan error, 1)
	go func() { late <- app.WatchSessionEvents(s2.ID) }()
	<-parked
	if err := app.WatchSessionEvents(""); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-late; err == nil {
		t.Fatal("the late s2 subscribe installed after the stop")
	}
	if session, installed := watchState(app); session != "" || installed {
		t.Fatalf("watched %q (installed %v) after the stop", session, installed)
	}
	runUnwatched(t, app, s2.ID)
	if got := events(); len(got) != 0 {
		t.Fatalf("forwarded %d events after the stop, first %+v", len(got), got[0])
	}
}

// The context pickers are native modal dialogs; the workspace can be switched while one is open.
// Paths chosen for workspace A must not be attached once B (or a newer generation of A) owns the
// window: they are refused instead of being resolved against whatever is open on return.
func TestW1SubWP1ContextPickersRefuseAnOwnerChangedWhileTheDialogWasOpen(t *testing.T) {
	a := pickerWorkspace(t, "a.txt")
	b := pickerWorkspace(t, "b.txt")
	app := newTestApp(t)
	defer app.shutdown(context.Background())
	open := func(path string) {
		t.Helper()
		if _, err := app.OpenWorkspace(path); err != nil {
			t.Fatal(err)
		}
	}
	pick := func(during func(), file string) ([]string, []string, error, error) {
		t.Helper()
		app.openFilesDialog = func(context.Context, wailsruntime.OpenDialogOptions) ([]string, error) {
			during()
			return []string{filepath.Join(app.backend.WorkspacePath(), file)}, nil
		}
		app.openDirectoryDialog = func(context.Context, wailsruntime.OpenDialogOptions) (string, error) {
			during()
			return filepath.Join(app.backend.WorkspacePath(), "notes"), nil
		}
		files, filesErr := app.PickContextFiles()
		dirs, dirsErr := app.PickContextDirectory()
		return files, dirs, filesErr, dirsErr
	}

	open(a)
	files, dirs, filesErr, dirsErr := pick(func() {}, "a.txt")
	if filesErr != nil || dirsErr != nil || len(files) != 1 || files[0] != "a.txt" || len(dirs) != 1 || dirs[0] != "notes" {
		t.Fatalf("unchanged owner: files=%v %v dirs=%v %v", files, filesErr, dirs, dirsErr)
	}

	cases := []struct {
		name   string
		during func()
		file   string
	}{
		{"A -> B", func() { open(b) }, "b.txt"},
		{"A -> B -> A", func() { open(b); open(a) }, "a.txt"},
	}
	for _, c := range cases {
		open(a)
		before := app.backend.Owner()
		// Each picker opens once per call; reopen A between the two pickers so both start from A.
		app.openFilesDialog = func(context.Context, wailsruntime.OpenDialogOptions) ([]string, error) {
			c.during()
			return []string{filepath.Join(app.backend.WorkspacePath(), c.file)}, nil
		}
		if paths, err := app.PickContextFiles(); !errors.Is(err, backend.ErrWorkspaceChanged) {
			t.Fatalf("%s files: want ErrWorkspaceChanged, got %v %v", c.name, paths, err)
		}
		open(a)
		app.openDirectoryDialog = func(context.Context, wailsruntime.OpenDialogOptions) (string, error) {
			c.during()
			return filepath.Join(app.backend.WorkspacePath(), "notes"), nil
		}
		if paths, err := app.PickContextDirectory(); !errors.Is(err, backend.ErrWorkspaceChanged) {
			t.Fatalf("%s directory: want ErrWorkspaceChanged, got %v %v", c.name, paths, err)
		}
		if after := app.backend.Owner(); after.Generation == before.Generation {
			t.Fatalf("%s: the switch did not install a new generation", c.name)
		}
	}
}

// NEON-W1-N04: with no workspace open the pickers refuse before any dialog opens, from the one Owner
// snapshot that would also give the dialog its folder.
func TestW1SubWP1bContextPickersRefuseWithoutAnOwnerBeforeTheDialog(t *testing.T) {
	app := newTestApp(t)
	defer app.shutdown(context.Background())
	app.openFilesDialog = func(context.Context, wailsruntime.OpenDialogOptions) ([]string, error) {
		t.Fatal("the files dialog opened without a workspace")
		return nil, nil
	}
	app.openDirectoryDialog = func(context.Context, wailsruntime.OpenDialogOptions) (string, error) {
		t.Fatal("the directory dialog opened without a workspace")
		return "", nil
	}
	if _, err := app.PickContextFiles(); !errors.Is(err, backend.ErrNoWorkspace) {
		t.Fatalf("files: want ErrNoWorkspace, got %v", err)
	}
	if _, err := app.PickContextDirectory(); !errors.Is(err, backend.ErrNoWorkspace) {
		t.Fatalf("directory: want ErrNoWorkspace, got %v", err)
	}
	// The dialog opens at the snapshot's workspace.
	ws := pickerWorkspace(t, "a.txt")
	if _, err := app.OpenWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	var folder string
	app.openFilesDialog = func(_ context.Context, options wailsruntime.OpenDialogOptions) ([]string, error) {
		folder = options.DefaultDirectory
		return nil, nil
	}
	if _, err := app.PickContextFiles(); err != nil || folder != app.backend.Owner().Workspace {
		t.Fatalf("dialog folder %q (owner %q), err %v", folder, app.backend.Owner().Workspace, err)
	}
}

func pickerWorkspace(t *testing.T, file string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, file), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

// replyRecorder keeps what the App forwards as session:reply.
type replyRecorder struct {
	mu  sync.Mutex
	got []backend.ReplyNotice
}

func recordReplies(app *App) *replyRecorder {
	r := &replyRecorder{}
	app.emitReply = func(_ context.Context, notice backend.ReplyNotice) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.got = append(r.got, notice)
	}
	return r
}

func (r *replyRecorder) of(sessionID string) []backend.ReplyNotice {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []backend.ReplyNotice
	for _, notice := range r.got {
		if notice.SessionID == sessionID {
			out = append(out, notice)
		}
	}
	return out
}

func (r *replyRecorder) kinds(sessionID string) []string {
	var out []string
	for _, notice := range r.of(sessionID) {
		out = append(out, notice.Kind)
	}
	return out
}

func (r *replyRecorder) text(sessionID string) string {
	var out strings.Builder
	for _, notice := range r.of(sessionID) {
		out.WriteString(notice.Text)
	}
	return out.String()
}

func followedReplies(app *App) []string {
	app.replies.mu.Lock()
	defer app.replies.mu.Unlock()
	var out []string
	for id := range app.replies.open {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// The page reads an answer while the model still writes it, and the last notice names the row the
// thread then shows. Leaving the project ends the stream.
func TestWatchRepliesShowsAnAnswerBeforeItIsStored(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"The first half\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-req.Context().Done():
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" and the rest.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)
	t.Cleanup(finish)
	baselineHome(t, fmt.Sprintf(`{"model": "test/a", "title": {"enabled": false}, "providers": {"test": {"settings": {"baseURL": %q}, "models": {"a": {"modelID": "a", "limit": {"context": 65536, "output": 8192}}}}}}`, server.URL+"/v1"))
	app := baselineApp(t, canonicalTempDir(t))
	replies := recordReplies(app)
	session, err := app.CreateSession("say something long")
	if err != nil {
		t.Fatal(err)
	}
	generation := app.backend.Generation()
	if err := app.WatchReplies(generation, []string{session.ID}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stream to open", func() bool { return slices.Contains(replies.kinds(session.ID), "open") })
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first half on session:reply", func() bool { return replies.text(session.ID) == "The first half" })
	if text := assistantText(t, app, session.ID); text != "" || !activeRun(t, app, session.ID) {
		t.Fatalf("the answer was already stored when the page read it: %q", text)
	}
	// Naming the same thread again keeps its stream, so nothing is sent twice.
	if err := app.WatchReplies(generation, []string{session.ID}); err != nil {
		t.Fatal(err)
	}
	finish()
	waitFor(t, "the end of the answer", func() bool { return slices.Contains(replies.kinds(session.ID), "stored") })
	got := replies.of(session.ID)
	last := got[len(got)-1]
	page, err := app.MessagePage(session.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	row := page.Messages[len(page.Messages)-1]
	if last.Kind != "stored" || row.Role != "assistant" || row.Seq != last.Seq || !strings.Contains(string(row.JSON), "The first half and the rest.") {
		t.Fatalf("the live answer ended with %+v, the thread with %+v", last, row)
	}
	if n := strings.Count(strings.Join(replies.kinds(session.ID), " "), "open"); n != 1 || !strings.HasPrefix("The first half and the rest.", replies.text(session.ID)) {
		t.Fatalf("%d streams delivered %q", n, replies.text(session.ID))
	}

	if _, err := app.OpenWorkspace(canonicalTempDir(t)); err != nil {
		t.Fatal(err)
	}
	if left := followedReplies(app); len(left) != 0 {
		t.Fatalf("still following %v of the departed project", left)
	}
}

// Nothing of a project the window has left reaches the page: not a notice that arrives before its
// streams are stopped, and not a call the page made before it knew.
func TestWatchRepliesNeverMixesProjects(t *testing.T) {
	provider := newScriptedProvider(t, "ok")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	replies := recordReplies(app)
	left := app.backend.Generation()
	old, err := app.CreateSession("a thread of the first project")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.WatchReplies(left, []string{old.ID}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first project's stream", func() bool { return len(replies.kinds(old.ID)) == 1 })
	app.afterBackendOpenHook = func(string) {
		// The workspace is the next one and its streams are not stopped yet: this one ends by itself.
		app.replies.mu.Lock()
		stream := app.replies.open[old.ID]
		app.replies.mu.Unlock()
		stream.cancel()
		waitFor(t, "the stream to end", func() bool { return len(followedReplies(app)) == 0 })
	}
	if _, err := app.OpenWorkspace(canonicalTempDir(t)); err != nil {
		t.Fatal(err)
	}
	next, err := app.CreateSession("a thread of the second project")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.WatchReplies(app.backend.Generation(), []string{next.ID}); err != nil {
		t.Fatal(err)
	}
	if err := app.WatchReplies(left, []string{old.ID}); err != backend.ErrWorkspaceChanged {
		t.Fatalf("a late call from the first project: %v", err)
	}
	if got := followedReplies(app); !slices.Equal(got, []string{next.ID}) {
		t.Fatalf("following %v, want the second project's thread", got)
	}
	if kinds := replies.kinds(old.ID); !slices.Equal(kinds, []string{"open"}) {
		t.Fatalf("the thread left behind was sent %v", kinds)
	}
}

// Each call names the whole set: a dropped thread stops without a word, one the daemon refuses says it
// is closed, and the others are not touched.
func TestWatchRepliesFollowsExactlyTheNamedThreads(t *testing.T) {
	provider := newScriptedProvider(t, "ok")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))
	replies := recordReplies(app)
	var ids []string
	for i := range 3 {
		session, err := app.CreateSession(fmt.Sprintf("thread %d", i))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, session.ID)
	}
	generation := app.backend.Generation()
	if err := app.WatchReplies(generation, append([]string{"ses_missing", ""}, ids[:2]...)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the refusal and both streams", func() bool {
		return slices.Equal(replies.kinds("ses_missing"), []string{"closed"}) && len(replies.kinds(ids[0])) == 1 && len(replies.kinds(ids[1])) == 1
	})
	if err := app.WatchReplies(generation, ids[1:]); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the third stream", func() bool { return len(replies.kinds(ids[2])) == 1 })
	want := slices.Sorted(slices.Values(ids[1:]))
	if got := followedReplies(app); !slices.Equal(got, want) {
		t.Fatalf("following %v, want %v", got, want)
	}
	if err := app.WatchReplies(generation, make([]string, maxReplyWatches+1)); err == nil {
		t.Fatal("more live replies than the bound were accepted")
	}
	if err := app.WatchReplies(generation, nil); err != nil || len(followedReplies(app)) != 0 {
		t.Fatalf("an empty set still follows %v (%v)", followedReplies(app), err)
	}
	for _, id := range ids {
		if kinds := replies.kinds(id); !slices.Equal(kinds, []string{"open"}) {
			t.Errorf("thread %s was sent %v", id, kinds)
		}
	}
	app.shutdown(context.Background())
	if err := app.WatchReplies(generation, ids[:1]); err != errAppClosing {
		t.Fatalf("a closed window opened a stream: %v", err)
	}
}
