package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// runOutputs is the kept tool output one run sees: that of the run's session.
type runOutputs struct {
	engine    *Engine
	sessionID string
}

func (e *Engine) runOutputs(sessionID string) toolset.OutputStore {
	return runOutputs{engine: e, sessionID: sessionID}
}

func (r runOutputs) Capture() *outputs.Capture { return r.engine.outputs.Capture(r.sessionID) }

// Read resolves a handle through the transcript: the copy is readable while the bash or MCP result that issued the
// handle is in it, neither withdrawn by a revocation nor emptied by the deletion of a session it named. A
// revocation that commits after the check fences the session, and the result of this call is then refused
// at its own commit.
func (r runOutputs) Read(ctx context.Context, handle string, q outputs.Query) (outputs.Page, error) {
	if !outputs.ValidHandle(handle) {
		return outputs.Page{}, outputs.ErrUnavailable
	}
	visible, err := r.engine.store.VisibleToolResult(ctx, r.sessionID, protocol.ToolBash, `"handle":"`+handle+`"`)
	if err == nil && !visible {
		visible, err = r.engine.store.VisibleMCPOutput(ctx, r.sessionID, handle)
	}
	if err != nil {
		return outputs.Page{}, err
	}
	if !visible {
		return outputs.Page{}, outputs.ErrUnavailable
	}
	page, err := r.engine.outputs.Read(r.sessionID, handle, q)
	if err != nil && !errors.Is(err, outputs.ErrGone) && !errors.Is(err, outputs.ErrRange) {
		r.engine.log.Warn("read kept tool output", "session_id", r.sessionID, "error", err)
		err = errors.New("the kept output could not be read")
	}
	return page, err
}

// sweepOutputs applies the job retention to kept tool output and removes that of deleted sessions.
func (e *Engine) sweepOutputs(ctx context.Context, cutoff time.Time) error {
	return e.outputs.Sweep(cutoff, func(id string) (bool, error) {
		_, err := e.store.Get(ctx, id)
		if errors.Is(err, session.ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	})
}
