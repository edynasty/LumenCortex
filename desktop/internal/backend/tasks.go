package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// ExecutionTask is a started execution task (ADR-0006 D4): the child session, its worktree and base.
type ExecutionTask = lcx.ExecutionTask

// StartProposedTask starts exactly the parent's proposed task taskID, as the user's approval. Core
// holds the parent's run lock: it returns ErrRunHeld while the parent runs, and refuses an unknown or
// already started proposal, a workspace without a commit and a parent at its child limit.
func (r *Runtime) StartProposedTask(ctx context.Context, parentID, taskID string) (ExecutionTask, error) {
	r.mu.RLock()
	supervisor := r.supervisor
	r.mu.RUnlock()
	if supervisor == nil {
		return ExecutionTask{}, ErrNoWorkspace
	}
	return supervisor.StartProposedTask(ctx, parentID, taskID)
}

// CancelSubtree is the thread's Stop (DT-04c, MIGRATED_HOST): through the Host it previews the
// session's subtree, asks Core to stop exactly the runs this process executes (state active_here),
// and returns the ids Core reports as requested. Runs held by another process are not reachable; an
// empty result while the tree shows running children means they run elsewhere. Core stops only the
// previewed generations (a run started after the preview is not followed, by design) and pages the
// preview at hostapi.MaxStopTargets, far above its concurrent agent limit.
func (r *Runtime) CancelSubtree(ctx context.Context, sessionID string) ([]string, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if err := h.supported(hostapi.CapStopSubtree); err != nil {
		return nil, err
	}
	preview, err := h.client.PreviewStopSubtree(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	targets := make([]hostapi.StopTarget, 0, len(preview.Targets))
	for _, t := range preview.Targets {
		if t.State == lcx.HostStopLocal {
			targets = append(targets, hostapi.StopTarget{SessionID: t.SessionID, RunID: t.RunID, SessionEpoch: t.SessionEpoch})
		}
	}
	cancelled := []string{}
	if len(targets) == 0 {
		return cancelled, nil
	}
	result, err := h.client.StopSubtree(ctx, hostapi.StopSubtreeRequest{Scope: h.client.Session(sessionID), Targets: targets})
	if err != nil {
		return nil, err
	}
	for _, t := range result.Targets {
		if t.State == lcx.HostStopRequested {
			cancelled = append(cancelled, t.SessionID)
		}
	}
	return cancelled, nil
}

// StopTargetView.State is not enumerated by hostapi or its schema (DT04-CR-08); the values are Core's
// exported runtime.HostStop* constants, referenced so that a Core rename fails the build instead of
// silently stopping nothing.
