//go:build darwin || linux

package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestP4WP3EvalConfigDoesNotProbe(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fake-interpreter")
	marker := exe + ".marker"
	if err := os.WriteFile(exe, []byte("#!/bin/sh\ntouch \"$0.marker\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	opts := &runtime.EvalOptions{Python: exe, JavaScript: filepath.Join(dir, "absent"), RunID: "private-run-id"}
	f := newP4EvalFixture(t, opts)
	scope := f.scope()
	var cfg hostapi.EvalConfigView
	raw := f.call("", hostapi.MethodEvalConfig, hostapi.EvalConfigRequest{Scope: &scope, AttachmentID: f.attachment}, &cfg, "")
	if !cfg.Enabled || !cfg.PythonExplicit || !cfg.JavaScriptExplicit || len(cfg.Runtimes) != 1 || cfg.Runtimes[0].RuntimeID != "python" || strings.Contains(string(raw), dir) || strings.Contains(string(raw), opts.RunID) {
		t.Fatalf("config: %s", raw)
	}
	if string(raw) != string(p4MustJSON(t, P4EvalConfig(opts))) {
		t.Fatal("scoped and global configuration disagree")
	}
	f.call("", hostapi.MethodEvalKernelsList, hostapi.EvalKernelsListRequest{Scope: f.owner, AttachmentID: f.attachment}, nil, "")
	f.call("", hostapi.MethodEvalKernelInspect, hostapi.EvalKernelInspectRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: "missing"}, nil, hostapi.CodeNotFound)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a read launched an interpreter: %v", err)
	}
}

