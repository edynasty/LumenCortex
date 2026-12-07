package eca

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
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
}
