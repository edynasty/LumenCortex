package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/workflow"
)

// Workflow gate refusals a host maps to stable codes.
var (
	// ErrUnknownWorkflowGate reports a gate id the workflow's current action does not define.
	ErrUnknownWorkflowGate = errors.New("the session's workflow has no such gate")
	// ErrWorkflowGateNotHuman reports a gate that is not a human gate: only a person decides those.
	ErrWorkflowGateNotHuman = errors.New("the workflow gate is not a human gate")
	// ErrWorkflowGateNotPending reports a human gate that is already decided: the approval names a
	// state that no longer exists.
	ErrWorkflowGateNotPending = errors.New("the workflow gate is no longer pending")
)

// WorkflowGate is one gate of a session's workflow as a host reads it.
type WorkflowGate struct {
	ID                 string `json:"id"`
	Type               string `json:"type"`
	Title              string `json:"title"`
	Description        string `json:"description,omitempty"`
	WaitingForApproval bool   `json:"waitingForApproval"`
}

// WorkflowView is a session's workflow as a host reads it: the stable identity of the workflow and its
// current action, the current action's gates, and the Task State revision, pending host edits and run
// identity a human-gate approval must name. Present is false for a session whose Task State carries no
// workflow; the revision and run identity are still reported.
//
// Facts are deliberately not part of the view: they are the workflow contract's own data, available
// through the trusted 1.0 Task State read, not through this typed projection.
type WorkflowView struct {
	SessionID      string         `json:"sessionId"`
	Present        bool           `json:"present"`
	WorkflowID     string         `json:"workflowId,omitempty"`
	Title          string         `json:"title,omitempty"`
	CurrentAction  string         `json:"currentAction,omitempty"`
	CurrentTitle   string         `json:"currentTitle,omitempty"`
	WorkflowStatus string         `json:"workflowStatus,omitempty"`
	SessionStatus  string         `json:"sessionStatus"`
	Terminal       bool           `json:"terminal"`
	CanFinish      bool           `json:"canFinish"`
	AllowedTools   []string       `json:"allowedTools,omitempty"`
	PendingGates   []WorkflowGate `json:"pendingGates"`
	WaitingGates   []WorkflowGate `json:"waitingGates"`
	Revision       int64          `json:"revision"`
	PendingEdits   int            `json:"pendingEdits"`
	RunID          string         `json:"runId,omitempty"`
	RunEpoch       int64          `json:"runEpoch,omitempty"`
}

// SessionWorkflow reports the session's workflow and the preconditions a gate approval names. It reads
// only, takes no lock and runs nothing.
func (e *Engine) SessionWorkflow(ctx context.Context, sessionID string) (WorkflowView, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return WorkflowView{}, err
	}
	state, err := e.loadTaskState(ctx, sessionID)
	if err != nil {
		return WorkflowView{}, err
	}
	edits, err := e.inboxEdits(ctx, sessionID)
	if err != nil {
		return WorkflowView{}, err
	}
	wf, err := state.RestoreWorkflow()
	if err != nil {
		return WorkflowView{}, err
	}
	return e.workflowView(ctx, sessionID, wf, state.Version, len(edits))
}

