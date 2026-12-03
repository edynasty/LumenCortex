package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Workpack A3 (Part 1 — Cross-project pre-cancelled open):
// A workspace switch whose context is already cancelled MUST fail before calling lcx.Open,
// so no candidate Engine or candidate Scheduler can claim or execute a due one-shot task.
func TestR3A3_PreCancelledSwitchDoesNotRunCandidateScheduler(t *testing.T) {
	wsA := canonicalDir(t)
	wsB := canonicalDir(t)
	marker := filepath.Join(wsB, "candidate-ran.marker")

	// Seed wsB with a due one-shot shell schedule, then close the seeding Engine.
	seed := openRuntime(t, wsB)
	ctx := context.Background()
	enabled := true
	seed.mu.RLock()
	seedEngine := seed.engine
	seed.mu.RUnlock()
	_, err := seedEngine.CreateSchedule(ctx, lcx.ScheduleRequest{
		Name:         "oneshot-marker",
		Kind:         "shell",
		Command:      "touch " + marker,
		MissedPolicy: "run_once",
		Enabled:      &enabled,
		Trigger:      lcx.ScheduleTrigger{Kind: "once", At: time.Now().UTC().Add(1 * time.Second).Format(time.RFC3339)},
	})
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)

	// Open wsA, then attempt to switch to wsB with an already-cancelled context.
	r := openRuntime(t, wsA)
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.OpenWorkspace(cancelledCtx, wsB); err == nil {
		t.Fatal("pre-cancelled OpenWorkspace(wsB) succeeded, want error")
	}
	time.Sleep(250 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("pre-cancelled candidate Engine ran one-shot scheduled shell task (%s exists)", marker)
	}
	if r.WorkspacePath() != wsA {
		t.Fatalf("workspace switched to %q despite cancelled context", r.WorkspacePath())
	}
}

