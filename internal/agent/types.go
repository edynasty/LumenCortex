package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// MutationEvidence is the three-valued causal mutation classification of an answered tool-call group
// (ADR-0024 §4.2, §4.6).
type MutationEvidence string

const (
	MutationNone    MutationEvidence = "none"
	MutationUnknown MutationEvidence = "unknown"
	MutationProven  MutationEvidence = "proven"
)

type SessionState struct {
	ID     string
	Goal   string
	Status string
	Final  string
	Usage  protocol.Usage
}

// SessionPatch changes session columns.
type SessionPatch struct {
	Status     *string
	Final      *string
	ClearFinal bool
	Usage      *protocol.Usage
	Error      map[string]any
	ClearError bool
}

// TaskStateChange is the Task State version a write commits: Next.Version is its base, and the store
// writes base+1 with Reason. InboxThrough, when positive, consumes the inbox edits Next applied. Edges
// are the derived edges of the entries the version introduces, committed with it (HostStateEdges).
type TaskStateChange struct {
	Reason       string
	Next         taskstate.State
	InboxThrough int64
	Edges        []session.DerivedEdge
}

type Store interface {
	// NewestMessageSeq is the seq of the session's newest transcript row, -1 when it has none. The
	// loop reads it for a child a subagent tool reported, to name the child's state it derived from.
	NewestMessageSeq(ctx context.Context, sessionID string) (int64, error)
	Get(context.Context, string) (SessionState, error)
	// Transcript calls fn with every row whose seq is at least fromSeq, oldest first.
	Transcript(ctx context.Context, sessionID string, fromSeq int64, fn func(seq int64, m protocol.Message) error) error
	// AppendMessage appends one row and, when change is non-nil, the Task State version the row
	// caused, in one transaction. It returns the row's seq and the new version (0 without a change).
	AppendMessage(ctx context.Context, sessionID string, m protocol.Message, change *TaskStateChange) (int64, int64, error)
	// AdmitRequest durably records a provider request before it is sent (ADR-0018). A nil error
	// means the request is admitted and may be sent; session.ErrFenced means the failed envelope
	// is committed and nothing may be sent or retried.
	AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error)
	ChargeRecovery(context.Context, session.RunOwner, string) error
	// AppendAnswered stores the assistant message of an admitted main request and marks the
	// request answered in one transaction. session.ErrFenced means the message was not stored and
	// the envelope is committed as unknown.
	AppendAnswered(ctx context.Context, sessionID, requestID string, m protocol.Message) (int64, error)
	// SettleRequest ends an admitted request that produced no stored answer.
	SettleRequest(ctx context.Context, requestID string, st session.Settlement) error
	// AdmitExecution durably records that a side-effect tool is about to run (ADR-0018, plan T1-S4).
	// The pre-state ref was taken by the caller beforehand. A nil error means the tool may run;
	// session.ErrFenced means nothing was recorded and the tool must not run.
	AdmitExecution(ctx context.Context, a session.ExecutionAdmission) error
	// CommitToolResult stores a tool row with the Task State version it caused, the post record of
	// its execution (when it was admitted) and its derived edges in one transaction. It returns the
	// row's seq and the new version. session.ErrFenced means the row was not stored and the execution,
	// if any, is settled.
	CommitToolResult(ctx context.Context, c ToolResultCommit) (int64, int64, error)
	// ListAnsweredExecutions returns the answered-request execution summaries at or after fromSeq.
	ListAnsweredExecutions(ctx context.Context, sessionID string, fromSeq int64) ([]session.AnsweredExecutionSummary, error)
	AppendStep(context.Context, string, int64, any) error
	NextStep(context.Context, string) (int64, error)
	Update(context.Context, string, SessionPatch) error
	// TaskState returns the newest Task State version (version 0 when there is none).
	TaskState(ctx context.Context, sessionID string) (taskstate.State, error)
	// InboxEdits returns the session's queued host edits in order.
	InboxEdits(ctx context.Context, sessionID string) ([]taskstate.QueuedEdit, error)
	// PutTaskState writes change on its own and returns the new version.
	PutTaskState(ctx context.Context, sessionID string, change TaskStateChange) (int64, error)
}

// ToolResultCommit is one tool result as the loop commits it: the tool row, the Task State change it
// caused (nil for none), the execution's post record when the tool was admitted, and the edges.
type ToolResultCommit struct {
	SessionID string
	RunID     string
	Message   protocol.Message
	Change    *TaskStateChange
	Execution *session.ExecutionResult
	Edges     []session.DerivedEdge
}

