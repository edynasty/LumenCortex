package main

import (
	"testing"
	"time"
)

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