// workflowView builds one WorkflowView from the session row and the workflow, if any.
func (e *Engine) workflowView(ctx context.Context, sessionID string, wf *workflow.Runtime, revision int64, pendingEdits int) (WorkflowView, error) {
	row, err := e.store.Get(ctx, sessionID)
	if err != nil {
		return WorkflowView{}, err
	}
	view := WorkflowView{SessionID: sessionID, Revision: revision, PendingEdits: pendingEdits,
		SessionStatus: row.Status, RunID: row.CurrentRunID, RunEpoch: row.RunEpoch,
		PendingGates: []WorkflowGate{}, WaitingGates: []WorkflowGate{}}
	if wf == nil {
		return view, nil
	}
	summary := wf.Summary()
	view.Present = true
	view.WorkflowID = summary.ID
	view.Title = summary.Title
	view.CurrentAction = summary.CurrentAction
	view.CurrentTitle = summary.CurrentTitle
	view.WorkflowStatus = summary.Status
	view.Terminal = summary.Terminal
	view.CanFinish = summary.CanFinish
	if summary.AllowedTools != nil {
		view.AllowedTools = append([]string(nil), *summary.AllowedTools...)
	}
	waiting := make(map[string]bool, len(wf.WaitingHumanGates()))
	for _, gate := range wf.WaitingHumanGates() {
		waiting[gate.ID] = true
	}
	for _, gate := range wf.PendingGates() {
		view.PendingGates = append(view.PendingGates, WorkflowGate{ID: gate.ID, Type: gate.Type, Title: gate.Title,
			Description: gate.Description, WaitingForApproval: waiting[gate.ID]})
	}
	for _, gate := range wf.WaitingHumanGates() {
		view.WaitingGates = append(view.WaitingGates, WorkflowGate{ID: gate.ID, Type: gate.Type, Title: gate.Title,
			Description: gate.Description, WaitingForApproval: true})
	}
	return view, nil
}

// WorkflowGatePreconditions bind an approval to the workflow, action, Task State revision and run
// identity the host showed the person. Every field is compared exactly; a mismatch refuses before
// anything is written.
type WorkflowGatePreconditions struct {
	WorkflowID string
	Action     string
	Revision   int64
	RunID      string
	RunEpoch   int64
}

// WorkflowGateApproval is a host's decision of one human workflow gate. Preconditions is nil for the
// legacy approval, which decides the gate as it is; every new host approval names them.
type WorkflowGateApproval struct {
	SessionID     string
	GateID        string
	Actor         string
	DecisionRef   string
	Preconditions *WorkflowGatePreconditions
}

// WorkflowGateCommit is a prepared gate approval: the session's run lock is held and the transition was
// applied in memory after the gate was re-verified. Commit is the bounded write (the next Task State
// version, under the same lock and its version CAS); Abort releases the lock and writes nothing.
type WorkflowGateCommit struct {
	engine       *Engine
	lock         *runlock.Lock
	sessionID    string
	req          WorkflowGateApproval
	state        taskstate.State
	wf           *workflow.Runtime
	transition   *workflow.Transition
	detail       map[string]any
	pendingEdits int
	release      sync.Once
	committed    bool
}