type CheckpointStore interface {
	AppendCheckpoint(context.Context, string, string, any) error
}

// FenceEpochStore is an optional Store capability returning the monotonic source-fence epoch
// used by CORE-ACI-01 step-boundary snapshots and CORE-ACI-02 fenced cognitive hint writes.
type FenceEpochStore interface {
	FenceEpoch(ctx context.Context) (int64, error)
}

// CognitiveHintStore is an optional Store capability for atomic, idempotent, fence-checked
// OriginCognitiveHint commits with derived_origins provenance edges (CORE-ACI-02).
type CognitiveHintStore interface {
	AppendCognitiveHint(ctx context.Context, w session.CognitiveHintWrite) (seq int64, alreadyDelivered bool, err error)
}

var (
	// ErrExperimentalACIProductionForbidden fails closed if any caller attempts to enable
	// ProductionACIEnabled through the experimental wiring gate (CORE-ACI-02).
	ErrExperimentalACIProductionForbidden = errors.New("experimental aci: production ACI enablement is forbidden; experimental wiring does not authorize production ID-10")
	// ErrExperimentalACILevel4Forbidden fails closed if any experimental proposal requests Level 4
	// autonomous repair execution authority (permanently prohibited).
	ErrExperimentalACILevel4Forbidden = errors.New("experimental aci: Level 4 repair execution authority is permanently forbidden")
)

// StepBoundaryEvent is the authoritative read-only snapshot delivered by CORE-ACI-01 strictly after
// a step and its required Task State have been committed and strictly before the next provider request.
type StepBoundaryEvent struct {
	SessionID           string `json:"sessionId"`
	RunID               string `json:"runId"`
	RequestID           string `json:"requestId"`
	CommittedSeq        int64  `json:"committedSeq"`
	CommittedStepIndex  int64  `json:"committedStepIndex"`
	TaskStateVersion    int64  `json:"taskStateVersion"`
	FenceEpoch          int64  `json:"fenceEpoch"`
	HasToolCalls        bool   `json:"hasToolCalls"`
	CompletionBlocked   bool   `json:"completionBlocked"`
	ReadThreadAvailable bool   `json:"readThreadAvailable,omitempty"`
}

// StepBoundaryObserver observes committed step boundaries before the next provider request
// (CORE-ACI-01). It is strictly read-only and must not mutate Core runtime state. Returning a
// non-nil error stops the run fail-closed before the next provider request.
type StepBoundaryObserver func(ctx context.Context, ev StepBoundaryEvent) error

// ExperimentalCognitiveHintProposal is one bounded, typed, source-bound hint returned by an
// explicitly authorized experimental ACI controller at an authoritative step boundary (CORE-ACI-02).
type ExperimentalCognitiveHintProposal struct {
	HintID             string
	Content            string
	ExpectedFenceEpoch int64
	SourceSessionIDs   []string
	ExternalSources    []session.CognitiveHintExternalSource
	ExecuteRepair      bool // Permanently forbidden; must always be false.
}

// ExperimentalRequestDeliveryEvent reports that an admitted main ProviderRequest executed and
// committed its assistant answer, together with exact proof of whether any OriginCognitiveHint row
// entered the transmitted provider request window (CORE-ACI-02).
type ExperimentalRequestDeliveryEvent struct {
	SessionID           string
	RunID               string
	Step                int64
	RequestID           string
	RequestIndex        int
	AnsweredSeq         int64
	WindowFirstSeq      int64
	DeliveredHintSeq    int64 // -1 when no committed cognitive hint entered this request's window
	DeliveredHintID     string
	DeliveredHintSHA256 string
	HintCountInRequest  int
}

// ExperimentalCognitiveHintHook wires an explicitly authorized experimental cognitive runner into
// Core's post-step-commit / pre-next-request boundary (CORE-ACI-02). ProductionACIEnabled must
// remain false; experimental wiring never authorizes production ID-10 enablement.
type ExperimentalCognitiveHintHook struct {
	ExperimentalACIEnabled bool
	ProductionACIEnabled   bool // Must be false; Core fails closed if true.
	MaxHintBytes           int  // Defaults to 320 when <= 0; hard-capped at 1024.
	ProposeHint            func(ctx context.Context, ev StepBoundaryEvent) (*ExperimentalCognitiveHintProposal, error)
	OnRequestDelivered     func(ev ExperimentalRequestDeliveryEvent)
}

type Tools interface {
	Specs([]string) []protocol.ToolSpec
	Execute(context.Context, string, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error)
}

