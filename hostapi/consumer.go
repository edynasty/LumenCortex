package hostapi

import "time"

const (
	MethodListSessionRows   = "session.rows.list"
	MethodGetSessionRow     = "session.rows.get"
	MethodPatchPresentation = "session.presentation.patch"
	// CapStartRefusals is an opt-in modifier of StartIntent, not a Start grant.
	CapStartRefusals = "execution.intent.refusal.v1"
)

var consumerCatalog = []Method{
	{MethodListSessionRows, KindQuery, CapSessionsRead, "ListSessionsRequest", "SessionRowPage", true, "1.2"},
	{MethodGetSessionRow, KindQuery, CapSessionsRead, "GetSessionRequest", "SessionRow", true, "1.2"},
	{MethodPatchPresentation, KindCommand, CapSessionsWrite, "UpdateSessionUIRequest", "SessionPresentationPatched", true, "1.2"},
}

// SessionRow is a presentation read. Session contains the existing row fields;
// Provider and Model are the persisted provider and upstream model of the last Start,
// not a guess from the catalog pin or a claim about per-request routing.
type SessionRow struct {
	Session    SessionView         `json:"session"`
	Provider   string              `json:"provider,omitempty"`
	Model      string              `json:"model,omitempty"`
	Cause      *SessionCauseView   `json:"cause,omitempty"`
	Runtime    *SessionRuntimeView `json:"runtime,omitempty"`
	Delegation string              `json:"delegation,omitempty"`
	ParentID   string              `json:"parentSessionId,omitempty"`
	ChildMode  string              `json:"childMode,omitempty"`
	Usage      *SessionUsageView   `json:"usage,omitempty"`
}

type SessionRowPage struct {
	Sessions      []SessionRow `json:"sessions"`
	NextPageToken string       `json:"nextPageToken,omitempty"`
}

// SessionPresentationPatched confirms the write. Reading the updated row requires sessions.read.v1.
type SessionPresentationPatched struct {
	SessionID string `json:"sessionId"`
}

// SessionCauseView carries a known Core category and timestamp, never error text.
type SessionCauseView struct {
	Kind string     `json:"kind"`
	At   *time.Time `json:"at,omitempty"`
}

// SessionRuntimeView describes a recorded binding, not checkout availability or authority.
// An absent view means unknown, not local. It cannot be used to construct an absolute path.
type SessionRuntimeView struct {
	Kind   string `json:"kind"`
	Branch string `json:"branch,omitempty"`
}

// SessionUsageView is Core's stored session tally, not a cost or estimate. Token
// sums are known-only and may be partial; missing observations are not reported as zero.
type SessionUsageView struct {
	Requests         *int64 `json:"requests,omitempty"`
	PromptTokens     *int64 `json:"promptTokens,omitempty"`
	CompletionTokens *int64 `json:"completionTokens,omitempty"`
	TotalTokens      *int64 `json:"totalTokens,omitempty"`
	CompleteInputs   *int64 `json:"completeInputs,omitempty"`
	CompleteOutputs  *int64 `json:"completeOutputs,omitempty"`
	ReportedTotals   *int64 `json:"reportedTotals,omitempty"`
}

type StartRefusalReason string

const (
	StartUnknownModel      StartRefusalReason = "unknown_model"
	StartModelWithoutTools StartRefusalReason = "model_without_tool_calling"
	StartUnknownAgent      StartRefusalReason = "unknown_agent"
	StartAgentIneligible   StartRefusalReason = "agent_ineligible"
	StartInvalidEffort     StartRefusalReason = "invalid_effort"
	StartIntentUnsupported StartRefusalReason = "intent_constraint_unsupported"
	StartPolicyChanged     StartRefusalReason = "tool_policy_source_changed"
	StartInvalidConfig     StartRefusalReason = "invalid_configuration"
	StartCredentialMissing StartRefusalReason = "credential_missing"
	StartRetiredConfig     StartRefusalReason = "retired_configuration"
)

// StartRefusalDetails refines the original Start error when the caller expressly
// requires CapStartRefusals. It never changes Code, Retry or the receipt phase.
type StartRefusalDetails struct {
	Reason StartRefusalReason `json:"reason"`
}
