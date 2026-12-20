package backend

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// noEngine fails when the daemon session built a local Engine or Supervisor: every migrated
// notebook, eval and census binding must have answered from the daemon alone.
func (f *daemonFixture) noEngine(t *testing.T) {
	t.Helper()
	f.r.mu.RLock()
	defer f.r.mu.RUnlock()
	if f.r.engine != nil || f.r.supervisor != nil {
		t.Fatalf("the daemon session built a local engine=%v supervisor=%v", f.r.engine, f.r.supervisor)
	}
}

// DESK-W3-SubWP2 Notebook: CRUD, single-step compare-and-set, import without execution and export,
// all through notebooks.* against the pinned daemon.
func TestDaemonNotebookCASImportExport(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "notebook fixture")
	if err != nil {
		t.Fatal(err)
	}
	created, err := f.r.CreateExecutionNotebook(ctx, session.ID, "Analysis", "python")
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "Analysis" || created.Version < 1 || created.SessionID != session.ID {
		t.Fatalf("created = %#v", created)
	}
	added, err := f.r.AddExecutionCell(ctx, session.ID, created.ID, ExecutionCell{CellType: "code", Source: "print(1)"}, -1, created.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(added.Document.Cells) != 1 || added.Version <= created.Version {
		t.Fatalf("added = %#v", added)
	}
	second, err := f.r.AddExecutionCell(ctx, session.ID, created.ID, ExecutionCell{CellType: "markdown", Source: "note"}, -1, added.Version)
	if err != nil {
		t.Fatal(err)
	}

	// A stale version is Core's refusal and leaves the concurrent edit intact.
	stale := ExecutionCell{CellType: "code", ID: added.Document.Cells[0].ID, Source: "print('overwrite')"}
	if _, err := f.r.UpdateExecutionCell(ctx, session.ID, created.ID, stale, added.Version); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("stale update = %v", err)
	}
	read, err := f.r.ExecutionNotebook(ctx, session.ID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Version != second.Version || len(read.Document.Cells) != 2 || string(read.Document.Cells[0].Source) != "print(1)" || string(read.Document.Cells[1].Source) != "note" {
		t.Fatalf("after the refused write: %#v", read)
	}

	updated, err := f.r.UpdateExecutionCell(ctx, session.ID, created.ID, ExecutionCell{CellType: "code", ID: read.Document.Cells[0].ID, Source: "print(2)"}, read.Version)
	if err != nil {
		t.Fatal(err)
	}
	if string(updated.Document.Cells[0].Source) != "print(2)" || string(updated.Document.Cells[1].Source) != "note" {
		t.Fatalf("update touched another cell: %#v", updated.Document.Cells)
	}
	moved, err := f.r.MoveExecutionCell(ctx, session.ID, created.ID, updated.Document.Cells[1].ID, 0, updated.Version)
	if err != nil {
		t.Fatal(err)
	}
	if string(moved.Document.Cells[0].Source) != "note" {
		t.Fatalf("moved = %#v", moved.Document.Cells)
	}
	trimmed, err := f.r.DeleteExecutionCell(ctx, session.ID, created.ID, moved.Document.Cells[0].ID, moved.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(trimmed.Document.Cells) != 1 || string(trimmed.Document.Cells[0].Source) != "print(2)" {
		t.Fatalf("trimmed = %#v", trimmed.Document.Cells)
	}

	// An import executes nothing: no kernel and no run exist afterwards.
	dir := t.TempDir()
	source := filepath.Join(dir, "in.ipynb")
	notebook := `{"nbformat": 4, "nbformat_minor": 5, "metadata": {"language_info": {"name": "python"}},
 "cells": [{"cell_type": "code", "id": "c1", "metadata": {}, "source": "open('imported-ran', 'w')", "outputs": [], "execution_count": null}]}`
	if err := os.WriteFile(source, []byte(notebook), 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := f.r.ImportExecutionNotebookFile(ctx, session.ID, "Imported", source)
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.Document.Cells) != 1 || imported.Document.Cells[0].ExecutionCount != nil {
		t.Fatalf("imported = %#v", imported)
	}
	// This daemon has no execution opt-in, so the kernel views are its NOT_SUPPORTED, never a local
	// answer; either way no kernel or run exists and the cell left nothing in the workspace.
	if kernels, err := f.r.ExecutionKernels(ctx, session.ID); len(kernels) != 0 || (err != nil && !isHostCode(err, hostapi.CodeNotSupported)) {
		t.Fatalf("kernels after import: %#v, %v", kernels, err)
	}
	if runs, err := f.r.ExecutionNotebookRuns(ctx, session.ID); len(runs) != 0 || (err != nil && !isHostCode(err, hostapi.CodeNotSupported)) {
		t.Fatalf("runs after import: %#v, %v", runs, err)
	}
	if _, err := os.Stat(filepath.Join(f.ws, "imported-ran")); !os.IsNotExist(err) {
		t.Fatalf("the imported cell ran: %v", err)
	}
	big := filepath.Join(dir, "big.ipynb")
	if err := os.WriteFile(big, make([]byte, lcx.ExecutionNotebookMaxImportBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.ImportExecutionNotebookFile(ctx, session.ID, "Big", big); err == nil {
		t.Fatal("an oversized notebook was imported")
	}

	saved, err := f.r.ExportExecutionNotebookFile(ctx, session.ID, imported.ID, filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(saved) != ".ipynb" {
		t.Fatalf("saved path = %q", saved)
	}
	written, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		NBFormat int               `json:"nbformat"`
		Cells    []json.RawMessage `json:"cells"`
	}
	if err := json.Unmarshal(written, &decoded); err != nil || decoded.NBFormat != 4 || len(decoded.Cells) != 1 {
		t.Fatalf("exported %s: %v", written, err)
	}

	list, err := f.r.ExecutionNotebooks(ctx, session.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %#v, %v", list, err)
	}
	if err := f.r.DeleteExecutionNotebook(ctx, session.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.ExecutionNotebook(ctx, session.ID, created.ID); !isHostCode(err, hostapi.CodeNotFound) {
		t.Fatalf("deleted notebook read = %v", err)
	}
	// Another session's id is not a scope this attachment can read.
	if _, err := f.r.ExecutionNotebooks(ctx, "missing-session"); !isHostCode(err, hostapi.CodeNotFound) && !isHostCode(err, hostapi.CodePermissionDenied) {
		t.Fatalf("unknown session list = %v", err)
	}
	f.noEngine(t)
}

// The page appends with index -1 (useExecutionNotebook): the daemon session appends too, and a stale
// version is still refused after the append resolved its index.
func TestDaemonNotebookAppendIndex(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "notebook append fixture")
	if err != nil {
		t.Fatal(err)
	}
	nb, err := f.r.CreateExecutionNotebook(ctx, session.ID, "Append", "python")
	if err != nil {
		t.Fatal(err)
	}
	for _, cell := range []ExecutionCell{{CellType: "markdown", Source: "a"}, {CellType: "markdown", Source: "b"}, {CellType: "markdown", Source: "c"}} {
		if nb, err = f.r.AddExecutionCell(ctx, session.ID, nb.ID, cell, -1, nb.Version); err != nil {
			t.Fatal(err)
		}
	}
	if len(nb.Document.Cells) != 3 || string(nb.Document.Cells[2].Source) != "c" {
		t.Fatalf("cells = %#v", nb.Document.Cells)
	}
	if _, err := f.r.AddExecutionCell(ctx, session.ID, nb.ID, ExecutionCell{CellType: "markdown", Source: "late"}, -1, nb.Version-1); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("stale append = %v", err)
	}
}

// DESK-W3-SubWP2 Eval/Census: GetEvalConfig is the daemon's opt-in, never this process's
// environment; reads never start a kernel; the census is the daemon's registry.
func TestDaemonEvalConfigIsTheDaemons(t *testing.T) {
	t.Setenv("LCX_EVAL_ENABLED", "")
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "eval disabled fixture")
	if err != nil {
		t.Fatal(err)
	}
	// The daemon already runs without the opt-in; this process opting in later changes nothing.
	t.Setenv("LCX_EVAL_ENABLED", "1")
	t.Setenv("LCX_EVAL_PYTHON", "/usr/bin/python3")
	cfg, err := f.r.EvalConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Daemon || cfg.Enabled || cfg.Python != "" || len(cfg.Runtimes) != 0 {
		t.Fatalf("EvalConfig = %#v", cfg)
	}
	if runtimes, err := f.r.ExecutionRuntimes(ctx); err == nil && len(runtimes) != 0 {
		t.Fatalf("runtimes without the daemon opt-in: %#v", runtimes)
	}
	if kernels, err := f.r.EvalKernels(ctx, session.ID); err == nil && len(kernels) != 0 {
		t.Fatalf("kernels without the daemon opt-in: %#v", kernels)
	}
	if _, err := f.r.CreateEvalKernel(ctx, session.ID, "python"); err == nil {
		t.Fatal("a kernel was created without the daemon opt-in")
	}
	if processes, err := f.r.ProcessCensus(ctx, session.ID); err != nil || len(processes) != 0 {
		t.Fatalf("census = %#v, %v", processes, err)
	}
	f.noEngine(t)
}

// DESK-W3-SubWP2 Eval with the daemon opted in: execute binds the generation, restart keeps the
// workspace files, reset wipes them, a stale interrupt touches nothing and the census lists the worker.
func TestDaemonEvalKernelLifecycle(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 for the eval kernel")
	}
	t.Setenv("LCX_EVAL_ENABLED", "1")
	t.Setenv("LCX_EVAL_PYTHON", python)
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "eval fixture")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := f.r.EvalConfig(ctx)
	if err != nil || !cfg.Daemon || !cfg.Enabled {
		t.Fatalf("EvalConfig = %#v, %v", cfg, err)
	}
	if kernels, err := f.r.EvalKernels(ctx, session.ID); err != nil || len(kernels) != 0 {
		t.Fatalf("a read started a kernel: %#v, %v", kernels, err)
	}
	kernel, err := f.r.CreateEvalKernel(ctx, session.ID, "python")
	if err != nil {
		t.Fatal(err)
	}
	if !kernel.Alive || kernel.Language != "python" || kernel.Generation == 0 {
		t.Fatalf("kernel = %#v", kernel)
	}
	if _, err := f.r.ExecuteEvalKernel(ctx, session.ID, kernel.ID, "x = 41\nopen('keep.txt', 'w').write('kept')", nil, kernel.Generation); err != nil {
		t.Fatal(err)
	}
	inspection, err := f.r.InspectEvalKernel(ctx, session.ID, kernel.ID, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range inspection.Entries {
		found = found || (e.Name == "x" && e.Type == "int")
	}
	if !found {
		t.Fatalf("inspection = %#v", inspection)
	}
	if processes, err := f.r.ProcessCensus(ctx, session.ID); err != nil || len(processes) == 0 {
		t.Fatalf("census with a live kernel = %#v, %v", processes, err)
	}

	restarted, err := f.r.RestartEvalKernel(ctx, session.ID, kernel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Generation <= kernel.Generation {
		t.Fatalf("restart generation %d after %d", restarted.Generation, kernel.Generation)
	}
	// The old generation is refused: the cell was bound to a kernel that no longer exists.
	if _, err := f.r.ExecuteEvalKernel(ctx, session.ID, kernel.ID, "print('late')", nil, kernel.Generation); err == nil {
		t.Fatal("a cell bound to the previous generation ran")
	}
	kept, err := f.r.ExecuteEvalKernel(ctx, session.ID, kernel.ID, "print(open('keep.txt').read())", nil, restarted.Generation)
	if err != nil || kept.Stdout != "kept\n" {
		t.Fatalf("after restart: %#v, %v", kept, err)
	}
	// An interrupt for a request that is not running is a no-op that names the target.
	outcome, err := f.r.InterruptEvalKernel(ctx, session.ID, kernel.ID, kept.RequestID, kernel.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Status == "interrupted" {
		t.Fatalf("a stale interrupt stopped something: %#v", outcome)
	}

	reset, err := f.r.ResetEvalKernel(ctx, session.ID, kernel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reset.Generation <= restarted.Generation {
		t.Fatalf("reset generation %d after %d", reset.Generation, restarted.Generation)
	}
	wiped, err := f.r.ExecuteEvalKernel(ctx, session.ID, kernel.ID, "import os\nprint(os.path.exists('keep.txt'))", nil, reset.Generation)
	if err != nil || wiped.Stdout != "False\n" {
		t.Fatalf("after reset: %#v, %v", wiped, err)
	}
	if err := f.r.CloseEvalKernel(ctx, session.ID, kernel.ID); err != nil {
		t.Fatal(err)
	}
	f.noEngine(t)
}

// DESK-W3-SubWP2 Notebook execution with the daemon opted in: a cell runs only on the explicit run,
// its output and execution count land in the document, the kernel and its resources are the daemon's,
// and a kernel reset is the explicit action alone.
func TestDaemonNotebookRunCellAndKernelViews(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 for the notebook kernel")
	}
	t.Setenv("LCX_EVAL_ENABLED", "1")
	t.Setenv("LCX_EVAL_PYTHON", python)
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "notebook run fixture")
	if err != nil {
		t.Fatal(err)
	}
	runtimes, err := f.r.ExecutionRuntimes(ctx)
	if err != nil || len(runtimes) == 0 {
		t.Fatalf("runtimes = %#v, %v", runtimes, err)
	}
	nb, err := f.r.CreateExecutionNotebook(ctx, session.ID, "Run", "python")
	if err != nil {
		t.Fatal(err)
	}
	nb, err = f.r.AddExecutionCell(ctx, session.ID, nb.ID, ExecutionCell{CellType: "code", Source: "print(6 * 7)"}, -1, nb.Version)
	if err != nil {
		t.Fatal(err)
	}
	if kernels, err := f.r.ExecutionKernels(ctx, session.ID); err != nil || len(kernels) != 0 {
		t.Fatalf("an edit started a kernel: %#v, %v", kernels, err)
	}
	ran, err := f.r.RunExecutionCell(ctx, session.ID, nb.ID, nb.Document.Cells[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	cell := ran.Document.Cells[0]
	if cell.ExecutionCount == nil || len(cell.Outputs) == 0 || ran.Version <= nb.Version {
		t.Fatalf("ran cell = %#v (version %d after %d)", cell, ran.Version, nb.Version)
	}
	kernels, err := f.r.ExecutionKernels(ctx, session.ID)
	if err != nil || len(kernels) != 1 || kernels[0].Language != "python" || !kernels[0].Alive {
		t.Fatalf("kernels = %#v, %v", kernels, err)
	}
	resources, err := f.r.ExecutionResources(ctx, session.ID)
	if err != nil || len(resources) != 1 || resources[0].Kernel.SessionID != kernels[0].SessionID || resources[0].Limits != nil {
		t.Fatalf("resources = %#v, %v", resources, err)
	}
	if err := f.r.ResetExecutionKernel(ctx, session.ID, "python"); err != nil {
		t.Fatal(err)
	}
	if err := f.r.CloseExecutionKernel(ctx, session.ID, "python"); err != nil {
		t.Fatal(err)
	}
	if kernels, err := f.r.ExecutionKernels(ctx, session.ID); err != nil || len(kernels) != 0 && kernels[0].Alive {
		t.Fatalf("after close: %#v, %v", kernels, err)
	}
	f.noEngine(t)
}