// Delegation grants (Options.Delegation).
const (
	DelegationNone     = ""
	DelegationPropose  = "propose"
	DelegationIsolated = "isolated"
)

// ValidDelegation reports whether d is a known grant; "none" is accepted as DelegationNone.
func ValidDelegation(d string) bool {
	return d == DelegationNone || d == "none" || d == DelegationPropose || d == DelegationIsolated
}

// TaskStarter starts an execution task for delegation isolated: a child session that runs the
// objective on its own. It returns the child's session id and a summary for the tool result.
type TaskStarter interface {
	// agentID is the catalog agent the child runs; the loop has checked it against Options.TaskAgents.
	StartTask(ctx context.Context, objective, agentID string, suggestion config.Effort) (sessionID string, detail any, err error)
}

type Event struct {
	Type      string
	SessionID string
	Data      map[string]any
}

// SystemLayer is one system message of the run's prefix, between the base prompt and the agent's
// instructions: a labelled piece of the system prompt with the source it came from (ADR-0013). Text
// is the whole message, label included, so what a run sends is exactly what Engine.EffectivePrompt
// reports for the same run.
type SystemLayer struct {
	// Kind is the layer's role: "global-instructions", "project-instructions" or "skills".
	Kind string
	// Source names where the text came from: a file path, or the skill roots.
	Source string
	Text   string
	// CompactText is the bounded ModeCompact form of the layer when available; "" for layers that must
	// never be compacted (such as global-instructions).
	CompactText string
}

// Options is a run's fixed inputs.
type Options struct {
	// MaxSteps: positive is explicit, -1 is unlimited; zero uses config.DefaultMaxSteps.
	MaxSteps int
	// MaxToolCallsPerStep truncates batches only when explicitly positive; nonpositive is unlimited.
	MaxToolCallsPerStep int
	ToolAllowlist       []string
	ToolDenylist        []string
	SystemPrompt        string
	SystemLayers        []SystemLayer
	// Instructions are the agent's instructions (ADR-0009), appended as the last system message after
	// SystemPrompt and SystemLayers (the instruction files and the skills prompt). They are plain
	// text: they cannot replace the default prompt or change the policy, authority, permissions or
	// tool set the run was built with, and the loop never persists them.
	Instructions string
	MaxTokens    int
	Temperature  *float64
	// Session is the model the run starts on and Failover the agent's list that follows it; both
	// must be keys of Loop.Models. EffortDefault is the default of a candidate CandidateEfforts does
	// not name. Effort is the per-run override ("" for none), which wins over every default.
	Session       config.ModelRef
	Failover      []config.ModelRef
	EffortDefault config.Effort
	Effort        config.Effort
	// EffortAutoCeiling is effort.auto.max when EffortDefault was resolved from auto, "" when it
	// was not. A candidate whose reasoning.efforts offers nothing at or below it sends no
	// reasoning parameter (rule effort.auto_unavailable).
	EffortAutoCeiling config.Effort
	EffortAutoSource  string // judge or heuristic, retained across the steps of this Start
	ChildEffort       *session.ChildEffortPolicy
	RestoredEffort    *session.RequestEffort
	DelegatedEffort   taskstate.ChildEffortInputs
	// CandidateEfforts are the candidates whose default differs from EffortDefault: an agent list
	// entry with its own effort (ADR-0009), auto already resolved.
	CandidateEfforts map[config.ModelRef]CandidateEffort
	// Decisions are the decisions made before the loop started (the Start's model resolution). The
	// first step record of the run carries them.
	Decisions []Decision
	// Resumed reports that the session was interrupted before this Start; the run
	// records an agent.resume checkpoint. Start sets it from the status it found.
	Resumed bool
	// RecoveryState and its owner come only from the committed BeginRun transaction.
	RecoveryState *session.RetryContract
	RecoveryOwner session.RunOwner
	// RunID identifies this run: a 128-bit random hex value drawn by the runtime's Start after Reconcile.
	// It lives in memory for the run's lifetime and is the nullable run_id column of request and
	// execution rows; it is not a session field. "" means the caller supplied none.
	RunID string
	// RecordExperienceActions gives eligible read tools durable execution identities
	// for opt-in learning. It grants no additional tool permission.
	RecordExperienceActions bool
	// WorkerRoot is the root session of the run's message scope (the session itself for a thread, its
	// root for a child). The loop pushes the root's undelivered worker messages into the request window
	// as bounded asides (Hub collaboration §4); "" disables push delivery.
	WorkerRoot string
	// Withheld are the transcript seqs whose content this run must not send: rows that carry content of
	// a revoked source, as the Start's projection found them (DATA_AND_FAILURES §5 step 3). Their
	// rows stay in the window with the same role, tool call id and order, and their content replaced
	// (window.Withhold). Sorted ascending.
	Withheld []int64
	// Interactive marks a conversation turn (ADR-0006 D3). Without a host workflow, a text answer then
	// ends the run completed: open work units and unpassed required checks stay obligations of the
	// thread instead of blocking the answer. A run that changed the workspace still has its required
	// checks decided before it ends. A host workflow keeps the whole completion gate.
	Interactive bool
	// Delegation grants the start_task tool (ADR-0006 D4): DelegationNone (the default) registers no
	// such tool, DelegationPropose records proposals the user starts, DelegationIsolated starts
	// execution tasks through Loop.Tasks. It is independent of the run's tool policy and is checked
	// again when the tool executes.
	Delegation string
	// TaskAgents are the catalog agents start_task may run (ADR-0009 A3): delegation use, workspace
	// ceiling. They form the tool's agent enum; an empty list offers no agent parameter (worker runs).
	TaskAgents []config.AgentInfo
	// Deadline is the run's absolute deadline; zero means none (ADR-0019 §2). Tool calls get a tool
	// deadline before it (the answer margin), the model sees the time left in every tool result, and the
	// run ends interrupted with KindDeadline when it passes. DeadlineReserve is the time before the
	// deadline from which the model is asked to deliver; 0 takes a tenth of the budget within 30 s-120 s.
	Deadline        time.Time
	DeadlineReserve time.Duration
	// Budget bounds the run's tool calls, model requests, tokens and cost (ADR-0019 §6); a zero field
	// is no limit. Every new request and tool call is admitted against it.
	Budget config.Budget
	// Recovery is how a step waits out availability failures no failover candidate answered. The zero
	// value never retries; the runtime fills it from execution.retry.
	Recovery Recovery
	// Verification configures the completion gate's semantic level, claim coverage and bounded repair
	// loop (spec §24-25). Zero values keep the existing gate.
	Verification VerificationOptions
	// Presentation is the model profile's presentation variant (spec §26). It changes wording and
	// length only; policy, permissions, parameters and mutating flags stay the same.
	Presentation PresentationOptions
}

