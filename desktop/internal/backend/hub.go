package backend

import (
	"context"
	"errors"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The Desktop Agent Hub is an adapter over Core's Hub control plane (runtime.HubView /
// runtime.RunSupervisor.Command). Core projects the state the run supervisor, DebugControl, Task State,
// jobs, DAP and Eval already own, and routes a host command to those modules. Desktop keeps no agent
// state of its own: every row the UI shows comes from one HubView, and every action is one HubCommand.

type HubTaskSpec = lcx.HubTaskSpec
type HubTask = lcx.HubTask
type HubTaskLease = lcx.HubTaskLease
type HubView = lcx.HubView
type HubAgent = lcx.HubAgent
type HubCommand = lcx.HubCommand
type HubArgs = lcx.HubArgs
type HubCommandResult = lcx.HubCommandResult
type WorkerMessage = lcx.WorkerMessage
type WorkerMessagePage = lcx.WorkerMessagePage

// Hub command refusal codes. Core decides whether a command may run; Desktop only names the refusal so
// the UI can offer the right next step (refresh the view, start a run, release the session) instead of
// showing a raw Go error.
const (
	HubOutcomeStaleRevision = "stale_revision"
	HubOutcomeRunInactive   = "run_inactive"
	HubOutcomeRunHeld       = "run_held"
	// HubOutcomeWorktreeOwned refuses a handoff of a session that owns a worktree to another session: the
	// worktree handoff has to move the worktree first (Core's owner rule, L9).
	HubOutcomeWorktreeOwned = "worktree_owned"
	// HubOutcomeRetryInThread refuses the Hub's retry of a top-level session (HB-D14, SR-08). Core
	// 9ccc2007 does not persist or replay a Host Start's ExecutionLimits/policy/denylist on Hub retry
	// (DT04-CR-17), so Desktop refuses Hub retry and directs the user to continue a new turn in the
	// conversation under current settings rather than claiming original limits are preserved.
	HubOutcomeRetryInThread = "retry_in_thread"
	// HubOutcomeChildRequiresParent refuses a direct Hub start or retry of a child session (HB-D08,
	// SR-09): a child runs only under its parent's launch authority and limits (Core HB-RC3-05).
	HubOutcomeChildRequiresParent = "child_requires_parent"
	HubOutcomeRejected            = "rejected"
	HubOutcomeInvalid       = "invalid"
	HubOutcomeDuplicate     = "duplicate"
	// HubOutcomePending answers a retried command id whose first execution has no recorded outcome yet;
	// Core does not run it again. HubOutcomeUnrecorded marks a command that ran but whose outcome Core
	// could not journal. Neither is a refusal: the UI reads the view again instead of resending.
	HubOutcomePending    = "pending"
	HubOutcomeUnrecorded = "unrecorded"
)

// HubCommandOutcome is Core's command result in the shape the UI needs: the outcome, the agent state the
// command produced, and — for a refused command — the refusal code. A refusal is an outcome, never a
// bridge failure: the command did not run and the run is unchanged.
type HubCommandOutcome struct {
	Status    string   `json:"status"`
	Verb      string   `json:"verb"`
	CommandID string   `json:"commandId"`
	Code      string   `json:"code,omitempty"`
	Error     string   `json:"error,omitempty"`
	Note      string   `json:"note,omitempty"`
	Target    string   `json:"target,omitempty"`
	Duplicate bool     `json:"duplicate,omitempty"`
	Agent     HubAgent `json:"agent"`
	// ExpectedRevision is the revision the command was formed against; the UI compares it with
	// Agent.Revision after a stale_revision refusal.
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Revision is the agent's live command revision the outcome was read at.
	Revision uint64 `json:"revision"`
}

// ConfigureHub seeds the root's task DAG. Assignment and dependencies are fixed here; Core owns the
// rest of the task lifecycle.
func (r *Runtime) ConfigureHub(ctx context.Context, id string, specs []HubTaskSpec) error {
	e, err := r.currentEngine()
	if err != nil {
		return err
	}
	return e.ConfigureHub(ctx, id, specs)
}

// HubView reads the root's Hub projection: the agent tree with each agent's live state, boundary,
// current tool, model, start time, usage, jobs, DAP sessions, Eval kernels and Task Lease holdings, the
// task DAG with its claims, and the event cursor a subscriber resumes from.
func (r *Runtime) HubView(ctx context.Context, id string) (HubView, error) {
	r.mu.RLock()
	supervisor := r.supervisor
	r.mu.RUnlock()
	if supervisor == nil {
		return HubView{}, ErrNoWorkspace
	}
	return supervisor.View(ctx, id)
}

// ControlHub routes one Hub command to Core. CommandID makes the call idempotent — the same id returns
// the first result instead of a second effect — and ExpectedRevision must match the addressed agent's
// revision, so a delayed UI action cannot drive a run it has not seen. A command Core refuses is
// returned as an outcome with its refusal code and a nil error, and so is Core's answer that a command's
// outcome is pending or could not be journalled (codes pending, unrecorded); only an unusable bridge (no
// workspace, closed supervisor, cancelled context, unreadable store) fails the call.
//
// A verb that starts a run - start, retry, and the target run of a handoff - outlives the call. Core's
// RunSupervisor.Start derives the run's context from the command's, and the binding cancels that context
// when the call returns, so such a command runs detached from the call's cancellation. The run then ends
// the way a run StartAgent began does: on its own, on a cancel command, or at the supervisor's shutdown
// when the workspace closes. Core bounds a handoff's wait for its source run itself.
func (r *Runtime) ControlHub(ctx context.Context, command HubCommand) (HubCommandOutcome, error) {
	r.mu.RLock()
	supervisor := r.supervisor
	r.mu.RUnlock()
	if supervisor == nil {
		return HubCommandOutcome{}, ErrNoWorkspace
	}
	if command.Verb == lcx.HubVerbRetry || command.Verb == lcx.HubVerbStart {
		// Refused before Core is asked: nothing is started, journalled or sent again.
		session, err := r.GetSession(ctx, command.SessionID)
		if err != nil {
			return HubCommandOutcome{}, err
		}
		if session.ParentSessionID != "" || session.Kind == "child" {
			return HubCommandOutcome{
				Status: lcx.HubRejected, Verb: command.Verb, CommandID: command.CommandID, Code: HubOutcomeChildRequiresParent,
				Error: "a child session cannot be started or retried directly; start it from the parent session's task", ExpectedRevision: command.ExpectedRevision,
			}, nil
		}
		if command.Verb == lcx.HubVerbRetry {
			return HubCommandOutcome{
				Status: lcx.HubRejected, Verb: command.Verb, CommandID: command.CommandID, Code: HubOutcomeRetryInThread,
				Error: "Hub retry cannot preserve the original run's Host Start limits; open the conversation to continue a new turn with current settings", ExpectedRevision: command.ExpectedRevision,
			}, nil
		}
	}
	if command.Verb == lcx.HubVerbStart || command.Verb == lcx.HubVerbRetry {
		// Hold r.mu.RLock() across run admission so a same-project debug rebuild cannot swap the Engine
		// while a Hub start/retry is admitting a run (SR-01).
		r.mu.RLock()
		sup := r.supervisor
		if sup == nil {
			r.mu.RUnlock()
			return HubCommandOutcome{}, ErrNoWorkspace
		}
		result, err := sup.Command(context.WithoutCancel(ctx), command)
		r.mu.RUnlock()
		return hubControlOutcome(command, result, err)
	}
	if command.Verb == lcx.HubVerbHandoff {
		// Track in-flight handoffs so a same-project debug rebuild cannot close the supervisor in the
		// window after the source run stops (ActiveRuns == 0) and before the target run is admitted
		// (R3 A4). We do NOT hold r.mu.RLock() across the 20s stop wait so cross-project switches and
		// app shutdown still acquire r.mu.Lock() and cancel the supervisor immediately.
		r.mu.Lock()
		sup := r.supervisor
		if sup == nil {
			r.mu.Unlock()
			return HubCommandOutcome{}, ErrNoWorkspace
		}
		r.activeHandoffs++
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.activeHandoffs--
			r.mu.Unlock()
		}()
		result, err := sup.Command(context.WithoutCancel(ctx), command)
		return hubControlOutcome(command, result, err)
	}
	if hubVerbStartsRun(command.Verb) {
		ctx = context.WithoutCancel(ctx)
	}
	result, err := supervisor.Command(ctx, command)
	return hubControlOutcome(command, result, err)
}

