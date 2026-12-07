package eca

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestACIAdaptiveShadowV1_20ScenariosDeterminismAnd3StrategyComparison(t *testing.T) {
	fixture := filepath.Join("testdata", "aci_phase1_shadow_trajectories.json")
	rep1, err := RunACIAdaptiveShadowV1(fixture)
	if err != nil {
		t.Fatalf("RunACIAdaptiveShadowV1 run 1: %v", err)
	}
	rep2, err := RunACIAdaptiveShadowV1(fixture)
	if err != nil {
		t.Fatalf("RunACIAdaptiveShadowV1 run 2: %v", err)
	}
	if rep1.ReportSHA256 == "" || rep1.ReportSHA256 != rep2.ReportSHA256 {
		t.Fatalf("Shadow Replay V1 must be byte-deterministic: %q vs %q", rep1.ReportSHA256, rep2.ReportSHA256)
	}

	// Verify all 20 required counterexample scenarios passed.
	if rep1.ScenarioMatrixTotal != 20 || rep1.ScenarioMatrixPassed != 20 {
		for _, row := range rep1.ScenarioMatrix20 {
			if !row.Passed {
				t.Errorf("scenario %s FAILED: expected=%s/%s actual=%s/%s state=%s class=%s note=%s",
					row.ScenarioID, row.ExpectedDecision, row.ExpectedReasonCode,
					row.ActualDecision, row.ActualReasonCode, row.ExecutionState, row.ExperienceClass, row.Note)
			}
		}
		t.Fatalf("expected 20/20 scenarios passed, got %d/%d", rep1.ScenarioMatrixPassed, rep1.ScenarioMatrixTotal)
	}

	// Verify strict 4-tag provenance accounting (zero Live Observed calls in offline stage).
	if rep1.ProvenanceCounts[ProvenanceLiveObserved] != 0 {
		t.Fatalf("offline stage MUST have 0 Live Observed items, got %d", rep1.ProvenanceCounts[ProvenanceLiveObserved])
	}
	if rep1.ProvenanceCounts[ProvenanceHistoricalObserved] != 8 || rep1.HistoricalStage1B.TotalSteps != 74 {
		t.Fatalf("expected 8 historical Stage 1B trajectories / 74 steps, got %d / %d",
			rep1.ProvenanceCounts[ProvenanceHistoricalObserved], rep1.HistoricalStage1B.TotalSteps)
	}
	if rep1.HistoricalStage1B.AggregateDecisionCounts[ACIKeepSilent] != 74 {
		t.Fatalf("all 74 historical Stage 1B steps must stay silent (0 false triggers), got %+v", rep1.HistoricalStage1B.AggregateDecisionCounts)
	}
	if rep1.ProvenanceCounts[ProvenanceSyntheticFixture] != 40 {
		t.Fatalf("expected 40 synthetic fixtures (20 Phase 1 corpus + 20 V1 counterexamples), got %d", rep1.ProvenanceCounts[ProvenanceSyntheticFixture])
	}

	// Verify mandatory B9 causal boundary flags.
	cb := rep1.CausalBoundary
	if cb.CounterfactualCausalClaimAllowed || cb.TaskSuccessImprovementClaimed || cb.NEVICalibrated ||
		cb.SuperiorityOverBaseAgentClaimed || cb.L4AutonomousLearningReliableClaimed ||
		cb.ProductionEquivalent || cb.ProductionExecutionEnabled ||
		cb.LiveProviderCallsExecuted != 0 || !cb.StageAR2RemainsHardLocked {
		t.Fatalf("B9 causal boundary violation: %+v", cb)
	}

	// Verify 3-strategy comparison metrics.
	if len(rep1.StrategyComparison) != 3 {
		t.Fatalf("expected 3 strategies in comparison, got %d", len(rep1.StrategyComparison))
	}
	uncond, autoPull, adaptive := rep1.StrategyComparison[0], rep1.StrategyComparison[1], rep1.StrategyComparison[2]
	if adaptive.SilenceAccuracy != 1.0 || adaptive.FalseInterventionRate != 0.0 || adaptive.RepeatInterventionRate != 0.0 {
		t.Fatalf("Adaptive V1 expected 100%% silence accuracy, 0%% false/repeat rate, got %+v", adaptive)
	}
	if adaptive.InterventionAccuracy != 1.0 || adaptive.MissedInterventionRate != 0.0 {
		t.Fatalf("Adaptive V1 expected 100%% offline intervention accuracy, got %+v", adaptive)
	}
	if uncond.FalseInterventionRate <= adaptive.FalseInterventionRate || uncond.ExtraContextTokensEstimate <= adaptive.ExtraContextTokensEstimate {
		t.Fatalf("expected Unconditional Prompting to incur strictly higher false intervention rate & token tax than Adaptive V1: uncond=%+v adaptive=%+v", uncond, adaptive)
	}
	if autoPull.MissedInterventionRate <= adaptive.MissedInterventionRate {
		t.Fatalf("expected Autonomous Pull to miss strictly more stalled interventions than Adaptive V1: autoPull=%+v adaptive=%+v", autoPull, adaptive)
	}

	// Optional sealed artifact export when explicitly requested during report generation.
	if outPath := os.Getenv("WRITE_ACI_ADAPTIVE_V1_REPORT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir report dir: %v", err)
		}
		pretty, err := json.MarshalIndent(rep1, "", "  ")
		if err != nil {
			t.Fatalf("marshal report: %v", err)
		}
		if err := os.WriteFile(outPath, append(pretty, '\n'), 0o644); err != nil {
			t.Fatalf("write report: %v", err)
		}
	}

	// If the sealed artifact already exists in repo docs, verify its ReportSHA256 matches live execution!
	sealedPath := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "experiments", "ACI-ADAPTIVE-V1", "shadow-replay-report.json")
	if rawSealed, err := os.ReadFile(sealedPath); err == nil {
		var sealed ACIAdaptiveShadowV1Report
		if err := json.Unmarshal(rawSealed, &sealed); err != nil {
			t.Fatalf("decode sealed report: %v", err)
		}
		if sealed.ReportSHA256 != rep1.ReportSHA256 {
			t.Fatalf("sealed shadow-replay-report.json SHA-256 drift: artifact=%s computed=%s", sealed.ReportSHA256, rep1.ReportSHA256)
		}
	}

	t.Logf("ACIAdaptiveShadowV1 ReportSHA256=%s scenarios=%d/%d histSteps=%d uncondFalse=%.4f autoMiss=%.4f adaptiveSil=%.4f adaptiveInt=%.4f adaptiveExtraTok=%d uncondExtraTok=%d",
		rep1.ReportSHA256, rep1.ScenarioMatrixPassed, rep1.ScenarioMatrixTotal,
		rep1.HistoricalStage1B.TotalSteps,
		uncond.FalseInterventionRate, autoPull.MissedInterventionRate,
		adaptive.SilenceAccuracy, adaptive.InterventionAccuracy,
		adaptive.ExtraContextTokensEstimate, uncond.ExtraContextTokensEstimate)
}

