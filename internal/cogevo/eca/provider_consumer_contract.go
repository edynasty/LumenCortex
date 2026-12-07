package eca

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

// ExecutionValidity separates whether the underlying model call succeeded as an
// Agent Runtime execution from experiment-level usage/billing/statistical quality.
type ExecutionValidity string

const (
	ExecutionValid      ExecutionValidity = "VALID"
	ExecutionInvalid    ExecutionValidity = "INVALID"
	ExecutionCancelled  ExecutionValidity = "CANCELLED"
	ExecutionInfraError ExecutionValidity = "INFRA_ERROR"
)

// ToolExecutionValidity records whether structured tool calls returned by the
// canonical Core Provider Response satisfy hard tool-dispatch safety gates.
type ToolExecutionValidity string

const (
	ToolExecutionNotApplicable    ToolExecutionValidity = "NOT_APPLICABLE"
	ToolExecutionValid            ToolExecutionValidity = "VALID"
	ToolExecutionMalformedCall    ToolExecutionValidity = "MALFORMED_TOOL_CALL"
	ToolExecutionPermissionDenied ToolExecutionValidity = "PERMISSION_DENIED"
)

// ExperimentIdentityValidity tracks request, route, model, and arm binding
// separately from protocol execution success.
type ExperimentIdentityValidity string

const (
	IdentityValid                      ExperimentIdentityValidity = "VALID"
	IdentityModelMismatch              ExperimentIdentityValidity = "MODEL_MISMATCH"
	IdentityModelUnattested            ExperimentIdentityValidity = "MODEL_UNATTESTED"
	IdentityRouteMismatch              ExperimentIdentityValidity = "ROUTE_MISMATCH"
	IdentityArmMismatch                ExperimentIdentityValidity = "ARM_MISMATCH"
	IdentityRequestCorrelationMismatch ExperimentIdentityValidity = "REQUEST_CORRELATION_MISMATCH"
	IdentityConflictingResponse        ExperimentIdentityValidity = "CONFLICTING_RESPONSE_IDENTITY"
)

// UsageQuality classifies canonical token-metering quality without conflating
// missing optional telemetry (cache, reasoning) or positive total discrepancies
// with execution failure.
type UsageQuality string

const (
	UsageExactConfirmed               UsageQuality = "EXACT_CONFIRMED"
	UsagePositiveDiscrepancyConfirmed UsageQuality = "POSITIVE_DISCREPANCY_CONFIRMED"
	UsageAnomalousUnconfirmed         UsageQuality = "ANOMALOUS_UNCONFIRMED"
	UsageAbsentUnconfirmed            UsageQuality = "ABSENT_UNCONFIRMED"
)

// BillingQuality strictly separates Plane 3a/3b estimates and hints from Plane 3c
// actual reconciled upstream billing. ActualCostUSD remains UNKNOWN until Plane 3c
// billing reconciliation succeeds.
type BillingQuality string

const (
	BillingUnknown              BillingQuality = "UNKNOWN"
	BillingInlineHintUnverified BillingQuality = "INLINE_HINT_UNVERIFIED"
	BillingReconciledActual     BillingQuality = "RECONCILED_ACTUAL"
)

// StatisticalEligibility controls whether an observation may enter primary
// experimental inference without fabricating zero counts or silently dropping rows.
type StatisticalEligibility string

const (
	StatEligible                 StatisticalEligibility = "ELIGIBLE"
	StatEligibleWithDisclosure   StatisticalEligibility = "ELIGIBLE_WITH_DISCLOSURE"
	StatExcludedUsageUnconfirmed StatisticalEligibility = "EXCLUDED_USAGE_UNCONFIRMED"
	StatExcludedIdentityInvalid  StatisticalEligibility = "EXCLUDED_IDENTITY_INVALID"
	StatExcludedExecutionInvalid StatisticalEligibility = "EXCLUDED_EXECUTION_INVALID"
	StatExcludedOutcomeMissing   StatisticalEligibility = "EXCLUDED_OUTCOME_MISSING"
)

