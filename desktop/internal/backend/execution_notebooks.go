package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Execution notebooks are Core's: the document, its compare-and-set version, the kernels and the
// artifacts all live behind the Engine's execution-notebook methods. This adapter only adds what a
// desktop host needs around them: the language list for the picker, bounded file import/export, and
// artifact bytes as the base64 a Wails JSON call carries.

type ExecutionNotebook = lcx.ExecutionNotebook
type ExecutionNotebookInfo = lcx.ExecutionNotebookInfo
type ExecutionNotebookDocument = lcx.ExecutionNotebookDocument
type ExecutionCell = lcx.ExecutionCell
type ExecutionRuntime = lcx.ExecutionRuntime
type ExecutionKernel = lcx.ExecutionKernel
type ExecutionNotebookRun = lcx.ExecutionNotebookRun

// ExecutionArtifact is one artifact's bytes. Data crosses Wails JSON as base64.
type ExecutionArtifact struct {
	ArtifactID string `json:"artifactId"`
	SessionID  string `json:"sessionId"`
	CellID     string `json:"cellId"`
	MIME       string `json:"mime"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	CreatedAt  string `json:"createdAt"`
	Data       []byte `json:"data"`
}

// ExecutionNotebooks lists the session's execution notebooks, newest first.
func (r *Runtime) ExecutionNotebooks(ctx context.Context, sessionID string) ([]ExecutionNotebookInfo, error) {
	if r.daemonRequested {
		return r.daemonExecutionNotebooks(ctx, sessionID)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	return engine.ExecutionNotebooks(ctx, sessionID)
}

// ExecutionNotebook reads one notebook with its document.
func (r *Runtime) ExecutionNotebook(ctx context.Context, sessionID, ref string) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonExecutionNotebook(ctx, sessionID, ref)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.ExecutionNotebook(ctx, sessionID, ref)
}

// ExecutionRuntimes lists the languages an execution plugin provides, for the notebook's language
// picker. Core refuses the call when the host did not opt into execution.
func (r *Runtime) ExecutionRuntimes(ctx context.Context) ([]ExecutionRuntime, error) {
	if r.daemonRequested {
		return r.daemonExecutionRuntimes(ctx)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	manifests, err := engine.EvalRuntimes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ExecutionRuntime, 0, len(manifests))
	for _, manifest := range manifests {
		out = append(out, ExecutionRuntime{
			ID: manifest.ID, Language: manifest.Language,
			Version: manifest.Version, RuntimeVersion: manifest.RuntimeVersion,
		})
	}
	return out, nil
}

// ExecutionKernels lists the session's kernels with their live state.
func (r *Runtime) ExecutionKernels(ctx context.Context, sessionID string) ([]ExecutionKernel, error) {
	if r.daemonRequested {
		return r.daemonExecutionKernels(ctx, sessionID)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	return engine.ExecutionKernels(ctx, sessionID)
}

// ExecutionNotebookRuns lists the runs of the session's notebooks that are in flight. A page reads it
// on open, so a run that started before a route switch is still shown as running and offers Cancel
// instead of queueing a second run.
func (r *Runtime) ExecutionNotebookRuns(ctx context.Context, sessionID string) ([]ExecutionNotebookRun, error) {
	if r.daemonRequested {
		return r.daemonExecutionNotebookRuns(ctx, sessionID)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	return engine.ExecutionNotebookRuns(ctx, sessionID)
}

// CreateExecutionNotebook creates an empty notebook; language may be empty for a notebook whose cells
// each name their own.
func (r *Runtime) CreateExecutionNotebook(ctx context.Context, sessionID, title, language string) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonCreateExecutionNotebook(ctx, sessionID, title, language)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.CreateExecutionNotebook(ctx, sessionID, title, language)
}

// DeleteExecutionNotebook deletes one notebook and its kept revisions.
func (r *Runtime) DeleteExecutionNotebook(ctx context.Context, sessionID, ref string) error {
	if r.daemonRequested {
		return r.daemonDeleteExecutionNotebook(ctx, sessionID, ref)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return err
	}
	return engine.DeleteExecutionNotebook(ctx, sessionID, ref)
}

// AddExecutionCell inserts one cell at index (out of range appends).
func (r *Runtime) AddExecutionCell(ctx context.Context, sessionID, ref string, cell ExecutionCell, index int, expectedVersion int64) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonAddExecutionCell(ctx, sessionID, ref, cell, index, expectedVersion)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.AddExecutionCell(ctx, sessionID, ref, cell, index, expectedVersion)
}

// UpdateExecutionCell replaces one cell.
func (r *Runtime) UpdateExecutionCell(ctx context.Context, sessionID, ref string, cell ExecutionCell, expectedVersion int64) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonUpdateExecutionCell(ctx, sessionID, ref, cell, expectedVersion)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.UpdateExecutionCell(ctx, sessionID, ref, cell, expectedVersion)
}

// DeleteExecutionCell deletes one cell.
func (r *Runtime) DeleteExecutionCell(ctx context.Context, sessionID, ref, cellID string, expectedVersion int64) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonDeleteExecutionCell(ctx, sessionID, ref, cellID, expectedVersion)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.DeleteExecutionCell(ctx, sessionID, ref, cellID, expectedVersion)
}

// MoveExecutionCell moves one cell to index.
func (r *Runtime) MoveExecutionCell(ctx context.Context, sessionID, ref, cellID string, index int, expectedVersion int64) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonMoveExecutionCell(ctx, sessionID, ref, cellID, index, expectedVersion)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.MoveExecutionCell(ctx, sessionID, ref, cellID, index, expectedVersion)
}

// RunExecutionCell executes one cell on its language's kernel.
func (r *Runtime) RunExecutionCell(ctx context.Context, sessionID, ref, cellID string) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonRunExecutionCell(ctx, sessionID, ref, cellID)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.RunExecutionCell(ctx, sessionID, ref, cellID)
}

// RunExecutionNotebook executes every code cell in order; replay starts from clean kernels and clears
// the recorded results first. Both run synchronously for as long as the cells take: the notebook UI
// refreshes from Core's execution_notebook events while the call is in flight, and Cancel interrupts
// the kernels from another call.
func (r *Runtime) RunExecutionNotebook(ctx context.Context, sessionID, ref string, replay bool) (ExecutionNotebook, error) {
	if r.daemonRequested {
		return r.daemonRunExecutionNotebook(ctx, sessionID, ref, replay)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.RunExecutionNotebook(ctx, sessionID, ref, replay)
}

// InterruptExecutionNotebook interrupts the notebook's kernels.
func (r *Runtime) InterruptExecutionNotebook(ctx context.Context, sessionID, ref string) error {
	if r.daemonRequested {
		return r.daemonInterruptExecutionNotebook(ctx, sessionID, ref)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return err
	}
	return engine.InterruptExecutionNotebook(ctx, sessionID, ref)
}

// ResetExecutionKernel resets one language's kernel to a clean session.
func (r *Runtime) ResetExecutionKernel(ctx context.Context, sessionID, language string) error {
	if r.daemonRequested {
		return r.daemonExecutionKernelControl(ctx, sessionID, language, hostapi.KernelActionReset)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return err
	}
	return engine.ResetExecutionKernel(ctx, sessionID, language)
}

// CloseExecutionKernel closes one language's kernel.
func (r *Runtime) CloseExecutionKernel(ctx context.Context, sessionID, language string) error {
	if r.daemonRequested {
		return r.daemonExecutionKernelControl(ctx, sessionID, language, hostapi.KernelActionClose)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return err
	}
	return engine.CloseExecutionKernel(ctx, sessionID, language)
}

// ExecutionArtifact reads one artifact an execution recorded.
func (r *Runtime) ExecutionArtifact(ctx context.Context, sessionID, evalSessionID, artifactID string) (ExecutionArtifact, error) {
	if r.daemonRequested {
		return r.daemonExecutionArtifact(ctx, sessionID, evalSessionID, artifactID)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionArtifact{}, err
	}
	artifact, err := engine.ExecutionArtifact(ctx, sessionID, evalSessionID, artifactID)
	if err != nil {
		return ExecutionArtifact{}, err
	}
	return artifactData(artifact), nil
}

// artifactData is Core's artifact as the bridge carries it.
func artifactData(artifact lcx.ExecutionArtifact) ExecutionArtifact {
	return ExecutionArtifact{
		ArtifactID: artifact.ArtifactID, SessionID: artifact.SessionID, CellID: artifact.CellID,
		MIME: artifact.MIME, Size: artifact.Size, SHA256: artifact.SHA256,
		CreatedAt: artifact.CreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
		Data:      artifact.Data,
	}
}

// StoredExecutionArtifact reads one artifact the notebook kept durably: the bytes are host-owned, so
// they survive a restart and go with the session.
func (r *Runtime) StoredExecutionArtifact(ctx context.Context, sessionID, artifactID string) (ExecutionArtifact, error) {
	if r.daemonRequested {
		return r.daemonStoredExecutionArtifact(ctx, sessionID, artifactID)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionArtifact{}, err
	}
	artifact, err := engine.StoredExecutionArtifact(ctx, sessionID, artifactID)
	if err != nil {
		return ExecutionArtifact{}, err
	}
	return artifactData(artifact), nil
}

// ImportExecutionNotebookFile reads one .ipynb file and stores it as a new execution notebook. It
// executes nothing, and it refuses a file larger than the notebook body limit before reading it.
func (r *Runtime) ImportExecutionNotebookFile(ctx context.Context, sessionID, title, path string) (ExecutionNotebook, error) {
	if r.daemonRequested {
		data, err := readNotebookFile(path)
		if err != nil {
			return ExecutionNotebook{}, err
		}
		return r.daemonImportExecutionNotebook(ctx, sessionID, title, data)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	data, err := readNotebookFile(path)
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return engine.ImportExecutionNotebook(ctx, sessionID, title, data)
}

// ExportExecutionNotebookFile writes one notebook as a standard .ipynb file and returns the path it
// wrote (the .ipynb suffix is added when the chosen name has none).
func (r *Runtime) ExportExecutionNotebookFile(ctx context.Context, sessionID, ref, path string) (string, error) {
	if r.daemonRequested {
		document, err := r.daemonExportExecutionNotebook(ctx, sessionID, ref)
		if err != nil {
			return "", err
		}
		return writeNotebookFile(path, document)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return "", err
	}
	document, _, err := engine.ExportExecutionNotebook(ctx, sessionID, ref)
	if err != nil {
		return "", err
	}
	return writeNotebookFile(path, document)
}
