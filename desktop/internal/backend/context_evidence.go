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
	return r.daemonExecutionResources(ctx, id)
}
