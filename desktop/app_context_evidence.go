package main

import "github.com/edynasty/LumenCortex-Desktop/internal/backend"

func (a *App) GetContextGraph(id string) (backend.ContextGraphView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetContextGraph(ctx, id)
}
func (a *App) ExecutionResources(id string) ([]backend.ExecutionResource, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ExecutionResources(ctx, id)
}
