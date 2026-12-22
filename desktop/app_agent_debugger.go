package main

import "github.com/edynasty/LumenCortex-Desktop/internal/backend"

func (a *App) GetAgentDebugSnapshot(id string) (backend.AgentDebugSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.AgentDebugSnapshot(ctx, id)
}
func (a *App) ControlAgentDebug(command backend.AgentDebugCommand) (backend.AgentDebugSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ControlAgentDebug(ctx, command)
}
