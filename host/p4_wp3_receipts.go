package host

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/commandeffect"
)

// The namespace flight may have waited behind another command. Recheck once
// it owns the reservation. Keep bounded document transactions inside the
// grant hold; kernel calls recheck at dispatch and must not pin revocation
// for the lifetime of an interpreter request.
func (h *callEnv) executeTracked(ctx context.Context, raw json.RawMessage, fn handler) (any, error) {
	release, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	switch h.p4.method.Capability {
	case hostapi.CapNotebooksWrite, hostapi.CapSkillsWrite:
		defer release()
	default:
		release()
	}
	// Admission itself is reversible. Once any nested operation has crossed
	// its boundary, no later refusal (even from a different cell) is proof
	// that the command did nothing. Keep the bit across cancellation too.
	ctx, started := commandeffect.Track(ctx)
	resp, err := fn(ctx, h, raw)
	if h.p4.method.Name == hostapi.MethodSessionCreateWithContext {
		h.p4.createdSession = h.effect.sessionID
	}
	if started.Load() || err == nil {
		h.markEffectCommitted(h.p4.sessionID, "")
	}
	if err != nil {
		return nil, err
	}
	if err := h.checkPostEffectHook(h.p4.method.Name); err != nil {
		return nil, err
	}
	return resp, nil
}

// A receipt is a durable disposition, not a second notebook or transcript.
// Project from the typed response, never from a serialized client request.
func wp3ReceiptReply(resp any) (json.RawMessage, error) {
	notebook := func(n hostapi.NotebookView) hostapi.NotebookView {
		return hostapi.NotebookView{NotebookID: n.NotebookID, SessionID: n.SessionID, Version: n.Version, UpdatedAt: n.UpdatedAt, UpdatedBy: n.UpdatedBy, Omitted: true}
	}
	switch r := resp.(type) {
	case hostapi.NotebookView:
		return json.Marshal(notebook(r))
	case hostapi.NotebookRunResult:
		r.Notebook = notebook(r.Notebook)
		return json.Marshal(r)
	case hostapi.EvalKernelExecuteResult:
		return json.Marshal(hostapi.EvalKernelExecuteResult{KernelID: r.KernelID, RequestID: r.RequestID, CellID: r.CellID,
			RuntimeID: r.RuntimeID, Language: r.Language, Generation: r.Generation, Status: r.Status, StateStatus: r.StateStatus,
			Lost: r.Lost, ExitCode: r.ExitCode, PartialEffects: r.PartialEffects, Limit: r.Limit, Enforcement: r.Enforcement,
			OutputTruncated: r.OutputTruncated, Usage: r.Usage, Displays: []hostapi.EvalDisplay{}, Artifacts: []hostapi.EvalArtifactView{}, Omitted: true})
	case hostapi.NotebookDeleteResult, hostapi.NotebookInterruptResult, hostapi.NotebookKernelControlResult,
		hostapi.EvalKernelView, hostapi.EvalKernelLifecycleResult, hostapi.EvalKernelRestartResult, hostapi.EvalKernelInterruptOutcome:
		return json.Marshal(r)
	default:
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
}