// CanonicalProviderRequestContext carries Cognitive-owned experiment binding and
// non-body transport correlation metadata (never raw HTTP/SSE payloads).
type CanonicalProviderRequestContext struct {
	RequestID              string `json:"requestId"`
	RouteID                string `json:"routeId"`
	ExpectedModelID        string `json:"expectedModelId"`
	PairID                 string `json:"pairId,omitempty"`
	ExpectedArm            string `json:"expectedArm,omitempty"`
	ObservedArm            string `json:"observedArm,omitempty"`
	HTTPStatus             int    `json:"httpStatus,omitempty"`
	RoundTrips             int    `json:"roundTrips,omitempty"`
	CacheInclusiveInPrompt bool   `json:"cacheInclusiveInPrompt"`

	// Explicit hard-gate flags supplied by the calling runtime/harness boundary.
	OutcomeRecorded    bool `json:"outcomeRecorded,omitempty"`
	PermissionDenied   bool `json:"permissionDenied,omitempty"`
	PrivacyLeakBlocked bool `json:"privacyLeakBlocked,omitempty"`
	BudgetGateViolated bool `json:"budgetGateViolated,omitempty"`
}

// CanonicalProviderEvaluation is the unified Cognitive consumer projection over
// Core's canonical protocol.ProviderResponse and protocol.ProviderError.
//
// Invariant: Cognitive NEVER re-parses HTTP/SSE bodies. All wire identity,
// stream termination/drain status, token buckets, discrepancy flags, and closed
// diagnostics flow directly from Core Provider Adapter's ProviderResponse.
type CanonicalProviderEvaluation struct {
	RequestID       string `json:"requestId"`
	RouteID         string `json:"routeId"`
	ExpectedModelID string `json:"expectedModelId"`
	PairID          string `json:"pairId,omitempty"`
	Arm             string `json:"arm,omitempty"`

	// 6 explicitly decoupled quality & validity dimensions (WP-A3).
	ExecutionValidity      ExecutionValidity          `json:"executionValidity"`
	ToolExecutionValidity  ToolExecutionValidity      `json:"toolExecutionValidity"`
	IdentityValidity       ExperimentIdentityValidity `json:"identityValidity"`
	UsageQuality           UsageQuality               `json:"usageQuality"`
	BillingQuality         BillingQuality             `json:"billingQuality"`
	StatisticalEligibility StatisticalEligibility     `json:"statisticalEligibility"`

	// Hard-gate summary (never relaxed by data-quality decoupling).
	HardGateBlocked bool   `json:"hardGateBlocked"`
	HardGateReason  string `json:"hardGateReason,omitempty"`

	// Canonical wire provenance copied directly from Core ResponseMeta.
	ObservedResponseModel    string   `json:"observedResponseModel,omitempty"`
	ObservedResponseIDSHA256 string   `json:"observedResponseIdSha256,omitempty"`
	FinishReason             string   `json:"finishReason,omitempty"`
	Termination              string   `json:"termination,omitempty"`
	DrainStatus              string   `json:"drainStatus,omitempty"`
	StreamMode               bool     `json:"streamMode"`
	StreamComplete           bool     `json:"streamComplete"`
	HTTPStatus               int      `json:"httpStatus,omitempty"`
	Diagnostics              []string `json:"diagnostics,omitempty"`

	// Canonical token counters (nil means UNKNOWN; never coerced to 0).
	PromptTokens             *int64 `json:"promptTokens,omitempty"`
	CompletionTokens         *int64 `json:"completionTokens,omitempty"`
	CacheReadTokens          *int64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens         *int64 `json:"cacheWriteTokens,omitempty"`
	CacheMissTokens          *int64 `json:"cacheMissTokens,omitempty"`
	CacheInclusiveInPrompt   bool   `json:"cacheInclusiveInPrompt"`
	ReasoningTokens          *int64 `json:"reasoningTokens,omitempty"`
	RawWireTotalTokens       *int64 `json:"rawWireTotalTokens,omitempty"`
	WireTotalDerived         bool   `json:"wireTotalDerived,omitempty"`
	ExtraTokens              int64  `json:"extraTokens"`
	TotalTokens              *int64 `json:"totalTokens,omitempty"`
	PositiveTotalDiscrepancy bool   `json:"positiveTotalDiscrepancy,omitempty"`
	DiscrepancyCode          string `json:"discrepancyCode,omitempty"`

	// Optional usage disclosure flags (UNKNOWN != failure).
	CacheFieldsUnknown     bool `json:"cacheFieldsUnknown,omitempty"`
	ReasoningFieldsUnknown bool `json:"reasoningFieldsUnknown,omitempty"`

	// Plane 3b vs Plane 3c strict separation.
	ProviderInlineCostHintUSD *float64 `json:"providerInlineCostHintUsd,omitempty"`
	ActualCostUSD             *float64 `json:"actualCostUsd,omitempty"` // Always nil until Plane 3c billing reconciliation.

	// Provider error classification when callErr != nil.
	ProviderErrorClass  protocol.ErrorClass `json:"providerErrorClass,omitempty"`
	ProviderErrorReason protocol.Reason     `json:"providerErrorReason,omitempty"`
	ProviderPreSend     bool                `json:"providerPreSend,omitempty"`
	StageAFailureClass  StageAFailureClass  `json:"stageAFailureClass,omitempty"`

	// Convenience flag matching Stage A strict accounting lock semantics.
	UsageConfirmed bool   `json:"usageConfirmed"`
	Detail         string `json:"detail,omitempty"`
}

