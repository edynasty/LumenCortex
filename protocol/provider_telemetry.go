package protocol

import "slices"

// Stream termination classifications recorded on ResponseMeta.Termination.
const (
	TerminationDoneSentinel            = "done_sentinel"
	TerminationFinishReasonEOF         = "finish_reason_eof"
	TerminationFinishReasonGraceCapped = "finish_reason_grace_capped"
	TerminationMessageStop             = "message_stop"
	TerminationNonStreaming            = "non_streaming"
)

// Post-terminal EOF drain classifications recorded on ResponseMeta.DrainStatus.
const (
	DrainStatusEOFClean      = "eof_clean"
	DrainStatusTimeoutClosed = "drain_timeout_closed"
	DrainStatusCapExceeded   = "drain_cap_exceeded"
	DrainStatusNotApplicable = "not_applicable"
)

// Closed canonical diagnostic codes emitted on ResponseMeta.Diagnostics and
// ProviderError.Diagnostic. Keep this vocabulary closed; never publish duplicate
// alias codes for the same event.
const (
	DiagnosticConflictingResponseModel                 = "CONFLICTING_RESPONSE_MODEL"
	DiagnosticConflictingResponseID                    = "CONFLICTING_RESPONSE_ID"
	DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed = "POSITIVE_TOTAL_DISCREPANCY_CAUSE_UNCONFIRMED"
	DiagnosticNegativeTotalDiscrepancy                 = "NEGATIVE_TOTAL_DISCREPANCY"
	DiagnosticMalformedTotalTokens                     = "MALFORMED_TOTAL_TOKENS"
	DiagnosticCacheFieldsAbsent                        = "CACHE_FIELDS_ABSENT"
	DiagnosticInvalidCacheCounters                     = "INVALID_CACHE_COUNTERS"
	DiagnosticInvalidReasoningTokens                   = "INVALID_REASONING_TOKENS"
	DiagnosticUnverifiedInlineCostPresent              = "UNVERIFIED_INLINE_COST_PRESENT"
	DiagnosticInvalidInlineCostHint                    = "INVALID_INLINE_COST_HINT"
	DiagnosticUsageAbsentOnResponse                    = "USAGE_ABSENT_ON_RESPONSE"
	DiagnosticPostFinishGraceTimeout                   = "POST_FINISH_GRACE_TIMEOUT"
	DiagnosticPostFinishGraceCapExceeded               = "POST_FINISH_GRACE_CAP_EXCEEDED"
	DiagnosticPostTerminalDrainTimeout                 = "POST_TERMINAL_DRAIN_TIMEOUT"
	DiagnosticPostTerminalDrainCapExceeded             = "POST_TERMINAL_DRAIN_CAP_EXCEEDED"
	DiagnosticEOFWithoutTrailingBlankLine              = "EOF_WITHOUT_TRAILING_BLANK_LINE"
	DiagnosticMislabeledSSEBodyError                   = "MISLABELED_SSE_BODY_ERROR"
	DiagnosticMissingContentTypeHeader                 = "MISSING_CONTENT_TYPE_HEADER"
	DiagnosticMalformedContentTypeHeader               = "MALFORMED_CONTENT_TYPE_HEADER"
	DiagnosticWrongContentType                         = "WRONG_CONTENT_TYPE"
	DiagnosticWrongContentTypeJSONError                = "WRONG_CONTENT_TYPE_JSON_ERROR"
	DiagnosticWrongContentTypeNonStreamJSON            = "WRONG_CONTENT_TYPE_NON_STREAM_JSON"
	DiagnosticMalformedToolCallMissingName             = "MALFORMED_TOOL_CALL_MISSING_NAME"
	DiagnosticMalformedToolCallDelta                   = "MALFORMED_TOOL_CALL_DELTA"
	DiagnosticPostFinishNonEmptyChoices                = "POST_FINISH_NON_EMPTY_CHOICES"
	// DiagnosticPrefixThinkingCandidate counts tool-call steps whose text began with a thinking tag.
	DiagnosticPrefixThinkingCandidate = "PREFIX_THINKING_CANDIDATE"
)

// OutputUsage captures normalized output-token sub-buckets. Reasoning tokens are
// a subset of Usage.CompletionTokens and are never added to TotalTokens.
type OutputUsage struct {
	Reasoning TokenBucket `json:"reasoning"`
}

// ResponseMeta carries canonical, credential-free per-response wire provenance,
// stream termination/drain status, unverified inline provider cost hints (Plane 3b),
// and closed diagnostics. Raw response IDs, credentials, and private reasoning text
// must never be stored here.
//
// Pre-randomization preregistration gates (such as tokenizer/placebo length-balance
// verification) are non-substitutable causal preconditions that require verified
// ResponseMeta.Model alongside CompleteInputs == 1 and valid input/cache buckets.
// Intra-stream response model or ID conflicts (DiagnosticConflictingResponseModel,
// DiagnosticConflictingResponseID) are rejected at the adapter and runtime boundaries
// rather than returned as valid responses.
type ResponseMeta struct {
	Model            string `json:"model,omitempty"`
	ResponseIDSHA256 string `json:"responseIdSha256,omitempty"`
	RawFinishReason  string `json:"rawFinishReason,omitempty"`
	Termination      string `json:"termination,omitempty"`
	DrainStatus      string `json:"drainStatus,omitempty"`
	// ProviderInlineCostHintUSD records an unverified per-response wire cost hint
	// (Plane 3b). It exists exclusively on per-response ResponseMeta, never on
	// Usage, Spend, admission, or actual reconciled billing (Plane 3c).
	ProviderInlineCostHintUSD *float64 `json:"providerInlineCostHintUsd,omitempty"`
	Diagnostics               []string `json:"diagnostics,omitempty"`
}

// AppendDiagnostic adds code to m.Diagnostics if it is non-empty and not already present.
func (m *ResponseMeta) AppendDiagnostic(code string) {
	if m == nil || code == "" {
		return
	}
	if slices.Contains(m.Diagnostics, code) {
		return
	}
	m.Diagnostics = append(m.Diagnostics, code)
}

// IdentityConflictDiagnostic returns the first intra-stream response identity conflict
// diagnostic recorded on m, or "" when no identity conflict is present.
func (m *ResponseMeta) IdentityConflictDiagnostic() string {
	if m == nil {
		return ""
	}
	if slices.Contains(m.Diagnostics, DiagnosticConflictingResponseModel) {
		return DiagnosticConflictingResponseModel
	}
	if slices.Contains(m.Diagnostics, DiagnosticConflictingResponseID) {
		return DiagnosticConflictingResponseID
	}
	return ""
}
