package hostapi

import "time"

// ---- Host API 1.1: the three approval paths (HP-P1C, C3) ----
//
// Each path decides exactly one thing, needs its own grant, and names the state it was shown so a
// competing decision has one winner:
//
//	checks.approveCurrent  the project's current check set, under a new approval epoch
//	checks.sessionView     a session's checks and the acceptance target of each
//	checks.acceptResult    one session check, at the exact definition and workspace the person saw
//	workflow.summary       a session's workflow, its gates and the preconditions to decide one
//	workflow.approveGate   one human workflow gate, bound to that workflow/action/gate and revision
//
// A grant for one path never authorizes another: the actor and approver are the server's principal, a
// request cannot name either, and DecisionRef is an audit correlation, not authorization. None of these
// paths approves a project rule from a session, completes a task, starts a run, or settles a session.

// Method names of the additive 1.1 approval surface.
const (
	MethodApproveCurrentChecks = "checks.approveCurrent"
	MethodSessionChecks        = "checks.sessionView"
	MethodAcceptCheckResult    = "checks.acceptResult"
	MethodWorkflowSummary      = "workflow.summary"
	MethodApproveWorkflowGate  = "workflow.approveGate"
)

// Capability names of the additive 1.1 approval surface. Each is a separate grant.
const (
	// CapChecksApproveCurrent commits the project's current check set under a new epoch. It does not
	// imply, and is not implied by, checks.approval.write.v1 (the v1.0 unconditional approval).
	CapChecksApproveCurrent = "checks.approval.current.write.v1"
	// CapChecksSessionRead reads one session's checks and their acceptance targets.
	CapChecksSessionRead = "checks.session.read.v1"
	// CapChecksAcceptResult records a person's acceptance of one session check.
	CapChecksAcceptResult = "checks.session.accept.v1"
	// CapWorkflowRead reads the session's workflow and gate identity.
	CapWorkflowRead = "workflows.read.v1"
	// CapWorkflowApprove decides one human workflow gate.
	CapWorkflowApprove = "workflows.approve.v1"
)

// ---- checks.approveCurrent ----

// ApproveCurrentChecksRequest approves the project's current effective check set, bound to the approval
// generation the client was shown. SetDigest is CheckApprovalView.SetDigest, ExpectedEpoch is its
// ApprovalRevision and ExpectedState the state of its Previous record ("", "active" or "revoked"). A
// generation that changed since it was read is PRECONDITION_FAILED and nothing is approved.
type ApproveCurrentChecksRequest struct {
	Scope         Scope  `json:"scope"`
	SetDigest     string `json:"setDigest"`
	ExpectedEpoch int64  `json:"expectedEpoch"`
	ExpectedState string `json:"expectedState"`
	DecisionRef   string `json:"decisionRef,omitempty"`
}

// ---- checks.sessionView ----

// SessionChecksRequest reads one session's checks.
type SessionChecksRequest struct {
	Scope Scope `json:"scope"`
}