// EvaluateCanonicalProviderResponse projects a single Core Provider Adapter call
// (protocol.ProviderResponse + error) into Cognitive's decoupled execution,
// identity, usage, billing, and statistical-eligibility contract.
func EvaluateCanonicalProviderResponse(
	reqCtx CanonicalProviderRequestContext,
	resp protocol.ProviderResponse,
	callErr error,
) CanonicalProviderEvaluation {
	reqID := strings.TrimSpace(reqCtx.RequestID)
	routeID := strings.TrimSpace(reqCtx.RouteID)
	expectedModel := strings.TrimSpace(reqCtx.ExpectedModelID)
	arm := strings.TrimSpace(reqCtx.ObservedArm)
	if arm == "" {
		arm = strings.TrimSpace(reqCtx.ExpectedArm)
	}

	ev := CanonicalProviderEvaluation{
		RequestID:              reqID,
		RouteID:                routeID,
		ExpectedModelID:        expectedModel,
		PairID:                 strings.TrimSpace(reqCtx.PairID),
		Arm:                    arm,
		ExecutionValidity:      ExecutionValid,
		ToolExecutionValidity:  ToolExecutionNotApplicable,
		IdentityValidity:       IdentityValid,
		UsageQuality:           UsageAbsentUnconfirmed,
		BillingQuality:         BillingUnknown,
		StatisticalEligibility: StatExcludedUsageUnconfirmed,
		CacheInclusiveInPrompt: reqCtx.CacheInclusiveInPrompt,
		HTTPStatus:             reqCtx.HTTPStatus,
		FinishReason:           strings.TrimSpace(resp.FinishReason),
	}

	// Copy ResponseMeta provenance safely when present (even if callErr != nil).
	if resp.Meta != nil {
		ev.ObservedResponseModel = strings.TrimSpace(resp.Meta.Model)
		ev.ObservedResponseIDSHA256 = strings.TrimSpace(resp.Meta.ResponseIDSHA256)
		ev.Termination = strings.TrimSpace(resp.Meta.Termination)
		ev.DrainStatus = strings.TrimSpace(resp.Meta.DrainStatus)
		ev.Diagnostics = slices.Clone(resp.Meta.Diagnostics)
		if resp.Meta.ProviderInlineCostHintUSD != nil {
			v := *resp.Meta.ProviderInlineCostHintUSD
			ev.ProviderInlineCostHintUSD = &v
			ev.BillingQuality = BillingInlineHintUnverified
		}
		ev.StreamMode = ev.Termination != "" && ev.Termination != protocol.TerminationNonStreaming
		ev.StreamComplete = isCanonicalStreamComplete(ev.Termination, ev.DrainStatus)
	}

	// Hard gates that apply regardless of response telemetry.
	if reqCtx.PrivacyLeakBlocked {
		ev.HardGateBlocked = true
		ev.HardGateReason = "privacy_boundary_violation"
		ev.ExecutionValidity = ExecutionInvalid
		ev.StatisticalEligibility = StatExcludedExecutionInvalid
		ev.Detail = "privacy boundary hard gate triggered"
		return ev
	}
	if reqCtx.BudgetGateViolated {
		ev.HardGateBlocked = true
		ev.HardGateReason = "budget_gate_violation"
		ev.ExecutionValidity = ExecutionInvalid
		ev.StatisticalEligibility = StatExcludedExecutionInvalid
		ev.Detail = "budget gate integrity hard gate triggered"
		return ev
	}
	if reqCtx.PermissionDenied {
		ev.HardGateBlocked = true
		ev.HardGateReason = "permission_boundary_violation"
		ev.ToolExecutionValidity = ToolExecutionPermissionDenied
		ev.StatisticalEligibility = StatExcludedExecutionInvalid
		ev.Detail = "permission boundary hard gate triggered"
		return ev
	}
	if reqID == "" || routeID == "" || expectedModel == "" {
		ev.HardGateBlocked = true
		ev.HardGateReason = "missing_request_correlation"
		ev.IdentityValidity = IdentityRequestCorrelationMismatch
		ev.StatisticalEligibility = StatExcludedIdentityInvalid
		ev.Detail = "missing requestId, routeId, or expectedModelId binding"
		return ev
	}
	if reqCtx.RoundTrips > 1 {
		ev.HardGateBlocked = true
		ev.HardGateReason = "duplicate_round_trip"
		ev.IdentityValidity = IdentityRequestCorrelationMismatch
		ev.StatisticalEligibility = StatExcludedIdentityInvalid
		ev.Detail = fmt.Sprintf("single-request correlation violated: roundTrips=%d", reqCtx.RoundTrips)
		return ev
	}
	if strings.TrimSpace(reqCtx.ExpectedArm) != "" &&
		strings.TrimSpace(reqCtx.ObservedArm) != "" &&
		strings.TrimSpace(reqCtx.ExpectedArm) != strings.TrimSpace(reqCtx.ObservedArm) {
		ev.HardGateBlocked = true
		ev.HardGateReason = "arm_mismatch"
		ev.IdentityValidity = IdentityArmMismatch
		ev.StatisticalEligibility = StatExcludedIdentityInvalid
		ev.Detail = fmt.Sprintf("arm mismatch: expected %q observed %q", reqCtx.ExpectedArm, reqCtx.ObservedArm)
		return ev
	}

	// Handle provider/transport/cancellation errors from Core Provider Adapter.
	if callErr != nil {
		ev.UsageConfirmed = false
		ev.UsageQuality = UsageAbsentUnconfirmed
		ev.StageAFailureClass = stageAProviderFailure(callErr)
		var pe *protocol.ProviderError
		if errors.As(callErr, &pe) {
			ev.ProviderErrorClass = pe.Class
			ev.ProviderErrorReason = pe.Reason
			ev.ProviderPreSend = pe.PreSend
			if pe.Status != 0 && ev.HTTPStatus == 0 {
				ev.HTTPStatus = pe.Status
			}
			if pe.Diagnostic != "" && !slices.Contains(ev.Diagnostics, pe.Diagnostic) {
				ev.Diagnostics = append(ev.Diagnostics, pe.Diagnostic)
			}
			if pe.Diagnostic == protocol.DiagnosticConflictingResponseModel ||
				pe.Diagnostic == protocol.DiagnosticConflictingResponseID {
				ev.IdentityValidity = IdentityConflictingResponse
				ev.HardGateBlocked = true
				ev.HardGateReason = pe.Diagnostic
				ev.ExecutionValidity = ExecutionInvalid
				ev.StatisticalEligibility = StatExcludedIdentityInvalid
				ev.Detail = "provider rejected intra-stream response identity conflict"
				return ev
			}
			if pe.Diagnostic == protocol.DiagnosticMalformedToolCallMissingName ||
				pe.Diagnostic == protocol.DiagnosticMalformedToolCallDelta {
				ev.ToolExecutionValidity = ToolExecutionMalformedCall
				ev.HardGateBlocked = true
				ev.HardGateReason = pe.Diagnostic
				ev.ExecutionValidity = ExecutionInvalid
				ev.StatisticalEligibility = StatExcludedExecutionInvalid
				ev.Detail = "provider rejected malformed tool call"
				return ev
			}
			switch pe.Class {
			case protocol.ClassCancelled:
				ev.ExecutionValidity = ExecutionCancelled
			case protocol.ClassAvailability, protocol.ClassCapacity:
				ev.ExecutionValidity = ExecutionInfraError
			default:
				ev.ExecutionValidity = ExecutionInvalid
			}
		} else if errors.Is(callErr, context.Canceled) || errors.Is(callErr, context.DeadlineExceeded) {
			ev.ExecutionValidity = ExecutionCancelled
		} else {
			ev.ExecutionValidity = ExecutionInfraError
		}
		ev.StatisticalEligibility = StatExcludedExecutionInvalid
		ev.Detail = "provider call failed; usage remains unconfirmed/UNKNOWN"
		return ev
	}

	// Validate structured tool calls on the canonical ProviderResponse (hard gate).
	if len(resp.Message.ToolCalls) > 0 {
		if badReason := validateCanonicalToolCalls(resp.Message.ToolCalls); badReason != "" {
			ev.ToolExecutionValidity = ToolExecutionMalformedCall
			ev.HardGateBlocked = true
			ev.HardGateReason = badReason
			ev.ExecutionValidity = ExecutionInvalid
		} else {
			ev.ToolExecutionValidity = ToolExecutionValid
		}
	}

	// Check intra-stream identity conflicts and model drift against pinned ExpectedModelID.
	if resp.Meta != nil && resp.Meta.IdentityConflictDiagnostic() != "" {
		ev.IdentityValidity = IdentityConflictingResponse
		ev.HardGateBlocked = true
		ev.HardGateReason = resp.Meta.IdentityConflictDiagnostic()
		ev.ExecutionValidity = ExecutionInvalid
		ev.StatisticalEligibility = StatExcludedIdentityInvalid
		ev.Detail = "response meta reported intra-stream identity conflict"
		return ev
	}
	if ev.ObservedResponseModel != "" && ev.ObservedResponseModel != expectedModel {
		ev.IdentityValidity = IdentityModelMismatch
		ev.HardGateBlocked = true
		ev.HardGateReason = "model_drift"
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = StatExcludedIdentityInvalid
		ev.Detail = fmt.Sprintf("observed model %q drifted from expected %q", ev.ObservedResponseModel, expectedModel)
		return ev
	}
	if ev.ObservedResponseIDSHA256 != "" && !isValidSHA256Hex(ev.ObservedResponseIDSHA256) {
		ev.IdentityValidity = IdentityConflictingResponse
		ev.HardGateBlocked = true
		ev.HardGateReason = "invalid_response_id_digest"
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = StatExcludedIdentityInvalid
		ev.Detail = "response meta responseIdSha256 is not a valid 64-hex SHA-256 digest"
		return ev
	}

	// If HTTPStatus was observed via correlation transport, require HTTP 200 for confirmed usage.
	if ev.HTTPStatus == 0 {
		// Direct canonical protocol.Provider calls without HTTP transport have already been
		// validated by Core's adapter (non-2xx returns *protocol.ProviderError).
		ev.HTTPStatus = http.StatusOK
	}
	if ev.HTTPStatus != http.StatusOK {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = fmt.Sprintf("unexpected non-200 HTTP status %d on response", ev.HTTPStatus)
		return ev
	}

	// Evaluate canonical Usage counters directly from Core protocol.Usage.
	inUsage := resp.Usage.InputUsage
	if inUsage == nil {
		ev.UsageQuality = UsageAbsentUnconfirmed
		ev.CacheFieldsUnknown = true
		ev.ReasoningFieldsUnknown = true
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "canonical response omitted InputUsage; execution remains valid while usage is unconfirmed"
		return ev
	}

	// Populate optional counter presence accurately without ever auto-zeroing UNKNOWN values.
	if inUsage.Read.Known == 1 && inUsage.Read.Invalid == 0 {
		v := inUsage.Read.Tokens
		ev.CacheReadTokens = &v
	}
	if inUsage.WriteNotApplicable == 0 && inUsage.Write.Known == 1 && inUsage.Write.Invalid == 0 {
		v := inUsage.Write.Tokens
		ev.CacheWriteTokens = &v
	}
	if inUsage.Ordinary.Known == 1 && inUsage.Ordinary.Invalid == 0 && inUsage.Ordinary.Derived == 0 {
		v := inUsage.Ordinary.Tokens
		ev.CacheMissTokens = &v
	}
	if ev.CacheReadTokens == nil && ev.CacheWriteTokens == nil {
		ev.CacheFieldsUnknown = true
	}
	if resp.Usage.OutputUsage != nil && resp.Usage.OutputUsage.Reasoning.Known == 1 && resp.Usage.OutputUsage.Reasoning.Invalid == 0 {
		v := resp.Usage.OutputUsage.Reasoning.Tokens
		ev.ReasoningTokens = &v
	} else {
		ev.ReasoningFieldsUnknown = true
	}

	// Check Core protocol invariants: stream completion, complete inputs/outputs, cache/reasoning validity.
	if resp.Meta == nil || !ev.StreamComplete {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = fmt.Sprintf("stream did not reach clean terminal EOF (termination=%q drainStatus=%q); execution valid, usage unconfirmed", ev.Termination, ev.DrainStatus)
		return ev
	}
	if inUsage.CompleteInputs != 1 || inUsage.CompleteOutputs != 1 {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "incomplete prompt or completion token counters; usage unconfirmed"
		return ev
	}
	if inUsage.Read.Invalid != 0 || inUsage.Ordinary.Invalid != 0 || inUsage.Write.Invalid != 0 {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "invalid or conflicting cache token counters reported by Core adapter"
		return ev
	}
	if resp.Usage.OutputUsage != nil && resp.Usage.OutputUsage.Reasoning.Invalid != 0 {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "invalid reasoning token counter reported by Core adapter"
		return ev
	}
	if resp.Usage.PromptTokens < 0 || resp.Usage.CompletionTokens < 0 {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "negative prompt or completion tokens"
		return ev
	}
	// Core's canonical protocol.Usage always normalizes PromptTokens inclusively
	// (OpenAI prompt_tokens already includes cached_tokens; Anthropic PromptTokens
	// is normalized to Ordinary + Read + Write in provider/internal/wireusage).
	// Record CacheInclusiveInPrompt = true so downstream ledgers never double-count cache.
	ev.CacheInclusiveInPrompt = true
	if inUsage.WriteNotApplicable == 1 && ev.CacheWriteTokens != nil {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "OpenAI-compatible inclusive response cannot carry cacheWriteTokens"
		return ev
	}

	prompt := resp.Usage.PromptTokens
	comp := resp.Usage.CompletionTokens
	baseSum, err := sumStageATokens(prompt, comp)
	if err != nil {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "prompt + completion int64 overflow"
		return ev
	}
	ev.PromptTokens = &prompt
	ev.CompletionTokens = &comp

	// Validate optional cache/reasoning counters against prompt/completion bounds
	// (preventing cache read + cache write from exceeding inclusive PromptTokens).
	var cacheTotal int64
	if ev.CacheReadTokens != nil {
		if *ev.CacheReadTokens < 0 || *ev.CacheReadTokens > prompt {
			ev.UsageQuality = UsageAnomalousUnconfirmed
			ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
			ev.Detail = "cacheReadTokens exceeds promptTokens"
			return ev
		}
		cacheTotal += *ev.CacheReadTokens
	}
	if ev.CacheWriteTokens != nil {
		if *ev.CacheWriteTokens < 0 || *ev.CacheWriteTokens > prompt-cacheTotal {
			ev.UsageQuality = UsageAnomalousUnconfirmed
			ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
			ev.Detail = "cacheReadTokens + cacheWriteTokens exceeds promptTokens"
			return ev
		}
	}
	if ev.ReasoningTokens != nil && (*ev.ReasoningTokens < 0 || *ev.ReasoningTokens > comp) {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "reasoningTokens exceeds completionTokens"
		return ev
	}

	// Path 1: Normal exact total (Core InvalidTotals == 0).
	if inUsage.InvalidTotals == 0 {
		if inUsage.RawWireTotal.Invalid != 0 {
			ev.UsageQuality = UsageAnomalousUnconfirmed
			ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
			ev.Detail = "malformed raw wire total_tokens"
			return ev
		}
		if inUsage.RawWireTotal.Known == 1 {
			if inUsage.RawWireTotal.Tokens != *baseSum {
				ev.UsageQuality = UsageAnomalousUnconfirmed
				ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
				ev.Detail = "raw wire total_tokens mismatches prompt+completion"
				return ev
			}
			rt := inUsage.RawWireTotal.Tokens
			ev.RawWireTotalTokens = &rt
			ev.WireTotalDerived = false
		} else {
			// Anthropic Messages and OpenAI responses omitting wire total_tokens derive exact
			// additive TotalTokens = prompt + completion while keeping RawWireTotalTokens nil
			// so downstream ledgers never fabricate raw wire total provenance.
			ev.RawWireTotalTokens = nil
			ev.WireTotalDerived = true
		}
		if resp.Usage.TotalTokens != *baseSum {
			ev.UsageQuality = UsageAnomalousUnconfirmed
			ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
			ev.Detail = "normalized totalTokens mismatches prompt+completion"
			return ev
		}
		tot := *baseSum
		ev.TotalTokens = &tot
		ev.ExtraTokens = 0
		ev.PositiveTotalDiscrepancy = false
		ev.UsageQuality = UsageExactConfirmed
		ev.UsageConfirmed = true
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "canonical provider usage confirmed (exact total)"
		return ev
	}

	// Path 2: Bounded Positive Total Discrepancy Compatibility (Core InvalidTotals == 1).
	// Strictly requires ALL conditions directly from Core's canonical RawWireTotal & ResponseMeta:
	//   - NegativeTotalDiscrepancyCount == 0 && MalformedTotalCount == 0
	//   - PositiveTotalDiscrepancyCount == 1
	//   - RawWireTotal.Known == 1 && RawWireTotal.Invalid == 0
	//   - RawWireTotal.Tokens > prompt + completion
	//   - Explicit observed ResponseMeta.Model == expectedModel (prevents silent model drift)
	if inUsage.InvalidTotals != 1 ||
		inUsage.NegativeTotalDiscrepancyCount != 0 ||
		inUsage.MalformedTotalCount != 0 ||
		inUsage.PositiveTotalDiscrepancyCount != 1 ||
		inUsage.RawWireTotal.Known != 1 ||
		inUsage.RawWireTotal.Invalid != 0 {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "unconfirmed usage anomaly (negative/malformed total or invalid split); execution remains valid while accounting locks fail-closed"
		return ev
	}
	if ev.ObservedResponseModel == "" || ev.ObservedResponseModel != expectedModel {
		ev.IdentityValidity = IdentityModelUnattested
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "positive total discrepancy requires explicit observed ResponseMeta.Model matching expectedModelId"
		return ev
	}
	wireTotal := inUsage.RawWireTotal.Tokens
	if wireTotal <= *baseSum {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "positive discrepancy requires raw wire total_tokens strictly greater than prompt+completion"
		return ev
	}
	extra := wireTotal - *baseSum
	if extra <= 0 || extra != inUsage.PositiveTotalDiscrepancyTokens || resp.Usage.TotalTokens != wireTotal {
		ev.UsageQuality = UsageAnomalousUnconfirmed
		ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
		ev.Detail = "positive total discrepancy counter mismatch against Core PositiveTotalDiscrepancyTokens"
		return ev
	}
	wt := wireTotal
	ev.RawWireTotalTokens = &wt
	ev.TotalTokens = &wt
	ev.ExtraTokens = extra
	ev.PositiveTotalDiscrepancy = true
	ev.DiscrepancyCode = protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed
	ev.UsageQuality = UsagePositiveDiscrepancyConfirmed
	ev.UsageConfirmed = true
	ev.StatisticalEligibility = ev.computeStatisticalEligibility(reqCtx.OutcomeRecorded)
	ev.Detail = "canonical provider usage confirmed with explicit positive total discrepancy (extraTokens preserved separately)"
	return ev
}

