package hostapi

import "time"

// ---- command receipts ----

// ReceiptPhase is how far a command got. A command is admitted when Core committed its effect (for
// execution.start: the run's Start transaction); rejected means nothing was admitted.
type ReceiptPhase string

const (
	PhaseRejected ReceiptPhase = "rejected"
	PhaseAdmitted ReceiptPhase = "admitted"
	PhaseSettled  ReceiptPhase = "settled"
)

// Outcome is a settled command's result. OutcomeUnknown is final for the original command: a later
// inspection or disposition is a separate record linked by DispositionRef and never rewrites it.
type Outcome string

const (
	OutcomeSucceeded Outcome = "succeeded"
	OutcomeFailed    Outcome = "failed"
	OutcomeCancelled Outcome = "cancelled"
	OutcomeUnknown   Outcome = "outcome_unknown"
)

// Receipt durability. v1's Embedded server keeps receipts for the life of its process and namespace
// ("process"); durable receipts that survive a restart are HP-P2 and reported as unsupported.
const (
	ReceiptDurabilityProcess = "process"
	ReceiptDurabilityDurable = "durable"
)

// CommandReceipt is the server's record of one command. CommandNamespace is server-issued (handshake);
// a command id is unique within it. A namespace the server no longer holds — another server instance,
// or one rotated out after its receipt table filled — is answered with RECONCILIATION_REQUIRED and is
// never executed again.
type CommandReceipt struct {
	CommandNamespace string       `json:"commandNamespace"`
	CommandID        string       `json:"commandId"`
	Phase            ReceiptPhase `json:"phase"`
	Outcome          Outcome      `json:"outcome,omitempty"`
	DispositionRef   string       `json:"dispositionRef,omitempty"`
	SessionID        string       `json:"sessionId,omitempty"`
	RunID            string       `json:"runId,omitempty"`
	Durability       string       `json:"durability"`
	// Error is the refusal of a rejected command, as the original call returned it.
	Error *Error `json:"error,omitempty"`
	// v1.1 optional extensions preserve the original receipt shape for old consumers.
	SessionEpoch    string           `json:"sessionEpoch,omitempty"`
	SettlementKind  string           `json:"settlementKind,omitempty"`
	EffectiveIntent *EffectiveIntent `json:"effectiveIntent,omitempty"`
}

const SettlementWaitingForApproval = "waiting_for_approval"

// ---- execution ----

// Policy is a run's tool authority as the user chose it; the agent's ceilings and Core's own checks
// still apply and may narrow it.
type Policy string

const (
	PolicyReadOnly  Policy = "read-only"
	PolicyWorkspace Policy = "workspace"
	PolicyFull      Policy = "full"
)

// StartExecutionRequest starts a run of Scope.SessionID. CommandID (unique per CommandNamespace)
// makes the start idempotent: the same command with the same request returns the same receipt and
// starts at most one run; the same id with a different request is IDEMPOTENCY_CONFLICT.
type StartExecutionRequest struct {
	CommandNamespace     string   `json:"commandNamespace"`
	CommandID            string   `json:"commandId"`
	Scope                Scope    `json:"scope"`
	Input                string   `json:"input,omitempty"`
	AgentID              string   `json:"agentId,omitempty"`
	ModelRef             string   `json:"modelRef,omitempty"`
	Effort               string   `json:"effort,omitempty"`
	Policy               Policy   `json:"policy,omitempty"`
	Interactive          bool     `json:"interactive,omitempty"`
	RequiredCapabilities []string `json:"requiredCapabilities,omitempty"`
}

// ReceiptRequest reads a command's receipt.
type ReceiptRequest struct {
	Scope            Scope  `json:"scope"`
	CommandNamespace string `json:"commandNamespace"`
	CommandID        string `json:"commandId"`
}

// CancelExecutionRequest stops exactly the named Run and the synchronous runs it owns.
// Preconditions.RunID is required; a different current run is STALE_EPOCH and keeps running.
type CancelExecutionRequest struct {
	Scope         Scope         `json:"scope"`
	Preconditions Preconditions `json:"preconditions,omitempty"`
}

// CancelExecutionResult reports whether a run of this server was asked to stop. Requested is false when
// no run was active here; the run's terminal state is reported by Core, not by this answer.
type CancelExecutionResult struct {
	Requested bool   `json:"requested"`
	RunID     string `json:"runId,omitempty"`
}

