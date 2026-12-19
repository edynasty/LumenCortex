package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"strconv"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Recheck after each potentially long wait, but never hold a grant while
// calling a kernel. Otherwise revocation and interrupts could block on code.
func (h *callEnv) notebookBefore(ctx context.Context) error {
	release, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return err
	}
	release()
	return nil
}

func notebookRun(ctx context.Context, h *callEnv, id, cell string, replay bool) (any, error) {
	if h.engine.EvalConfiguration() == nil {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	run, err := h.engine.HostRunExecutionNotebook(ctx, h.p4.sessionID, id, cell, replay, h.notebookBefore)
	if err != nil {
		// A recorded execution failure is a partial result, not permission to
		// repeat effects. Never translate admission failures into success.
		var apiErr *hostapi.Error
		if run.Notebook.ID == "" || errors.As(err, &apiErr) || ctx.Err() != nil {
			return nil, notebookError(h, err)
		}
	}
	out := hostapi.NotebookRunResult{Notebook: notebookView(run.Notebook), Cells: make([]hostapi.NotebookCellOutcome, len(run.Cells)), Replay: replay, Partial: run.Partial}
	for i, c := range run.Cells {
		out.Cells[i] = hostapi.NotebookCellOutcome{CellID: c.CellID, Language: c.Language, RuntimeID: c.RuntimeID, KernelID: c.KernelID, Generation: notebookGeneration(c.Generation), RequestID: c.RequestID, Status: c.Status, PartialEffects: c.PartialEffects}
	}
	return out, nil
}

func handleP4NotebooksCellRun(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksCellRunRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	return notebookRun(ctx, h, req.NotebookID, req.CellID, false)
}

func handleP4NotebooksRun(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksRunRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	return notebookRun(ctx, h, req.NotebookID, "", req.Replay)
}

func handleP4NotebooksInterrupt(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksInterruptRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	outcome, err := h.engine.HostInterruptExecutionNotebook(ctx, h.p4.sessionID, req.NotebookID, h.notebookBefore)
	if err != nil {
		return nil, notebookError(h, err)
	}
	out := hostapi.NotebookInterruptResult{NotebookID: req.NotebookID, RequestID: outcome.RequestID, Generation: notebookGeneration(outcome.Generation), ResultStatus: outcome.ResultStatus}
	switch outcome.Status {
	case evalapi.InterruptInterrupted, evalapi.InterruptCancelledBeforeStart:
		out.Status = "interrupted"
	case evalapi.InterruptNoActiveExecution:
		out.Status = "idle"
	case evalapi.InterruptTargetFinished:
		out.Status = "already_completed"
	case evalapi.InterruptGenerationMismatch:
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
	default:
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	return out, nil
}

func handleP4NotebooksKernelControl(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksKernelControlRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	applied, err := h.engine.HostControlExecutionKernel(ctx, h.p4.sessionID, req.Language, string(req.Action), h.notebookBefore)
	if err != nil {
		return nil, notebookError(h, err)
	}
	return hostapi.NotebookKernelControlResult{Language: req.Language, Action: req.Action, Applied: applied}, nil
}

func handleP4NotebooksKernels(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	kernels, err := h.engine.ExecutionKernels(ctx, h.p4.sessionID)
	if err != nil {
		return nil, notebookError(h, err)
	}
	out := hostapi.NotebooksKernelsView{Kernels: make([]hostapi.NotebookKernelView, len(kernels))}
	for i, k := range kernels {
		out.Kernels[i] = hostapi.NotebookKernelView{KernelID: k.SessionID, RuntimeID: k.RuntimeID, Language: k.Language, State: k.State, Generation: strconv.FormatUint(k.Generation, 10), Alive: k.Alive, CreatedAt: notebookTime(k.CreatedAt)}
	}
	return out, nil
}

func handleP4NotebooksRuns(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	runs, err := h.engine.ExecutionNotebookRuns(ctx, h.p4.sessionID)
	if err != nil {
		return nil, notebookError(h, err)
	}
	out := hostapi.NotebooksRunsView{Runs: make([]hostapi.NotebookRunView, len(runs))}
	for i, r := range runs {
		out.Runs[i] = hostapi.NotebookRunView{NotebookID: r.NotebookID, CellID: r.CellID, Replay: r.Replay, StartedAt: notebookTime(r.StartedAt)}
	}
	return out, nil
}

// Resource results contain usage and artifact metadata only. Never return
// Eval sessions directly: they carry workspaces, grants and private errors.
func notebookResource(kernel evalapi.Session, results []evalapi.Result) hostapi.NotebookResourceView {
	view := hostapi.NotebookResourceView{KernelID: kernel.ID, Language: kernel.Language, RuntimeID: kernel.RuntimeID, State: kernel.State, Alive: kernel.Alive(), Generation: strconv.FormatUint(kernel.Generation, 10), ActiveRequestID: kernel.ActiveRequestID, Enforcement: p4EvalEnforcement(kernel.Enforcement), Results: make([]hostapi.EvalResourceResult, 0, len(results))}
	for _, r := range results {
		if r.SessionID != kernel.ID {
			continue
		}
		view.Results = append(view.Results, hostapi.EvalResourceResult{RequestID: r.RequestID, CellID: r.CellID, Status: r.Status, StateStatus: r.StateStatus, Generation: strconv.FormatUint(r.Generation, 10), Usage: p4EvalUsage(r.Usage), Artifacts: p4EvalArtifacts(r.Artifacts)})
	}
	return view
}

func handleP4NotebooksResources(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	config := P4EvalConfig(h.engine.EvalConfiguration())
	if !config.Enabled {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	kernels, err := h.engine.EvalSessions(ctx, h.p4.sessionID)
	if err != nil {
		return nil, notebookError(h, err)
	}
	out := hostapi.NotebooksResourcesView{Runtimes: config.Runtimes, Kernels: make([]hostapi.NotebookResourceView, 0, len(kernels))}
	for _, k := range kernels {
		if k.OwnerID != h.p4.sessionID {
			continue
		}
		results, err := h.engine.EvalResults(ctx, h.p4.sessionID, k.ID)
		if err != nil {
			return nil, notebookError(h, err)
		}
		out.Kernels = append(out.Kernels, notebookResource(k, results))
	}
	return out, nil
}

func notebookArtifactReply(h *callEnv, a runtime.ExecutionArtifact, kernel string, err error) (any, error) {
	if errors.Is(err, fs.ErrNotExist) {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	if err != nil {
		return nil, notebookError(h, err)
	}
	if len(a.Data) > runtime.ExecutionNotebookArtifactMaxBytes || base64.StdEncoding.EncodedLen(len(a.Data)) > hostapi.MaxProjectionPageBytes {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	out := hostapi.NotebookArtifactView{SessionID: h.p4.sessionID, EvalSessionID: kernel, ArtifactID: a.ArtifactID, CellID: a.CellID, MIME: a.MIME, Size: a.Size, SHA256: a.SHA256, CreatedAt: notebookTime(a.CreatedAt), DataBase64: base64.StdEncoding.EncodeToString(a.Data)}
	return p4Bounded(h.p4.method.Name, out)
}

func handleP4NotebooksArtifactLive(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksArtifactLiveRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	a, err := h.engine.ExecutionArtifact(ctx, h.p4.sessionID, req.EvalSessionID, req.ArtifactID)
	return notebookArtifactReply(h, a, req.EvalSessionID, err)
}

func handleP4NotebooksArtifactStored(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksArtifactStoredRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	a, err := h.engine.StoredExecutionArtifact(ctx, h.p4.sessionID, req.ArtifactID)
	return notebookArtifactReply(h, a, "", err)
}
