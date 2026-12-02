package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
)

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
	app.eventMu.Lock()
	hasEvents := app.stopEvents != nil
	app.eventMu.Unlock()
	if hasEvents {
		t.Fatal("event forwarder leaked after shutdown")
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