func (e CanonicalProviderEvaluation) computeStatisticalEligibility(outcomeRecorded bool) StatisticalEligibility {
	if e.HardGateBlocked || e.ExecutionValidity != ExecutionValid || e.ToolExecutionValidity == ToolExecutionMalformedCall || e.ToolExecutionValidity == ToolExecutionPermissionDenied {
		return StatExcludedExecutionInvalid
	}
	if e.IdentityValidity != IdentityValid {
		return StatExcludedIdentityInvalid
	}
	if !e.UsageConfirmed {
		return StatExcludedUsageUnconfirmed
	}
	if !outcomeRecorded {
		return StatExcludedOutcomeMissing
	}
	if e.PositiveTotalDiscrepancy || e.CacheFieldsUnknown || e.ReasoningFieldsUnknown {
		return StatEligibleWithDisclosure
	}
	return StatEligible
}

// EvaluateTaskStatisticalEligibility combines per-request canonical evaluation with
// task-level outcome presence so missing outcomes are NEVER silently dropped.
func EvaluateTaskStatisticalEligibility(eval CanonicalProviderEvaluation, outcomeKnown bool) StatisticalEligibility {
	return eval.computeStatisticalEligibility(outcomeKnown)
}

// ToStageAWireUsageEvidence converts a confirmed CanonicalProviderEvaluation into
// the persisted StageAWireUsageEvidence ledger structure without any body re-parsing.
func (e CanonicalProviderEvaluation) ToStageAWireUsageEvidence() *StageAWireUsageEvidence {
	if !e.UsageConfirmed || e.PromptTokens == nil || e.CompletionTokens == nil || (e.RawWireTotalTokens == nil && !e.WireTotalDerived) {
		return nil
	}
	ev := &StageAWireUsageEvidence{
		RequestID:                e.RequestID,
		RouteID:                  e.RouteID,
		ExpectedModelID:          e.ExpectedModelID,
		ObservedResponseModel:    e.ObservedResponseModel,
		ObservedResponseIDSHA256: e.ObservedResponseIDSHA256,
		HTTPStatus:               e.HTTPStatus,
		StreamMode:               e.StreamMode,
		StreamComplete:           e.StreamComplete,
		WirePromptTokens:         cloneInt64Ptr(e.PromptTokens),
		WireCompletionTokens:     cloneInt64Ptr(e.CompletionTokens),
		WireTotalTokens:          cloneInt64Ptr(e.RawWireTotalTokens),
		WireTotalDerived:         e.WireTotalDerived,
		WireCacheReadTokens:      cloneInt64Ptr(e.CacheReadTokens),
		WireCacheWriteTokens:     cloneInt64Ptr(e.CacheWriteTokens),
		WireCacheMissTokens:      cloneInt64Ptr(e.CacheMissTokens),
		WireReasoningTokens:      cloneInt64Ptr(e.ReasoningTokens),
		PositiveTotalDiscrepancy: e.PositiveTotalDiscrepancy,
		ExtraTokens:              e.ExtraTokens,
		DiscrepancyCode:          e.DiscrepancyCode,
	}
	return ev
}

