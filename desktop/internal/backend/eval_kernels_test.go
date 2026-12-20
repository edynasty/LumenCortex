package backend

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// openEvalRuntime opens a workspace with Core execution explicitly enabled for the host's python3
// and node, then creates a session. A host without both interpreters skips: the point is the real
// kernel path, never a mock.
func openEvalRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 for the eval kernel")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node for the eval kernel")
	}
	writeFile(t, useConfigDir(t), `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`)
	t.Setenv("LCX_EVAL_ENABLED", "1")
	t.Setenv("LCX_EVAL_PYTHON", python)
	t.Setenv("LCX_EVAL_JAVASCRIPT", node)
	workspace := t.TempDir()
	r := New()
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), workspace); err != nil {
		t.Fatal(err)
	}
	session, err := r.CreateSession(context.Background(), "kernel console")
	if err != nil {
		t.Fatal(err)
	}
	return r, session.ID
}

// TestEvalPythonKernelLifecycle runs a real Python kernel across cells: state survives calls,
// inspection reports names and types without rendering values, restart replaces the process but
// keeps its workspace files, reset clears the interpreter in place, interrupt stops exactly the
// target execution, and the census lists the supervised worker.
func TestEvalPythonKernelLifecycle(t *testing.T) {
	r, sessionID := openEvalRuntime(t)
	ctx := context.Background()

	kernel, err := r.CreateEvalKernel(ctx, sessionID, "python")
	if err != nil {
		t.Fatal(err)
	}
	if kernel.RuntimeID != "python" || kernel.Language != "python" || !kernel.Alive {
		t.Fatalf("created kernel = %+v", kernel)
	}
	if kernel.Enforcement.Memory == "" && kernel.Enforcement.CPU == "" {
		t.Fatalf("kernel without enforcement facts: %+v", kernel.Enforcement)
	}
	if kernel.Budget.MemoryBytes == 0 || kernel.Budget.MaxWorkers == 0 {
		t.Fatalf("kernel without its budget: %+v", kernel.Budget)
	}

	first, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "x = 41", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != "completed" || first.StateStatus != "ok" || first.Lost {
		t.Fatalf("first cell = %+v", first)
	}
	second, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "x += 1\nprint(x)", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(second.Stdout) != "42" {
		t.Fatalf("cross-call state lost: stdout=%q result=%+v", second.Stdout, second)
	}
	if second.RequestID == "" || second.Generation == 0 {
		t.Fatalf("result without provenance: %+v", second)
	}

	// Inspection lists names and types; it never renders a value.
	inspection, err := r.InspectEvalKernel(ctx, sessionID, kernel.ID, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !inspection.Alive {
		t.Fatalf("inspection of a live kernel = %+v", inspection)
	}
	found := false
	for _, entry := range inspection.Entries {
		if entry.Name == "x" && entry.Type == "int" {
			found = true
		}
	}
	if !found {
		t.Fatalf("x int not inspected: %+v", inspection.Entries)
	}

	// A file the kernel wrote survives a restart (which replaces the process) and a reset.
	if _, err = r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, `open("keep.txt", "w").write("kept")`, nil, 0); err != nil {
		t.Fatal(err)
	}

	restarted, err := r.RestartEvalKernel(ctx, sessionID, kernel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Generation <= kernel.Generation {
		t.Fatalf("restart did not raise the generation: %+v -> %+v", kernel, restarted)
	}
	afterRestart, err := r.InspectEvalKernel(ctx, sessionID, kernel.ID, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range afterRestart.Entries {
		if entry.Name == "x" {
			t.Fatalf("restart kept live state: %+v", afterRestart.Entries)
		}
	}
	kept, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, `print(open("keep.txt").read())`, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(kept.Stdout) != "kept" {
		t.Fatalf("restart discarded the kernel workspace: %q", kept.Stdout)
	}

	// Reset is restart plus a workspace wipe: it advances the generation and the file is gone.
	if _, err = r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "y = 5", nil, 0); err != nil {
		t.Fatal(err)
	}
	reset, err := r.ResetEvalKernel(ctx, sessionID, kernel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reset.Generation <= restarted.Generation {
		t.Fatalf("reset did not advance the generation: %d -> %d", restarted.Generation, reset.Generation)
	}
	afterReset, err := r.InspectEvalKernel(ctx, sessionID, kernel.ID, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range afterReset.Entries {
		if entry.Name == "y" || entry.Name == "x" {
			t.Fatalf("reset kept live state: %+v", afterReset.Entries)
		}
	}
	wiped, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, `print(open("keep.txt").read())`, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if wiped.Status == "completed" || wiped.Lost {
		t.Fatalf("reset kept the kernel workspace: %+v", wiped)
	}
	if !strings.Contains(wiped.Error+wiped.Traceback, "No such file") {
		t.Fatalf("reset did not wipe the workspace: error=%q", wiped.Error+wiped.Traceback)
	}

	// The census lists the supervised worker of this session with its enforcement.
	census, err := r.ProcessCensus(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(census) == 0 {
		t.Fatal("the live kernel is missing from the process census")
	}
	row := census[0]
	if row.PID <= 0 || row.State == "" || row.MemoryEnforcement == "" {
		t.Fatalf("census row without facts: %+v", row)
	}
	if row.Owner.SessionID != sessionID {
		t.Fatalf("census row owned by %q, want %q", row.Owner.SessionID, sessionID)
	}

	if err = r.CloseEvalKernel(ctx, sessionID, kernel.ID); err != nil {
		t.Fatal(err)
	}
	kernels, err := r.EvalKernels(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range kernels {
		if item.ID == kernel.ID && item.Alive {
			t.Fatalf("closed kernel still alive: %+v", item)
		}
	}
	t.Logf("PYTHON_KERNEL: enforcement=%+v census=%+v", kernel.Enforcement, row)
}

// TestEvalKernelsReportHowAnInterruptStops pins what the console tells the user before an interrupt: each
// kernel carries its runtime's declared interrupt capability. Python takes the signal and keeps the
// kernel; JavaScript cannot preempt synchronous code, so its interrupt terminates the worker and the state
// is lost (L4), and the kernel row says so with Core's note (DFR-05).
func TestEvalKernelsReportHowAnInterruptStops(t *testing.T) {
	r, sessionID := openEvalRuntime(t)
	ctx := context.Background()
	type wire struct {
		Interrupt *struct {
			Name      string `json:"name"`
			Supported bool   `json:"supported"`
			Notes     string `json:"notes"`
		} `json:"interrupt"`
	}
	interruptOf := func(kernel EvalKernel) wire {
		t.Helper()
		raw, err := json.Marshal(kernel)
		if err != nil {
			t.Fatal(err)
		}
		var shape wire
		if err := json.Unmarshal(raw, &shape); err != nil {
			t.Fatal(err)
		}
		if shape.Interrupt == nil || shape.Interrupt.Name != "interrupt" {
			t.Fatalf("kernel %s (%s) does not report its interrupt capability: %s", kernel.ID, kernel.RuntimeID, raw)
		}
		return shape
	}
	python, err := r.CreateEvalKernel(ctx, sessionID, "python")
	if err != nil {
		t.Fatal(err)
	}
	if got := interruptOf(python); !got.Interrupt.Supported {
		t.Fatalf("python interrupt reported as not cooperative: %+v", *got.Interrupt)
	}
	javascript, err := r.CreateEvalKernel(ctx, sessionID, "javascript")
	if err != nil {
		t.Fatal(err)
	}
	kernels, err := r.EvalKernels(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, kernel := range kernels {
		if kernel.ID != javascript.ID {
			continue
		}
		found = true
		if got := interruptOf(kernel); got.Interrupt.Supported || !strings.Contains(got.Interrupt.Notes, "state is lost") {
			t.Fatalf("javascript interrupt does not say it loses the kernel state: %+v", *got.Interrupt)
		}
	}
	if !found {
		t.Fatalf("javascript kernel %s missing from %+v", javascript.ID, kernels)
	}
}

// TestEvalInterruptStopsOnlyTheTargetExecution interrupts a long Python cell by naming its request,
// and reads the lost-state result that follows.
func TestEvalInterruptStopsOnlyTheTargetExecution(t *testing.T) {
	r, sessionID := openEvalRuntime(t)
	ctx := context.Background()

	kernel, err := r.CreateEvalKernel(ctx, sessionID, "python")
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		result EvalKernelResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "import time\ntime.sleep(30)\nprint('never')", nil, 0)
		done <- outcome{result: result, err: err}
	}()

	// The kernel reports the execution it is running; an interrupt names exactly that request.
	var active EvalKernel
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		kernels, listErr := r.EvalKernels(ctx, sessionID)
		if listErr != nil {
			t.Fatal(listErr)
		}
		for _, item := range kernels {
			if item.ID == kernel.ID && item.ActiveRequestID != "" {
				active = item
			}
		}
		if active.ActiveRequestID != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if active.ActiveRequestID == "" {
		t.Fatal("the running cell never became the kernel's active request")
	}
	interrupt, err := r.InterruptEvalKernel(ctx, sessionID, kernel.ID, active.ActiveRequestID, active.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if interrupt.Status != "interrupted" && interrupt.Status != "cancelled_before_start" {
		t.Fatalf("interrupt outcome = %+v", interrupt)
	}
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("interrupted cell returned an error instead of a result: %v", got.err)
		}
		if got.result.Status == "completed" {
			t.Fatalf("interrupted cell completed: %+v", got.result)
		}
		// Python handles the interrupt in-process: the cell is cancelled with partial effects, and
		// the kernel either survives (state ok) or is lost. Both are reported, never hidden.
		if got.result.StateStatus != "ok" && !got.result.Lost {
			t.Fatalf("interrupted cell lost its worker without reporting it: %+v", got.result)
		}
		t.Logf("INTERRUPT: outcome=%+v result=status:%s state:%s lost:%v", interrupt, got.result.Status, got.result.StateStatus, got.result.Lost)
	case <-time.After(20 * time.Second):
		t.Fatal("the interrupt never ended the cell")
	}
	_ = r.CloseEvalKernel(ctx, sessionID, kernel.ID)
}

// TestEvalLostWorkerIsReported kills the kernel worker from inside a cell: the execution reports the
// lost state, so the UI shows a dead kernel instead of a completed cell.
func TestEvalLostWorkerIsReported(t *testing.T) {
	r, sessionID := openEvalRuntime(t)
	ctx := context.Background()

	kernel, err := r.CreateEvalKernel(ctx, sessionID, "python")
	if err != nil {
		t.Fatal(err)
	}
	lost, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "import os\nos._exit(3)", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !lost.Lost || lost.StateStatus != "lost" {
		t.Fatalf("worker death not reported as lost: %+v", lost)
	}
	if lost.Status == "completed" {
		t.Fatalf("a dead worker reported a completed cell: %+v", lost)
	}
	// The next cell starts a fresh generation, so the kernel remains usable.
	recovered, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "print('alive')", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Status != "completed" || recovered.Generation <= lost.Generation {
		t.Fatalf("kernel did not recover into a new generation: %+v", recovered)
	}
	_ = r.CloseEvalKernel(ctx, sessionID, kernel.ID)
	t.Logf("LOST: status=%s state=%s limit=%q enforcement=%q", lost.Status, lost.StateStatus, lost.Limit, lost.Enforcement)
}

// TestEvalJavaScriptKernelPersistsAcrossCalls runs a real JavaScript kernel: a top-level declaration
// survives the next cell, output is captured, inspection reports the name and its kind.
func TestEvalJavaScriptKernelPersistsAcrossCalls(t *testing.T) {
	r, sessionID := openEvalRuntime(t)
	ctx := context.Background()

	kernel, err := r.CreateEvalKernel(ctx, sessionID, "javascript")
	if err != nil {
		t.Fatal(err)
	}
	if kernel.Language != "javascript" {
		t.Fatalf("kernel language = %q", kernel.Language)
	}
	if _, err = r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "var counter = 7", nil, 0); err != nil {
		t.Fatal(err)
	}
	printed, err := r.ExecuteEvalKernel(ctx, sessionID, kernel.ID, "console.log(counter + 1)", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(printed.Stdout) != "8" {
		t.Fatalf("cross-call JavaScript state lost: %q", printed.Stdout)
	}
	inspection, err := r.InspectEvalKernel(ctx, sessionID, kernel.ID, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range inspection.Entries {
		if entry.Name == "counter" {
			found = true
		}
	}
	if !found {
		t.Fatalf("counter not inspected: %+v", inspection.Entries)
	}
	if err = r.CloseEvalKernel(ctx, sessionID, kernel.ID); err != nil {
		t.Fatal(err)
	}
	t.Logf("JS_KERNEL: enforcement=%+v entries=%+v", kernel.Enforcement, inspection.Entries)
}

// TestEvalKernelsRequireHostOptIn proves the Desktop refusal: an unconfigured host creates nothing.
func TestEvalKernelsRequireHostOptIn(t *testing.T) {
	writeFile(t, useConfigDir(t), `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`)
	t.Setenv("LCX_EVAL_ENABLED", "")
	r := New()
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	session, err := r.CreateSession(context.Background(), "no kernels")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.CreateEvalKernel(context.Background(), session.ID, "python"); err == nil {
		t.Fatal("an unconfigured host created a kernel")
	}
}