// Workpack A3 (Part 2 — Core 9ccc200 empirical probe):
// Proves whether Core 9ccc200's lcx.Open starts the background scheduler unconditionally before
// returning to Desktop (i.e. even if Desktop never creates a RunSupervisor or commits the switch).
func TestR3A3_Core9ccc200_OpenStartsSchedulerBeforeReturn(t *testing.T) {
	wsB := canonicalDir(t)
	marker := filepath.Join(wsB, "core-open-ran.marker")

	seed := openRuntime(t, wsB)
	ctx := context.Background()
	enabled := true
	seed.mu.RLock()
	seedEngine := seed.engine
	seed.mu.RUnlock()
	_, err := seedEngine.CreateSchedule(ctx, lcx.ScheduleRequest{
		Name:         "oneshot-core-probe",
		Kind:         "shell",
		Command:      "touch " + marker,
		MissedPolicy: "run_once",
		Enabled:      &enabled,
		Trigger:      lcx.ScheduleTrigger{Kind: "once", At: time.Now().UTC().Add(1 * time.Second).Format(time.RFC3339)},
	})
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)

	eng, err := lcx.Open(lcx.Options{Workspace: wsB})
	if err != nil {
		t.Fatalf("lcx.Open: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	_ = eng.Close()

	_, statErr := os.Stat(marker)
	t.Logf("Core 9ccc200 lcx.Open one-shot shell marker exists before commit/supervisor: %v", statErr == nil)
}

// Workpack A4:
// A Hub handoff transitions from source to target while ActiveRuns is 0 (either on an idle source
// or after stopping a running source and before admitting the target run). A concurrent same-project
// Debug rebuild parked right before r.mu.Lock() MUST NOT swap and close the supervisor while the
// handoff is in flight.
func TestR3A4_DebugRebuildDoesNotKillActiveHubHandoff(t *testing.T) {
	targetStarted := make(chan struct{})
	releaseTarget := make(chan struct{})
	var targetStartOnce, releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(releaseTarget) }) }
	var reqCount atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		reqCount.Add(1)
		targetStartOnce.Do(func() { close(targetStarted) })
		select {
		case <-releaseTarget:
			replyText(w, "target-completed")
		case <-req.Context().Done():
		}
	}))
	defer server.Close()
	defer releaseAll()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	ws := r.WorkspacePath()
	genBefore := r.Generation()

	source, err := r.CreateSession(ctx, "handoff source")
	if err != nil {
		t.Fatal(err)
	}
	target, err := r.CreateSession(ctx, "handoff target")
	if err != nil {
		t.Fatal(err)
	}

	view, err := r.HubView(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sourceRev uint64
	for _, ag := range view.Agents {
		if ag.SessionID == source.ID {
			sourceRev = ag.Revision
		}
	}

	// Park a same-project Debug rebuild at debugRebuildHook (right before r.mu.Lock()).
	r.SetProgramDebugDiscovery(true)
	inRebuildWindow := make(chan struct{})
	releaseRebuild := make(chan struct{})
	var relRebuildOnce sync.Once
	unlockRebuild := func() { relRebuildOnce.Do(func() { close(releaseRebuild) }) }
	defer unlockRebuild()
	r.debugRebuildHook = func() {
		close(inRebuildWindow)
		<-releaseRebuild
	}

	reopenDone := make(chan error, 1)
	go func() {
		_, err := r.OpenWorkspace(ctx, ws)
		reopenDone <- err
	}()
	select {
	case <-inRebuildWindow:
	case <-time.After(10 * time.Second):
		t.Fatal("debug rebuild never reached pre-swap window")
	}

	// Subscribe to runtime events so we release the parked debug rebuild at the exact instant
	// Core publishes "agent.handoff" (after source stopped/validated, before s.Start(target) runs!).
	events, stopEvents, ok := r.Events(128)
	if !ok {
		t.Fatal("Events unavailable")
	}
	defer stopEvents()

	handoffArgs, err := json.Marshal(HubArgs{Target: target.ID, Note: "take over cleanly"})
	if err != nil {
		t.Fatal(err)
	}
	type handoffResult struct {
		out HubCommandOutcome
		err error
	}
	handoffDone := make(chan handoffResult, 1)
	go func() {
		out, err := r.ControlHub(ctx, HubCommand{
			SessionID:        source.ID,
			Verb:             lcx.HubVerbHandoff,
			CommandID:        "r3-handoff-1",
			ExpectedRevision: sourceRev,
			Args:             handoffArgs,
		})
		handoffDone <- handoffResult{out: out, err: err}
	}()

	// Release debug rebuild immediately upon seeing "agent.handoff" (ActiveRuns == 0, handoff in flight).
	seenHandoff := false
	deadline := time.After(10 * time.Second)
	for !seenHandoff {
		select {
		case ev := <-events:
			if ev.Type == "agent.handoff" {
				seenHandoff = true
				unlockRebuild()
			}
		case <-deadline:
			unlockRebuild()
			t.Fatal("never observed agent.handoff event")
		}
	}

	select {
	case err := <-reopenDone:
		if err != nil {
			t.Fatalf("OpenWorkspace: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OpenWorkspace did not return")
	}

	var hr handoffResult
	select {
	case hr = <-handoffDone:
	case <-time.After(10 * time.Second):
		t.Fatal("ControlHub(handoff) did not return")
	}
	if hr.err != nil || hr.out.Status != lcx.HubAccepted {
		t.Fatalf("handoff failed under concurrent debug rebuild: out=%+v err=%v", hr.out, hr.err)
	}
	if got := r.Generation(); got != genBefore {
		t.Fatalf("debug rebuild swapped generation %d -> %d during active handoff", genBefore, got)
	}

	select {
	case <-targetStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("handoff target run never started")
	}
	releaseAll()
	waitIdle(t, r, ctx)
	row, err := r.GetSession(ctx, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "completed" {
		t.Fatalf("handoff target ended %q, want completed", row.Status)
	}
}
