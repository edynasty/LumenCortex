package main

import (
	"context"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
)

// WatchAgentDebug returns the next bounded batch of debug.agent.watch frames for one run (DESK-W3,
// C29): the backend waits up to 20s for a frame, so the call's own deadline sits above that. Closing
// the page only stops calling; nothing here sends a control or cancel.
func (a *App) WatchAgentDebug(sessionID, runID, afterRevision string) (backend.AgentDebugWatchBatch, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return a.backend.WatchAgentDebug(ctx, sessionID, runID, afterRevision)
}