// A real Linux kernel needs a delegated cgroup. An installed Python alone
// isn't sufficient inside an offline, unprivileged container. Keep exercising
// the actual refusal and receipt there; never skip a failed live create when
// the manager advertises Python or the user manager is reachable.
func requireP4PythonWorker(t *testing.T, f *p4EvalFixture) {
	t.Helper()
	if goruntime.GOOS != "linux" || os.Geteuid() == 0 {
		return
	}
	runtimes, err := f.engine.EvalRuntimes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, rt := range runtimes {
		if rt.ID == "python" {
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=Version").Run(); err == nil || ctx.Err() != nil {
		return
	}
	r3CheckRefusal(t, f, "python", hostapi.CodeNotFound)
	t.Skip("Linux Python worker unavailable without a systemd user manager for cgroup delegation; verified pre-effect refusal")
}

func newP4PythonKernel(t *testing.T) (*p4EvalFixture, hostapi.EvalKernelView) {
	t.Helper()
	python := os.Getenv("LCX_TEST_PYTHON")
	if python == "" {
		python = "python3"
	}
	path, err := exec.LookPath(python)
	if err != nil {
		t.Skip("test Python interpreter not installed")
	}
	f := newP4EvalFixture(t, &runtime.EvalOptions{Python: path, JavaScript: filepath.Join(t.TempDir(), "absent"), Budget: evalapi.Budget{WallSeconds: 30, MaxWorkers: 2}})
	requireP4PythonWorker(t, f)
	var k hostapi.EvalKernelView
	req := hostapi.EvalKernelCreateRequest{Scope: f.owner, AttachmentID: f.attachment, RuntimeID: "python"}
	f.call("create", hostapi.MethodEvalKernelCreate, req, &k, "")
	if k.KernelID == "" || !k.Alive || k.Generation != "1" || k.RuntimeID != "python" || k.CreatedAt == "" || k.Enforcement.Memory == "" {
		t.Fatalf("created kernel: %+v", k)
	}
	return f, k
}

func TestP4WP3EvalKernelLifecycle(t *testing.T) {
	f, k := newP4PythonKernel(t)
	ctx := context.Background()
	var list hostapi.EvalKernelsListView
	listReq := hostapi.EvalKernelsListRequest{Scope: f.owner, AttachmentID: f.attachment}
	f.call("", hostapi.MethodEvalKernelsList, listReq, &list, "")
	if len(list.Kernels) != 1 || list.Kernels[0].KernelID != k.KernelID || list.Kernels[0].Generation != k.Generation {
		t.Fatalf("kernel list: %+v", list)
	}
	r := hostapi.EvalKernelExecuteRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, CellID: "first", ExpectedGeneration: k.Generation,
		Code: "counter = globals().get('counter', 0) + 1\nanswer = 42\nopen('notes.txt', 'w').write('kept')\nlc_artifact(b'hello', name='source.txt', mime='text/plain')\nprint('live-only')\nanswer"}
	var first hostapi.EvalKernelExecuteResult
	f.call("run", hostapi.MethodEvalKernelExecute, r, &first, "")
	if first.Status != evalapi.ResultStatusCompleted || first.StateStatus != evalapi.StateStatusOK || first.Generation != k.Generation || first.CellID != "first" || first.RuntimeID != "python" || first.RequestID == "" || !strings.Contains(first.Stdout, "live-only") || len(first.Displays) != 1 || first.Displays[0].Text != "42" || len(first.Artifacts) != 1 || first.Artifacts[0].Size != 5 || first.Artifacts[0].EvalSessionID != k.KernelID || first.Artifacts[0].SHA256 == "" || first.Usage.OutputBytes == 0 {
		t.Fatalf("first cell: %+v", first)
	}
	var replay hostapi.EvalKernelExecuteResult
	raw := f.call("run", hostapi.MethodEvalKernelExecute, r, &replay, "")
	if !replay.Omitted || replay.RequestID != first.RequestID || strings.Contains(string(raw), "live-only") || len(replay.Artifacts) != 0 {
		t.Fatalf("unredacted replay: %s", raw)
	}
	r.Code = "raise RuntimeError('other intent')"
	f.call("run", hostapi.MethodEvalKernelExecute, r, nil, hostapi.CodeIdempotencyConflict)
	inspect := hostapi.EvalKernelInspectRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, Names: []string{"answer", "counter", "absent"}, Limit: 1}
	var view hostapi.EvalKernelInspectView
	f.call("", hostapi.MethodEvalKernelInspect, inspect, &view, "")
	if !view.Alive || view.Generation != k.Generation || view.Total != 2 || !view.Truncated || view.Enforcement != k.Enforcement || len(view.Entries) != 1 || view.Entries[0].Name != "answer" || view.Entries[0].Type != "int" {
		t.Fatalf("inspect: %+v", view)
	}
	if history, err := f.engine.EvalResults(ctx, f.owner.SessionID, k.KernelID); err != nil || len(history) != 1 {
		t.Fatalf("replay or inspection executed a cell: %+v, %v", history, err)
	}
	other, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "separate actor"})
	if err != nil {
		t.Fatal(err)
	}
	foreign := inspect
	foreign.Scope.SessionID = other.ID
	f.call("", hostapi.MethodEvalKernelInspect, foreign, nil, hostapi.CodeNotFound)
	hidden := r
	hidden.Scope = foreign.Scope
	hidden.ExpectedGeneration = "42"
	f.call("other", hostapi.MethodEvalKernelExecute, hidden, nil, hostapi.CodeNotFound)
	var restarted hostapi.EvalKernelRestartResult
	f.call("restart", hostapi.MethodEvalKernelRestart, hostapi.EvalKernelRestartRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID}, &restarted, "")
	if !restarted.WorkspacePreserved || !restarted.Kernel.Alive || restarted.Kernel.Generation != "2" || restarted.Kernel.KernelID != k.KernelID {
		t.Fatalf("restart: %+v", restarted)
	}
	r.Code = "open('stale.txt', 'w').write('refused')"
	f.call("stale", hostapi.MethodEvalKernelExecute, r, nil, hostapi.CodeStaleEpoch)
	r.ExpectedGeneration = restarted.Kernel.Generation
	r.Code = "import os\nassert 'answer' not in globals() and not os.path.exists('stale.txt')\nprint(open('notes.txt').read(), open('copied.txt').read())"
	r.Inputs = []hostapi.EvalInput{{EvalSessionID: k.KernelID, ArtifactID: first.Artifacts[0].ArtifactID, Name: "copied.txt"}}
	var after hostapi.EvalKernelExecuteResult
	f.call("after-restart", hostapi.MethodEvalKernelExecute, r, &after, "")
	if after.Status != evalapi.ResultStatusCompleted || strings.TrimSpace(after.Stdout) != "kept hello" || after.Generation != "2" {
		t.Fatalf("after restart: %+v", after)
	}
	life := hostapi.EvalKernelLifecycleRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, Action: hostapi.KernelActionReset}
	var reset hostapi.EvalKernelLifecycleResult
	f.call("reset", hostapi.MethodEvalKernelLifecycle, life, &reset, "")
	if !reset.WorkspaceCleared || reset.Closed || reset.Kernel == nil || !reset.Kernel.Alive || reset.Kernel.Generation != "3" {
		t.Fatalf("reset: %+v", reset)
	}
	r.ExpectedGeneration = ""
	r.Inputs = nil
	r.Code = "assert 'os' not in globals()\nimport os\nassert not os.path.exists('notes.txt') and not os.path.exists('copied.txt')\nprint('clean')"
	var clean hostapi.EvalKernelExecuteResult
	f.call("after-reset", hostapi.MethodEvalKernelExecute, r, &clean, "")
	if clean.Status != evalapi.ResultStatusCompleted || clean.Generation != "3" || strings.TrimSpace(clean.Stdout) != "clean" {
		t.Fatalf("after reset: %+v", clean)
	}
	var sibling hostapi.EvalKernelView
	f.call("sibling", hostapi.MethodEvalKernelCreate, hostapi.EvalKernelCreateRequest{Scope: f.owner, AttachmentID: f.attachment, RuntimeID: "python"}, &sibling, "")
	life.Action = hostapi.KernelActionClose
	var closed hostapi.EvalKernelLifecycleResult
	f.call("close", hostapi.MethodEvalKernelLifecycle, life, &closed, "")
	if !closed.Closed || closed.WorkspaceCleared || closed.KernelID != k.KernelID || closed.Kernel != nil {
		t.Fatalf("close: %+v", closed)
	}
	var stopped hostapi.EvalKernelInspectView
	f.call("", hostapi.MethodEvalKernelInspect, inspect, &stopped, "")
	if stopped.Alive || stopped.Generation != "3" || stopped.Entries == nil || len(stopped.Entries) != 0 {
		t.Fatalf("closed kernel restarted: %+v", stopped)
	}
	r.KernelID = sibling.KernelID
	r.Code = "print('sibling')"
	var stillLive hostapi.EvalKernelExecuteResult
	f.call("check-sibling", hostapi.MethodEvalKernelExecute, r, &stillLive, "")
	if stillLive.Generation != sibling.Generation || strings.TrimSpace(stillLive.Stdout) != "sibling" {
		t.Fatalf("close hit another kernel: %+v", stillLive)
	}
}

