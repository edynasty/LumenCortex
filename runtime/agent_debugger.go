package runtime

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/internal/agent"
)

type AgentDebugOptions = agent.DebugOptions
type AgentDebugBreakpoint = agent.DebugBreakpoint
type AgentDebugSnapshot = agent.DebugSnapshot

// AgentDebugCommand is host-only; it is not registered as an Agent tool.
// RunID + Revision prevent a delayed UI command from controlling a new run or pause.
type AgentDebugCommand struct {
	SessionID   string                 `json:"sessionId"`
	RunID       string                 `json:"runId"`
	Revision    uint64                 `json:"revision"`
	Action      string                 `json:"action"`
	Breakpoints []AgentDebugBreakpoint `json:"breakpoints,omitempty"`
}

// trackRun closes the controller under its own lock before untracking the
// run. A pinned controller can therefore never act on its successor.
func (e *Engine) agentDebugRun(ctx context.Context, sessionID string) (*agent.DebugControl, context.CancelFunc, error) {
	if err := e.runtimeEventAccess(ctx, sessionID); err != nil {
		return nil, nil, err
	}
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	if run := e.runs[sessionID]; run != nil {
		return run.debug, run.cancel, nil
	}
	return nil, nil, nil
}

func (e *Engine) AgentDebugSnapshot(ctx context.Context, sessionID string) (AgentDebugSnapshot, error) {
	control, _, err := e.agentDebugRun(ctx, sessionID)
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	if control == nil {
		return AgentDebugSnapshot{State: "inactive"}, nil
	}
	return control.Snapshot(), nil
}

func (e *Engine) ControlAgentDebug(ctx context.Context, command AgentDebugCommand) (AgentDebugSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return AgentDebugSnapshot{}, err
	}
	control, cancel, err := e.agentDebugRun(ctx, command.SessionID)
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	if control == nil {
		return AgentDebugSnapshot{}, agent.ErrDebugStale
	}
	if command.Action == "close" {
		// Legacy native API only. The Host wire never accepts this alias.
		command.Action = "cancel"
	}
	snapshot, err := control.CommandForRun(ctx, command.RunID, command.Revision, command.Action, command.Breakpoints, cancel)
	if errors.Is(err, agent.ErrDebugPersistence) {
		e.events.publish("hub.state.error", command.SessionID, map[string]any{"phase": "resume", "runId": command.RunID, "error": "resume persistence failed"})
	}
	return snapshot, err
}