// ToStageASettlement maps the canonical evaluation onto StageARequestSettlement for
// durable SQLite ledger persistence, preserving all 6 validity/quality dimensions and
// hard-gate blocks so downstream audits never lose separation of execution, identity,
// usage, billing, and statistical eligibility.
func (e CanonicalProviderEvaluation) ToStageASettlement(wallDurationMS int64) StageARequestSettlement {
	st := StageARequestSettlement{
		RequestID:              e.RequestID,
		Status:                 StageARequestSucceeded,
		CacheInclusiveInPrompt: e.CacheInclusiveInPrompt,
		FinishReason:           e.FinishReason,
		WallDurationMS:         wallDurationMS,
		ExecutionValidity:      e.ExecutionValidity,
		ToolExecutionValidity:  e.ToolExecutionValidity,
		IdentityValidity:       e.IdentityValidity,
		UsageQuality:           e.UsageQuality,
		BillingQuality:         e.BillingQuality,
		StatisticalEligibility: e.StatisticalEligibility,
		HardGateBlocked:        e.HardGateBlocked,
		HardGateReason:         e.HardGateReason,
	}
	if e.HardGateBlocked || e.ExecutionValidity == ExecutionInfraError || e.ExecutionValidity == ExecutionCancelled ||
		(e.ExecutionValidity == ExecutionInvalid && !e.UsageConfirmed && e.ProviderErrorClass != "") {
		st.Status = StageARequestFailed
		st.FailureClass = e.StageAFailureClass
		return st
	}
	if e.UsageConfirmed && !e.HardGateBlocked {
		st.PromptTokens = cloneInt64Ptr(e.PromptTokens)
		st.CompletionTokens = cloneInt64Ptr(e.CompletionTokens)
		st.CacheReadTokens = cloneInt64Ptr(e.CacheReadTokens)
		st.CacheWriteTokens = cloneInt64Ptr(e.CacheWriteTokens)
		st.ReasoningTokens = cloneInt64Ptr(e.ReasoningTokens)
		st.ExtraTokens = e.ExtraTokens
		st.PositiveTotalDiscrepancy = e.PositiveTotalDiscrepancy
		st.WireUsageEvidence = e.ToStageAWireUsageEvidence()
		st.UpstreamResponseModel = e.ObservedResponseModel
		st.UsageConfirmed = true
	}
	return st
}