// CandidateEffort is one candidate's default effort and, when that default was resolved from auto,
// the auto ceiling that applies to it.
type CandidateEffort struct {
	Default     config.Effort
	AutoCeiling config.Effort
}

type Result struct {
	SessionID   string
	Status      string
	Final       string
	Usage       protocol.Usage
	WaitingGate bool
	Workflow    any
	// Spend is what this run used against its budget, whether or not it set one.
	Spend Spend
}

// Session statuses the loop writes.
const (
	StatusRunning     = "running"
	StatusInterrupted = "interrupted"
	StatusWaitingGate = "waiting_gate"
	StatusFailed      = "failed"
	StatusCompleted   = "completed"
)

// Kinds of ExitCause the loop produces. Provider error classes and stale-run
// recovery have their own kinds in later migration items.
const (
	KindCancelled     = "cancelled"
	KindMaxSteps      = "max_steps"
	KindEmptyResponse = "empty_response"
	// KindOutputLimit: the reply hit the output token limit before it held a tool call, so it is an
	// unfinished thought, not an answer; the run ends without completing.
	KindOutputLimit = "output_limit"
	// KindDeadline: the run reached Options.Deadline (ADR-0019 §2); a request or tool in flight was
	// cancelled. External cancellation stays KindCancelled.
	KindDeadline             = "deadline"
	KindProviderAvailability = "provider:availability"
	KindProviderCapacity     = "provider:capacity"
	KindProviderAuth         = "provider:auth"
	KindProviderBadRequest   = "provider:bad_request"
	KindWindowOverflow       = "window_overflow"
	KindTranscriptUnpaired   = "transcript_unpaired"
	KindWorkflowGate         = "workflow_gate"
	KindConfig               = "config"
	KindStorage              = "storage"
	// KindFenced: the session was revoked (a source fence) before a request or its answer could be
	// stored. The fence's terminal records are committed; the run neither retries nor sends (R-1).
	KindFenced = "fenced"
	KindPanic  = "panic"
	// KindSpecUnapproved: a non-interactive run's completion gate needs a required check whose
	// definition the host has not approved, or whose definition or approval changed while it ran
	// (ADR-0017). Only the user can approve it, so the run ends instead of asking the model again.
	KindSpecUnapproved = "spec_unapproved"
	// Budget kinds (ADR-0019 §6): the run's budget refused the next tool call or model request. The
	// run ends interrupted; nothing was sent or executed past the limit.
	KindBudgetToolCalls     = "budget:tool_calls"
	KindBudgetModelRequests = "budget:model_requests"
	KindBudgetTokens        = "budget:tokens"
	KindBudgetCost          = "budget:cost"
)

