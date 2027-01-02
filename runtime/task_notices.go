package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/session"
)

func (s agentStore) AppendTaskNotices(ctx context.Context, id string) ([]session.RuntimeRow, session.NoticeBasis, error) {
	if s.owner.SessionID != id {
		return nil, session.NoticeBasis{}, session.ErrRunSuperseded
	}
	return s.store.AppendTaskNotices(ctx, s.owner)
}

func (s agentStore) PendingRunJobNotice(ctx context.Context) (string, error) {
	return s.store.PendingRunJobNotice(ctx, s.owner)
}

// InspectTaskResult retrieves a named native-child transition without starting a child or its parent.
func (e *Engine) InspectTaskResult(ctx context.Context, parentID, notificationID string) (map[string]any, error) {
	return e.store.InspectTaskResult(ctx, parentID, notificationID)
}
func (r threadReader) inspectTask(ctx context.Context, id string) (map[string]any, error) {
	return r.engine.InspectTaskResult(ctx, r.sessionID, id)
}

func (s agentStore) LoadContextEpoch(ctx context.Context, id string) (session.ContextEpoch, error) {
	if s.owner.SessionID != id {
		return session.ContextEpoch{}, session.ErrRunSuperseded
	}
	return s.store.LoadContextEpoch(ctx, s.owner)
}
