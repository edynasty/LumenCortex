package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// Delivery is host-selected and independent of the Agent's execution status.
type DeliveryContract = taskstate.DeliveryContract
type DeliveryFile = taskstate.DeliveryFile
type DeliveryResult = taskstate.DeliveryResult
type DeliverySnapshot = taskstate.DeliverySnapshot
type DeliveryIssue = taskstate.DeliveryIssue
type DeliveryFileEvidence = taskstate.DeliveryFileEvidence

const (
	DeliveryPending     = taskstate.DeliveryPending
	DeliveryVerified    = taskstate.DeliveryVerified
	DeliveryFailed      = taskstate.DeliveryFailed
	DeliveryUnavailable = taskstate.DeliveryUnavailable
)

// ErrNoDeliveryContract: the session has no host delivery contract to verify.
var ErrNoDeliveryContract = errors.New("session has no delivery contract")

// VerifyDelivery retries only read-only verification of a completed execution.
// It never starts an Agent, refreshes baselines, or replays successful tools.
func (e *Engine) VerifyDelivery(ctx context.Context, sessionID string) (*DeliveryResult, error) {
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	ctx, done := e.trackRun(ctx, sessionID)
	defer done()
	_, lease, err := e.leaseWorkspace(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	defer lease.Release()
	row, err := e.store.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if row.Status != "completed" {
		return nil, errors.New("delivery verification requires a completed Agent execution")
	}
	if err := e.HostSessionAccess(ctx, sessionID); err != nil {
		return nil, err
	}
	state, err := e.loadTaskState(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if state.Delivery == nil {
		return nil, ErrNoDeliveryContract
	}
	owner := session.RunOwner{SessionID: sessionID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
	if state.DeliveryResult == nil || state.DeliveryResult.RunID != owner.RunID {
		return nil, session.ErrRunSuperseded
	}
	// A retry first supersedes the stored outcome, as a Start does: until this attempt settles, and if
	// its settlement cannot be saved, readers see pending, never an earlier verified that no longer holds.
	// An attempt whose start cannot be recorded does not run.
	state.DeliveryResult = &DeliveryResult{Status: DeliveryPending, RunID: owner.RunID, Issues: slices.Clone(state.Delivery.BaselineIssues)}
	if state.Resolution.By == taskstate.ByEvidence {
		state.Reopen(time.Now().UTC())
	}
	if err := e.putDeliveryState(ctx, owner, state, 0, nil, false); err != nil {
		return nil, fmt.Errorf("record delivery verification start: %w", err)
	}
	return e.settleDelivery(ctx, owner), nil
}

// ObserveDelivery checks the session's contract against its workspace now. It records nothing, takes no
// lock and changes no status, so a host hook can ask while the run is active; only the settlement after
// the run decides the delivery.
func (e *Engine) ObserveDelivery(ctx context.Context, sessionID string) (DeliveryResult, error) {
	state, err := e.loadTaskState(ctx, sessionID)
	if err != nil {
		return DeliveryResult{}, err
	}
	if state.Delivery == nil {
		return DeliveryResult{}, ErrNoDeliveryContract
	}
	workspace, err := e.agentWorkspace(ctx, sessionID)
	if err != nil {
		return DeliveryResult{}, err
	}
	repo, err := repository.New(workspace)
	if err != nil {
		return DeliveryResult{}, err
	}
	return inspectDelivery(func() DeliveryResult { return repo.VerifyDelivery(ctx, state.Delivery) }), nil
}

// deliveryReason is the Task State version reason of a delivery record outside a Start.
const deliveryReason = "delivery"

// settleDelivery runs after Loop.Run has committed completed and owned jobs have
// stopped, for a session whose contract the caller knows. Even a verifier panic or
// evidence-storage failure cannot change that committed execution outcome. Every
// exit publishes the result: an asynchronous host has no other way to see it.
func (e *Engine) settleDelivery(ctx context.Context, owner session.RunOwner) *DeliveryResult {
	result := e.verifyDelivery(ctx, owner)
	e.events.publish("delivery.result", owner.SessionID, result)
	return &result
}

// verifyDelivery verifies and records one attempt. The stored pending record its caller wrote stays
// in place when this record cannot be saved. Queued host edits are applied before the resolution rule
// runs and consumed with the record, so the user's resolution is never replaced by an automatic one.
func (e *Engine) verifyDelivery(ctx context.Context, owner session.RunOwner) DeliveryResult {
	sessionID, runID := owner.SessionID, owner.RunID
	loadCtx, loadCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	state, err := e.loadTaskState(loadCtx, sessionID)
	loadCancel()
	if err != nil {
		return DeliveryResult{Status: DeliveryUnavailable, RunID: runID, Issues: []DeliveryIssue{{Phase: "state", Reason: err.Error()}}}
	}
	if state.Delivery == nil {
		return DeliveryResult{Status: DeliveryUnavailable, RunID: runID, Issues: []DeliveryIssue{{Phase: "state", Reason: "the stored Task State lost the delivery contract its Start recorded"}}}
	}
	if state.DeliveryResult == nil || state.DeliveryResult.Status != DeliveryPending || state.DeliveryResult.RunID != runID {
		return DeliveryResult{Status: DeliveryUnavailable, RunID: runID, Issues: []DeliveryIssue{{Phase: "state", Reason: "no pending delivery for this run"}}}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result := inspectDelivery(func() DeliveryResult {
		pre, err := e.DispatchExecutionHook(ctx, LifecycleRequest{Event: LifecycleBeforeDelivery, SessionID: sessionID, RunID: runID})
		if err != nil {
			return unavailableDelivery("hook", "", err)
		}
		if pre.Denied() {
			return unavailableDelivery("hook", "", errors.New("delivery denied: "+pre.FeedbackText()))
		}
		workspace, err := e.agentWorkspace(ctx, sessionID)
		if err != nil {
			return unavailableDelivery("workspace", "", err)
		}
		repo, err := repository.New(workspace)
		if err != nil {
			return unavailableDelivery("workspace", workspace, err)
		}
		return repo.VerifyDelivery(ctx, state.Delivery)
	})
	result.RunID = runID
	// Recording the attempt is cleanup, not resumed Agent execution: a cancelled verifier is recorded.
	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer saveCancel()
	edits, err := e.inboxEdits(saveCtx, sessionID)
	if err != nil {
		result.Status = DeliveryUnavailable
		result.Issues = append(result.Issues, DeliveryIssue{Phase: "persistence", Reason: "queued host edits unreadable: " + err.Error()})
		return result
	}
	before := state.Clone()
	var through int64
	if len(edits) > 0 {
		state.Apply(edits)
		through = edits[len(edits)-1].Seq
	}
	state.DeliveryResult = &result
	if result.Status != DeliveryVerified && state.Resolution.By == taskstate.ByEvidence {
		state.Reopen(time.Now().UTC())
	}
	resolved, gatesClear := false, false
	if result.Status == DeliveryVerified {
		if ev, err := e.taskEvidence(saveCtx, sessionID, state); err == nil {
			// Only a retry has a baseline. The first settlement is evaluated
			// after all cleanup, by recordRunOutcome, never from Task State.
			baseline, err := e.store.RunOutcome(saveCtx, sessionID, owner.Epoch)
			if err == nil && baseline.VerificationPassed && baseline.Facts.Clean {
				gatesClear = e.deliveryGatesClear(saveCtx, owner, state, ev, baseline.Facts)
			}
			resolved = state.AutoDone(ev, time.Now().UTC())
		} else {
			e.events.publish("task_state.evidence_unavailable", sessionID, map[string]any{"reason": deliveryReason, "error": err.Error()})
		}
	}
	if err := e.putDeliveryState(saveCtx, owner, state, through, agent.HostStateEdges(before, state), gatesClear && ctx.Err() == nil); err != nil {
		result.Status = DeliveryUnavailable
		result.Issues = append(result.Issues, DeliveryIssue{Phase: "persistence", Reason: err.Error()})
		return result
	}
	if resolved {
		e.events.publish("task_state.resolved", sessionID, map[string]any{"state": state.Resolution.State, "by": state.Resolution.By})
	}
	_, _ = e.DispatchExecutionHook(saveCtx, LifecycleRequest{Event: LifecycleAfterDelivery, SessionID: sessionID, RunID: runID, Detail: map[string]any{"status": result.Status}})
	return result
}

// The Task State and the owner's delivery receipt change at one commit, even
// on retries. Neither an event nor a reader can see the old success at pending.
func (e *Engine) putDeliveryState(ctx context.Context, owner session.RunOwner, state taskstate.State, through int64, edges []session.DerivedEdge, gatesClear bool) error {
	raw, err := state.Encode()
	if err != nil {
		return err
	}
	version, err := e.store.PutDeliveryState(ctx, owner, session.TaskStateWrite{
		Base: state.Version, Reason: deliveryReason, JSON: raw, InboxThrough: through, Edges: edges,
	}, state.DeliveryResult.Status, gatesClear)
	if err != nil {
		return err
	}
	e.events.publish("task_state.changed", owner.SessionID, map[string]any{"version": version, "reason": deliveryReason})
	return nil
}

func unavailableDelivery(phase, path string, err error) DeliveryResult {
	return DeliveryResult{Status: DeliveryUnavailable, Issues: []DeliveryIssue{{Phase: phase, Path: path, Reason: err.Error()}}}
}

// This boundary catches verifier defects, not Agent/tool exceptions, and retains
// their cause as unavailable evidence instead of manufacturing success or failure.
func inspectDelivery(verify func() DeliveryResult) (result DeliveryResult) {
	defer func() {
		if value := recover(); value != nil {
			result = unavailableDelivery("panic", "", fmt.Errorf("delivery verifier panic: %v", value))
		}
	}()
	return verify()
}
