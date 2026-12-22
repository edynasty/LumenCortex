package main

import (
	"context"
	"errors"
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
