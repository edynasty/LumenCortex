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

// StopOutcome is Core's answer to a subtree Stop, by target state. Requested lists the runs Core was
// asked to stop: a request, not a confirmation; a run has stopped only when Core's state and events
// say so, which the page reads again after the call. Nothing else is counted as stopped.
type StopOutcome struct {
	// Requested: runs of this process Core accepted the stop for (requested).
	Requested []string `json:"requested"`
	// Elsewhere: runs another process holds or this one does not observe (foreign_or_unobserved).
	Elsewhere []string `json:"elsewhere"`
	// Changed: runs whose generation changed, that were not admitted yet or that were left out
	// (stale, not_admitted, not_selected). They were not asked to stop. Ended runs are not listed.
	Changed []string `json:"changed"`
	// Unknown: a state this Desktop does not know (DT04-CR-08). Never treated as stopped.
	Unknown []string `json:"unknown"`
	// Truncated: Core listed only the first hostapi.MaxStopTargets runs; the others were not asked.
	Truncated bool `json:"truncated"`
}

// CancelSubtree is the thread's Stop (DT-04c, MIGRATED_HOST): through the Host it previews the
// session's subtree, asks Core to stop exactly the runs this process executes (state active_here) and
// reports every target's state. Core stops only the previewed generations (a run started after the
// preview is not followed, by design); a truncated preview is reported, never assumed complete.
func (r *Runtime) CancelSubtree(ctx context.Context, sessionID string) (StopOutcome, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return StopOutcome{}, err
	}
	if err := h.supported(hostapi.CapStopSubtree); err != nil {
		return StopOutcome{}, err
	}
	preview, err := h.client.PreviewStopSubtree(ctx, sessionID)
	if err != nil {
		return StopOutcome{}, err
	}
	targets := make([]hostapi.StopTarget, 0, len(preview.Targets))
	for _, t := range preview.Targets {
		if t.State == lcx.HostStopLocal {
			targets = append(targets, hostapi.StopTarget{SessionID: t.SessionID, RunID: t.RunID, SessionEpoch: t.SessionEpoch})
		}
	}
	if len(targets) == 0 {
		return stopOutcome(preview, nil), nil
	}
	result, err := h.client.StopSubtree(ctx, hostapi.StopSubtreeRequest{Scope: h.client.Session(sessionID), Targets: targets})
	if err != nil {
		return StopOutcome{}, err
	}
	return stopOutcome(preview, &result), nil
}

// stopOutcome sorts the targets by state: the apply result when a stop was sent (it lists every
// previewed target), the preview otherwise. An active_here target in the outcome was not stopped: with
// no apply it was never asked, and an apply never leaves one in that state.
func stopOutcome(preview hostapi.StopSubtreeResult, applied *hostapi.StopSubtreeResult) StopOutcome {
	out := StopOutcome{Requested: []string{}, Elsewhere: []string{}, Changed: []string{}, Unknown: []string{}, Truncated: preview.Truncated}
	views := preview.Targets
	if applied != nil {
		views = applied.Targets
		out.Truncated = out.Truncated || applied.Truncated
	}
	for _, t := range views {
		switch t.State {
		case lcx.HostStopRequested:
			out.Requested = append(out.Requested, t.SessionID)
		case lcx.HostStopForeign:
			out.Elsewhere = append(out.Elsewhere, t.SessionID)
		case lcx.HostStopStale, lcx.HostStopPreparing, lcx.HostStopUnlisted:
			out.Changed = append(out.Changed, t.SessionID)
		case lcx.HostStopEnded:
		case lcx.HostStopLocal:
			if applied != nil {
				out.Unknown = append(out.Unknown, t.SessionID)
			}
		default:
			out.Unknown = append(out.Unknown, t.SessionID)
		}
	}
	return out
}

// StopTargetView.State is not enumerated by hostapi or its schema (DT04-CR-08); the values are Core's
// exported runtime.HostStop* constants, referenced so that a Core rename fails the build instead of
// silently stopping nothing.