// ExitCause is why a run ended. Every return path of Loop.Run after the session
// row became "running" maps to exactly one ExitCause, persisted by Loop.finish.
type ExitCause struct {
	Status string
	Kind   string
	Err    error
}

// Controlled stops name why a run's context was cancelled. Each wraps context.Canceled, so every existing
// cancellation check still matches; the end cause recorded for the session is the only difference.
var (
	ErrParentRunEnded = fmt.Errorf("parent run ended: %w", context.Canceled)
	ErrUserStopped    = fmt.Errorf("user stopped run: %w", context.Canceled)
	ErrHostShutdown   = fmt.Errorf("host shutdown: %w", context.Canceled)
)

// controlledStop returns the controlled stop that cancelled ctx, or nil.
func controlledStop(ctx context.Context) error {
	cause := context.Cause(ctx)
	for _, stopped := range []error{ErrParentRunEnded, ErrUserStopped, ErrHostShutdown} {
		if errors.Is(cause, stopped) {
			return stopped
		}
	}
	return nil
}

// endCauseLabel is the finite label a controlled stop records as the session's end cause.
func endCauseLabel(err error) string {
	switch {
	case errors.Is(err, ErrParentRunEnded):
		return "parent_ended"
	case errors.Is(err, ErrUserStopped):
		return "user_stopped"
	case errors.Is(err, ErrHostShutdown):
		return "host_cancelled"
	}
	return ""
}

// errorData is the sessions.error_json payload: {"kind", "message", "at"}, plus endCause for a controlled stop.
func (c ExitCause) errorData(at time.Time) map[string]any {
	message := ""
	if c.Err != nil {
		message = c.Err.Error()
	}
	data := map[string]any{"kind": c.Kind, "message": message, "at": at.UTC().Format(time.RFC3339Nano)}
	if label := endCauseLabel(c.Err); label != "" {
		data["endCause"] = label
	}
	return data
}

// returnErr is the error Run reports: only interrupted and failed exits are errors.
func (c ExitCause) returnErr() error {
	if c.Status == StatusInterrupted || c.Status == StatusFailed {
		return c.Err
	}
	return nil
}

type stepRecord struct {
	Step         int64  `json:"step"`
	FinishReason string `json:"finishReason,omitempty"`
	Content      string `json:"content,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	// ModelRef is the catalog reference of the model that answered.
	ModelRef  config.ModelRef  `json:"modelRef,omitempty"`
	Decisions []Decision       `json:"decisions,omitempty"`
	ToolCalls []toolCallRecord `json:"toolCalls,omitempty"`
	Workflow  any              `json:"workflow,omitempty"`
	WorkUnit  any              `json:"workUnit,omitempty"`
	// TaskState is the Task State version the step ended on.
	TaskState int64 `json:"taskStateVersion,omitempty"`
	// Window summarizes the request that was answered (design §5).
	Window *windowSummary `json:"window,omitempty"`
	// Projection describes the request that answered the step; nil for records written before it existed.
	Projection *PromptProjection `json:"projection,omitempty"`
}

// PromptProjection describes the request that answered one recorded step: the projection that was
// sent, not a preview of the next request. PrefixDigests are the SHA-256 digests of the content of
// each system message in order, then of the visible Task State message; no prompt text is stored.
type PromptProjection struct {
	RequestID     string         `json:"requestId"`
	Mode          ProjectionMode `json:"mode"`
	ReceiptNotes  bool           `json:"receiptNotes"`
	FloorRelaxed  bool           `json:"floorRelaxed"`
	PrefixDigests []string       `json:"prefixDigests"`
	ToolsDigest   string         `json:"toolsDigest"`
}

// windowSummary is the request window of one step: the oldest transcript row it held (-1 for none),
// the groups left out, oldest first, and its estimated tokens.
type windowSummary struct {
	FirstSeq int64 `json:"firstSeq"`
	Dropped  int   `json:"dropped"`
	Tokens   int   `json:"tokens"`
}

type toolCallRecord struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Args   map[string]any `json:"args"`
	OK     bool           `json:"ok"`
	Denied bool           `json:"denied,omitempty"`
}

func metadataJSON(value map[string]any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}
