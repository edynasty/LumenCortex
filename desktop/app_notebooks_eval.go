package main

import (
	"context"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// Execution notebooks (the multi-language Notebook surface of a session). Every method is a thin
// pass-through to Core: the document, its compare-and-set version, the kernels and the artifacts are
// Core's, and the UI never reimplements them. RunExecutionNotebook blocks for as long as the cells
// take; Cancel calls InterruptExecutionNotebook from another call, which is why the Wails binding
// dispatches each call on its own goroutine.

func (a *App) ExecutionNotebooks(sessionID string) ([]backend.ExecutionNotebookInfo, error) {
	return a.backend.ExecutionNotebooks(context.Background(), sessionID)
}

func (a *App) ExecutionNotebook(sessionID, ref string) (backend.ExecutionNotebook, error) {
	return a.backend.ExecutionNotebook(context.Background(), sessionID, ref)
}

func (a *App) ExecutionRuntimes() ([]backend.ExecutionRuntime, error) {
	return a.backend.ExecutionRuntimes(context.Background())
}

func (a *App) ExecutionKernels(sessionID string) ([]backend.ExecutionKernel, error) {
	return a.backend.ExecutionKernels(context.Background(), sessionID)
}

// ExecutionNotebookRuns reports the runs in flight in Core, so a page that opens while a run is
// executing shows that run instead of guessing from its own state.
func (a *App) ExecutionNotebookRuns(sessionID string) ([]backend.ExecutionNotebookRun, error) {
	return a.backend.ExecutionNotebookRuns(context.Background(), sessionID)
}

func (a *App) CreateExecutionNotebook(sessionID, title, language string) (backend.ExecutionNotebook, error) {
	return a.backend.CreateExecutionNotebook(context.Background(), sessionID, title, language)
}

func (a *App) DeleteExecutionNotebook(sessionID, ref string) error {
	return a.backend.DeleteExecutionNotebook(context.Background(), sessionID, ref)
}

func (a *App) AddExecutionCell(sessionID, ref string, cell backend.ExecutionCell, index int, expectedVersion int64) (backend.ExecutionNotebook, error) {
	return a.backend.AddExecutionCell(context.Background(), sessionID, ref, cell, index, expectedVersion)
}

func (a *App) UpdateExecutionCell(sessionID, ref string, cell backend.ExecutionCell, expectedVersion int64) (backend.ExecutionNotebook, error) {
	return a.backend.UpdateExecutionCell(context.Background(), sessionID, ref, cell, expectedVersion)
}

func (a *App) DeleteExecutionCell(sessionID, ref, cellID string, expectedVersion int64) (backend.ExecutionNotebook, error) {
	return a.backend.DeleteExecutionCell(context.Background(), sessionID, ref, cellID, expectedVersion)
}

func (a *App) MoveExecutionCell(sessionID, ref, cellID string, index int, expectedVersion int64) (backend.ExecutionNotebook, error) {
	return a.backend.MoveExecutionCell(context.Background(), sessionID, ref, cellID, index, expectedVersion)
}

func (a *App) RunExecutionCell(sessionID, ref, cellID string) (backend.ExecutionNotebook, error) {
	return a.backend.RunExecutionCell(context.Background(), sessionID, ref, cellID)
}

func (a *App) RunExecutionNotebook(sessionID, ref string, replay bool) (backend.ExecutionNotebook, error) {
	return a.backend.RunExecutionNotebook(context.Background(), sessionID, ref, replay)
}

func (a *App) InterruptExecutionNotebook(sessionID, ref string) error {
	return a.backend.InterruptExecutionNotebook(context.Background(), sessionID, ref)
}

func (a *App) ResetExecutionKernel(sessionID, language string) error {
	return a.backend.ResetExecutionKernel(context.Background(), sessionID, language)
}

func (a *App) CloseExecutionKernel(sessionID, language string) error {
	return a.backend.CloseExecutionKernel(context.Background(), sessionID, language)
}

func (a *App) ExecutionArtifact(sessionID, evalSessionID, artifactID string) (backend.ExecutionArtifact, error) {
	return a.backend.ExecutionArtifact(context.Background(), sessionID, evalSessionID, artifactID)
}

// StoredExecutionArtifact reads one artifact the notebook kept durably (a reference without
// notDurable). It works after a restart, unlike a kernel-scoped reference.
func (a *App) StoredExecutionArtifact(sessionID, artifactID string) (backend.ExecutionArtifact, error) {
	return a.backend.StoredExecutionArtifact(context.Background(), sessionID, artifactID)
}

// GetEvalConfig reports the execution configuration of the session: in the daemon session the
// daemon's opt-in and runtimes, never this process's environment; in the Embedded one the executables
// this process named and whether they were explicit. The notebook's empty state uses it to explain
// what to set.
func (a *App) GetEvalConfig() (backend.EvalConfig, error) {
	return a.backend.EvalConfig(context.Background())
}

// PickNotebookFile opens the native file picker for one .ipynb import. An empty path means the user
// cancelled; nothing is imported.
func (a *App) PickNotebookFile() (string, error) {
	return wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title: "Import notebook",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "Jupyter notebook (*.ipynb)", Pattern: "*.ipynb"},
		},
	})
}