// hubControlOutcome maps Core's answer to a command onto the bridge. A refusal, and Core's answer that a
// command's outcome is pending or was not journalled, are outcomes; anything else fails the call.
func hubControlOutcome(command HubCommand, result HubCommandResult, err error) (HubCommandOutcome, error) {
	outcome := hubOutcome(command, result, err)
	if err != nil && !isHubRefusal(err) && !isHubJournalAnswer(result, err) {
		return outcome, err
	}
	return outcome, nil
}

// isHubJournalAnswer reports Core's answer about a command's journal record: its first execution has no
// recorded outcome yet, or it ran and its outcome could not be recorded. The command must not be sent
// again under a new id; the view says what it did. A rejected command whose error is not a refusal
// failed: an unrecorded journal write joined to that error does not make it an outcome.
func isHubJournalAnswer(result HubCommandResult, err error) bool {
	if errors.Is(err, lcx.ErrHubCommandPending) {
		return true
	}
	return errors.Is(err, lcx.ErrHubCommandUnrecorded) && result.Status != lcx.HubRejected
}

// hubVerbStartsRun reports the verbs whose accepted command leaves a new run behind.
func hubVerbStartsRun(verb string) bool {
	switch verb {
	case lcx.HubVerbStart, lcx.HubVerbRetry, lcx.HubVerbHandoff:
		return true
	}
	return false
}

