package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// WorkflowGateSummary is one gate of the workflow's current action, as the approval card and the inbox
// show it.
type WorkflowGateSummary struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// WorkflowSummary is the session's workflow as the page shows it (DT-04c, MIGRATED_HOST): the Host's
// workflow.summary mapped onto the fields the page reads, plus the approval basis it was read at.
// Revision, RunID and RunEpoch are opaque: the page hands them back unchanged with the gate it
// approves, so Core decides the gate only in the state the person was shown. The workflow's facts are
// not part of the Host view and the page never read them.
type WorkflowSummary struct {
	ID            string                `json:"id"`
	Title         string                `json:"title"`
	CurrentAction string                `json:"currentAction"`
	CurrentTitle  string                `json:"currentTitle"`
	Terminal      bool                  `json:"terminal"`
	Status        string                `json:"status"`
	AllowedTools  []string              `json:"allowedTools,omitempty"`
	CanFinish     bool                  `json:"canFinish"`
	PendingGates  []WorkflowGateSummary `json:"pendingGates"`
	Revision      string                `json:"revision"`
	RunID         string                `json:"runId,omitempty"`
	RunEpoch      string                `json:"runEpoch,omitempty"`
}

// WorkflowSummary reads the session's workflow through the Host; nil when the session has none.
func (r *Runtime) WorkflowSummary(ctx context.Context, sessionID string) (*WorkflowSummary, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	return h.workflowSummary(ctx, sessionID)
}

func (h *hostAdapter) workflowSummary(ctx context.Context, sessionID string) (*WorkflowSummary, error) {
	if err := h.supported(hostapi.CapWorkflowRead); err != nil {
		return nil, err
	}
	view, err := h.client.WorkflowSummary(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return workflowSummaryFromHost(view), nil
}

// ApproveWorkflowGate decides one human gate through the Host, bound to the workflow, action, Task
// State revision and run identity of shown, the summary the person approved from. If any of them
// changed since, Core refuses (PRECONDITION_FAILED, or STALE_EPOCH for the run) and nothing is written;
// the page then reads the summary again. The approver is the Host principal (hostPrincipal), the actor
// the direct call recorded. Core leaves the session in waiting_gate; the page starts the next run.
func (r *Runtime) ApproveWorkflowGate(ctx context.Context, sessionID, gateID string, shown WorkflowSummary) (*WorkflowSummary, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	return h.approveWorkflowGate(ctx, sessionID, gateID, shown)
}

func (h *hostAdapter) approveWorkflowGate(ctx context.Context, sessionID, gateID string, shown WorkflowSummary) (*WorkflowSummary, error) {
	if err := h.supported(hostapi.CapWorkflowApprove); err != nil {
		return nil, err
	}
	view, err := h.client.ApproveWorkflowGate(ctx, hostapi.ApproveWorkflowGateRequest{
		Scope:            h.client.Session(sessionID),
		WorkflowID:       shown.ID,
		ActionID:         shown.CurrentAction,
		GateID:           gateID,
		ExpectedRevision: shown.Revision,
		ExpectedRunID:    shown.RunID,
		ExpectedRunEpoch: shown.RunEpoch,
	})
	if err != nil {
		return nil, pageError(err)
	}
	return workflowSummaryFromHost(view), nil
}

func workflowSummaryFromHost(v hostapi.WorkflowView) *WorkflowSummary {
	if !v.Present {
		return nil
	}
	gates := make([]WorkflowGateSummary, 0, len(v.PendingGates))
	for _, g := range v.PendingGates {
		gates = append(gates, WorkflowGateSummary{ID: g.ID, Type: g.Type, Title: g.Title, Description: g.Description})
	}
	return &WorkflowSummary{
		ID:            v.WorkflowID,
		Title:         v.Title,
		CurrentAction: v.CurrentAction,
		CurrentTitle:  v.CurrentTitle,
		Terminal:      v.Terminal,
		Status:        v.WorkflowStatus,
		AllowedTools:  v.AllowedTools,
		CanFinish:     v.CanFinish,
		PendingGates:  gates,
		Revision:      v.Revision,
		RunID:         v.RunID,
		RunEpoch:      v.RunEpoch,
	}
}

// pageError turns a Host refusal that has exactly one Core sentinel back into that sentinel, whose
// text the page localizes (frontend/src/lib/core-errors.json). Codes that stand for several Core
// errors stay the Host's answer.
func pageError(err error) error {
	if isHostCode(err, hostapi.CodeRunHeld) {
		return lcx.ErrRunHeld
	}
	return err
}