// PrepareWorkflowGateApproval takes the session's run lock (ErrRunHeld while a run holds it), reads the
// newest Task State, re-verifies the workflow/action/gate identity and that the gate is still pending,
// and applies the approval in memory. It writes nothing: Commit is the commit. A caller that does not
// commit must Abort to release the run lock.
func (e *Engine) PrepareWorkflowGateApproval(ctx context.Context, req WorkflowGateApproval) (*WorkflowGateCommit, error) {
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("%w: a gate approval needs a session", ErrApprovalInvalid)
	}
	if strings.TrimSpace(req.GateID) == "" {
		return nil, fmt.Errorf("%w: a gate approval names its gate", ErrApprovalInvalid)
	}
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*WorkflowGateCommit, error) {
		lock.Release()
		return nil, err
	}
	state, err := e.loadTaskState(ctx, sessionID)
	if err != nil {
		return fail(err)
	}
	edits, err := e.inboxEdits(ctx, sessionID)
	if err != nil {
		return fail(err)
	}
	wf, err := state.RestoreWorkflow()
	if err != nil {
		return fail(err)
	}
	if wf == nil {
		return fail(ErrNoWorkflow)
	}
	if pre := req.Preconditions; pre != nil {
		if state.Version != pre.Revision {
			return fail(fmt.Errorf("%w: the Task State is at revision %d now, not %d", ErrApprovalStale, state.Version, pre.Revision))
		}
		if row, err := e.store.Get(ctx, sessionID); err != nil {
			return fail(err)
		} else if row.CurrentRunID != pre.RunID || row.RunEpoch != pre.RunEpoch {
			return fail(session.ErrRunSuperseded)
		}
		if pre.WorkflowID != "" && pre.WorkflowID != wf.Definition.ID {
			return fail(fmt.Errorf("%w: the workflow is %q now, not %q", ErrApprovalStale, wf.Definition.ID, pre.WorkflowID))
		}
		if pre.Action != "" && pre.Action != wf.CurrentAction {
			return fail(fmt.Errorf("%w: the workflow is at action %q now, not %q", ErrApprovalStale, wf.CurrentAction, pre.Action))
		}
	}
	var gate *workflow.Gate
	if action := wf.Action(); action != nil {
		for i := range action.Gates {
			if action.Gates[i].ID == req.GateID {
				gate = &action.Gates[i]
				break
			}
		}
	}
	if gate == nil {
		return fail(ErrUnknownWorkflowGate)
	}
	if gate.Type != "human" {
		return fail(ErrWorkflowGateNotHuman)
	}
	if req.Preconditions != nil {
		pending := false
		for _, g := range wf.PendingGates() {
			if g.ID == req.GateID {
				pending = true
				break
			}
		}
		if !pending {
			return fail(ErrWorkflowGateNotPending)
		}
	}
	beforeAction := wf.CurrentAction
	transition, err := wf.Approve(req.GateID, strings.TrimSpace(req.Actor))
	if err != nil {
		return fail(err)
	}
	// A human gate changes authority-bearing workflow state even when the action remains the same (for
	// example a terminal action awaiting approval).
	detail := map[string]any{"from": beforeAction, "to": wf.CurrentAction, "gate": req.GateID}
	pre, hookErr := e.DispatchExecutionHook(ctx, LifecycleRequest{Event: LifecycleBeforeWorkflowTransition, SessionID: sessionID, Detail: detail})
	if hookErr != nil {
		return fail(hookErr)
	}
	if pre.Denied() {
		return fail(errors.New("workflow transition denied: " + pre.FeedbackText()))
	}
	state.SetWorkflow(wf)
	return &WorkflowGateCommit{engine: e, lock: lock, sessionID: sessionID, req: req, state: state, wf: wf,
		transition: transition, detail: detail, pendingEdits: len(edits)}, nil
}

// Commit writes the next Task State version (reason user) under the held run lock; the store's version
// CAS is the single winner. The session's status is not touched: a host continues with a Start. It
// publishes the approval and releases the run lock.
func (c *WorkflowGateCommit) Commit(ctx context.Context) (WorkflowView, error) {
	if c.committed {
		return WorkflowView{}, errors.New("the workflow gate approval was already committed")
	}
	version, err := c.engine.putTaskState(ctx, c.sessionID, taskstate.ReasonUser, c.state, 0, nil)
	if err != nil {
		c.Abort()
		return WorkflowView{}, err
	}
	c.committed = true
	detail := map[string]any{
		"gate": c.req.GateID, "actor": c.req.Actor, "transition": c.transition, "workflow": c.wf.Summary(),
	}
	if c.req.DecisionRef != "" {
		detail["decisionRef"] = c.req.DecisionRef
	}
	c.engine.events.publish("workflow.approved", c.sessionID, detail)
	c.Abort()
	return c.engine.workflowView(ctx, c.sessionID, c.wf, version, c.pendingEdits)
}

// After dispatches the after-transition hook of the approval. It is called after Commit, outside any
// guard, and its outcome is not part of the decision.
func (c *WorkflowGateCommit) After(ctx context.Context) {
	_, _ = c.engine.DispatchExecutionHook(ctx, LifecycleRequest{Event: LifecycleAfterWorkflowTransition, SessionID: c.sessionID, Detail: c.detail})
}

// Abort releases the run lock without writing. It is idempotent.
func (c *WorkflowGateCommit) Abort() {
	c.release.Do(func() { c.lock.Release() })
}

// Summary is the workflow's own summary, for the legacy approval's answer.
func (c *WorkflowGateCommit) Summary() any { return c.wf.Summary() }