func hubOutcome(command HubCommand, result HubCommandResult, err error) HubCommandOutcome {
	out := HubCommandOutcome{
		Status:           result.Status,
		Verb:             result.Verb,
		CommandID:        result.CommandID,
		Error:            result.Error,
		Note:             result.Note,
		Target:           result.Target,
		Agent:            result.Agent,
		ExpectedRevision: command.ExpectedRevision,
		Revision:         result.Agent.Revision,
	}
	if out.Verb == "" {
		out.Verb = command.Verb
	}
	if out.CommandID == "" {
		out.CommandID = command.CommandID
	}
	if result.Status == lcx.HubDuplicate {
		out.Duplicate = true
		out.Code = HubOutcomeDuplicate
	}
	if err == nil {
		if out.Status == "" {
			out.Status = lcx.HubAccepted
		}
		return out
	}
	if out.Status == "" {
		out.Status = lcx.HubRejected
	}
	if out.Error == "" {
		out.Error = err.Error()
	}
	out.Code = hubRefusalCode(err)
	return out
}

// isHubRefusal reports that Core refused the command in the agent's current state. Such a refusal is a
// UI outcome; anything else means the bridge itself could not reach the runtime.
func isHubRefusal(err error) bool {
	switch {
	case errors.Is(err, lcx.ErrHubStaleRevision),
		errors.Is(err, lcx.ErrHubRunInactive),
		errors.Is(err, lcx.ErrRunHeld),
		errors.Is(err, lcx.ErrHubWorktreeOwned),
		errors.Is(err, lcx.ErrHubRejected),
		errors.Is(err, lcx.ErrHubCommandInvalid):
		return true
	}
	return false
}

func hubRefusalCode(err error) string {
	switch {
	case errors.Is(err, lcx.ErrHubStaleRevision):
		return HubOutcomeStaleRevision
	case errors.Is(err, lcx.ErrHubRunInactive):
		return HubOutcomeRunInactive
	case errors.Is(err, lcx.ErrRunHeld):
		return HubOutcomeRunHeld
	case errors.Is(err, lcx.ErrHubWorktreeOwned):
		return HubOutcomeWorktreeOwned
	case errors.Is(err, lcx.ErrHubCommandInvalid):
		return HubOutcomeInvalid
	case errors.Is(err, lcx.ErrHubRejected):
		return HubOutcomeRejected
	case errors.Is(err, lcx.ErrHubCommandPending):
		return HubOutcomePending
	case errors.Is(err, lcx.ErrHubCommandUnrecorded):
		return HubOutcomeUnrecorded
	}
	return HubOutcomeRejected
}

// SendWorkerMessage posts one root-scoped message to a worker. The message is data: it grants no
// authority and carries no verification result.
func (r *Runtime) SendWorkerMessage(ctx context.Context, root, recipient, id, body string) (WorkerMessage, error) {
	e, err := r.currentEngine()
	if err != nil {
		return WorkerMessage{}, err
	}
	return e.SendWorkerMessage(ctx, root, root, recipient, id, body)
}

// WorkerMessages reads the root's messages after a cursor. Delivery state (receivedAt) is Core's record
// of a pushed message the recipient has actually read.
func (r *Runtime) WorkerMessages(ctx context.Context, root string, after int64) (WorkerMessagePage, error) {
	e, err := r.currentEngine()
	if err != nil {
		return WorkerMessagePage{}, err
	}
	return e.WorkerMessages(ctx, root, root, after, 100, false)
}
