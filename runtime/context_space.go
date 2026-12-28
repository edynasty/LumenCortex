package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// ContextSpaceStatus reports the effective soft aperture (zero means auto),
// including queued controls, alongside the durable maintenance boundaries.
type ContextSpaceStatus struct {
	WorkingTokens  int   `json:"workingTokens"`
	Pending        bool  `json:"pending"`
	WindowStartSeq int64 `json:"windowStartSeq"`
	ShakeBeforeSeq int64 `json:"shakeBeforeSeq"`
}

// ContextSpace reads the session's aperture without acquiring its run lock,
// consuming edits, pricing a request or inspecting the transcript.
func (e *Engine) ContextSpace(ctx context.Context, id string) (ContextSpaceStatus, error) {
	if err := e.requireNativeContext(ctx, id); err != nil {
		return ContextSpaceStatus{}, err
	}
	if err := e.HostSessionAccess(ctx, id); err != nil {
		return ContextSpaceStatus{}, err
	}
	// Read the inbox first: a step atomically persists and consumes edits.
	// Reading the version first could miss an edit on both sides of that commit.
	edits, err := e.inboxEdits(ctx, id)
	if err != nil {
		return ContextSpaceStatus{}, err
	}
	state, err := e.loadTaskState(ctx, id)
	if err != nil {
		return ContextSpaceStatus{}, err
	}
	tokens, pending := taskstate.PendingWorkingTokens(edits)
	if !pending {
		tokens = state.WorkingTokens
	}
	if err := e.HostSessionAccess(ctx, id); err != nil {
		return ContextSpaceStatus{}, err
	}
	return ContextSpaceStatus{
		WorkingTokens: tokens, Pending: pending,
		WindowStartSeq: state.WindowStartSeq, ShakeBeforeSeq: state.ShakeBeforeSeq,
	}, nil
}

// SetContextSpace queues a session-local soft aperture for the next step or
// Start. It never takes the run lock or advances a durable maintenance boundary.
func (e *Engine) SetContextSpace(ctx context.Context, id string, tokens int) (ContextSpaceStatus, error) {
	raw, err := taskstate.EncodeWorkingTokensEdit(tokens)
	if err != nil {
		return ContextSpaceStatus{}, err
	}
	if err := e.HostSessionAccess(ctx, id); err != nil {
		return ContextSpaceStatus{}, err
	}
	if err := e.requireNativeContext(ctx, id); err != nil {
		return ContextSpaceStatus{}, err
	}
	seq, err := e.store.QueueEdit(ctx, id, raw)
	if err != nil {
		return ContextSpaceStatus{}, err
	}
	commandeffect.Mark(ctx)
	e.events.publish("task_state.edit_queued", id, map[string]any{"seq": seq})
	return e.ContextSpace(ctx, id)
}
