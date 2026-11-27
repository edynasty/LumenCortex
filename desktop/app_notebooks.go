package main

import (
	"context"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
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

func (a *App) SaveExecutionNotebook(sessionID, ref string, document backend.ExecutionNotebookDocument, expectedVersion int64) (backend.ExecutionNotebook, error) {
	return a.backend.SaveExecutionNotebook(context.Background(), sessionID, ref, document, expectedVersion)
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

// GetEvalConfig reports the execution configuration this process resolved: the executables the host
// named and whether they were explicit. The notebook's empty state uses it to explain what to set.
func (a *App) GetEvalConfig() backend.EvalConfig {
	return backend.EvalConfiguration()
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
