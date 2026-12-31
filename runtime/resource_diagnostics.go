package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/resource"
)

// ResourceSnapshot separates process-wide resident observations from a single
// Engine's storage and explicit reservations. None of these samples gate work.
type ResourceSnapshot struct {
	Process   resource.ProcessStats `json:"process"`
	Workspace WorkspaceResources    `json:"workspace"`
}

type WorkspaceResources struct {
	ReservedBytes int64                `json:"reservedBytes"`
	SQLite        resource.SQLiteStats `json:"sqlite"`
}

// WorkspaceResources avoids sampling the same process again for each open Engine.
func (e *Engine) WorkspaceResources(ctx context.Context) WorkspaceResources {
	return WorkspaceResources{ReservedBytes: e.resources.UsedBytes(), SQLite: e.store.SQLiteStats(ctx)}
}

func (e *Engine) ResourceSnapshot(ctx context.Context) ResourceSnapshot {
	return ResourceSnapshot{Process: resource.ObserveProcess(ctx), Workspace: e.WorkspaceResources(ctx)}
}
