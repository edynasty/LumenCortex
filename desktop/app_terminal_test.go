package main

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// eventSink collects the manager's emitted events so a test can read pty output without a window.
type eventSink struct {
	mu      sync.Mutex
	outputs map[string][]byte
	exits   map[string]int
}

func newEventSink() *eventSink {
	return &eventSink{outputs: map[string][]byte{}, exits: map[string]int{}}
}

func (s *eventSink) emit(event string, payload any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch value := payload.(type) {
	case TerminalOutput:
		data, err := base64.StdEncoding.DecodeString(value.Data)
		if err != nil {
			return
		}
		s.outputs[value.ID] = append(s.outputs[value.ID], data...)
	case TerminalExit:
		s.exits[value.ID] = value.Code
	}
}

func (s *eventSink) output(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.outputs[id])
}

func (s *eventSink) exited(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	code, ok := s.exits[id]
	return code, ok
}

func waitFor(t *testing.T, description string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func testTerminalManager(t *testing.T) (*terminalManager, *eventSink) {
	t.Helper()
	sink := newEventSink()
	manager := newTerminalManager(sink.emit)
	manager.shell = "/bin/sh"
	manager.shellArgs = []string{"-l"}
	return manager, sink
}

func TestTerminalRunsACommandInItsDirectory(t *testing.T) {
	manager, sink := testTerminalManager(t)
	dir := t.TempDir()
	id, err := manager.Start(dir, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.CloseAll()
	if err := manager.Write(id, "echo marker-$((40+2))\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the shell's echo", func() bool { return strings.Contains(sink.output(id), "marker-42") })

	if err := manager.Resize(id, 120, 40); err != nil {
		t.Fatal(err)
	}
	if err := manager.Close(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the exit event", func() bool {
		_, ok := sink.exited(id)
		return ok
	})
	if err := manager.Write(id, "echo late\n"); err == nil {
		t.Fatal("writing to a closed terminal should fail")
	}
	if err := manager.Close(id); err == nil {
		t.Fatal("closing a closed terminal should fail")
	}
}

func TestTerminalStartsInTheRequestedDirectory(t *testing.T) {
	manager, sink := testTerminalManager(t)
	dir := t.TempDir()
	id, err := manager.Start(dir, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.CloseAll()
	if err := manager.Write(id, "pwd\n"); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pwd", func() bool { return strings.Contains(sink.output(id), real) })
}

func TestTerminalRefusesMoreThanItsBound(t *testing.T) {
	manager, _ := testTerminalManager(t)
	manager.max = 1
	defer manager.CloseAll()
	if _, err := manager.Start(t.TempDir(), 80, 24); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(t.TempDir(), 80, 24); err == nil {
		t.Fatal("a second terminal over the bound should be refused")
	}
}

func TestTerminalRefusesAMissingDirectory(t *testing.T) {
	manager, _ := testTerminalManager(t)
	if _, err := manager.Start(filepath.Join(t.TempDir(), "missing"), 80, 24); err == nil {
		t.Fatal("a missing cwd should fail")
	}
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(file, 80, 24); err == nil {
		t.Fatal("a file as cwd should fail")
	}
}

func TestTerminalCloseAllStopsEveryShell(t *testing.T) {
	manager, sink := testTerminalManager(t)
	first, err := manager.Start(t.TempDir(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Start(t.TempDir(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	manager.CloseAll()
	waitFor(t, "both exits", func() bool {
		_, firstDone := sink.exited(first)
		_, secondDone := sink.exited(second)
		return firstDone && secondDone
	})
	manager.mu.Lock()
	remaining := len(manager.sessions)
	manager.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("%d terminals remain", remaining)
	}
}

func TestDaemonTerminalBindingNeverFallsBackToDesktopPTY(t *testing.T) {
	// This test never dials or starts the daemon; its configured binary need not exist.
	root := t.TempDir()
	t.Setenv("LCX_WAVE0_DAEMON", filepath.Join(root, "unused-daemon"))
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	app := newTestApp(t)
	defer app.shutdown(context.Background())
	for _, action := range []func() error{
		func() error { return app.TerminalWrite("missing", "not sent") },
		func() error { return app.TerminalResize("missing", 80, 24) },
		func() error { return app.TerminalClose("missing") },
	} {
		if err := action(); hostapi.CodeOf(err) != hostapi.CodeNotFound {
			t.Fatalf("expected a managed observer refusal, got %v", err)
		}
	}
	app.terminals.mu.Lock()
	local := len(app.terminals.sessions)
	app.terminals.mu.Unlock()
	if local != 0 {
		t.Fatalf("Desktop spawned %d local PTYs", local)
	}
}

func TestDaemonTerminalCleanupOnlyCancelsOldObservers(t *testing.T) {
	manager := newTerminalManager(nil)
	old, cancelOld := context.WithCancel(t.Context())
	defer cancelOld()
	next, cancelNext := context.WithCancel(t.Context())
	defer cancelNext()
	manager.managed = map[string]*terminalObservation{
		"old": {ownerGen: 1, cancel: cancelOld, token: "old-view"},
		"new": {ownerGen: 2, cancel: cancelNext, token: "new-view"},
	}
	manager.CloseOwnedBefore(2)
	if old.Err() == nil || next.Err() != nil {
		t.Fatalf("workspace switch stopped old=%v new=%v", old.Err(), next.Err())
	}
	manager.detachManaged("new", "old-view")
	if next.Err() != nil {
		t.Fatal("a stale view detached the replacement observer")
	}
	manager.CloseAll()
	if next.Err() == nil {
		t.Fatal("shutdown did not release the observer")
	}
}
