package eca

import (
	"net/http"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestStageA_RoundTripCorrelationAndCanonicalEvaluation(t *testing.T) {
	corr := newStageARoundTripCorrelation("req-A", "route-1", StageAModelDeepSeekV41Flash)

	// Wrong request ID, route ID, or expected model ID MUST be rejected before forwarding.
	if err := corr.beginRoundTrip("req-B", "route-1", StageAModelDeepSeekV41Flash); err == nil {
		t.Fatalf("expected mismatch error for wrong requestID")
	}
	corr2 := newStageARoundTripCorrelation("req-A", "route-1", StageAModelDeepSeekV41Flash)
	if err := corr2.beginRoundTrip("req-A", "route-2", StageAModelDeepSeekV41Flash); err == nil {
		t.Fatalf("expected mismatch error for wrong routeID")
	}
	corr3 := newStageARoundTripCorrelation("req-A", "route-1", StageAModelDeepSeekV41Flash)
	if err := corr3.beginRoundTrip("req-A", "route-1", "deepseek-v4.1-flash-economy"); err == nil {
		t.Fatalf("expected mismatch error for wrong modelID")
	}

	// Single valid round-trip succeeds; duplicate round-trip on the same tracker MUST fail.
	corr4 := newStageARoundTripCorrelation("req-A", "route-1", StageAModelDeepSeekV41Flash)
	if err := corr4.beginRoundTrip("req-A", "route-1", StageAModelDeepSeekV41Flash); err != nil {
		t.Fatalf("first valid beginRoundTrip failed: %v", err)
	}
	if err := corr4.beginRoundTrip("req-A", "route-1", StageAModelDeepSeekV41Flash); err == nil {
		t.Fatalf("expected duplicate beginRoundTrip to fail")
	}
	corr4.recordHTTPStatus(http.StatusOK)
	rt, status := corr4.snapshot()
	if rt != 1 || status != http.StatusOK {
		t.Fatalf("unexpected correlation snapshot: rt=%d status=%d", rt, status)
	}

	// Canonical Core response with positive total discrepancy (80+1 -> 140) confirms cleanly
	// when bound to matching request/route/model and clean SSE EOF.
	respSSE := protocol.ProviderResponse{
		Message:      protocol.Message{Role: "assistant", Content: "x"},
		FinishReason: "length",
		Usage: protocol.Usage{
			PromptTokens:     80,
			CompletionTokens: 1,
			TotalTokens:      140,
			InputUsage: &protocol.InputUsage{
				CompleteInputs:                 1,
				CompleteOutputs:                1,
				WriteNotApplicable:             1,
				InvalidTotals:                  1,
				RawWireTotal:                   protocol.TokenBucket{Tokens: 140, Known: 1},
				PositiveTotalDiscrepancyCount:  1,
				PositiveTotalDiscrepancyTokens: 59,
			},
			OutputUsage: &protocol.OutputUsage{
				Reasoning: protocol.TokenBucket{Tokens: 1, Known: 1},
			},
		},
		Meta: &protocol.ResponseMeta{
			Model:            StageAModelDeepSeekV41Flash,
			ResponseIDSHA256: ComputeStageASHA256Digest([]byte("r1")),
			RawFinishReason:  "length",
			Termination:      protocol.TerminationDoneSentinel,
			DrainStatus:      protocol.DrainStatusEOFClean,
			Diagnostics:      []string{protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed},
		},
	}

	if ev := EvaluateCanonicalProviderResponse(CanonicalProviderRequestContext{
		RequestID: "req-A", RouteID: "route-1", ExpectedModelID: "deepseek-v4.1-flash-sg",
		HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true,
	}, respSSE, nil); ev.UsageConfirmed || ev.IdentityValidity != IdentityModelMismatch {
		t.Fatalf("cross-model evaluation must fail identity check, got %+v", ev)
	}

	evOK := EvaluateCanonicalProviderResponse(CanonicalProviderRequestContext{
		RequestID: "req-A", RouteID: "route-1", ExpectedModelID: StageAModelDeepSeekV41Flash,
		HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true,
	}, respSSE, nil)
	if !evOK.UsageConfirmed || !evOK.PositiveTotalDiscrepancy || evOK.ExtraTokens != 59 ||
		evOK.ReasoningTokens == nil || *evOK.ReasoningTokens != 1 || evOK.UsageQuality != UsagePositiveDiscrepancyConfirmed {
		t.Fatalf("expected exact canonical SSE evaluation to confirm with extra=59, got %+v", evOK)
	}

	// Non-streaming JSON canonical response with positive discrepancy also confirms cleanly.
	respJSON := respSSE
	respJSON.Meta = &protocol.ResponseMeta{
		Model:            StageAModelDeepSeekV41Flash,
		ResponseIDSHA256: ComputeStageASHA256Digest([]byte("j1")),
		RawFinishReason:  "stop",
		Termination:      protocol.TerminationNonStreaming,
		DrainStatus:      protocol.DrainStatusNotApplicable,
		Diagnostics:      []string{protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed},
	}
	evJSON := EvaluateCanonicalProviderResponse(CanonicalProviderRequestContext{
		RequestID: "req-JSON", RouteID: "route-1", ExpectedModelID: StageAModelDeepSeekV41Flash,
		HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true,
	}, respJSON, nil)
	if !evJSON.UsageConfirmed || evJSON.StreamMode || !evJSON.StreamComplete || evJSON.ExtraTokens != 59 {
		t.Fatalf("expected non-stream JSON positive discrepancy to confirm, got %+v", evJSON)
	}
}

func TestStageA_CanonicalDrainTimeoutOrCapFailsClosedForUsageWhileKeepingExecutionValid(t *testing.T) {
	baseResp := protocol.ProviderResponse{
		Message:      protocol.Message{Role: "assistant", Content: "x"},
		FinishReason: "length",
		Usage: protocol.Usage{
			PromptTokens:     80,
			CompletionTokens: 1,
			TotalTokens:      140,
			InputUsage: &protocol.InputUsage{
				CompleteInputs:                 1,
				CompleteOutputs:                1,
				WriteNotApplicable:             1,
				InvalidTotals:                  1,
				RawWireTotal:                   protocol.TokenBucket{Tokens: 140, Known: 1},
				PositiveTotalDiscrepancyCount:  1,
				PositiveTotalDiscrepancyTokens: 59,
			},
			OutputUsage: &protocol.OutputUsage{
				Reasoning: protocol.TokenBucket{Tokens: 1, Known: 1},
			},
		},
	}

	cases := []struct {
		name        string
		termination string
		drain       string
		diag        string
	}{
		{
			name:        "post_terminal_drain_timeout",
			termination: protocol.TerminationDoneSentinel,
			drain:       protocol.DrainStatusTimeoutClosed,
			diag:        protocol.DiagnosticPostTerminalDrainTimeout,
		},
		{
			name:        "post_terminal_drain_cap_exceeded",
			termination: protocol.TerminationDoneSentinel,
			drain:       protocol.DrainStatusCapExceeded,
			diag:        protocol.DiagnosticPostTerminalDrainCapExceeded,
		},
		{
			name:        "post_finish_grace_capped",
			termination: protocol.TerminationFinishReasonGraceCapped,
			drain:       protocol.DrainStatusTimeoutClosed,
			diag:        protocol.DiagnosticPostFinishGraceTimeout,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := baseResp
			resp.Meta = &protocol.ResponseMeta{
				Model:            StageAModelDeepSeekV41Flash,
				ResponseIDSHA256: ComputeStageASHA256Digest([]byte(tc.name)),
				RawFinishReason:  "length",
				Termination:      tc.termination,
				DrainStatus:      tc.drain,
				Diagnostics:      []string{tc.diag},
			}
			ev := EvaluateCanonicalProviderResponse(CanonicalProviderRequestContext{
				RequestID: "req-drain", RouteID: "route-1", ExpectedModelID: StageAModelDeepSeekV41Flash,
				HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true,
			}, resp, nil)
			if ev.ExecutionValidity != ExecutionValid {
				t.Fatalf("expected ExecutionValidity=VALID when Core returned a response, got %s", ev.ExecutionValidity)
			}
			if ev.UsageConfirmed || ev.StreamComplete || ev.UsageQuality != UsageAnomalousUnconfirmed {
				t.Fatalf("unclean drain (%s/%s) MUST fail closed for usage confirmation, got %+v", tc.termination, tc.drain, ev)
			}
		})
	}
}
