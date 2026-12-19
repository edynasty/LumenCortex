package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/agent"
)

// AgentDebugWatch is a read-only handle to just the controller at open.
// It holds no subscription, run lock or cancellation authority.
type AgentDebugWatch struct {
	engine    *Engine
	sessionID string
	control   *agent.DebugControl
}

func (e *Engine) WatchAgentDebug(ctx context.Context, sessionID string) (*AgentDebugWatch, error) {
	control, _, err := e.agentDebugRun(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return &AgentDebugWatch{engine: e, sessionID: sessionID, control: control}, nil
}

// Snapshot returns metadata and the signal captured with that revision. A nil
// signal means the observed run has ended or was inactive at open.
func (w *AgentDebugWatch) Snapshot(ctx context.Context) (AgentDebugSnapshot, <-chan struct{}, error) {
	if err := w.engine.runtimeEventAccess(ctx, w.sessionID); err != nil {
		return AgentDebugSnapshot{}, nil, err
	}
	if w.control == nil {
		return AgentDebugSnapshot{State: "inactive"}, nil, nil
	}
	s, changed := w.control.WatchSnapshot()
	return s, changed, nil
}
