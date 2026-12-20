package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
)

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
