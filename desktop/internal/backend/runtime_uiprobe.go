//go:build uiprobe

package backend

import "context"

// ProbeStartWithWorkflow starts a run of a session seeded with a workflow definition, as
// `lcx-go --workflow` does (Core seeds it into the session's Task State on the first Start). Probe
// builds only: the app has no surface that writes workflows, and the UI probe needs a session that
// Core itself stops at a human gate to drive the inbox against the real Core (module-2-agents A2-3).
func (r *Runtime) ProbeStartWithWorkflow(ctx context.Context, sessionID string, workflow []byte) (Session, error) {
	r.mu.RLock()
	supervisor := r.supervisor
	r.mu.RUnlock()
	if supervisor == nil {
		return Session{}, ErrNoWorkspace
	}
	opts := agentOptionsFor(AgentConfig{MaxSteps: 4}, nil, "")
	opts.Workflow = workflow
	if _, err := supervisor.Start(ctx, sessionID, opts); err != nil {
		return Session{}, err
	}
	return r.GetSession(ctx, sessionID)
}
