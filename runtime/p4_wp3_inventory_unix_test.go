//go:build darwin || linux

package runtime

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/terminal"
)

func TestP4WP3InventoryDAP(t *testing.T) {
	e, id, root := fakeDebugEngine(t, dapfake.Config{StopDelayMS: 5})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	snap, err := e.DebugStart(ctx, DebugStartOptions{SessionID: id, AdapterID: "fake", Program: filepath.Join(root, "fixture.c")})
	if err != nil {
		t.Fatal(err)
	}
	check := func(active, paused int) {
		t.Helper()
		got := e.ResourceInventory(ctx)
		if got.ActiveDebugSessions != active || got.PausedDebugSessions != paused || got.HasActiveExecutionWork() || (active > 0 && got.SafeToReplace()) {
			t.Fatalf("want %d active, %d paused: %+v", active, paused, got)
		}
	}
	check(1, 0)
	c := DebugControl{SessionID: id, DebugID: snap.ID, Epoch: snap.Epoch, Action: "configure"}
	if _, _, err := e.DebugControlAndWait(ctx, c, DebugWaitOptions{Timeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	check(1, 1)
	if _, _, err := e.DebugDisconnect(ctx, c, true); err != nil {
		t.Fatal(err)
	}
	check(0, 0)
}

func TestP4WP3InventoryLiveKernelAndNotebook(t *testing.T) {
	e, owner := executionTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if got := e.ResourceInventory(ctx); got.ActiveEvalKernels != 0 || e.evalManager != nil {
		t.Fatalf("inventory initialized opt-in host: %+v", got)
	}
	k, err := e.CreateEvalSession(ctx, owner, executionRuntimeID(t, e, "python"))
	if err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.ActiveEvalKernels != 1 || got.SafeToReplace() || got.HasActiveExecutionWork() {
		t.Fatalf("ready kernel: %+v", got)
	}
	nb, err := e.CreateExecutionNotebook(ctx, owner, "Inventory", "python")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddExecutionCell(ctx, owner, nb.ID, ExecutionCell{ID: "block", CellType: ipynb.CellCode, Source: "import time\ntime.sleep(15)"}, 0, nb.Version); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := e.RunExecutionNotebook(ctx, owner, nb.ID, false)
		done <- err
	}()
	waitUntil(t, "notebook request on the existing worker", func() bool {
		kernels, err := e.EvalSessions(ctx, owner)
		return err == nil && len(kernels) == 1 && kernels[0].ID == k.ID && kernels[0].State == evalapi.StateBusy && kernels[0].ActiveRequestID != ""
	})
	if got := e.ResourceInventory(ctx); got.ActiveEvalKernels != 1 || got.ActiveNotebookRuns != 1 || got.ActiveAgentDebugSessions != 0 || !slices.Equal(got.ActiveRunSessions, []string{owner}) || !got.HasActiveExecutionWork() || got.SafeToReplace() {
		t.Fatalf("busy kernel and notebook: %+v", got)
	}
	if err := e.InterruptExecutionNotebook(ctx, owner, nb.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := e.EvalClose(ctx, owner, k.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.ActiveEvalKernels != 0 || got.ActiveNotebookRuns != 0 || got.HasActiveExecutionWork() {
		t.Fatalf("closed kernel and finished run: %+v", got)
	}
}

func TestP4WP3InventoryJobAndTerminal(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	peer := openEngineAt(t, e.workspace)
	job, err := e.SubmitJob(ctx, JobRequest{Command: "sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, e, job.ID, session.JobRunning, 15*time.Second)
	if got := e.ResourceInventory(ctx); got.ActiveJobs != 1 || got.AdmittingJobs != 0 || !got.HasActiveExecutionWork() || got.SafeToReplace() {
		t.Fatalf("running job: %+v", got)
	}
	if got := peer.ResourceInventory(ctx); got.ActiveJobs != 0 {
		t.Fatalf("foreign job counted: %+v", got)
	}
	if _, err := e.CancelJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "job settlement", func() bool { return e.ResourceInventory(ctx).ActiveJobs == 0 })
	mgr, err := e.HostTerminalManager("inventory-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Start(terminal.StartRequest{Cwd: e.workspace, Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.LiveTerminals != 1 || got.PendingTerminals != 0 || !got.HasActiveExecutionWork() || got.SafeToReplace() {
		t.Fatalf("live PTY: %+v", got)
	}
	mgr.Close()
	if got := e.ResourceInventory(ctx); got.LiveTerminals != 0 || got.PendingTerminals != 0 || got.HasActiveExecutionWork() {
		t.Fatalf("reaped PTY: %+v", got)
	}
}

func TestP4WP3InventoryHostLSP(t *testing.T) {
	useGlobalConfig(t, lspConfig(fakeLSPServer(t)))
	e := openEngineAt(t, lspWorkspace(t))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	svc, _, err := e.HostLSPService(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.HostLSPActive != 0 || got.LSPServers != 0 {
		t.Fatalf("configured server counted: %+v", got)
	}
	running, err := svc.Start(ctx, "go")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.HostLSPActive != 1 || got.LSPServers != 1 || !got.HasActiveExecutionWork() || got.SafeToReplace() {
		t.Fatalf("one shared host server: %+v", got)
	}
	if _, err := svc.Stop(ctx, "go", running.Generation); err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.HostLSPActive != 0 || got.LSPServers != 0 || got.HasActiveExecutionWork() {
		t.Fatalf("stopped server: %+v", got)
	}
}
