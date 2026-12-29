package runtime

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
)

// RunOutcome separates the terminal execution, verification of its answer and
// evidence of delivery. It is an in-process receipt, not a Host wire contract.
type RunOutcome = session.RunOutcome
type RunOutcomeFacts = session.RunOutcomeFacts

// RunOutcome reads an exact epoch (zero means the session's current run).
// A run without a committed receipt returns a not-found error, even if an
// earlier epoch succeeded or the session already says completed.
func (e *Engine) RunOutcome(ctx context.Context, sessionID string, epoch int64) (RunOutcome, error) {
	if err := e.HostSessionAccess(ctx, sessionID); err != nil {
		return RunOutcome{}, err
	}
	return e.store.RunOutcome(ctx, sessionID, epoch)
}

// Recording a cancelled run is cleanup, not permission to accept it. Inspect
// the workspace only for a candidate positive delivery; a failed inspection
// withholds the positive without changing the committed execution status.
func (e *Engine) recordRunOutcome(ctx context.Context, owner session.RunOwner, status string, report verify.Report, delivery *DeliveryResult, clean bool, live func(context.Context) (taskstate.Evidence, error)) (RunOutcome, error) {
	var deliveryStatus string
	if delivery != nil {
		deliveryStatus = delivery.Status
		if delivery.RunID != owner.RunID || deliveryStatus == "" {
			deliveryStatus, clean = DeliveryUnavailable, false
		}
	}
	version := int64(-1)
	artifact := report.Levels[verify.LevelArtifact] == verify.StatusPassed
	proof := deliveryStatus == DeliveryVerified || (delivery == nil && artifact)
	if clean && ctx.Err() == nil && status == agent.StatusCompleted && report.Passed && report.Scope.Complete() && proof {
		checkCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		state, err := e.loadTaskState(checkCtx, owner.SessionID)
		clean = err == nil && (state.Delivery != nil) == (delivery != nil)
		if clean {
			version = state.Version
			// Only the evaluator that closed this episode can attest a runtime
			// pass. A newly opened one deliberately rejects another run's checks.
			var ev taskstate.Evidence
			if live == nil {
				ev, err = e.taskEvidence(checkCtx, owner.SessionID, state)
			} else {
				ev, err = live(checkCtx)
				ev.DeliverySatisfied = deliveryStatus == DeliveryVerified
				if err == nil {
					wf, restoreErr := state.RestoreWorkflow()
					err = restoreErr
					if wf != nil {
						ev.Workflow, ev.WorkflowCanFinish, ev.GatePending = true, wf.CanFinish(), len(wf.PendingGates()) > 0
					}
				}
			}
			facts := RunOutcomeFacts{Levels: report.Levels, EvidenceIDs: report.EvidenceIDs, Links: report.Links}
			if len(state.Claims) != 0 {
				// Only witnesses that survive the receipt's bounds and redaction
				// may count, including at the initial settlement.
				facts, _ = session.ProjectOutcomeReport(report)
			}
			clean = err == nil && e.deliveryGatesClear(checkCtx, owner, state, ev, facts) && checkCtx.Err() == nil
		}
		stop()
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return e.store.RecordRunOutcome(saveCtx, owner, status, report, deliveryStatus, clean && ctx.Err() == nil, version)
}

func (e *Engine) deliveryGatesClear(ctx context.Context, owner session.RunOwner, state taskstate.State, ev taskstate.Evidence, facts RunOutcomeFacts) bool {
	if len(state.Obligations(ev)) != 0 || state.Resolution.State == taskstate.ResolutionDropped || len(state.Resolution.CancelledUnits) != 0 {
		return false
	}
	for _, child := range ev.Tasks {
		if child.Status != agent.StatusCompleted {
			return false
		}
	}
	// A pre-existing contract file was inspected at the gate, even though it
	// generated no execution or artifact edge. Recheck that observation after
	// completion hooks and on every retry, including outside Git.
	var fingerprint string
	if state.Verification != nil {
		fingerprint = ev.Fingerprint
		if fingerprint == "" {
			var err error
			fingerprint, err = e.workspaceFingerprint(ctx, owner.SessionID)
			if err != nil {
				return false
			}
		}
		if fingerprint == "" || state.Verification.Fingerprint != fingerprint {
			return false
		}
	} else if facts.Levels[verify.LevelArtifact] == verify.StatusPassed ||
		slices.ContainsFunc(facts.EvidenceIDs, func(id string) bool { return strings.HasPrefix(id, "review:") }) {
		return false
	}
	if !facts.BindsClaims(state.Claims, fingerprint) {
		return false
	}
	if state.Delivery == nil {
		return state.DeliveryResult == nil
	}
	r := state.DeliveryResult
	return r != nil && r.RunID == owner.RunID && r.Status == DeliveryVerified && len(r.Missing) == 0 && len(r.Issues) == 0
}