func TestACIAdaptiveV1_7ExperienceClassesNEVIExtendedAndContestedUnverified(t *testing.T) {
	// 1. Explicitly verify all 7 ExperienceClass categories.
	base := v1BaseCandidate("cls_base")
	if got := ClassifyACIExperienceClass(base, true, false); got != ExpClassVerifiedApplicable {
		t.Fatalf("expected verified_applicable, got %s", got)
	}
	if got := ClassifyACIExperienceClass(base, false, false); got != ExpClassVerifiedSimilarSymptom {
		t.Fatalf("expected verified_similar_symptom, got %s", got)
	}
	stale := v1BaseCandidate("cls_stale")
	stale.VersionStatus = VersionConfirmedStale
	if got := ClassifyACIExperienceClass(stale, true, false); got != ExpClassStale {
		t.Fatalf("expected stale, got %s", got)
	}
	conf := v1BaseCandidate("cls_conf")
	conf.L2Verdict.Logical = LogicConflicted
	if got := ClassifyACIExperienceClass(conf, true, false); got != ExpClassConflicted {
		t.Fatalf("expected conflicted, got %s", got)
	}
	wd := v1BaseCandidate("cls_wd")
	wd.L2Verdict.Logical = LogicWithdrawn
	if got := ClassifyACIExperienceClass(wd, true, false); got != ExpClassWithdrawn {
		t.Fatalf("expected withdrawn, got %s", got)
	}
	wh := v1BaseCandidate("cls_wh")
	wh.L2Verdict.Privacy = PrivacyWithheld
	if got := ClassifyACIExperienceClass(wh, true, false); got != ExpClassWithheld {
		t.Fatalf("expected withheld, got %s", got)
	}
	unk := v1BaseCandidate("cls_unk")
	unk.L2Verdict.Logical = LogicUnknown
	if got := ClassifyACIExperienceClass(unk, true, false); got != ExpClassUnknown {
		t.Fatalf("expected unknown, got %s", got)
	}

	// 2. Verify extended B6 NEVI fails closed when RequireExtendedCostTerms=true and fields are missing.
	neviMissing := v1ValidNEVI(false)
	neviMissing.RequireExtendedCostTerms = true
	resMiss := EvaluateACINEVI(neviMissing)
	if resMiss.Status != NEVIStatusUnknown || resMiss.RecommendationEligible || resMiss.CalibrationStatus != "uncalibrated" ||
		resMiss.ProductionInterventionAuthorized || len(resMiss.MissingInputs) != 3 || resMiss.InputEvidenceCompleteness >= 1.0 {
		t.Fatalf("extended NEVI missing terms must fail closed: %+v", resMiss)
	}

	// 3. Verify ContestedUnverified never directly suggests precedent; routes to read-only probe or INSUFFICIENT_EVIDENCE.
	ctrl, err := NewACIController(DefaultACIConfig(), nil)
	if err != nil {
		t.Fatalf("NewACIController: %v", err)
	}
	contested := v1BaseCandidate("cand_contested")
	contested.L2Verdict.ContestedUnverified = true
	contested.ProbeEstimate = ACIProbeCostValue{} // no probe -> must abstain
	dec := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, ProblemKey: "p_cont",
		EvidenceRevision: 1, EvidenceDigest: "e1", ObservedPublicCues: []string{"cfg_default_missing"},
		Candidate: contested,
	})
	if dec.Decision != ACIInsufficientEvidence || dec.ReasonCode != ReasonL2ContestedUnverified || dec.ExperienceClass != ExpClassConflicted {
		t.Fatalf("contested unverified candidate must abstain fail-closed: %+v", dec)
	}

	// 4. Verify invalid UncertaintyPenalty lowers InputEvidenceCompleteness < 1.0 (Carbon P3-04).
	neviBadPen := v1ValidNEVI(false)
	neviBadPen.UncertaintyPenalty = -0.5
	resBadPen := EvaluateACINEVI(neviBadPen)
	if resBadPen.Status != NEVIStatusUnknown || !slices.Contains(resBadPen.MissingInputs, "uncertaintyPenalty") ||
		resBadPen.InputEvidenceCompleteness >= 1.0 || math.Abs(resBadPen.InputEvidenceCompleteness-0.9) > 1e-9 {
		t.Fatalf("invalid uncertaintyPenalty must reduce InputEvidenceCompleteness to 0.9: %+v", resBadPen)
	}
}