func TestP4WP3EvalTargetedInterrupt(t *testing.T) {
	f, k := newP4PythonKernel(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	r := hostapi.EvalKernelExecuteRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, ExpectedGeneration: k.Generation, Code: "kept = 17"}
	var first hostapi.EvalKernelExecuteResult
	f.call("first", hostapi.MethodEvalKernelExecute, r, &first, "")
	if first.Status != evalapi.ResultStatusCompleted {
		t.Fatalf("initial execution: %+v", first)
	}
	native, err := f.engine.HostEvalSession(ctx, f.owner.SessionID, k.KernelID)
	if err != nil {
		t.Fatal(err)
	}
	r.Code = "import time\nopen('ready', 'w').close()\ntime.sleep(25)"
	type outcome struct {
		raw json.RawMessage
		err error
	}
	done := make(chan outcome, 1)
	cc, raw := f.cc("running"), p4MustJSON(t, r)
	go func() {
		out, err := f.facade.Call(ctx, cc, hostapi.MethodEvalKernelExecute, raw)
		done <- outcome{out, err}
	}()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(filepath.Join(native.Workspace, "work", "ready")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case got := <-done:
			t.Fatalf("cell returned before it was running: %s, %v", got.raw, got.err)
		case <-tick.C:
		}
	}
	var kernels hostapi.EvalKernelsListView
	f.call("", hostapi.MethodEvalKernelsList, hostapi.EvalKernelsListRequest{Scope: f.owner, AttachmentID: f.attachment}, &kernels, "")
	if len(kernels.Kernels) != 1 || kernels.Kernels[0].ActiveRequestID == "" {
		t.Fatalf("no interrupt target: %+v", kernels)
	}
	active := kernels.Kernels[0].ActiveRequestID
	target := hostapi.EvalKernelInterruptRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, Generation: k.Generation, RequestID: first.RequestID}
	var late hostapi.EvalKernelInterruptOutcome
	f.call("late", hostapi.MethodEvalKernelInterrupt, target, &late, "")
	if late.Status != evalapi.InterruptTargetFinished || late.RequestID != first.RequestID || late.ActiveRequestID != active {
		t.Fatalf("late interrupt: %+v", late)
	}
	target.RequestID = active
	target.Generation = "2"
	var wrong hostapi.EvalKernelInterruptOutcome
	f.call("wrong", hostapi.MethodEvalKernelInterrupt, target, &wrong, "")
	if wrong.Status != evalapi.InterruptGenerationMismatch || wrong.Generation != k.Generation || wrong.ActiveRequestID != active {
		t.Fatalf("wrong target: %+v", wrong)
	}
	target.Generation = k.Generation
	var matched hostapi.EvalKernelInterruptOutcome
	f.call("match", hostapi.MethodEvalKernelInterrupt, target, &matched, "")
	if matched.Status != evalapi.InterruptInterrupted || matched.RequestID != active || matched.Generation != k.Generation || matched.ResultStatus != evalapi.ResultStatusCancelled {
		t.Fatalf("matched target: %+v", matched)
	}
	select {
	case got := <-done:
		var result hostapi.EvalKernelExecuteResult
		if got.err != nil || json.Unmarshal(got.raw, &result) != nil || result.RequestID != active || result.Status != matched.ResultStatus || result.StateStatus != matched.StateStatus || !result.PartialEffects {
			t.Fatalf("interrupt outcome differs from result: %s, %v", got.raw, got.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
