package daemon

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/resource"
	"github.com/edynasty/LumenCortex/runtime"
)

// ResourceSnapshot is a local diagnostic, not an IPC response. Never add up
// process-wide memory once per Engine or hold the pool lock across a store read.
type ResourceSnapshot struct {
	Process    resource.ProcessStats                 `json:"process"`
	Workspaces map[string]runtime.WorkspaceResources `json:"workspaces"`
}

func (m *WorkspaceManager) ResourceSnapshot(ctx context.Context) ResourceSnapshot {
	engines := m.Engines()
	out := ResourceSnapshot{
		Process:    resource.ObserveProcess(ctx),
		Workspaces: make(map[string]runtime.WorkspaceResources, len(engines)),
	}
	for id, engine := range engines {
		out.Workspaces[id] = engine.WorkspaceResources(ctx)
	}
	return out
}
