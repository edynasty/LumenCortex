package backend

import (
	"context"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type AgentDebugSnapshot = lcx.AgentDebugSnapshot
type AgentDebugCommand = lcx.AgentDebugCommand

func (r *Runtime) AgentDebugSnapshot(ctx context.Context, id string) (AgentDebugSnapshot, error) {
	e, err := r.currentEngine()
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	return e.AgentDebugSnapshot(ctx, id)
}
func (r *Runtime) ControlAgentDebug(ctx context.Context, command AgentDebugCommand) (AgentDebugSnapshot, error) {
	e, err := r.currentEngine()
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	return e.ControlAgentDebug(ctx, command)
}