// GetExecutionRequest reads the session's run state.
type GetExecutionRequest struct {
	Scope Scope `json:"scope"`
}

// Observed Run ownership values (Host API 1.4, open string enum).
const (
	// RunOwnerLocal means this server's RunSupervisor owns the live Run.
	RunOwnerLocal = "local"
	// RunOwnerForeign means another live Engine/process holds the session's OS run lock.
	RunOwnerForeign = "foreign"
	// RunOwnerUnknown means durable state is "running" outside this server without a proven live owner lock.
	RunOwnerUnknown = "unknown"
)

// RunView is a session's run state. RunID and SessionEpoch are the durable current run (the newest
// Start). ActiveHere reports a run this server is executing now, until the run has released the session:
// Status can already be the final one, and only ActiveHere == false says that a Start or a gate approval
// is no longer refused because of that run. A run of another process is visible through Status (and Owner
// in Host API 1.4+).
type RunView struct {
	SessionID       string        `json:"sessionId"`
	Status          SessionStatus `json:"status"`
	RunID           string        `json:"runId,omitempty"`
	SessionEpoch    string        `json:"sessionEpoch,omitempty"`
	ActiveHere      bool          `json:"activeHere"`
	Owner           string        `json:"owner,omitempty"`
	CancelRequested bool          `json:"cancelRequested,omitempty"`
	StartedAt       *time.Time    `json:"startedAt,omitempty"`
	// ResourceRevision (Host API 1.4) is an opaque equality token for this run observation; never ordered.
	ResourceRevision string `json:"resourceRevision,omitempty"`
}

// ---- jobs ----

// JobState is a background job's state. JobOutcomeUnknown is final: the command may have had effects
// and is never run again.
type JobState string

const (
	JobQueued         JobState = "queued"
	JobRunning        JobState = "running"
	JobCompleted      JobState = "completed"
	JobFailed         JobState = "failed"
	JobTimedOut       JobState = "timed_out"
	JobCancelled      JobState = "cancelled"
	JobOutcomeUnknown JobState = "outcome_unknown"
)

// Known reports a state this package defines.
func (s JobState) Known() bool {
	switch s {
	case JobQueued, JobRunning, JobCompleted, JobFailed, JobTimedOut, JobCancelled, JobOutcomeUnknown:
		return true
	}
	return false
}

// Active reports queued or running. An unknown state is treated as possibly active.
func (s JobState) Active() bool { return s == JobQueued || s == JobRunning || !s.Known() }

// JobView is one background job.
type JobView struct {
	JobID           string     `json:"jobId"`
	SessionID       string     `json:"sessionId,omitempty"`
	RunID           string     `json:"runId,omitempty"`
	Source          string     `json:"source"`
	State           JobState   `json:"state"`
	Command         string     `json:"command"`
	ExitCode        *int       `json:"exitCode,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
	FinishedAt      *time.Time `json:"finishedAt,omitempty"`
	StdoutBytes     int64      `json:"stdoutBytes"`
	StderrBytes     int64      `json:"stderrBytes"`
	OutputTruncated bool       `json:"outputTruncated"`
}

// ListJobsRequest lists jobs newest first, of Scope.SessionID when set.
type ListJobsRequest struct {
	Scope  Scope      `json:"scope"`
	States []JobState `json:"states,omitempty"`
	Limit  int        `json:"limit,omitempty"`
}

// JobPage is a list of jobs.
type JobPage struct {
	Jobs []JobView `json:"jobs"`
}

// JobRequest names one job. When Scope.SessionID is set the job must belong to that session.
type JobRequest struct {
	Scope Scope  `json:"scope"`
	JobID string `json:"jobId"`
}

// JobStream is one bounded output stream: head and tail, the total produced and the bytes cut between.
type JobStream struct {
	Head      string `json:"head"`
	Tail      string `json:"tail"`
	Total     int64  `json:"total"`
	Truncated bool   `json:"truncated"`
	Omitted   int64  `json:"omitted"`
}

// JobOutputView is a job's bounded output as it stands.
type JobOutputView struct {
	JobID  string    `json:"jobId"`
	State  JobState  `json:"state"`
	Stdout JobStream `json:"stdout"`
	Stderr JobStream `json:"stderr"`
}
