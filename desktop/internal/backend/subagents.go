package backend

import (
	"context"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

type SessionCheckpoint = lcx.SessionCheckpoint

func (r *Runtime) SessionCheckpoints(ctx context.Context, sessionID string, limit int) ([]SessionCheckpoint, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	return engine.SessionCheckpoints(ctx, sessionID, limit)
}
