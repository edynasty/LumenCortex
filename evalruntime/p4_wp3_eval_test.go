package evalruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
)

type p4EvalOutcome struct {
	result evalapi.Result
	err    error
}

// Hold the same slot a preceding cell owns until the request is interruptible.
// No worker timing determines whether the request is still queued.
func queueP4Eval(t *testing.T, h *harness, req evalapi.Request, generation uint64, before func(context.Context) error) (func(), <-chan p4EvalOutcome) {
	t.Helper()
	s, err := h.m.session(req.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	s.execSem <- struct{}{}
	release := sync.OnceFunc(func() { <-s.execSem })
	t.Cleanup(release)
	ctx := testContext(t)
	done := make(chan p4EvalOutcome, 1)
	go func() {
		result, err := h.m.ExecuteGuarded(ctx, req, generation, before)
		done <- p4EvalOutcome{result, err}
	}()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		s.mu.Lock()
		queued := s.requestIDs[req.ID] != nil
		s.mu.Unlock()
		if queued {
			return release, done
		}
		select {
		case <-tick.C:
		case out := <-done:
			t.Fatalf("request returned before admission: %+v", out)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestP4WP3EvalQueuedInterruptGeneration(t *testing.T) {
	h, _ := newFixtureHarness(t)
	kernel := h.create("fixture", "owner", "owner")
	req := evalapi.Request{ID: "preserved", SessionID: kernel.ID, AgentID: "owner", Code: "print 42"}
	release, done := queueP4Eval(t, h, req, kernel.Generation, nil)
	wrong := interruptTarget(t, h, kernel.ID, evalapi.InterruptTarget{RequestID: req.ID, Generation: kernel.Generation + 1})
	if wrong.Status != evalapi.InterruptGenerationMismatch || wrong.Generation != kernel.Generation || wrong.RequestID != req.ID {
		t.Fatalf("wrong-generation interrupt: %+v", wrong)
	}
	release()
	if out := <-done; out.err != nil || !out.result.Succeeded() || out.result.Generation != kernel.Generation || strings.TrimSpace(out.result.Stdout) != "42" {
		t.Fatalf("wrong-generation interrupt affected the cell: %+v", out)
	}

	for _, target := range []evalapi.InterruptTarget{
		{RequestID: "matching", Generation: kernel.Generation},
		{RequestID: "legacy"},
	} {
		req.ID = target.RequestID
		release, done := queueP4Eval(t, h, req, kernel.Generation, nil)
		late := interruptTarget(t, h, kernel.ID, evalapi.InterruptTarget{RequestID: "preserved", Generation: kernel.Generation})
		if late.Status != evalapi.InterruptTargetFinished {
			t.Fatalf("late interrupt: %+v", late)
		}
		got := interruptTarget(t, h, kernel.ID, target)
		if got.Status != evalapi.InterruptCancelledBeforeStart || got.RequestID != target.RequestID {
			t.Fatalf("queued interrupt: %+v", got)
		}
		select {
		case out := <-done:
			if out.err != nil || out.result.Status != evalapi.ResultStatusCancelled || out.result.StateStatus != evalapi.StateStatusOK || out.result.Generation != kernel.Generation || out.result.RuntimeID != kernel.RuntimeID {
				t.Fatalf("queued cell: %+v", out)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("queued interrupt waited for the worker")
		}
		release()
	}
	if started := h.events.byType(evalapi.EventExecutionStarted); len(started) != 1 || started[0].RequestID != "preserved" {
		t.Fatalf("unexpected executions: %+v", started)
	}
}

func TestP4WP3EvalGuardedAdmissionNoEffects(t *testing.T) {
	h, _ := newFixtureHarness(t)
	kernel := h.create("fixture", "owner", "owner")
	ctx := testContext(t)
	s, err := h.m.session(kernel.ID)
	if err != nil {
		t.Fatal(err)
	}
	src, err := h.m.PutArtifact(ctx, kernel.ID, "owner", "source.txt", "text/plain", []byte("input"))
	if err != nil {
		t.Fatal(err)
	}
	req := evalapi.Request{
		ID: "stale", AgentID: "owner", SessionID: kernel.ID, Code: "let changed = 1",
		Inputs: []evalapi.Input{{SessionID: kernel.ID, ArtifactID: src.ID, Name: "staged.txt"}},
	}
	if _, err := h.m.ExecuteGuarded(ctx, req, kernel.Generation+1, nil); !errors.Is(err, ErrEvalStaleGeneration) {
		t.Fatalf("stale generation: %v", err)
	}

	// A stale preflight did not even consume the request ID. Revalidation can
	// inspect the manager and session, and happens only after the queue drains.
	denied := errors.New("revoked while waiting")
	checked := make(chan struct{}, 1)
	release, done := queueP4Eval(t, h, req, kernel.Generation, func(ctx context.Context) error {
		if _, err := h.m.Session(ctx, kernel.ID, "owner"); err != nil {
			return err
		}
		checked <- struct{}{}
		return denied
	})
	select {
	case <-checked:
		t.Fatal("rechecked before acquiring the kernel")
	default:
	}
	release()
	if out := <-done; !errors.Is(out.err, denied) {
		t.Fatalf("late denial: %+v", out)
	}

	req.ID = "replaced"
	release, done = queueP4Eval(t, h, req, kernel.Generation, nil)
	next := s.bumpGeneration()
	release()
	if out := <-done; !errors.Is(out.err, ErrEvalStaleGeneration) {
		t.Fatalf("generation changed in queue: %+v", out)
	}
	// The session counter alone is not proof of a matching worker.
	req.ID = "worker-mismatch"
	if _, err := h.m.ExecuteGuarded(ctx, req, next, nil); !errors.Is(err, ErrEvalStaleGeneration) {
		t.Fatalf("mismatched worker: %v", err)
	}
	if _, err := os.Stat(filepath.Join(kernel.Workspace, "work", "staged.txt")); !os.IsNotExist(err) {
		t.Fatalf("refused request materialized input: %v", err)
	}
	if results, err := h.m.Results(ctx, kernel.ID, "owner"); err != nil || len(results) != 0 {
		t.Fatalf("refused request produced history: %+v, %v", results, err)
	}
	if len(h.events.byType(evalapi.EventExecutionStarted)) != 0 || len(h.events.byType(evalapi.EventWorkerStarted)) != 1 {
		t.Fatal("refused admission launched a worker or ran a cell")
	}
}

func TestP4WP3EvalDeadWorkerDoesNotRestartPinnedCell(t *testing.T) {
	h, _ := newFixtureHarness(t)
	kernel := h.create("fixture", "owner", "owner")
	req := evalapi.Request{ID: "pinned", AgentID: "owner", SessionID: kernel.ID, Code: "print 1"}
	proc := workerProc(t, h, kernel.ID)
	release, done := queueP4Eval(t, h, req, kernel.Generation, nil)
	if residual := proc.killTree(); len(residual) != 0 {
		t.Fatalf("worker cleanup: %v", residual)
	}
	select {
	case <-proc.waitCh:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture worker did not exit")
	}
	release()
	if out := <-done; !errors.Is(out.err, ErrEvalStaleGeneration) {
		t.Fatalf("dead worker accepted a pinned request: %+v", out)
	}
	if len(h.events.byType(evalapi.EventWorkerStarted)) != 1 || len(h.events.byType(evalapi.EventExecutionStarted)) != 0 {
		t.Fatal("pinned execution silently launched a replacement")
	}
	if view, err := h.m.Inspect(testContext(t), kernel.ID, "owner", evalapi.InspectOptions{}); err != nil || view.Alive || len(view.Entries) != 0 || view.Generation != kernel.Generation {
		t.Fatalf("dead worker inspection: %+v, %v", view, err)
	}
	if len(h.events.byType(evalapi.EventWorkerStarted)) != 1 {
		t.Fatal("inspection silently started a worker")
	}
	if result := h.expectCompleted(kernel, "owner", "print 2"); result.Generation <= kernel.Generation {
		t.Fatalf("legacy execution did not recover the kernel: %+v", result)
	}
}
