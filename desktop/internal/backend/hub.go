package backend

import (
	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The Desktop Agent Hub is an adapter over Core's Hub control plane (hub.view / hub.control). Core
// projects the state the run supervisor, DebugControl, Task State, jobs, DAP and Eval already own, and
// routes a host command to those modules. Desktop keeps no agent state of its own: every row the UI
// shows comes from one hub.view, and every action is one hub.control command.

type HubTaskSpec = hostapi.HubTaskSpec
type HubTask = lcx.HubTask
type HubTaskLease = lcx.HubTaskLease
type HubCommand = lcx.HubCommand
type WorkerMessage = lcx.WorkerMessage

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
	HubOutcomeInvalid             = "invalid"
	HubOutcomeDuplicate           = "duplicate"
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
	Status    string `json:"status"`
	Verb      string `json:"verb"`
	CommandID string `json:"commandId"`
	Code      string `json:"code,omitempty"`
	Error     string `json:"error,omitempty"`
	Note      string `json:"note,omitempty"`
	Target    string `json:"target,omitempty"`
	Duplicate bool   `json:"duplicate,omitempty"`
	// Agent is the addressed agent as hub.view projects it, read with the outcome.
	Agent HubViewAgent `json:"agent"`
	// ExpectedRevision is the revision the command was formed against; the UI compares it with
	// Agent.Revision after a stale_revision refusal.
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Revision is the agent's live command revision the outcome was read at.
	Revision uint64 `json:"revision"`
}