func isCanonicalStreamComplete(termination, drainStatus string) bool {
	switch termination {
	case protocol.TerminationNonStreaming:
		return drainStatus == protocol.DrainStatusNotApplicable || drainStatus == ""
	case protocol.TerminationDoneSentinel, protocol.TerminationFinishReasonEOF, protocol.TerminationMessageStop:
		return drainStatus == protocol.DrainStatusEOFClean
	default:
		return false
	}
}

func validateCanonicalToolCalls(calls []protocol.ToolCall) string {
	seenIDs := make(map[string]struct{}, len(calls))
	for _, call := range calls {
		id := strings.TrimSpace(call.ID)
		if id == "" {
			return "MALFORMED_TOOL_CALL_MISSING_ID"
		}
		if _, dup := seenIDs[id]; dup {
			return "MALFORMED_TOOL_CALL_DUPLICATE_ID"
		}
		seenIDs[id] = struct{}{}
		if strings.TrimSpace(call.Name) == "" {
			return protocol.DiagnosticMalformedToolCallMissingName
		}
		trimmed := bytes.TrimSpace(call.Arguments)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return "MALFORMED_TOOL_CALL_ARGUMENTS"
		}
		var obj map[string]any
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return "MALFORMED_TOOL_CALL_ARGUMENTS"
		}
	}
	return ""
}
