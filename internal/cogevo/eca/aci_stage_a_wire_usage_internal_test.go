package eca

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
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

// TestStageA_ArmProviderFactoryMismatchBlockedBeforeForwarding proves SOL-P1-2:
// stageAProvider.bindWithArm binds the independently supplied launcher PreRegisteredArmAssignment,
// and when reservation arm A disagrees with launcher arm B, Complete blocks BEFORE forwarding
// (0 upstream HTTP requests) and settles HardGateBlocked + IdentityArmMismatch.
func TestStageA_ArmProviderFactoryMismatchBlockedBeforeForwarding(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Minute)

	var upstreamHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		http.Error(w, "must never be called on arm mismatch", http.StatusInternalServerError)
	}))
	defer srv.Close()

	resolved := config.ResolvedModel{
		Ref:     "offline/arm-mismatch",
		ModelID: StageAModelDeepSeekV41Flash,
		Package: config.PackageOpenAICompatible,
		BaseURL: srv.URL + "/v1",
	}
	routeID := StageARouteID(resolved)
	manifest := BuildPhase3CorpusSpec()
	preregReq := StageAPreregistrationRequest{
		JobID:                  "job-arm-mismatch-before-forward",
		CoreCandidateSHA:       "fe213c2e90d2399953eebb73269adbb543fc52f8",
		PrecedentLibrarySHA256: ComputeStageASHA256Digest([]byte("frozen-stage-a-precedent-library-v1")),
		ModelID:                StageAModelDeepSeekV41Flash,
		RouteID:                routeID,
		ThinkingMode:           "default_unweakened",
		InitialTemplates: StageATemplateBinding{
			Revision:              1,
			PromptTemplateID:      "aci-locator-v1",
			PromptTemplateSHA256:  ComputeStageASHA256Digest([]byte("locator-prompt-template-v1")),
			PlaceboTemplateID:     "aci-placebo-v1",
			PlaceboTemplateSHA256: ComputeStageASHA256Digest([]byte("placebo-template-v1")),
			TokenizerSHA256:       ComputeStageASHA256Digest([]byte("deepseek-v4.1-flash-bpe-tokenizer-v1")),
		},
		Now: now,
	}
	store, spec, err := PreregisterStageAOptionA(ctx, filepath.Join(t.TempDir(), "arm_mismatch.db"), &manifest, FrozenPhase3CorpusManifestSHA256, preregReq)
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	defer func() { _ = store.Close() }()

	tasks := make([]string, 0, len(spec.Tasks))
	for _, pt := range spec.Tasks {
		tasks = append(tasks, pt.TaskID)
	}
	auth := &StageAOwnerAuthorization{
		AuthorizationID:         "owner-auth-arm-mismatch",
		AuthorizedBy:            "Owner",
		AuthorizedAtUTC:         now.UTC().Format(time.RFC3339),
		ExpiresAtUTC:            now.UTC().Add(24 * time.Hour).Format(time.RFC3339),
		Option:                  StageAOptionA,
		CoreCandidateSHA:        spec.CoreCandidateSHA,
		CorpusManifestSHA256:    FrozenPhase3CorpusManifestSHA256,
		PreregistrationSHA256:   spec.PreregistrationSHA256,
		ModelID:                 spec.ModelID,
		RouteID:                 spec.RouteID,
		ReuseExistingSub2APIKey: true,
		AllowedTasks:            tasks,
		NoCumulativeSpendCap:    true,
		SourceEvidenceRef:       "test-fixture://arm-mismatch-offline",
	}
	hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun: %v", err)
	}
	if _, err := store.claimStageADispatch(ctx, auth, hs.AttemptID, resolved, true); err != nil {
		t.Fatalf("claimStageADispatch: %v", err)
	}

	// Reservation expects ArmACIExplore; launcher supplies ArmTriggerMatchedPlacebo via ArmProviderFactory.
	meter := &stageAProvider{
		store:       store,
		attemptID:   hs.AttemptID,
		pairID:      spec.Tasks[0].PairID,
		expectedArm: string(ArmACIExplore),
		model:       resolved,
		auth:        auth,
	}
	prov, err := meter.bindWithArm(resolved, PreRegisteredArmAssignment{
		PairID:      spec.Tasks[0].PairID,
		TaskID:      spec.Tasks[0].TaskID,
		AssignedArm: ArmTriggerMatchedPlacebo,
	})
	if err != nil {
		t.Fatalf("bindWithArm: %v", err)
	}
	_, callErr := prov.Complete(ctx, protocol.ProviderRequest{
		Messages:  []protocol.Message{{Role: "user", Content: "ping"}},
		MaxTokens: 1,
	})
	if !errors.Is(callErr, ErrStageAArmMutationForbidden) {
		t.Fatalf("expected ErrStageAArmMutationForbidden on arm mismatch, got %v", callErr)
	}
	if hits := upstreamHits.Load(); hits != 0 {
		t.Fatalf("arm mismatch MUST block BEFORE forwarding upstream, got %d HTTP hits", hits)
	}
	reqs, err := store.ListRequests(ctx)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("ListRequests: len=%d err=%v", len(reqs), err)
	}
	if !reqs[0].HardGateBlocked ||
		reqs[0].IdentityValidity != IdentityArmMismatch ||
		reqs[0].StatisticalEligibility != StatExcludedIdentityInvalid ||
		reqs[0].Status != StageARequestFailed {
		t.Fatalf("expected settled hard-gated ARM_MISMATCH with Status=failed, got %+v", reqs[0])
	}

	// Repeat with matching arm (ArmACIExplore) but EMPTY launcher PairID against non-empty reserved PairID:
	// missing pair attestation MUST also block BEFORE forwarding (0 upstream HTTP hits)!
	meterEmptyPair := &stageAProvider{
		store:       store,
		attemptID:   hs.AttemptID,
		pairID:      spec.Tasks[0].PairID,
		expectedArm: string(ArmACIExplore),
		model:       resolved,
		auth:        auth,
	}
	provEmptyPair, err := meterEmptyPair.bindWithArm(resolved, PreRegisteredArmAssignment{
		PairID:      "", // missing launcher pair attestation
		TaskID:      spec.Tasks[0].TaskID,
		AssignedArm: ArmACIExplore,
	})
	if err != nil {
		t.Fatalf("bindWithArm(empty pair): %v", err)
	}
	_, emptyPairErr := provEmptyPair.Complete(ctx, protocol.ProviderRequest{
		Messages:  []protocol.Message{{Role: "user", Content: "ping"}},
		MaxTokens: 1,
	})
	if !errors.Is(emptyPairErr, ErrStageAArmMutationForbidden) {
		t.Fatalf("expected ErrStageAArmMutationForbidden on empty launcher PairID, got %v", emptyPairErr)
	}
	if hits := upstreamHits.Load(); hits != 0 {
		t.Fatalf("missing launcher PairID MUST block BEFORE forwarding upstream, got %d HTTP hits", hits)
	}
	reqs2, err := store.ListRequests(ctx)
	if err != nil || len(reqs2) != 2 {
		t.Fatalf("ListRequests after empty pair check: len=%d err=%v", len(reqs2), err)
	}
	if !reqs2[1].HardGateBlocked ||
		reqs2[1].IdentityValidity != IdentityRequestCorrelationMismatch ||
		reqs2[1].StatisticalEligibility != StatExcludedIdentityInvalid ||
		reqs2[1].Status != StageARequestFailed {
		t.Fatalf("expected settled hard-gated pair_mismatch on empty launcher PairID, got %+v", reqs2[1])
	}
}
