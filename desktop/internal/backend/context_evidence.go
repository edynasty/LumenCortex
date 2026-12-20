package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/evalapi"
)

type KernelHealth = evalapi.Health
type ExecutionLimits = evalapi.Limits

type ExecutionResource struct {
	Kernel    ExecutionKernel  `json:"kernel"`
	Health    KernelHealth     `json:"health"`
	Limits    *ExecutionLimits `json:"limits,omitempty"`
	LastUsage *evalapi.Usage   `json:"lastUsage,omitempty"`
}

// GetContextGraph reads the bounded context projection through the open owner's Host.
func (r *Runtime) GetContextGraph(ctx context.Context, id string) (ContextGraphView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return ContextGraphView{}, err
	}
	return h.contextGraph(ctx, id)
}

func (r *Runtime) ExecutionResources(ctx context.Context, id string) ([]ExecutionResource, error) {
	if r.daemonRequested {
		return r.daemonExecutionResources(ctx, id)
	}
	e, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	kernels, err := e.ExecutionKernels(ctx, id)
	if err != nil {
		return nil, err
	}
	manifests, err := e.EvalRuntimes(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := e.EvalSessions(ctx, id)
	if err != nil {
		return nil, err
	}
	budgets := make(map[string]evalapi.Budget, len(sessions))
	for _, session := range sessions {
		budgets[session.ID] = session.Budget
	}
	limits := map[string]ExecutionLimits{}
	for _, m := range manifests {
		limits[m.ID] = m.Limits
	}
	out := make([]ExecutionResource, 0, len(kernels))
	for _, kernel := range kernels {
		health, err := e.EvalHealth(ctx, id, kernel.SessionID)
		if err != nil {
			return nil, err
		}
		limit := limits[kernel.RuntimeID]
		resource := ExecutionResource{Kernel: kernel, Health: health, Limits: &limit}
		budget := budgets[kernel.SessionID]
		resource.Limits.WallSeconds = budget.WallSeconds
		resource.Limits.CPUSeconds = budget.CPUSeconds
		resource.Limits.MemoryBytes = budget.MemoryBytes
		resource.Limits.OutputBytes = budget.OutputBytes
		resource.Limits.ArtifactBytes = budget.ArtifactBytes
		resource.Limits.DiskBytes = budget.DiskBytes
		results, err := e.EvalResults(ctx, id, kernel.SessionID)
		if err != nil {
			return nil, err
		}
		if len(results) > 0 && results[len(results)-1].Generation == health.Generation {
			usage := results[len(results)-1].Usage
			resource.LastUsage = &usage
		}
		out = append(out, resource)
	}
	return out, nil
}