// PickNotebookExportPath opens the native save dialog for one .ipynb export.
func (a *App) PickNotebookExportPath(defaultName string) (string, error) {
	if defaultName == "" {
		defaultName = "notebook.ipynb"
	}
	return wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
		Title:           "Export notebook",
		DefaultFilename: defaultName,
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "Jupyter notebook (*.ipynb)", Pattern: "*.ipynb"},
		},
	})
}

// ImportExecutionNotebook stores the .ipynb file at path as a new notebook of the session. It never
// executes a cell.
func (a *App) ImportExecutionNotebook(sessionID, title, path string) (backend.ExecutionNotebook, error) {
	return a.backend.ImportExecutionNotebookFile(context.Background(), sessionID, title, path)
}

// ExportExecutionNotebook writes the notebook as a standard .ipynb file and returns the saved path.
func (a *App) ExportExecutionNotebook(sessionID, ref, path string) (string, error) {
	return a.backend.ExportExecutionNotebookFile(context.Background(), sessionID, ref, path)
}

// Eval kernel control for the Desktop inspector: the persistent Python and JavaScript workers of a
// session, their enforcement, one console execution and the session's process census. Every method
// is a thin pass-through; Core owns the kernels, the bounds and the census.
func (a *App) EvalKernels(sessionID string) ([]backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.EvalKernels(ctx, sessionID)
}

func (a *App) CreateEvalKernel(sessionID, runtimeID string) (backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.CreateEvalKernel(ctx, sessionID, runtimeID)
}

// ExecuteEvalKernel blocks for as long as the cell runs. Core bounds the cell by the kernel's wall
// budget and ends it on InterruptEvalKernel (the request id Core reports as the kernel's
// ActiveRequestID). A call deadline shorter than that budget would have Core kill the worker under a
// legitimate cell and lose the kernel state, so the call runs under the app's lifetime only: it
// returns when the app shuts down, and the kernel stays the daemon's (LIFE-02).
//
// generation is the kernel generation the panel read; the daemon session refuses the cell on a kernel
// that restarted since (0 binds none).
func (a *App) ExecuteEvalKernel(sessionID, kernelID, code string, inputs []backend.EvalKernelInput, generation float64) (backend.EvalKernelResult, error) {
	base := a.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.ExecuteEvalKernel(ctx, sessionID, kernelID, code, inputs, uint64(generation))
}

func (a *App) InspectEvalKernel(sessionID, kernelID string, names []string, limit int) (backend.EvalKernelInspection, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.InspectEvalKernel(ctx, sessionID, kernelID, names, limit)
}

func (a *App) RestartEvalKernel(sessionID, kernelID string) (backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.RestartEvalKernel(ctx, sessionID, kernelID)
}

func (a *App) ResetEvalKernel(sessionID, kernelID string) (backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ResetEvalKernel(ctx, sessionID, kernelID)
}

func (a *App) InterruptEvalKernel(sessionID, kernelID, requestID string, generation float64) (backend.EvalKernelInterruptOutcome, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.InterruptEvalKernel(ctx, sessionID, kernelID, requestID, uint64(generation))
}

func (a *App) CloseEvalKernel(sessionID, kernelID string) error {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.CloseEvalKernel(ctx, sessionID, kernelID)
}

// ProcessCensus lists the session's supervised child processes with the enforcement actually applied.
func (a *App) ProcessCensus(sessionID string) ([]backend.ProcessInfo, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProcessCensus(ctx, sessionID)
}