// CheckEnvView is the workspace state a check result is valid for. Head is "" outside git: nothing can
// be accepted there, and no result is reused. Truncated reports a workspace too large to fingerprint.
type CheckEnvView struct {
	Head        string `json:"head"`
	DirtyHash   string `json:"dirtyHash"`
	IgnoredHash string `json:"ignoredHash,omitempty"`
	WorktreeID  string `json:"worktreeId"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// CheckResultView is one stored check result, bounded: it never carries the command tail or artifact
// content, which need their own read path.
type CheckResultView struct {
	Seq           int64     `json:"seq"`
	CheckID       string    `json:"checkId"`
	Kind          string    `json:"kind"`
	Status        string    `json:"status"`
	Provenance    string    `json:"provenance"`
	Fingerprint   string    `json:"fingerprint,omitempty"`
	SpecDigest    string    `json:"specDigest,omitempty"`
	ApprovalEpoch int64     `json:"approvalEpoch,omitempty"`
	EpisodeID     string    `json:"episodeId,omitempty"`
	EpisodeStatus string    `json:"episodeStatus,omitempty"`
	At            time.Time `json:"at"`
	WorkUnitID    string    `json:"workUnitId,omitempty"`
}

// AcceptanceTargetView is what checks.acceptResult must name to accept one check now: the definition
// digest, the approval epoch it runs under, and the workspace fingerprint. It is present only when the
// acceptance can succeed now.
type AcceptanceTargetView struct {
	SpecDigest    string `json:"specDigest"`
	ApprovalEpoch int64  `json:"approvalEpoch"`
	Fingerprint   string `json:"fingerprint"`
}

// SessionCheckView is one configured check of the session. Refused is a stable reason (spec_unapproved,
// input_changed, no_fingerprint, session_fenced) when the check cannot be accepted now; otherwise
// Acceptance names the target. Satisfied means a stored result under the current approval and
// fingerprint decides it; Deciding is that result.
type SessionCheckView struct {
	ID         string                `json:"id"`
	Kind       string                `json:"kind"`
	Required   bool                  `json:"required"`
	Source     string                `json:"source"`
	Files      []string              `json:"files,omitempty"`
	SpecDigest string                `json:"specDigest"`
	Approved   bool                  `json:"approved"`
	Satisfied  bool                  `json:"satisfied"`
	Deciding   *CheckResultView      `json:"deciding,omitempty"`
	Newest     *CheckResultView      `json:"newest,omitempty"`
	Acceptance *AcceptanceTargetView `json:"acceptance,omitempty"`
	Refused    string                `json:"refused,omitempty"`
}

// SessionChecksView is a session's checks against its workspace's current state. Epoch is the approval
// epoch they run under; ApprovalRevision is the newest approval epoch (the generation approveCurrent
// names). SetDigest is the current effective set digest.
type SessionChecksView struct {
	SessionID        string             `json:"sessionId"`
	SetDigest        string             `json:"setDigest"`
	Approved         bool               `json:"approved"`
	Epoch            int64              `json:"epoch,omitempty"`
	ApprovalRevision int64              `json:"approvalRevision,omitempty"`
	Env              CheckEnvView       `json:"env"`
	Checks           []SessionCheckView `json:"checks"`
}

// ---- checks.acceptResult ----

// AcceptCheckResultRequest records a person's acceptance of one session check at the exact state the
// client was shown: CheckID, the target's SpecDigest, ApprovalEpoch and Fingerprint from
// checks.sessionView. Any of them changed since is PRECONDITION_FAILED and nothing is written. The
// acceptance is evidence: it approves no project rule, completes no task, and starts nothing.
type AcceptCheckResultRequest struct {
	Scope                 Scope  `json:"scope"`
	CheckID               string `json:"checkId"`
	ExpectedSpecDigest    string `json:"expectedSpecDigest"`
	ExpectedApprovalEpoch int64  `json:"expectedApprovalEpoch"`
	ExpectedFingerprint   string `json:"expectedFingerprint"`
	DecisionRef           string `json:"decisionRef,omitempty"`
}

// CheckAcceptanceView is the acceptance that was recorded: the human result row at the fingerprint and
// approval the person saw.
type CheckAcceptanceView struct {
	SessionID     string    `json:"sessionId"`
	CheckID       string    `json:"checkId"`
	Seq           int64     `json:"seq"`
	Status        string    `json:"status"`
	Provenance    string    `json:"provenance"`
	Fingerprint   string    `json:"fingerprint"`
	SpecDigest    string    `json:"specDigest"`
	ApprovalEpoch int64     `json:"approvalEpoch"`
	EpisodeID     string    `json:"episodeId,omitempty"`
	EpisodeStatus string    `json:"episodeStatus,omitempty"`
	At            time.Time `json:"at"`
}

// ---- workflow.summary / workflow.approveGate ----

// WorkflowSummaryRequest reads the session's workflow.
type WorkflowSummaryRequest struct {
	Scope Scope `json:"scope"`
}

// WorkflowGateView is one gate of the workflow's current action. WaitingForApproval marks a human gate
// that keeps the run at the gate and is what workflow.approveGate decides.
type WorkflowGateView struct {
	ID                 string `json:"id"`
	Type               string `json:"type"`
	Title              string `json:"title"`
	Description        string `json:"description,omitempty"`
	WaitingForApproval bool   `json:"waitingForApproval"`
}

// WorkflowView is the session's workflow and the preconditions its gate approval names. Revision is the
// stored Task State revision ("tv<N>") and PendingEdits the host edits not yet applied; RunID and
// RunEpoch are the durable run identity. Present is false for a session without a workflow.
type WorkflowView struct {
	SessionID      string             `json:"sessionId"`
	Present        bool               `json:"present"`
	WorkflowID     string             `json:"workflowId,omitempty"`
	Title          string             `json:"title,omitempty"`
	CurrentAction  string             `json:"currentAction,omitempty"`
	CurrentTitle   string             `json:"currentTitle,omitempty"`
	WorkflowStatus string             `json:"workflowStatus,omitempty"`
	SessionStatus  SessionStatus      `json:"sessionStatus"`
	Terminal       bool               `json:"terminal"`
	CanFinish      bool               `json:"canFinish"`
	AllowedTools   []string           `json:"allowedTools,omitempty"`
	PendingGates   []WorkflowGateView `json:"pendingGates"`
	WaitingGates   []WorkflowGateView `json:"waitingGates"`
	Revision       string             `json:"revision"`
	PendingEdits   int                `json:"pendingEdits"`
	RunID          string             `json:"runId,omitempty"`
	RunEpoch       string             `json:"runEpoch,omitempty"`
}

// ApproveWorkflowGateRequest decides one human gate of the session's workflow, bound to the workflow,
// action, Task State revision and run identity the client was shown. A mismatch is PRECONDITION_FAILED
// (STALE_EPOCH for the run identity) and nothing is written. The approval writes the next Task State
// version only: it does not start a model, settle the session or seed a workflow.
type ApproveWorkflowGateRequest struct {
	Scope            Scope  `json:"scope"`
	WorkflowID       string `json:"workflowId"`
	ActionID         string `json:"actionId"`
	GateID           string `json:"gateId"`
	ExpectedRevision string `json:"expectedRevision"`
	ExpectedRunID    string `json:"expectedRunId"`
	ExpectedRunEpoch string `json:"expectedRunEpoch"`
	DecisionRef      string `json:"decisionRef,omitempty"`
}

// v11ApprovalCatalog is the additive 1.1 approval catalog. It is merged into the server's catalog; the
// 1.0 inventory and its schema bytes are not rewritten by it.
var v11ApprovalCatalog = []Method{
	{MethodApproveCurrentChecks, KindCommand, CapChecksApproveCurrent, "ApproveCurrentChecksRequest", "CheckApprovalView", false, "1.1"},
	{MethodSessionChecks, KindQuery, CapChecksSessionRead, "SessionChecksRequest", "SessionChecksView", true, "1.1"},
	{MethodAcceptCheckResult, KindCommand, CapChecksAcceptResult, "AcceptCheckResultRequest", "CheckAcceptanceView", false, "1.1"},
	{MethodWorkflowSummary, KindQuery, CapWorkflowRead, "WorkflowSummaryRequest", "WorkflowView", true, "1.1"},
	{MethodApproveWorkflowGate, KindCommand, CapWorkflowApprove, "ApproveWorkflowGateRequest", "WorkflowView", false, "1.1"},
}

// V11ApprovalCatalog returns a copy of the additive 1.1 approval methods, in a stable order.
func V11ApprovalCatalog() []Method {
	out := make([]Method, len(v11ApprovalCatalog))
	copy(out, v11ApprovalCatalog)
	return out
}

// LookupV11ApprovalMethod finds an additive 1.1 approval method.
func LookupV11ApprovalMethod(name string) (Method, bool) {
	for _, m := range v11ApprovalCatalog {
		if m.Name == name {
			return m, true
		}
	}
	return Method{}, false
}

// V11ApprovalCapabilities lists the capabilities the 1.1 approval surface implements, sorted.
func V11ApprovalCapabilities() []string {
	return []string{CapChecksApproveCurrent, CapChecksAcceptResult, CapChecksSessionRead, CapWorkflowApprove, CapWorkflowRead}
}
