package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDaemonTerminalBindingNeverFallsBackToDesktopPTY(t *testing.T) {
	// This test never dials or starts the daemon; its configured binary need not exist.
	t.Setenv("LCX_DESKTOP_HOST", "daemon")
	root := t.TempDir()
	t.Setenv("LCX_WAVE0_DAEMON", filepath.Join(root, "unused-daemon"))
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	app := NewApp()
	if !app.backend.InDaemonSession() {
		t.Fatal("expected daemon mode")
	}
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
	if got := app.terminals.desktopOwnedPTYs(); got != 0 {
		t.Fatalf("Desktop spawned %d PTYs in daemon mode", got)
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
