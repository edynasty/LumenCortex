package backend

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// SR-01: a same-project debug-setting rebuild checks idle outside r.mu, builds the candidate engine,
// and MUST re-check active runs atomically under r.mu.Lock() before swapping. If StartAgent admitted a
// run in the window between the initial idle check and the swap lock, the rebuild must abort the swap,
// release the candidate cleanly, keep generation unchanged, and let the admitted run complete.
func TestSR01_DebugRebuildAbortsWhenRunAdmittedBeforeSwap(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	var cancelled atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
			replyText(w, "completed-after-aborted-rebuild")
		case <-req.Context().Done():
			cancelled.Add(1)
		}
	}))
	defer server.Close()
	defer releaseAll()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	ws := r.WorkspacePath()
	genBefore := r.Generation()

	session, err := r.CreateSession(ctx, "admitted between idle check and swap lock")
	if err != nil {
		t.Fatal(err)
	}

	// Change the debug discovery setting so reopening the same workspace enters the rebuild path.
	r.SetProgramDebugDiscovery(true)

	inWindow := make(chan struct{})
	resumeSwap := make(chan struct{})
	r.debugRebuildHook = func() {
		close(inWindow)
		<-resumeSwap
	}

	reopenDone := make(chan error, 1)
	go func() {
		_, err := r.OpenWorkspace(ctx, ws)
		reopenDone <- err
	}()

	select {
	case <-inWindow:
	case <-time.After(10 * time.Second):
		t.Fatal("debug rebuild never reached pre-swap window")
	}

	// Admit a real run while OpenWorkspace has already passed the initial idle check and built the candidate.
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		close(resumeSwap)
		t.Fatalf("StartAgent in rebuild window: %v", err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		close(resumeSwap)
		t.Fatal("admitted run never reached provider")
	}

	// Let the rebuild attempt its swap.
	close(resumeSwap)
	select {
	case err := <-reopenDone:
		if err != nil {
			t.Fatalf("OpenWorkspace: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OpenWorkspace did not return")
	}

	if got := r.Generation(); got != genBefore {
		t.Fatalf("debug rebuild swapped engine generation from %d to %d despite active run", genBefore, got)
	}
	if cancelled.Load() != 0 {
		t.Fatalf("debug rebuild cancelled the admitted run (cancelled=%d)", cancelled.Load())
	}
	state, err := r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.ActiveRuns) != 1 || state.ActiveRuns[0].SessionID != session.ID {
		t.Fatalf("admitted run lost from active runs: %+v", state.ActiveRuns)
	}

	releaseAll()
	waitIdle(t, r, ctx)
	row, err := r.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "completed" {
		t.Fatalf("admitted run ended with status %q, want completed", row.Status)
	}
}

// SR-01: when a same-project debug rebuild acquires r.mu.Lock() first while idle, it commits the new
// generation atomically; a StartAgent racing right after runs on the new generation and completes.
func TestSR01_DebugRebuildSwapFirstAdmitsStartOnNewGeneration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		replyText(w, "ran-on-new-generation")
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	ws := r.WorkspacePath()
	genBefore := r.Generation()

	session, err := r.CreateSession(ctx, "start after rebuild swap")
	if err != nil {
		t.Fatal(err)
	}
	r.SetProgramDebugDiscovery(true)

	if _, err := r.OpenWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	if got := r.Generation(); got != genBefore+1 {
		t.Fatalf("idle debug rebuild generation = %d, want %d", got, genBefore+1)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatalf("StartAgent on rebuilt generation: %v", err)
	}
	waitIdle(t, r, ctx)
	row, err := r.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "completed" {
		t.Fatalf("run on rebuilt generation ended %q, want completed", row.Status)
	}
}

// SR-01 + LIFE-01 matrix:
// 1. Same project + debug unchanged + idle -> no rebuild (same generation).
// 2. Same project + debug changed + active run -> no rebuild (same generation, run stays alive).
// 3. Different project + active run -> switches and stops the old project's run (LIFE-01).
func TestSR01_WorkspaceLifecycleMatrix(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	var cancelled atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
			replyText(w, "done")
		case <-req.Context().Done():
			cancelled.Add(1)
		}
	}))
	defer server.Close()
	defer releaseAll()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	wsA := r.WorkspacePath()
	gen1 := r.Generation()

	// 1. Same project, debug unchanged, idle -> keeps generation.
	if _, err := r.OpenWorkspace(ctx, wsA); err != nil {
		t.Fatal(err)
	}
	if r.Generation() != gen1 {
		t.Fatalf("same project unchanged debug bumped generation %d -> %d", gen1, r.Generation())
	}

	// 2. Same project, debug changed, active run -> keeps generation and run.
	session, err := r.CreateSession(ctx, "active run prevents debug rebuild")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("run did not start")
	}
	r.SetProgramDebugDiscovery(true)
	if _, err := r.OpenWorkspace(ctx, wsA); err != nil {
		t.Fatal(err)
	}
	if r.Generation() != gen1 {
		t.Fatalf("same project changed debug while active bumped generation %d -> %d", gen1, r.Generation())
	}
	if cancelled.Load() != 0 {
		t.Fatalf("same project reopen cancelled active run")
	}

	// 3. Different project while active -> switches generation and cancels old run (LIFE-01).
	wsB := canonicalDir(t)
	if _, err := r.OpenWorkspace(ctx, wsB); err != nil {
		t.Fatal(err)
	}
	if r.Generation() == gen1 {
		t.Fatalf("different workspace switch did not bump generation")
	}
	if r.WorkspacePath() != wsB {
		t.Fatalf("workspace = %q, want %q", r.WorkspacePath(), wsB)
	}
	deadline := time.Now().Add(5 * time.Second)
	for cancelled.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if cancelled.Load() == 0 {
		t.Fatal("switching to a different workspace did not cancel the previous workspace's run")
	}
}

// SR-01: stress concurrent same/different OpenWorkspace, debug discovery toggles, StartAgent, and Close
// under -race to verify zero data races, deadlocks, or panics.
func TestSR01_ConcurrentOpenStartCloseStress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		replyText(w, "ok")
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	wsA := canonicalDir(t)
	wsB := canonicalDir(t)
	r := openRuntime(t, wsA)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				if (id+j)%2 == 0 {
					r.SetProgramDebugDiscovery(j%2 == 0)
					_, _ = r.OpenWorkspace(ctx, wsA)
				} else {
					_, _ = r.OpenWorkspace(ctx, wsB)
				}
				if s, err := r.CreateSession(ctx, "stress"); err == nil && s.ID != "" {
					_, _ = r.StartAgent(ctx, s.ID, AgentConfig{Policy: "read-only", MaxSteps: 1})
				}
			}
		}(i)
	}
	wg.Wait()
	if err := r.Close(); err != nil {
		t.Fatalf("final Close: %v", err)
	}
}