// TestACIAdaptiveV1_RemediationCounterexamples closes SOL-P2-1, SOL-P2-2, SOL-P2-3, and SOL-P2-4:
//   - SOL-P2-1: A PrivacyWithheld item sharing a ClaimKey with a public precedent produces
//     bit-for-bit identical public decisions, CandidateComparisons, and ReportSHA256.
//   - SOL-P2-2: Grounded OriginCognitiveHint -> continued domain failure sets PostInterventionFailed
//     and FailedCandidateID; controller suppression is scoped to (ProblemKey, CandidateID,
//     CandidateVersion, EvidenceDigest) so problem B and new evidence are never cross-suppressed.
//   - SOL-P2-3: Grounded policy-denied tool calls preserve FailureObserved=false while setting
//     PermissionDeniedObserved=true and hitting ReasonPermissionFailureExcluded in ACIController;
//     grounded Schema.Counterexamples populates UnmitigatedCounterexample and suppresses candidate.
//   - SOL-P2-4: Validated schema with empty StrategySteps is downgraded to Locator-Only and NEVER
//     receives AuthorityRecommendRepairStrategy.
func TestACIAdaptiveV1_RemediationCounterexamples(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	// --- SOL-P2-4: Empty StrategySteps must NEVER grant AuthorityRecommendRepairStrategy ---
	t.Run("SOL_P2_4_empty_strategy_steps_downgraded_to_locator", func(t *testing.T) {
		ctrl, err := NewACIController(DefaultACIConfig(), nil)
		if err != nil {
			t.Fatalf("NewACIController: %v", err)
		}
		cand := makeValidACICandidate("empty_strat", "v1", "KeyError: 'account_id'")
		cand.AllowStrategyRecommendation = true
		cand.Schema.Repair.StrategySteps = nil // invalid L4 repair block
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex:                  1,
			EvidenceHypothesisConflict: true,
			ProblemKey:                 "prob:empty_strat",
			EvidenceRevision:           1,
			EvidenceDigest:             "ev_es_1",
			ObservedPublicCues:         []string{"utf8_bom_prefix"},
			Candidate:                  cand,
		})
		if dec.Decision != ACISuggestPrecedent || dec.AuthorityLevel != AuthorityPointHistoricalEvidence || dec.ExecuteRepairAllowed {
			t.Fatalf("empty StrategySteps must downgrade to POINT_HISTORICAL_EVIDENCE (never RECOMMEND_REPAIR_STRATEGY), got %s / %s / %v",
				dec.Decision, dec.AuthorityLevel, dec.ExecuteRepairAllowed)
		}
	})

	// --- SOL-P2-2 (Part A): Scoped post-intervention failure suppression across problems & new evidence ---
	t.Run("SOL_P2_2_scoped_post_intervention_suppression", func(t *testing.T) {
		ctrl, err := NewACIController(DefaultACIConfig(), nil)
		if err != nil {
			t.Fatalf("NewACIController: %v", err)
		}
		candX := v1BaseCandidate("cand_x")
		// Step 1-2: fail cand_x on prob:A at digest d_fail
		_ = ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "prob:A",
			EvidenceRevision: 1, EvidenceDigest: "d1", Candidate: candX,
		})
		d2 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "prob:A",
			PostInterventionFailed: true, FailedCandidateID: "cand_x", FailedCandidateVersion: "v1",
			EvidenceRevision: 2, EvidenceDigest: "d_fail", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: candX,
		})
		if d2.Decision != ACIKeepSilent || d2.ReasonCode != ReasonPostInterventionFailureSuppressed {
			t.Fatalf("expected immediate post-intervention suppression on (prob:A, d_fail), got %+v", d2)
		}
		// Step 3-4: switch to unrelated problem prob:B -> cand_x MUST NOT be suppressed!
		_ = ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 3, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "prob:B",
			EvidenceRevision: 3, EvidenceDigest: "d3", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: candX,
		})
		d4 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 4, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "prob:B",
			EvidenceRevision: 4, EvidenceDigest: "d4", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: candX,
		})
		if d4.Decision != ACISuggestPrecedent || d4.CandidateID != "cand_x" {
			t.Fatalf("cand_x failing on prob:A must NOT block cand_x on unrelated prob:B, got %+v", d4)
		}
		// Step 5-6: back on prob:A with NEW resolving evidence digest d_new -> cand_x MUST NOT be blocked by stale d_fail!
		_ = ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 5, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "prob:A",
			EvidenceRevision: 5, EvidenceDigest: "d5", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: candX,
		})
		d6 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 6, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "prob:A",
			EvidenceRevision: 6, EvidenceDigest: "d_new", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: candX,
		})
		if d6.Decision != ACISuggestPrecedent || d6.CandidateID != "cand_x" {
			t.Fatalf("cand_x failing at old digest d_fail must NOT block cand_x after new evidence d_new, got %+v", d6)
		}
	})

	// --- SOL-P2-2 (Part B) + SOL-P2-3 (Part A): Grounded OriginCognitiveHint & Denied tool calls ---
	t.Run("SOL_P2_2_and_P2_3_grounded_post_intervention_and_permission_denial", func(t *testing.T) {
		rec := &PublicSessionRecord{
			Session: &corpus.Session{
				ID:      "sess_grounded_signals",
				Harness: corpus.HarnessLC,
				Created: now.Add(-10 * time.Minute),
				Msgs: []protocol.Message{
					// Batch 1 (seq 0..1): domain failure on parser.py
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 parser.py","path":"parser.py"}`)}}},
					{Role: "tool", ToolCallID: "tc_1", Content: "KeyError: 'account_id'"},
					// Committed cognitive hint emitted between Batch 1 and Batch 2
					{Role: "user", Origin: OriginCognitiveHint, Content: `{"hintId":"h_1","candidateId":"cand_g1","candidateVersion":"v1"}`},
					// Batch 2 (seq 3..4): same domain failure continues after hint -> PostInterventionFailed=true!
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_2", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 parser.py","path":"parser.py"}`)}}},
					{Role: "tool", ToolCallID: "tc_2", Content: "KeyError: 'account_id'"},
					// Batch 3 (seq 5..6): policy-denied tool call -> PermissionDeniedObserved=true, FailureObserved=false
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_3", Name: "edit_file", Arguments: json.RawMessage(`{"path":"parser.py"}`)}}},
					{Role: "tool", ToolCallID: "tc_3", Content: "denied by policy"},
				},
				Seqs: []int64{0, 1, 2, 3, 4, 5, 6},
				Calls: map[string]corpus.CallOutcome{
					"tc_1": {Known: true, OK: false, At: now.Add(-5 * time.Minute)},
					"tc_2": {Known: true, OK: false, At: now.Add(-4 * time.Minute)},
					"tc_3": {Known: true, OK: false, Denied: true, At: now.Add(-3 * time.Minute)},
				},
			},
			HasJournal: true,
		}
		steps, err := ConvertPublicSessionToACISteps(rec, PublicEvidenceOptions{})
		if err != nil || len(steps) != 3 {
			t.Fatalf("ConvertPublicSessionToACISteps: len=%d err=%v", len(steps), err)
		}
		if steps[0].PostInterventionFailed || !steps[1].PostInterventionFailed || steps[1].FailedCandidateID != "cand_g1" || steps[1].FailedCandidateVersion != "v1" {
			t.Fatalf("expected grounded PostInterventionFailed on step 2 with cand_g1@v1, got s1=%+v s2=%+v", steps[0], steps[1])
		}
		if steps[2].FailureObserved || steps[2].FailureKind != ACIFailureNone || steps[2].FailureState != ObsFalse || !steps[2].PermissionDeniedObserved {
			t.Fatalf("expected grounded policy denial to preserve FailureObserved=false and set PermissionDeniedObserved=true, got %+v", steps[2])
		}

		ctrl, err := NewACIController(DefaultACIConfig(), nil)
		if err != nil {
			t.Fatalf("NewACIController: %v", err)
		}
		cand := v1BaseCandidate("cand_g1")
		_, _ = ctrl.EvaluateShadowCandidates(steps[0], []*ACICandidate{cand})
		d2, _ := ctrl.EvaluateShadowCandidates(steps[1], []*ACICandidate{cand})
		if d2.Decision != ACIKeepSilent || d2.ReasonCode != ReasonPostInterventionFailureSuppressed {
			t.Fatalf("grounded PostInterventionFailed must suppress proactive intervention, got %+v", d2)
		}
		d3, _ := ctrl.EvaluateShadowCandidates(steps[2], []*ACICandidate{cand})
		if d3.ExecutionState != ExecStateInfraOrPermissionFailure || d3.Decision != ACIKeepSilent ||
			d3.ReasonCode != ReasonPermissionFailureExcluded || ctrl.Monitor.PermissionFailures != 1 {
			t.Fatalf("grounded Denied tool call must hit ReasonPermissionFailureExcluded, got %+v (permFails=%d)", d3, ctrl.Monitor.PermissionFailures)
		}
	})

	// --- SOL-P2-1 + SOL-P2-3 (Part B): Grounded same-ClaimKey PrivacyWithheld non-interference & UnmitigatedCounterexample ---
	t.Run("SOL_P2_1_withheld_same_claim_key_noninterference_and_P2_3_counterexample", func(t *testing.T) {
		targetRec := &PublicSessionRecord{
			Session: &corpus.Session{
				ID:      "sess_target_p21",
				Harness: corpus.HarnessLC,
				Created: now,
				Msgs: []protocol.Message{
					{Role: "user", Content: "Fix KeyError account_id utf8_bom_prefix in csv loader"},
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "t1", Name: "read_file", Arguments: json.RawMessage(`{"path":"data.csv"}`)}}},
					{Role: "tool", ToolCallID: "t1", Content: "utf8_bom_prefix detected"},
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "t2", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest","path":"loader.py"}`)}}},
					{Role: "tool", ToolCallID: "t2", Content: "KeyError: 'account_id'"},
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "t3", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest","path":"loader.py"}`)}}},
					{Role: "tool", ToolCallID: "t3", Content: "KeyError: 'account_id'"},
				},
				Seqs: []int64{0, 1, 2, 3, 4, 5, 6},
				Calls: map[string]corpus.CallOutcome{
					"t1": {Known: true, OK: true, At: now.Add(time.Second)},
					"t2": {Known: true, OK: false, At: now.Add(2 * time.Second)},
					"t3": {Known: true, OK: false, At: now.Add(3 * time.Second)},
				},
			},
			HasJournal: true,
		}

		pubSrc := &corpus.Session{
			ID:      "src_pub_bom",
			Harness: corpus.HarnessLC,
			Created: now.Add(-1 * time.Hour),
			Msgs: []protocol.Message{
				{Role: "user", Content: "KeyError account_id utf8_bom_prefix loader.py"},
				{Role: "assistant", Content: "Fixed BOM handling for account_id"},
			},
			Seqs: []int64{0, 1},
		}
		probeArgs, err := ExtractStructuredProbeArgs("read_file", json.RawMessage(`{"path":"data.csv"}`), 1, []string{"src_pub_bom"})
		if err != nil {
			t.Fatalf("ExtractStructuredProbeArgs: %v", err)
		}
		nevi := v1ValidNEVI(false)
		probeEst := ACIProbeCostValue{
			UtilityUnit:        "equiv_k_tokens",
			ExpectedProbeValue: ACIInterval{Known: true, Low: 5.0, High: 8.0},
			ProbeCost:          ACIInterval{Known: true, Low: 0.5, High: 1.5},
		}

		makePubPrecedent := func(withCounterexample bool) GroundedPrecedent {
			sc := &DiagnosticRepairSchema{
				ID:                 "schema_pub_bom",
				State:              SchemaValidated,
				DefinitionVersion:  1,
				ProvenanceSessions: []string{"src_pub_bom"},
				LastObservedAt:     now.Add(-30 * time.Minute),
				ProblemPattern:     "csv_bom_header_key_error",
				ContextSummary:     "CSV reader fails on UTF-8 BOM prefix header key",
				HypothesisCause:    "UTF-8 BOM contaminates first column name",
				Preconditions: []knowledge.Assertion{
					{Kind: "file_exists", Target: "data.csv", Value: "present"},
				},
				Probe: DisambiguatingProbe{
					Tool:                "read_file",
					ProbeArgs:           probeArgs.Clone(),
					CommandTemplate:     RenderDisplayProbeTemplate(probeArgs),
					ExpectedCue:         "utf8_bom_prefix",
					ExpectedCueFeatures: []string{"utf8_bom_prefix"},
					ProbeObserved:       true,
					SideEffectFree:      true,
				},
				Repair: ParameterizedRepair{
					StrategySteps: []string{"Use utf-8-sig when reading CSV files"},
					RiskLevel:     "low",
				},
				Verification: VerificationObligation{
					Assertion: knowledge.Assertion{Kind: "symbol_signature", Target: "loader.py", Key: "suite", Value: "passed"},
				},
			}
			if withCounterexample {
				sc.Counterexamples = []CounterexampleRecord{{
					SessionID:       "src_pub_bom",
					ObservedAt:      now.Add(-20 * time.Minute),
					ProbeMatched:    true,
					RepairAttempted: true,
					VerifyOutcome:   "failed",
				}}
			}
			return GroundedPrecedent{
				CandidateID:      "cand_pub_bom",
				CandidateVersion: "v1",
				AvailableAt:      now.Add(-30 * time.Minute),
				Session:          pubSrc,
				Locator:          HintLocator{SessionID: "src_pub_bom", FirstSeq: 0, LastSeq: 1, Ordinal: 1},
				EpistemicItem: EpistemicItem{
					ID:                 "cand_pub_bom",
					Version:            "v1",
					ClaimKey:           "claim:shared_bom_key",
					Polarity:           +1,
					ProvenanceSessions: []string{"src_pub_bom"},
					Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "src_pub_bom:0"}}},
				},
				VersionStatus:                   VersionCompatible,
				VerificationPassCount:           2,
				ErrorClass:                      "KeyError: 'account_id'",
				Schema:                          sc,
				RequiredDisambiguationCues:      []string{"utf8_bom_prefix"},
				ResearchHypothesisNEVI:          &nevi,
				ResearchHypothesisProbeEstimate: &probeEst,
			}
		}

		runWith := func(addWithheldSameClaimKey bool, withCounterexample bool) *GroundedSessionReplayResult {
			precs := []GroundedPrecedent{makePubPrecedent(withCounterexample)}
			fenced := map[string]bool{}
			obs := map[string]bool{"src_pub_bom:0": true}
			if addWithheldSameClaimKey {
				fenced["src_secret_bom"] = true
				obs["src_secret_bom:0"] = true
				precs = append(precs, GroundedPrecedent{
					CandidateID:      "cand_secret_bom",
					CandidateVersion: "v1",
					AvailableAt:      now.Add(-35 * time.Minute),
					Session: &corpus.Session{
						ID:      "src_secret_bom",
						Harness: corpus.HarnessLC,
						Created: now.Add(-50 * time.Minute),
						Msgs:    []protocol.Message{{Role: "user", Content: "KeyError account_id utf8_bom_prefix"}},
						Seqs:    []int64{0},
					},
					Locator: HintLocator{SessionID: "src_secret_bom", FirstSeq: 0, LastSeq: 0, Ordinal: 1},
					EpistemicItem: EpistemicItem{
						ID:                 "cand_secret_bom",
						Version:            "v1",
						ClaimKey:           "claim:shared_bom_key", // EXACT SAME ClaimKey as public item!
						Polarity:           -1,
						ProvenanceSessions: []string{"src_secret_bom"},
						Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "src_secret_bom:0"}}},
					},
					VersionStatus:                   VersionCompatible,
					VerificationPassCount:           2,
					ErrorClass:                      "KeyError: 'account_id'",
					RequiredDisambiguationCues:      []string{"utf8_bom_prefix"},
					ResearchHypothesisNEVI:          &nevi,
					ResearchHypothesisProbeEstimate: &probeEst,
				})
			}
			world := &staticSnapshotWorld{
				rev:    SnapshotRevision{FenceEpoch: 1, StoreEpoch: 1, WorkspaceFingerprint: "ws_p21"},
				fenced: fenced,
				obs:    obs,
			}
			res, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
				ACIConfig:     DefaultACIConfig(),
				SnapshotWorld: world,
				NEVIMode:      NEVIModeResearchHypothesis,
				Precedents:    precs,
			}, targetRec)
			if err != nil {
				t.Fatalf("RunGroundedSessionPipeline: %v", err)
			}
			return res
		}

		resPubOnly := runWith(false, false)
		resWithWithheld := runWith(true, false)
		if resPubOnly.Steps[2].Decision.Decision != ACISuggestPrecedent || resPubOnly.Steps[2].Decision.CandidateID != "cand_pub_bom" {
			t.Fatalf("public precedent should be suggested on step 3, got %+v", resPubOnly.Steps[2].Decision)
		}
		if resPubOnly.ReportSHA256 != resWithWithheld.ReportSHA256 ||
			resWithWithheld.Steps[2].Decision.Decision != ACISuggestPrecedent ||
			resWithWithheld.Steps[2].Decision.CandidateID != "cand_pub_bom" {
			t.Fatalf("SOL-P2-1 privacy non-interference violated! pubSHA=%s withheldSHA=%s withheldStep3=%+v",
				resPubOnly.ReportSHA256, resWithWithheld.ReportSHA256, resWithWithheld.Steps[2].Decision)
		}

		// SOL-P2-3 (Part B): Grounded unmitigated Schema.Counterexamples MUST set UnmitigatedCounterexample=true and suppress!
		resCE := runWith(false, true)
		if resCE.Steps[2].Decision.Decision != ACISuppressCandidate ||
			resCE.Steps[2].Decision.ReasonCode != ReasonL2CounterexampleBlocked ||
			resCE.Steps[2].Decision.ExperienceClass != ExpClassConflicted {
			t.Fatalf("SOL-P2-3 grounded unmitigated counterexample must suppress candidate as conflicted, got %+v", resCE.Steps[2].Decision)
		}

		// SOL-P2-1 (Round 2): Mixed clean+fenced opponent on the EXACT SAME ClaimKey MUST NOT
		// alter public ACI decision or ReportSHA256 (even though core L2 preserves mixed-clause
		// semantics for other consumers).
		worldMixed := &staticSnapshotWorld{
			rev:    SnapshotRevision{FenceEpoch: 1, StoreEpoch: 1, WorkspaceFingerprint: "ws_p21"},
			fenced: map[string]bool{"src_secret_mixed": true},
			obs: map[string]bool{
				"src_pub_bom:0":      true,
				"src_clean_helper:0": true,
				"src_secret_mixed:0": true,
			},
		}
		resMixedOpponent, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			SnapshotWorld: worldMixed,
			NEVIMode:      NEVIModeResearchHypothesis,
			Precedents:    []GroundedPrecedent{makePubPrecedent(false)},
			CompetingEpistemicItems: []EpistemicItem{{
				ID:                 "item_mixed_opponent",
				Version:            "v1",
				ClaimKey:           "claim:shared_bom_key",
				Polarity:           -1,
				ProvenanceSessions: []string{"src_clean_helper", "src_secret_mixed"},
				// Clause 1 is clean (supported), Clause 2 is fenced -> core L2 marks item PrivacyWithheld
				// yet clean clause would still contest public item unless grounded ACI filters first!
				Justifications: [][]belief.Locator{
					{{Kind: belief.Obs, Ref: "src_clean_helper:0"}},
					{{Kind: belief.Obs, Ref: "src_secret_mixed:0"}},
				},
			}},
		}, targetRec)
		if err != nil {
			t.Fatalf("RunGroundedSessionPipeline(mixed opponent): %v", err)
		}
		if resMixedOpponent.ReportSHA256 != resPubOnly.ReportSHA256 ||
			resMixedOpponent.Steps[2].Decision.Decision != ACISuggestPrecedent ||
			resMixedOpponent.Steps[2].Decision.CandidateID != "cand_pub_bom" {
			t.Fatalf("SOL-P2-1 mixed-clause withheld opponent interfered with public ACI decision! pubSHA=%s mixedSHA=%s step3=%+v",
				resPubOnly.ReportSHA256, resMixedOpponent.ReportSHA256, resMixedOpponent.Steps[2].Decision)
		}
	})

	// --- SOL-P2-2 (Round 2): Real BuildControlledExplorationPayload ArmACIExplore & ArmTriggerMatchedPlacebo ---
	t.Run("SOL_P2_2_real_committed_explore_and_placebo_payloads", func(t *testing.T) {
		candExplore := v1BaseCandidate("cand_real_explore")
		candExplore.Locator = HintLocator{SessionID: "src_real_exp", FirstSeq: 2, LastSeq: 4, Ordinal: 1, CallID: "call_1"}
		explorePayload, _, err := BuildControlledExplorationPayload(ArmACIExplore, &GroundedPrecedent{
			CandidateID:      candExplore.CandidateID,
			CandidateVersion: candExplore.CandidateVersion,
			Locator:          candExplore.Locator,
		}, 1, "0123456789abcdef0123456789abcdef")
		if err != nil {
			t.Fatalf("BuildControlledExplorationPayload(ArmACIExplore): %v", err)
		}
		placeboPayload, _, err := BuildControlledExplorationPayload(ArmTriggerMatchedPlacebo, nil, 1, "0123456789abcdef0123456789abcdef")
		if err != nil {
			t.Fatalf("BuildControlledExplorationPayload(ArmTriggerMatchedPlacebo): %v", err)
		}

		makeSession := func(hintContent string) *PublicSessionRecord {
			return &PublicSessionRecord{
				Session: &corpus.Session{
					ID:      "sess_real_hint_formats",
					Harness: corpus.HarnessLC,
					Created: now.Add(-10 * time.Minute),
					Msgs: []protocol.Message{
						{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest","path":"loader.py"}`)}}},
						{Role: "tool", ToolCallID: "tc_1", Content: "KeyError: 'account_id'"},
						{Role: "user", Origin: OriginCognitiveHint, Content: hintContent},
						{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_2", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest","path":"loader.py"}`)}}},
						{Role: "tool", ToolCallID: "tc_2", Content: "KeyError: 'account_id'"},
					},
					Seqs: []int64{10, 11, 12, 13, 14},
					Calls: map[string]corpus.CallOutcome{
						"tc_1": {Known: true, OK: false, At: now.Add(-5 * time.Minute)},
						"tc_2": {Known: true, OK: false, At: now.Add(-4 * time.Minute)},
					},
				},
				HasJournal: true,
			}
		}

		// 1. Committed ArmACIExplore with trusted delivery metadata binds exact (CandidateID, CandidateVersion).
		stepsMeta, err := ConvertPublicSessionToACISteps(makeSession(explorePayload), PublicEvidenceOptions{
			DeliveredHints: []PublicHintDeliveryBinding{{
				MessageSeq:       12,
				Locator:          candExplore.Locator.Canonical(),
				Arm:              ArmACIExplore,
				CandidateID:      candExplore.CandidateID,
				CandidateVersion: candExplore.CandidateVersion,
			}},
		})
		if err != nil || len(stepsMeta) != 2 {
			t.Fatalf("ConvertPublicSessionToACISteps(explore+meta): len=%d err=%v", len(stepsMeta), err)
		}
		if !stepsMeta[1].PostInterventionFailed ||
			stepsMeta[1].FailedCandidateID != candExplore.CandidateID ||
			stepsMeta[1].FailedCandidateVersion != candExplore.CandidateVersion {
			t.Fatalf("ArmACIExplore with trusted metadata must bind exact candidate identity, got %+v", stepsMeta[1])
		}
		ctrlMeta, _ := NewACIController(DefaultACIConfig(), nil)
		_, _ = ctrlMeta.EvaluateShadowCandidates(stepsMeta[0], []*ACICandidate{candExplore})
		dMeta, _ := ctrlMeta.EvaluateShadowCandidates(stepsMeta[1], []*ACICandidate{candExplore})
		if dMeta.Decision != ACIKeepSilent || dMeta.ReasonCode != ReasonPostInterventionFailureSuppressed {
			t.Fatalf("ArmACIExplore post-intervention failure must suppress, got %+v", dMeta)
		}

		// 2. Committed ArmACIExplore without external metadata still resolves full canonical locator
		// (preserving "[call_1]" closing bracket!) and suppresses matching candidate.
		stepsLoc, err := ConvertPublicSessionToACISteps(makeSession(explorePayload), PublicEvidenceOptions{})
		if err != nil || len(stepsLoc) != 2 {
			t.Fatalf("ConvertPublicSessionToACISteps(explore locator-only): len=%d err=%v", len(stepsLoc), err)
		}
		if !stepsLoc[1].PostInterventionFailed || stepsLoc[1].FailedCandidateID != candExplore.Locator.Canonical() {
			t.Fatalf("ArmACIExplore without metadata must bind canonical locator %q, got %+v", candExplore.Locator.Canonical(), stepsLoc[1])
		}
		ctrlLoc, _ := NewACIController(DefaultACIConfig(), nil)
		_, _ = ctrlLoc.EvaluateShadowCandidates(stepsLoc[0], []*ACICandidate{candExplore})
		dLoc, _ := ctrlLoc.EvaluateShadowCandidates(stepsLoc[1], []*ACICandidate{candExplore})
		if dLoc.Decision != ACIKeepSilent || dLoc.ReasonCode != ReasonPostInterventionFailureSuppressed {
			t.Fatalf("ArmACIExplore CallID canonical locator must suppress matching candidate, got %+v", dLoc)
		}

		// 3. Committed ArmTriggerMatchedPlacebo MUST NEVER arm candidate-failure suppression!
		stepsPlacebo, err := ConvertPublicSessionToACISteps(makeSession(placeboPayload), PublicEvidenceOptions{})
		if err != nil || len(stepsPlacebo) != 2 {
			t.Fatalf("ConvertPublicSessionToACISteps(placebo): len=%d err=%v", len(stepsPlacebo), err)
		}
		if stepsPlacebo[1].PostInterventionFailed || stepsPlacebo[1].FailedCandidateID != "" {
			t.Fatalf("SOL-P2-2: ArmTriggerMatchedPlacebo MUST NOT arm PostInterventionFailed, got %+v", stepsPlacebo[1])
		}
	})

	// --- SOL-P2-3 (Round 2): Mixed batch with committed policy denial AND separate domain failure ---
	t.Run("SOL_P2_3_mixed_denial_and_domain_failure_batch", func(t *testing.T) {
		recMixed := &PublicSessionRecord{
			Session: &corpus.Session{
				ID:      "sess_mixed_denial_domain",
				Harness: corpus.HarnessLC,
				Created: now.Add(-10 * time.Minute),
				Msgs: []protocol.Message{
					// Step 1: pure domain failure (builds streak to 1).
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "m1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest","path":"loader.py"}`)}}},
					{Role: "tool", ToolCallID: "m1", Content: "KeyError: 'account_id'"},
					// Step 2: mixed batch with BOTH a committed policy-denied call AND a separate domain failure!
					{Role: "assistant", ToolCalls: []protocol.ToolCall{
						{ID: "m2_denied", Name: "edit_file", Arguments: json.RawMessage(`{"path":"loader.py"}`)},
						{ID: "m2_domain", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest","path":"loader.py"}`)},
					}},
					{Role: "tool", ToolCallID: "m2_denied", Content: "denied by policy"},
					{Role: "tool", ToolCallID: "m2_domain", Content: "KeyError: 'account_id'"},
				},
				Seqs: []int64{1, 2, 3, 4, 5},
				Calls: map[string]corpus.CallOutcome{
					"m1":        {Known: true, OK: false, At: now.Add(-5 * time.Minute)},
					"m2_denied": {Known: true, OK: false, Denied: true, At: now.Add(-4 * time.Minute)},
					"m2_domain": {Known: true, OK: false, At: now.Add(-4 * time.Minute)},
				},
			},
			HasJournal: true,
		}
		steps, err := ConvertPublicSessionToACISteps(recMixed, PublicEvidenceOptions{})
		if err != nil || len(steps) != 2 {
			t.Fatalf("ConvertPublicSessionToACISteps(mixed): len=%d err=%v", len(steps), err)
		}
		if !steps[1].PermissionDeniedObserved || !steps[1].FailureObserved || steps[1].FailureKind != ACIFailureDomain || steps[1].FailureState != ObsTrue {
			t.Fatalf("mixed batch must retain domain failure AND mark PermissionDeniedObserved=true, got %+v", steps[1])
		}
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		cand := v1BaseCandidate("cand_mixed")
		_, _ = ctrl.EvaluateShadowCandidates(steps[0], []*ACICandidate{cand})
		decMixed, _ := ctrl.EvaluateShadowCandidates(steps[1], []*ACICandidate{cand})
		if decMixed.ExecutionState != ExecStateInfraOrPermissionFailure ||
			decMixed.Decision != ACIKeepSilent ||
			decMixed.ReasonCode != ReasonPermissionFailureExcluded ||
			ctrl.Monitor.PermissionFailures != 1 ||
			!ctrl.Monitor.UnresolvedDomainFailure {
			t.Fatalf("SOL-P2-3: mixed denial+domain batch must count PermissionFailures++ and stay silent while retaining unresolved domain failure, got dec=%+v permFails=%d unresolved=%t",
				decMixed, ctrl.Monitor.PermissionFailures, ctrl.Monitor.UnresolvedDomainFailure)
		}

		// SOL-P2-3 (Round 3): 2 domain failures on Problem A -> mixed denial+domain failure on Problem B
		// -> neutral step without progress on Problem B MUST NOT inherit Problem A's streak!
		ctrlSwitch, _ := NewACIController(DefaultACIConfig(), nil)
		candB := v1BaseCandidate("cand_prob_b")
		candB.ErrorClass = "ValueError"
		_, _ = ctrlSwitch.EvaluateShadowCandidates(ACIStepInput{
			StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, FailureState: ObsTrue,
			ProgressState: ObsFalse, ProblemKey: "prob:A", ErrorClass: "KeyError",
			EvidenceRevision: 1, EvidenceDigest: "d1",
		}, []*ACICandidate{candB})
		_, _ = ctrlSwitch.EvaluateShadowCandidates(ACIStepInput{
			StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, FailureState: ObsTrue,
			ProgressState: ObsFalse, ProblemKey: "prob:A", ErrorClass: "KeyError",
			EvidenceRevision: 2, EvidenceDigest: "d2",
		}, []*ACICandidate{candB})
		if ctrlSwitch.Monitor.SameProblemFailureStreak != 2 {
			t.Fatalf("expected streak=2 on prob:A, got %d", ctrlSwitch.Monitor.SameProblemFailureStreak)
		}
		decMixB, _ := ctrlSwitch.EvaluateShadowCandidates(ACIStepInput{
			StepIndex: 3, FailureObserved: true, FailureKind: ACIFailureDomain, FailureState: ObsTrue,
			PermissionDeniedObserved: true, ProgressState: ObsFalse, ProblemKey: "prob:B", ErrorClass: "ValueError",
			EvidenceRevision: 3, EvidenceDigest: "d3",
		}, []*ACICandidate{candB})
		if decMixB.ReasonCode != ReasonPermissionFailureExcluded || ctrlSwitch.Monitor.PermissionFailures != 1 ||
			ctrlSwitch.Monitor.LastProblemKey != "prob:B" || ctrlSwitch.Monitor.SameProblemFailureStreak != 0 {
			t.Fatalf("mixed denial+domain switch to prob:B must reset prob:A streak to 0, got dec=%+v streak=%d lastProb=%q",
				decMixB, ctrlSwitch.Monitor.SameProblemFailureStreak, ctrlSwitch.Monitor.LastProblemKey)
		}
		decNeutralB, _ := ctrlSwitch.EvaluateShadowCandidates(ACIStepInput{
			StepIndex: 4, FailureObserved: false, FailureState: ObsFalse, ProgressObserved: false, ProgressState: ObsFalse,
			ProblemKey: "prob:B", EvidenceRevision: 4, EvidenceDigest: "d4",
		}, []*ACICandidate{candB})
		if decNeutralB.Decision != ACIKeepSilent || slices.Contains(decNeutralB.TriggerReasons, "repeated_unresolved_same_problem") {
			t.Fatalf("SOL-P2-3: prob:B must NOT inherit prob:A streak or fire repeated_unresolved_same_problem on neutral step, got %+v", decNeutralB)
		}
	})
}

type staticSnapshotWorld struct {
	rev    SnapshotRevision
	fenced map[string]bool
	obs    map[string]bool
}

func (w *staticSnapshotWorld) AcquireSnapshot(_ context.Context, _ SnapshotKeys) (*EvidenceSnapshot, error) {
	fencedCopy := make(map[string]bool, len(w.fenced))
	for k, v := range w.fenced {
		fencedCopy[k] = v
	}
	obsCopy := make(map[string]bool, len(w.obs))
	for k, v := range w.obs {
		obsCopy[k] = v
	}
	return &EvidenceSnapshot{
		Revision:       w.rev,
		Consistent:     true,
		FencedSessions: fencedCopy,
		ObsExists:      obsCopy,
	}, nil
}
func (w *staticSnapshotWorld) ValidateExposure(_ context.Context, rev SnapshotRevision, sources []string) error {
	if rev.FenceEpoch != w.rev.FenceEpoch || rev.StoreEpoch != w.rev.StoreEpoch {
		return ErrSnapshotStale
	}
	for _, s := range sources {
		if w.fenced[s] {
			return ErrSnapshotStale
		}
	}
	return nil
}
