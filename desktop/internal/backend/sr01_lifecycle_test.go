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

// SR-01 + LIFE-01 matrix (DT-08, daemon session; there is no in-process Engine to rebuild):
//  1. Same project + idle -> the attachment is kept (same generation), and a run starts on it.
//  2. Same project + active run -> same generation, the run stays alive.
//  3. Different project + active run -> switches generation; the daemon keeps the old project's run
//     (LIFE-01: only the window's attachment is released; TestHostBaseline_LIFE01_ProjectSwitchKeepsTheRun
//     pins the full reopen-and-complete sequence).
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

	// 1. Same project, idle -> keeps generation.
	if _, err := r.OpenWorkspace(ctx, wsA); err != nil {
		t.Fatal(err)
	}
	if r.Generation() != gen1 {
		t.Fatalf("same project unchanged debug bumped generation %d -> %d", gen1, r.Generation())
	}

	// 2. Same project, active run -> keeps generation and run.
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
	if _, err := r.OpenWorkspace(ctx, wsA); err != nil {
		t.Fatal(err)
	}
	if r.Generation() != gen1 {
		t.Fatalf("same project reopened while active bumped generation %d -> %d", gen1, r.Generation())
	}
	if cancelled.Load() != 0 {
		t.Fatalf("same project reopen cancelled active run")
	}

	// 3. Different project while active -> switches generation and leaves the old run alone (LIFE-01).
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
	time.Sleep(500 * time.Millisecond)
	if cancelled.Load() != 0 {
		t.Fatal("switching to a different workspace cancelled the previous workspace's run")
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
