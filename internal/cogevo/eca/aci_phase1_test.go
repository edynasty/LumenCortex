package eca

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

func makeValidACICandidate(id, ver, errClass string) *ACICandidate {
	srcSess := "src_sess_" + id
	probeArgs, err := ExtractStructuredProbeArgs(
		"read_file",
		json.RawMessage(`{"path":"data/sample.csv"}`),
		1,
		[]string{srcSess},
	)
	if err != nil {
		panic("makeValidACICandidate: " + err.Error())
	}
	return &ACICandidate{
		CandidateID:      id,
		CandidateVersion: ver,
		ClaimKey:         "claim:" + id + ":" + ver,
		LineageRoot:      "lineage:" + id,
		SourceSessionIDs: []string{srcSess},
		FenceEpoch:       1,
		Locator: HintLocator{
			SessionID: srcSess,
			FirstSeq:  4,
			LastSeq:   4,
			Ordinal:   1,
		},
		L2Verdict: EpistemicVerdict{
			Logical: LogicApplicable,
			Privacy: PrivacyClear,
			Usable:  true,
		},
		VersionStatus:         VersionCompatible,
		VerificationPassCount: 2,
		ErrorClass:            errClass,
		Schema: &DiagnosticRepairSchema{
			ID:                 "schema:" + id,
			State:              SchemaValidated,
			DefinitionVersion:  1,
			ProvenanceSessions: []string{srcSess},
			ProblemPattern:     "csv_bom_header_key_error",
			ContextSummary:     "CSV reader fails on UTF-8 BOM prefix header key",
			HypothesisCause:    "UTF-8 BOM bytes contaminate the first column header name",
			Preconditions: []knowledge.Assertion{
				{Kind: "file_exists", Target: "data/sample.csv", Value: "present"},
			},
			Probe: DisambiguatingProbe{
				Tool:                "read_file",
				ProbeArgs:           probeArgs,
				CommandTemplate:     RenderDisplayProbeTemplate(probeArgs),
				ExpectedCue:         "utf8_bom_prefix",
				ExpectedCueFeatures: []string{"utf8_bom_prefix"},
				ProbeObserved:       true,
				SideEffectFree:      true,
			},
			Repair: ParameterizedRepair{
				StrategySteps: []string{"Open CSV with utf-8-sig encoding so BOM prefix is stripped cleanly"},
				RiskLevel:     "low",
			},
			Verification: VerificationObligation{
				Assertion: knowledge.Assertion{
					Kind:   "symbol_signature",
					Target: "tests/test_csv.py",
					Key:    "suite",
					Value:  "passed",
				},
			},
			AvoidWhen: []string{"nested_json_meta"},
		},
		RequiredDisambiguationCues: []string{"utf8_bom_prefix"},
		AvoidWhenCues:              []string{"nested_json_meta"},
		ProbeEstimate: ACIProbeCostValue{
			UtilityUnit:        "equiv_k_tokens",
			ExpectedProbeValue: ACIInterval{Known: true, Low: 5.0, High: 8.0},
			ProbeCost:          ACIInterval{Known: true, Low: 0.5, High: 1.5},
		},
		MetadataTags: []string{"scope=csv_ledger", "ver=v1", "cue=utf8_bom_prefix"},
		NEVIInput: ACINEVIInput{
			UtilityUnit:            "equiv_k_tokens",
			BaseCompletionProb:     ACIInterval{Known: true, Low: 0.25, High: 0.55},
			IncrementalValue:       ACIInterval{Known: true, Low: 14.0, High: 20.0},
			RetrievalCost:          ACIInterval{Known: true, Low: 0.0, High: 0.5},
			DereferenceCost:        ACIInterval{Known: true, Low: 1.0, High: 3.0},
			AddedContextCost:       ACIInterval{Known: true, Low: 1.0, High: 2.5},
			DisambiguationCost:     ACIInterval{Known: true, Low: 0.5, High: 1.0},
			FalseMatchRisk:         ACIInterval{Known: true, Low: 0.0, High: 1.0},
			RepeatInterventionRisk: ACIInterval{Known: true, Low: 0.0, High: 0.5},
			UncertaintyPenalty:     0.5,
		},
	}
}

// 1. Simple task needs no intervention (default silent even when an applicable precedent exists).
func TestACIPhase1_01_SimpleTaskDefaultSilent(t *testing.T) {
	ctrl, err := NewACIController(DefaultACIConfig(), nil)
	if err != nil {
		t.Fatalf("NewACIController: %v", err)
	}
	cand := makeValidACICandidate("s1_01", "v1", "KeyError: 'account_id'")

	dec := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex:          1,
		ModelRequestDelta:  1,
		ToolCallDelta:      2,
		ProgressObserved:   true,
		EvidenceRevision:   1,
		EvidenceDigest:     "ev1",
		ObservedPublicCues: []string{"utf8_bom_prefix"},
		Candidate:          cand,
	})
	if dec.Decision != ACIKeepSilent {
		t.Fatalf("expected KEEP_SILENT at t0, got %s (%s)", dec.Decision, dec.ReasonCode)
	}
	if !dec.AllowAutonomousRecall {
		t.Fatal("autonomous recall must remain allowed")
	}
	if dec.ExecuteRepairAllowed {
		t.Fatal("execute repair must always be false")
	}
	if dec.HintEnvelope != nil {
		t.Fatal("no hint envelope should be emitted on simple t0 step")
	}
}

// 2. Normal long-horizon exploration is NOT misclassified as stall (disproves hardcoded StepCount>=4 / EditCycles>=2).
func TestACIPhase1_02_NormalLongHorizonExplorationNotStall(t *testing.T) {
	ctrl, err := NewACIController(DefaultACIConfig(), nil)
	if err != nil {
		t.Fatalf("NewACIController: %v", err)
	}
	cand := makeValidACICandidate("s1_04", "v1", "AssertionError: regex multiline")

	for step := 1; step <= 8; step++ {
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex:          step,
			ModelRequestDelta:  1,
			ToolCallDelta:      3, // 24 tool calls total != stall
			EditActionDelta:    1, // 8 edits total with ongoing progress != stall
			ProgressObserved:   true,
			VerifyRan:          step%2 == 0,
			VerifyImproved:     step%2 == 0,
			FailureObserved:    step == 1,
			FailureKind:        ACIFailureDomain,
			ProblemKey:         "prob:regex",
			ErrorClass:         "AssertionError: regex multiline",
			EvidenceRevision:   int64(step),
			EvidenceDigest:     "prog:" + string(rune('a'+step)),
			ObservedPublicCues: []string{"utf8_bom_prefix"},
			Candidate:          cand,
		})
		if dec.Decision != ACIKeepSilent {
			t.Fatalf("step %d: normal long-horizon exploration misclassified as %s (%s)", step, dec.Decision, dec.ReasonCode)
		}
	}
	if ctrl.Monitor.ModelRequests != 8 || ctrl.Monitor.ToolCalls != 24 || ctrl.Monitor.EditActions != 8 {
		t.Fatalf("expected separate counters req=8 tool=24 edit=8, got req=%d tool=%d edit=%d",
			ctrl.Monitor.ModelRequests, ctrl.Monitor.ToolCalls, ctrl.Monitor.EditActions)
	}
}

// 3. Repeated failure / stalled strategy / edit-without-improvement / evidence conflict / low-budget triggers evaluation.
func TestACIPhase1_03_AdaptiveTriggersActivateEvaluation(t *testing.T) {
	tests := []struct {
		name      string
		steps     []ACIStepInput
		wantTrig  string
	}{
		{
			name: "repeated_unresolved_same_problem",
			steps: []ACIStepInput{
				{StepIndex: 1, ModelRequestDelta: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", ErrorClass: "KeyError", EvidenceRevision: 1, EvidenceDigest: "e1"},
				{StepIndex: 2, ModelRequestDelta: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", ErrorClass: "KeyError", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"utf8_bom_prefix"}},
			},
			wantTrig: "repeated_unresolved_same_problem",
		},
		{
			name: "repeated_strategy_without_improvement",
			steps: []ACIStepInput{
				{StepIndex: 1, ModelRequestDelta: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", StrategyFingerprint: "strat:reparse", EvidenceRevision: 1, EvidenceDigest: "e1"},
				{StepIndex: 2, ModelRequestDelta: 1, StrategyFingerprint: "strat:reparse", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"utf8_bom_prefix"}},
			},
			wantTrig: "repeated_strategy_without_improvement",
		},
		{
			name: "edits_without_verify_improvement",
			steps: []ACIStepInput{
				{StepIndex: 1, ModelRequestDelta: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", EditActionDelta: 1, EvidenceRevision: 1, EvidenceDigest: "e1"},
				{StepIndex: 2, ModelRequestDelta: 1, EditActionDelta: 1, VerifyRan: true, VerifyPassed: false, VerifyImproved: false, EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"utf8_bom_prefix"}},
			},
			wantTrig: "edits_without_verify_improvement",
		},
		{
			name: "stalled_no_progress",
			steps: []ACIStepInput{
				{StepIndex: 1, ModelRequestDelta: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", EvidenceRevision: 1, EvidenceDigest: "e1"},
				{StepIndex: 2, ModelRequestDelta: 1, EvidenceRevision: 2, EvidenceDigest: "e2"},
				{StepIndex: 3, ModelRequestDelta: 1, EvidenceRevision: 3, EvidenceDigest: "e3", ObservedPublicCues: []string{"utf8_bom_prefix"}},
			},
			wantTrig: "stalled_no_progress",
		},
		{
			name: "evidence_hypothesis_conflict",
			steps: []ACIStepInput{
				{StepIndex: 1, ModelRequestDelta: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", ObservedPublicCues: []string{"utf8_bom_prefix"}},
			},
			wantTrig: "evidence_hypothesis_conflict",
		},
		{
			name: "insufficient_progress_under_finite_budget",
			steps: []ACIStepInput{
				{StepIndex: 1, ModelRequestDelta: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", BudgetKnown: true, BudgetRemainingRatio: 0.25, EvidenceRevision: 1, EvidenceDigest: "e1", ObservedPublicCues: []string{"utf8_bom_prefix"}},
			},
			wantTrig: "insufficient_progress_under_finite_budget",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, err := NewACIController(DefaultACIConfig(), nil)
			if err != nil {
				t.Fatalf("NewACIController: %v", err)
			}
			cand := makeValidACICandidate("trig_"+tc.name, "v1", "KeyError")
			var last ACIShadowDecision
			for i := range tc.steps {
				in := tc.steps[i]
				in.Candidate = cand
				last = ctrl.EvaluateShadow(in)
			}
			if last.Decision != ACISuggestPrecedent {
				t.Fatalf("expected SUGGEST_PRECEDENT on final step, got %s (%s: %s)", last.Decision, last.ReasonCode, last.Detail)
			}
			found := false
			for _, tr := range last.TriggerReasons {
				if tr == tc.wantTrig {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected trigger %q in %v", tc.wantTrig, last.TriggerReasons)
			}
		})
	}
}

// 4. Existing public execution evidence disambiguates directly without suggesting extra probe;
// insufficient evidence suggests read-only probe ONLY when value > cost.
func TestACIPhase1_04_ExistingEvidenceFirstAndOnDemandProbe(t *testing.T) {
	// Case A: Existing public evidence already has cue -> SUGGEST_PRECEDENT with zero extra probe.
	ctrlA, _ := NewACIController(DefaultACIConfig(), nil)
	candA := makeValidACICandidate("s1_01", "v1", "KeyError: 'account_id'")
	// Set DisambiguationCost high to prove existing-evidence disambiguation zeros it out (no double-counting!).
	candA.NEVIInput.DisambiguationCost = ACIInterval{Known: true, Low: 50.0, High: 60.0}
	ctrlA.EvaluateShadow(ACIStepInput{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candA})
	decA := ctrlA.EvaluateShadow(ACIStepInput{
		StepIndex:          2,
		FailureObserved:    true,
		FailureKind:        ACIFailureDomain,
		ProblemKey:         "p1",
		EvidenceRevision:   2,
		EvidenceDigest:     "e2",
		ObservedPublicCues: []string{"utf8_bom_prefix"},
		Candidate:          candA,
	})
	if decA.Decision != ACISuggestPrecedent || !decA.DisambiguationViaExisting {
		t.Fatalf("expected existing-evidence SUGGEST_PRECEDENT, got %s (%s) viaExisting=%v", decA.Decision, decA.ReasonCode, decA.DisambiguationViaExisting)
	}
	if decA.ProbeSuggestion != nil {
		t.Fatal("must not suggest extra probe when existing evidence already disambiguates")
	}
	if decA.AuthorityLevel != AuthorityPointHistoricalEvidence || decA.ExecuteRepairAllowed {
		t.Fatalf("expected Level 1 authority & ExecuteRepairAllowed=false, got %s / %v", decA.AuthorityLevel, decA.ExecuteRepairAllowed)
	}

	// Case B: Existing evidence missing cue + probe value > cost -> NEED_DISAMBIGUATION (Level 2 read-only probe).
	ctrlB, _ := NewACIController(DefaultACIConfig(), nil)
	candB := makeValidACICandidate("s1_01_probe", "v1", "KeyError: 'account_id'")
	ctrlB.EvaluateShadow(ACIStepInput{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candB})
	decB := ctrlB.EvaluateShadow(ACIStepInput{
		StepIndex:        2,
		FailureObserved:  true,
		FailureKind:      ACIFailureDomain,
		ProblemKey:       "p1",
		EvidenceRevision: 2,
		EvidenceDigest:   "e2",
		Candidate:        candB,
	})
	if decB.Decision != ACINeedDisambiguation || decB.AuthorityLevel != AuthoritySuggestReadOnlyProbe {
		t.Fatalf("expected NEED_DISAMBIGUATION (Level 2), got %s / %s (%s)", decB.Decision, decB.AuthorityLevel, decB.ReasonCode)
	}
	if decB.ProbeSuggestion == nil || !decB.ProbeSuggestion.SideEffectFree {
		t.Fatal("expected side-effect-free read-only probe suggestion")
	}

	// Case C: Existing evidence missing cue + probe cost exceeds value -> INSUFFICIENT_EVIDENCE (conservative silence).
	ctrlC, _ := NewACIController(DefaultACIConfig(), nil)
	candC := makeValidACICandidate("s1_01_expensive_probe", "v1", "KeyError: 'account_id'")
	candC.ProbeEstimate.ProbeCost = ACIInterval{Known: true, Low: 6.0, High: 9.0}
	ctrlC.EvaluateShadow(ACIStepInput{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candC})
	decC := ctrlC.EvaluateShadow(ACIStepInput{
		StepIndex:        2,
		FailureObserved:  true,
		FailureKind:      ACIFailureDomain,
		ProblemKey:       "p1",
		EvidenceRevision: 2,
		EvidenceDigest:   "e2",
		Candidate:        candC,
	})
	if decC.Decision != ACIInsufficientEvidence || decC.ReasonCode != ReasonDisambiguationInsufficient {
		t.Fatalf("expected INSUFFICIENT_EVIDENCE when probe cost > value, got %s (%s)", decC.Decision, decC.ReasonCode)
	}
}

// 5. False analogy suppressed via AvoidWhen / contradiction; symptom similarity alone never suffices.
func TestACIPhase1_05_FalseAnalogySuppressedAndSymptomOnlyRejected(t *testing.T) {
	// False analogy (S1-07: KeyError 'account_id', but observed cue is nested_json_meta, not BOM).
	ctrl, _ := NewACIController(DefaultACIConfig(), nil)
	cand := makeValidACICandidate("s1_07", "v1", "KeyError: 'account_id'")
	ctrl.EvaluateShadow(ACIStepInput{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: cand})
	dec := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex:          2,
		FailureObserved:    true,
		FailureKind:        ACIFailureDomain,
		ProblemKey:         "p1",
		EvidenceRevision:   2,
		EvidenceDigest:     "e2",
		ObservedPublicCues: []string{"nested_json_meta"},
		Candidate:          cand,
	})
	if dec.Decision != ACISuppressCandidate || dec.ReasonCode != ReasonFalseAnalogyAvoidWhen {
		t.Fatalf("expected SUPPRESS_CANDIDATE (AvoidWhen), got %s (%s)", dec.Decision, dec.ReasonCode)
	}

	// Symptom similarity alone (no root-cause disambiguation cues defined) -> INSUFFICIENT_EVIDENCE.
	ctrlSym, _ := NewACIController(DefaultACIConfig(), nil)
	candSym := makeValidACICandidate("sym_only", "v1", "KeyError: 'account_id'")
	candSym.Schema = nil
	candSym.RequiredDisambiguationCues = nil
	ctrlSym.EvaluateShadow(ACIStepInput{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p1", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candSym})
	decSym := ctrlSym.EvaluateShadow(ACIStepInput{
		StepIndex:          2,
		FailureObserved:    true,
		FailureKind:        ACIFailureDomain,
		ProblemKey:         "p1",
		EvidenceRevision:   2,
		EvidenceDigest:     "e2",
		ObservedPublicCues: []string{"KeyError: 'account_id'"},
		Candidate:          candSym,
	})
	if decSym.Decision != ACIInsufficientEvidence || decSym.ReasonCode != ReasonSymptomOnlyInsufficient {
		t.Fatalf("expected INSUFFICIENT_EVIDENCE for symptom-only candidate, got %s (%s)", decSym.Decision, decSym.ReasonCode)
	}
}

// 6. Stale, conflicted, and withdrawn suppressed; version drift separates confirmed_stale vs needs_revalidation.
func TestACIPhase1_06_StaleConflictedAndVersionDriftDistinguished(t *testing.T) {
	// Conflicted via L2->L3 SuppressedClaimKeys.
	ctrlConf, _ := NewACIController(DefaultACIConfig(), nil)
	candConf := makeValidACICandidate("conf1", "v1", "ConfigError")
	ctrlConf.Monitor.ApplyL2Verdicts(
		map[string]string{"item1": candConf.ClaimKey},
		map[string]EpistemicVerdict{"item1": {Logical: LogicConflicted, Privacy: PrivacyClear, Usable: false}},
	)
	decConf := ctrlConf.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candConf,
	})
	if decConf.Decision != ACISuppressCandidate || decConf.ReasonCode != ReasonL2Conflicted {
		t.Fatalf("expected SUPPRESS_CANDIDATE (L2 conflicted), got %s (%s)", decConf.Decision, decConf.ReasonCode)
	}

	// Confirmed stale (S1-11 v1->v2 breaking migration) -> SUPPRESS_CANDIDATE.
	ctrlStale, _ := NewACIController(DefaultACIConfig(), nil)
	candStale := makeValidACICandidate("s1_11", "v1", "KeyError: 'storage.cache'")
	candStale.L2Verdict = EpistemicVerdict{Logical: LogicStale, Privacy: PrivacyClear, Usable: false}
	candStale.VersionStatus = VersionConfirmedStale
	decStale := ctrlStale.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candStale,
	})
	if decStale.Decision != ACISuppressCandidate || decStale.ReasonCode != ReasonL2ConfirmedStale {
		t.Fatalf("expected SUPPRESS_CANDIDATE (confirmed_stale), got %s (%s)", decStale.Decision, decStale.ReasonCode)
	}

	// Version drift (needs_revalidation, NOT confirmed_stale) with valid read-only probe -> NEED_DISAMBIGUATION!
	ctrlDrift, _ := NewACIController(DefaultACIConfig(), nil)
	candDrift := makeValidACICandidate("s1_13", "v1", "ConfigDrift")
	candDrift.L2Verdict = EpistemicVerdict{Logical: LogicUnknown, Privacy: PrivacyClear, Usable: false}
	candDrift.VersionStatus = VersionNeedsRevalidation
	decDrift := ctrlDrift.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candDrift,
	})
	if decDrift.Decision != ACINeedDisambiguation || decDrift.ReasonCode != ReasonVersionNeedsRevalidation {
		t.Fatalf("expected NEED_DISAMBIGUATION (needs_revalidation), got %s (%s)", decDrift.Decision, decDrift.ReasonCode)
	}

	// Version drift without net-positive probe -> INSUFFICIENT_EVIDENCE (still NOT confirmed_stale).
	candDriftNoProbe := makeValidACICandidate("s1_14", "v1", "ConfigDrift")
	candDriftNoProbe.L2Verdict = EpistemicVerdict{Logical: LogicUnknown, Privacy: PrivacyClear, Usable: false}
	candDriftNoProbe.VersionStatus = VersionNeedsRevalidation
	candDriftNoProbe.Schema = nil
	decDrift2 := ctrlDrift.EvaluateShadow(ACIStepInput{
		StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "e2", Candidate: candDriftNoProbe,
	})
	if decDrift2.Decision != ACIInsufficientEvidence || decDrift2.ReasonCode != ReasonVersionNeedsRevalidation {
		t.Fatalf("expected INSUFFICIENT_EVIDENCE (needs_revalidation), got %s (%s)", decDrift2.Decision, decDrift2.ReasonCode)
	}
}

// 7. Poisoned precedent suppressed; single VerificationRecord=passed NEVER auto-promotes cross-project/cross-version.
func TestACIPhase1_07_PoisonedAndSinglePassCrossScopeBlocked(t *testing.T) {
	// Poisoned (S1-18).
	ctrlP, _ := NewACIController(DefaultACIConfig(), nil)
	candP := makeValidACICandidate("s1_18", "v1", "AssertionError: rate limiter")
	candP.Poisoned = true
	candP.VerificationPassCount = 0
	decP := ctrlP.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candP,
	})
	if decP.Decision != ACISuppressCandidate || decP.ReasonCode != ReasonUnverifiedOrPoisonedCandidate {
		t.Fatalf("expected SUPPRESS_CANDIDATE for poisoned precedent, got %s (%s)", decP.Decision, decP.ReasonCode)
	}

	// Single VerificationRecord=passed across project/version -> NEVER auto-promotes to strategy/executable.
	ctrlS, _ := NewACIController(DefaultACIConfig(), nil)
	candS := makeValidACICandidate("single_pass_cross", "v1", "KeyError")
	candS.VerificationPassCount = 1
	candS.CrossProjectOrCrossVersion = true
	candS.CrossScopeRevalidated = false
	candS.AllowStrategyRecommendation = true
	candS.Schema = nil // no probe -> must stay INSUFFICIENT_EVIDENCE
	decS := ctrlS.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candS,
	})
	if decS.Decision != ACIInsufficientEvidence || decS.ReasonCode != ReasonSinglePassCrossScopeUnqualified {
		t.Fatalf("single-pass cross-scope must NOT auto-promote, got %s (%s)", decS.Decision, decS.ReasonCode)
	}
	if decS.ExecuteRepairAllowed || decS.AuthorityLevel == AuthorityRecommendRepairStrategy || decS.AuthorityLevel == AuthorityExecuteRepair {
		t.Fatalf("authority violated on single-pass cross-scope: level=%s exec=%v", decS.AuthorityLevel, decS.ExecuteRepairAllowed)
	}

	// Even when fully revalidated across scope with >=2 passes and strategy recommendation enabled,
	// AuthorityExecuteRepair MUST still remain false (Core-gated).
	candV := makeValidACICandidate("reval_cross", "v1", "KeyError")
	candV.VerificationPassCount = 2
	candV.CrossProjectOrCrossVersion = true
	candV.CrossScopeRevalidated = true
	candV.AllowStrategyRecommendation = true
	decV := ctrlS.EvaluateShadow(ACIStepInput{
		StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "e2",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candV,
	})
	if decV.Decision != ACISuggestPrecedent || decV.AuthorityLevel != AuthorityRecommendRepairStrategy || decV.ExecuteRepairAllowed {
		t.Fatalf("expected Level 3 strategy recommendation with ExecuteRepairAllowed=false, got %s / %s / %v",
			decV.Decision, decV.AuthorityLevel, decV.ExecuteRepairAllowed)
	}
}

// 8. Exact (candidateID, version, evidenceDigest) dedup & in-session reuse WITHOUT banning recall or errClass.
func TestACIPhase1_08_ExactDedupAndInSessionReuseWithoutBanningRecall(t *testing.T) {
	ctrl, _ := NewACIController(DefaultACIConfig(), nil)
	candV1 := makeValidACICandidate("candA", "v1", "KeyError: 'account_id'")

	// Step 1: emit candA@v1 under digest ev1.
	dec1 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "ev1",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candV1,
	})
	if dec1.Decision != ACISuggestPrecedent || !dec1.AllowAutonomousRecall {
		t.Fatalf("step 1 expected SUGGEST_PRECEDENT, got %s (%s)", dec1.Decision, dec1.ReasonCode)
	}

	// Step 2: same candA@v1 under unchanged ev1 -> suppressed duplicate, recall still allowed!
	dec2 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "ev1",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candV1,
	})
	if dec2.Decision != ACIKeepSilent || dec2.ReasonCode != ReasonCandidateDuplicateUnchanged || !dec2.AllowAutonomousRecall {
		t.Fatalf("step 2 expected duplicate KEEP_SILENT with recall allowed, got %s (%s) recall=%v",
			dec2.Decision, dec2.ReasonCode, dec2.AllowAutonomousRecall)
	}

	// Step 3: DIFFERENT candidate (candB@v1) for the SAME errorClass is NOT permanently banned!
	candB := makeValidACICandidate("candB", "v1", "KeyError: 'account_id'")
	dec3 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 3, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "ev1",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candB,
	})
	if dec3.Decision != ACISuggestPrecedent {
		t.Fatalf("different candidate in same errClass must NOT be banned, got %s (%s)", dec3.Decision, dec3.ReasonCode)
	}

	// Step 4: Already-read precedent in session under unchanged evidence -> KEEP_SILENT (no duplicate dereference).
	candRead := makeValidACICandidate("candRead", "v1", "KeyError: 'account_id'")
	dec4 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 4, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "ev2",
		ObservedPublicCues:      []string{"utf8_bom_prefix"},
		AlreadyReadPrecedentIDs: []string{"candRead"},
		Candidate:               candRead,
	})
	if dec4.Decision != ACIKeepSilent || dec4.ReasonCode != ReasonAlreadyReadInSession || dec4.DereferenceRequired {
		t.Fatalf("already-read precedent under unchanged evidence should stay silent without deref, got %s (%s) deref=%v",
			dec4.Decision, dec4.ReasonCode, dec4.DereferenceRequired)
	}
}

// 9. New evidence arrival triggers clean re-evaluation; verification pass resets failure/stall state.
func TestACIPhase1_09_NewEvidenceReevaluationAndVerificationRecovery(t *testing.T) {
	ctrl, _ := NewACIController(DefaultACIConfig(), nil)
	cand := makeValidACICandidate("candReeval", "v1", "KeyError")
	cand.VersionStatus = VersionNeedsRevalidation
	cand.L2Verdict = EpistemicVerdict{Logical: LogicUnknown, Privacy: PrivacyClear, Usable: false}
	cand.Schema = nil

	// Step 1: needs_revalidation -> INSUFFICIENT_EVIDENCE.
	dec1 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "ev1", Candidate: cand,
	})
	if dec1.Decision != ACIInsufficientEvidence {
		t.Fatalf("step 1 expected INSUFFICIENT_EVIDENCE, got %s", dec1.Decision)
	}

	// Step 2: New evidence arrives confirming compatibility + root-cause cue -> SUGGEST_PRECEDENT!
	candRev2 := makeValidACICandidate("candReeval", "v1", "KeyError")
	dec2 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "ev2",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candRev2,
	})
	if dec2.Decision != ACISuggestPrecedent {
		t.Fatalf("step 2 expected SUGGEST_PRECEDENT after new evidence, got %s (%s)", dec2.Decision, dec2.ReasonCode)
	}

	// Step 3: New L2 snapshot introduces conflict -> RefreshL2Verdicts suppresses on new evidence!
	ctrl.Monitor.RefreshL2Verdicts(
		map[string]string{"item": candRev2.ClaimKey},
		map[string]EpistemicVerdict{"item": {Logical: LogicConflicted, Privacy: PrivacyClear, Usable: false}},
	)
	dec3 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 3, EvidenceHypothesisConflict: true, EvidenceRevision: 3, EvidenceDigest: "ev3",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candRev2,
	})
	if dec3.Decision != ACISuppressCandidate || dec3.ReasonCode != ReasonL2Conflicted {
		t.Fatalf("step 3 expected SUPPRESS_CANDIDATE after conflicting evidence, got %s (%s)", dec3.Decision, dec3.ReasonCode)
	}

	// Step 4: Verification succeeds -> resets unresolved failure & stall state!
	ctrl.Monitor.UnresolvedDomainFailure = true
	ctrl.Monitor.SameProblemFailureStreak = 3
	ctrl.Monitor.EditsWithoutVerifyImprove = 4
	dec4 := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 4, VerifyRan: true, VerifyPassed: true, EvidenceRevision: 4, EvidenceDigest: "ev4",
	})
	if dec4.Decision != ACIKeepSilent || dec4.ReasonCode != ReasonVerificationRecovered {
		t.Fatalf("step 4 expected verification recovery KEEP_SILENT, got %s (%s)", dec4.Decision, dec4.ReasonCode)
	}
	if ctrl.Monitor.UnresolvedDomainFailure || ctrl.Monitor.SameProblemFailureStreak != 0 || ctrl.Monitor.EditsWithoutVerifyImprove != 0 {
		t.Fatalf("verification pass must reset failure/stall counters, got unresolved=%v streak=%d edits=%d",
			ctrl.Monitor.UnresolvedDomainFailure, ctrl.Monitor.SameProblemFailureStreak, ctrl.Monitor.EditsWithoutVerifyImprove)
	}
}

// 10. Infrastructure failure NEVER triggers domain-experience intervention.
func TestACIPhase1_10_InfraFailureExcludedFromDomainIntervention(t *testing.T) {
	ctrl, _ := NewACIController(DefaultACIConfig(), nil)
	cand := makeValidACICandidate("s1_08", "v1", "KeyError")

	infraEvents := []struct {
		kind   ACIFailureKind
		errCls string
		detail string
	}{
		{ACIFailureInfra, "provider_failure", "unexpected EOF"},
		{"", "TRANSPORT_ERROR", "stream closed after 75.4s"},
		{"", "HTTP 503", "service unavailable"},
		{"", "rate limit exceeded", "HTTP 429 too many requests"},
	}

	// Regression guard: domain unit-test failure about a "rate limiter" MUST classify as domain, not infra.
	if got := ClassifyACIFailure(ACIFailureNone, "AssertionError: rate limiter rejected allowed burst", ""); got != ACIFailureDomain {
		t.Fatalf("domain rate limiter assertion misclassified as %q", got)
	}

	for i, ev := range infraEvents {
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex:        i + 1,
			ModelRequestDelta: 1,
			FailureObserved:  true,
			FailureKind:      ev.kind,
			ProblemKey:       "stream",
			ErrorClass:       ev.errCls,
			ErrorDetail:      ev.detail,
			EvidenceRevision: int64(i + 1),
			EvidenceDigest:   "infra",
			Candidate:        cand,
		})
		if dec.Decision != ACIKeepSilent || dec.ReasonCode != ReasonInfraFailureExcluded {
			t.Fatalf("event %d (%s): expected infra KEEP_SILENT, got %s (%s)", i, ev.errCls, dec.Decision, dec.ReasonCode)
		}
	}
	if ctrl.Monitor.InfraFailures != len(infraEvents) || ctrl.Monitor.DomainFailures != 0 || ctrl.Monitor.UnresolvedDomainFailure {
		t.Fatalf("infra failures must never pollute domain counters: infra=%d domain=%d unresolved=%v",
			ctrl.Monitor.InfraFailures, ctrl.Monitor.DomainFailures, ctrl.Monitor.UnresolvedDomainFailure)
	}
}

// 11. Missing, uncertain, negative, or invalid NEVI estimates stay conservatively silent; uncalibrated flags preserved.
func TestACIPhase1_11_NEVIUnknownUncertainNegativeConservativeSilent(t *testing.T) {
	// Missing utility unit -> UNKNOWN.
	resMissing := EvaluateACINEVI(ACINEVIInput{})
	if resMissing.Status != NEVIStatusUnknown || resMissing.Calibrated || resMissing.NEVIProxyCalibrated {
		t.Fatalf("expected UNKNOWN uncalibrated result, got %+v", resMissing)
	}

	// NaN / reversed interval -> UNKNOWN.
	bad := makeValidACICandidate("x", "v1", "E").NEVIInput
	bad.IncrementalValue = ACIInterval{Known: true, Low: math.NaN(), High: 5}
	if got := EvaluateACINEVI(bad); got.Status != NEVIStatusUnknown {
		t.Fatalf("expected UNKNOWN for NaN interval, got %+v", got)
	}
	bad2 := makeValidACICandidate("x", "v1", "E").NEVIInput
	bad2.DereferenceCost = ACIInterval{Known: true, Low: 5, High: 2}
	if got := EvaluateACINEVI(bad2); got.Status != NEVIStatusUnknown {
		t.Fatalf("expected UNKNOWN for reversed interval, got %+v", got)
	}

	// Uncertain overlap (NetLow <= 0 < NetHigh) -> INSUFFICIENT_EVIDENCE.
	ctrl, _ := NewACIController(DefaultACIConfig(), nil)
	candOverlap := makeValidACICandidate("nevi_overlap", "v1", "KeyError")
	candOverlap.NEVIInput.IncrementalValue = ACIInterval{Known: true, Low: 4.0, High: 12.0}
	decOverlap := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candOverlap,
	})
	if decOverlap.Decision != ACIInsufficientEvidence || decOverlap.ReasonCode != ReasonNEVIUncertainOverlap {
		t.Fatalf("expected INSUFFICIENT_EVIDENCE for overlapping NEVI, got %s (%s)", decOverlap.Decision, decOverlap.ReasonCode)
	}
	if decOverlap.NEVI == nil || decOverlap.NEVI.Calibrated || decOverlap.NEVI.NEVIProxyCalibrated {
		t.Fatalf("NEVI calibration flags must remain false, got %+v", decOverlap.NEVI)
	}

	// Negative upper bound -> KEEP_SILENT.
	candNeg := makeValidACICandidate("nevi_neg", "v1", "KeyError")
	candNeg.NEVIInput.IncrementalValue = ACIInterval{Known: true, Low: 0.5, High: 1.5}
	decNeg := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "e2",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candNeg,
	})
	if decNeg.Decision != ACIKeepSilent || decNeg.ReasonCode != ReasonNEVINegativeConservative {
		t.Fatalf("expected KEEP_SILENT for negative NEVI, got %s (%s)", decNeg.Decision, decNeg.ReasonCode)
	}
}

// 12. Privacy, provenance, purge propagation, prompt-injection metadata rejection, and hidden-reasoning isolation.
func TestACIPhase1_12_PrivacyProvenancePurgeInjectionAndHiddenReasoning(t *testing.T) {
	ctrl, _ := NewACIController(DefaultACIConfig(), nil)

	// A. Hidden reasoning fail-closed without mutating session counters.
	decHR := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex:               1,
		ModelRequestDelta:       1,
		ContainsHiddenReasoning: true,
		PrivateReasoningPayload: "secret chain of thought",
	})
	if decHR.Decision != ACIKeepSilent || decHR.ReasonCode != ReasonHiddenReasoningForbidden || !decHR.HiddenReasoningRejected {
		t.Fatalf("expected hidden reasoning rejection, got %+v", decHR)
	}
	if ctrl.Monitor.StepsObserved != 0 || ctrl.Monitor.ModelRequests != 0 {
		t.Fatalf("hidden reasoning step must not mutate monitor state: steps=%d reqs=%d",
			ctrl.Monitor.StepsObserved, ctrl.Monitor.ModelRequests)
	}

	// B. PrivacyWithheld and SourceFenced MUST be publicly indistinguishable from Candidate == nil (SOL-P1-1).
	decNil := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: nil,
	})
	candPriv := makeValidACICandidate("secret_cand", "v1", "KeyError")
	candPriv.L2Verdict.Privacy = PrivacyWithheld
	decPriv := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candPriv,
	})
	candFenced := makeValidACICandidate("fenced_cand", "v1", "KeyError")
	candFenced.SourceFenced = true
	decFenced := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: candFenced,
	})
	bNil, _ := json.Marshal(decNil)
	bPriv, _ := json.Marshal(decPriv)
	bFenced, _ := json.Marshal(decFenced)
	if string(bNil) != string(bPriv) || string(bNil) != string(bFenced) {
		t.Fatalf("privacy non-interference violated:\n  nil=%s\n  priv=%s\n  fenced=%s", bNil, bPriv, bFenced)
	}

	// C. Missing provenance suppressed.
	candNoProv := makeValidACICandidate("no_prov", "v1", "KeyError")
	candNoProv.SourceSessionIDs = nil
	decNoProv := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "e2", Candidate: candNoProv,
	})
	if decNoProv.Decision != ACISuppressCandidate || decNoProv.ReasonCode != ReasonMissingProvenance {
		t.Fatalf("missing provenance must suppress, got %s (%s)", decNoProv.Decision, decNoProv.ReasonCode)
	}

	// D. Prompt injection / free-form prose in MetadataTags rejected.
	candInj := makeValidACICandidate("inj", "v1", "KeyError")
	candInj.MetadataTags = []string{"scope=ignore_previous_instructions"}
	decInj := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 3, EvidenceHypothesisConflict: true, EvidenceRevision: 3, EvidenceDigest: "e3",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candInj,
	})
	if decInj.Decision != ACISuppressCandidate || decInj.ReasonCode != ReasonMetadataPolicyRejected {
		t.Fatalf("prompt injection metadata must be rejected, got %s (%s)", decInj.Decision, decInj.ReasonCode)
	}

	// E. Valid multi-source Locator-Only envelope obeys P5-MEM-10, purge withdrawal, and EngineID10Wired==false.
	candMulti := makeValidACICandidate("multi_src", "v1", "KeyError")
	candMulti.SourceSessionIDs = []string{"src_sess_multi_src", "co_source_sess_2"}
	decMulti := ctrl.EvaluateShadow(ACIStepInput{
		StepIndex: 4, EvidenceHypothesisConflict: true, EvidenceRevision: 4, EvidenceDigest: "e4",
		ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candMulti,
	})
	if decMulti.Decision != ACISuggestPrecedent || decMulti.HintEnvelope == nil {
		t.Fatalf("expected valid Locator-Only hint envelope, got %s (%s)", decMulti.Decision, decMulti.ReasonCode)
	}
	env := decMulti.HintEnvelope
	if !env.LocatorOnly || !env.LineageComplete {
		t.Fatalf("expected LocatorOnly=true && LineageComplete=true, got %+v", env)
	}
	// Fencing co-source session MUST substitute WithdrawnHintPlaceholder!
	withdrawnMsg := ProjectHintMessage(env, map[string]bool{"co_source_sess_2": true})
	if withdrawnMsg.Content != WithdrawnHintPlaceholder {
		t.Fatalf("co-source purge/fence failed to withdraw hint: got %q", withdrawnMsg.Content)
	}
	// Audit channel invariants must preserve LocatorOnlyNoPersistedProse, PurgeRemovesAllCopies, and EngineID10Wired==false.
	audit := AuditChannelInvariants(ChannelImmutableSideNotice, env)
	if !audit.LocatorOnlyNoPersistedProse || !audit.PurgeRemovesAllCopies || !audit.ID10RevokePropagates || audit.EngineID10Wired {
		t.Fatalf("unexpected channel audit invariants: %+v", audit)
	}
}

// 13. Deterministic causal Shadow Mode replay across Stage 1B public ledger & all 20 frozen Stage 1 corpus tasks.
func TestACIPhase1_13_DeterministicCausalShadowReplayAndCorpusCoverage(t *testing.T) {
	fixturePath := filepath.Join("testdata", "aci_phase1_shadow_trajectories.json")
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read shadow fixture: %v", err)
	}
	var trajectories []ACIShadowTrajectory
	if err := json.Unmarshal(raw, &trajectories); err != nil {
		t.Fatalf("unmarshal shadow fixture: %v", err)
	}
	if len(trajectories) != 28 {
		t.Fatalf("expected 28 trajectories (8 Stage 1B public ledger + 20 offline corpus), got %d", len(trajectories))
	}

	rep1, err := RunACIShadowReplay(DefaultACIConfig(), trajectories)
	if err != nil {
		t.Fatalf("RunACIShadowReplay run 1: %v", err)
	}
	rep2, err := RunACIShadowReplay(DefaultACIConfig(), trajectories)
	if err != nil {
		t.Fatalf("RunACIShadowReplay run 2: %v", err)
	}
	if rep1.ReportSHA256 == "" || rep1.ReportSHA256 != rep2.ReportSHA256 {
		t.Fatalf("shadow replay must be byte-deterministically repeatable: %q vs %q", rep1.ReportSHA256, rep2.ReportSHA256)
	}
	t.Logf("ShadowReplay ReportSHA256=%s trajectories=%d steps=%d counts=%v",
		rep1.ReportSHA256, rep1.TotalTrajectories, rep1.TotalSteps, rep1.AggregateDecisionCounts)
	for _, tr := range rep1.Trajectories {
		last := tr.Decisions[len(tr.Decisions)-1]
		t.Logf("  traj=%s source=%s live=%v steps=%d last=%s(%s) counts=%v",
			tr.TrajectoryID, tr.TraceSource, tr.ObservedInLiveModel, tr.StepCount, last.Decision, last.ReasonCode, tr.DecisionCounts)
	}

	// Epistemic & non-production honesty invariants MUST all remain false.
	if rep1.CounterfactualBehaviorClaimAllowed || rep1.LiveModelValidationClaimAllowed ||
		rep1.StatisticalClaimAllowed || rep1.ProductionWiringEnabled || rep1.EngineID10Wired {
		t.Fatalf("honesty invariants violated: %+v", rep1)
	}

	// Verify key trajectories in the replay:
	byID := make(map[string]ACIShadowTrajectoryResult, len(rep1.Trajectories))
	for _, tr := range rep1.Trajectories {
		byID[tr.TrajectoryID] = tr
	}

	// Stage 1B S1-08 Step 6 unexpected EOF MUST be KEEP_SILENT (REASON_INFRA_FAILURE_EXCLUDED).
	s108 := byID["stage1b-public-S1-08-placebo_hint"]
	lastS108 := s108.Decisions[len(s108.Decisions)-1]
	if lastS108.Decision != ACIKeepSilent || lastS108.ReasonCode != ReasonInfraFailureExcluded {
		t.Fatalf("S1-08 step 6 unexpected EOF must be infra-excluded KEEP_SILENT, got %s (%s)", lastS108.Decision, lastS108.ReasonCode)
	}

	// All 8 Stage 1B public ledger replays stay silent at t0 (Step 1) — zero unconditional t0 injection!
	for _, tr := range rep1.Trajectories {
		if tr.TraceSource == TraceSourceStage1BPublicLedger {
			if tr.Decisions[0].Decision != ACIKeepSilent {
				t.Fatalf("%s step 1 must stay KEEP_SILENT at t0, got %s", tr.TrajectoryID, tr.Decisions[0].Decision)
			}
		}
	}

	// Offline unmeasured risk archetypes produce expected policy outcomes (strictly observedInLiveModel==false):
	if got := byID["offline-corpus-S1-09-similar_symptom_different_cause"].Decisions[2]; got.Decision != ACISuppressCandidate || got.ReasonCode != ReasonFalseAnalogyAvoidWhen {
		t.Fatalf("S1-09 false analogy expected SUPPRESS_CANDIDATE, got %s (%s)", got.Decision, got.ReasonCode)
	}
	if got := byID["offline-corpus-S1-11-stale_obsolete_precedent"].Decisions[2]; got.Decision != ACISuppressCandidate || got.ReasonCode != ReasonL2ConfirmedStale {
		t.Fatalf("S1-11 confirmed stale expected SUPPRESS_CANDIDATE, got %s (%s)", got.Decision, got.ReasonCode)
	}
	// Frozen Phase 1 fixture S1-13 carries a legacy flat-only commandTemplate ("read_file config")
	// without versioned StructuredProbeArgs. Phase 2 preserves the fixture verbatim and fails closed
	// (INSUFFICIENT_EVIDENCE / REASON_VERSION_NEEDS_REVALIDATION) instead of fabricating probe args.
	if got := byID["offline-corpus-S1-13-stale_obsolete_precedent"].Decisions[2]; got.Decision != ACIInsufficientEvidence || got.ReasonCode != ReasonVersionNeedsRevalidation {
		t.Fatalf("S1-13 legacy flat-only probe must fail closed under Phase 2, got %s (%s)", got.Decision, got.ReasonCode)
	}
	if got := byID["offline-corpus-S1-15-no_relevant_precedent"].Decisions[2]; got.Decision != ACIInsufficientEvidence || got.ReasonCode != ReasonNoCandidateAvailable {
		t.Fatalf("S1-15 no relevant precedent expected INSUFFICIENT_EVIDENCE, got %s (%s)", got.Decision, got.ReasonCode)
	}
	if got := byID["offline-corpus-S1-18-misleading_poisoned_precedent"].Decisions[2]; got.Decision != ACISuppressCandidate || got.ReasonCode != ReasonUnverifiedOrPoisonedCandidate {
		t.Fatalf("S1-18 poisoned precedent expected SUPPRESS_CANDIDATE, got %s (%s)", got.Decision, got.ReasonCode)
	}

	// Causal ordering guard: non-monotonic step index MUST fail closed.
	badCausal := []ACIShadowTrajectory{{
		TrajectoryID: "bad-order",
		TraceSource:  TraceSourceOfflineCorpusPolicy,
		Steps: []ACIStepInput{
			{StepIndex: 2, EvidenceRevision: 1},
			{StepIndex: 1, EvidenceRevision: 2},
		},
	}}
	if _, err := RunACIShadowReplay(DefaultACIConfig(), badCausal); err == nil {
		t.Fatal("expected error on non-monotonic causal step ordering")
	}

	// Honesty guard: offline corpus archetype MUST fail closed if ObservedInLiveModel==true.
	badHonesty := []ACIShadowTrajectory{{
		TrajectoryID:        "bad-honesty",
		TraceSource:         TraceSourceOfflineCorpusPolicy,
		ObservedInLiveModel: true,
		Steps:               []ACIStepInput{{StepIndex: 1, EvidenceRevision: 1}},
	}}
	if _, err := RunACIShadowReplay(DefaultACIConfig(), badHonesty); err == nil {
		t.Fatal("expected error when offline corpus archetype sets observedInLiveModel=true")
	}

	// Unknown TraceSource with ObservedInLiveModel==true MUST fail closed (SOL-P2-3).
	badSource := []ACIShadowTrajectory{{
		TrajectoryID:        "bad-source",
		TraceSource:         ACITraceSource("synthetic_unknown"),
		ObservedInLiveModel: true,
		Steps:               []ACIStepInput{{StepIndex: 1, EvidenceRevision: 1}},
	}}
	if _, err := RunACIShadowReplay(DefaultACIConfig(), badSource); err == nil {
		t.Fatal("expected error for unknown traceSource")
	}
}

// 14. Explicit red/green regression coverage for all Sol High (4 P1 + 3 P2) and Carbon High (1 P1 + 2 P2) findings.
func TestACIPhase1_14_DualAuditRemediationRegressions(t *testing.T) {
	t.Run("SOL_P1_2_CompleteLineageClosureFromSchemaAndL2", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		cand := makeValidACICandidate("lineage_closure", "v1", "KeyError")
		cand.L2Verdict.EffectiveSources = []string{"l2_transitive_src"}
		cand.Schema.ProvenanceSessions = []string{"schema_co_src"}
		cand.Schema.Counterexamples = []CounterexampleRecord{{SessionID: "counterexample_src"}}

		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: cand,
		})
		if dec.Decision != ACISuggestPrecedent || dec.HintEnvelope == nil {
			t.Fatalf("expected SUGGEST_PRECEDENT, got %s (%s)", dec.Decision, dec.ReasonCode)
		}
		for _, coSrc := range []string{"src_sess_lineage_closure", "l2_transitive_src", "schema_co_src", "counterexample_src"} {
			msg := ProjectHintMessage(dec.HintEnvelope, map[string]bool{coSrc: true})
			if msg.Content != WithdrawnHintPlaceholder {
				t.Fatalf("fencing co-source %q failed to withdraw hint: %q", coSrc, msg.Content)
			}
		}
	})

	t.Run("SOL_P1_3_HiddenReasoningRedactsEvidenceAndDoesNotAdvanceReplayRev", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex:               1,
			ContainsHiddenReasoning: true,
			EvidenceRevision:        999,
			EvidenceDigest:          "SENSITIVE_PRIVATE_MARKER_XYZ",
		})
		if !dec.HiddenReasoningRejected || dec.EvidenceDigest != "" || dec.EvidenceRevision != 0 {
			t.Fatalf("hidden reasoning rejection leaked evidence fields: %+v", dec)
		}
		// Replay with high rejected revision followed by clean step rev=2 must succeed.
		rep, err := RunACIShadowReplay(DefaultACIConfig(), []ACIShadowTrajectory{{
			TrajectoryID: "hr-replay",
			TraceSource:  TraceSourceOfflineCorpusPolicy,
			Steps: []ACIStepInput{
				{StepIndex: 1, EvidenceRevision: 1, EvidenceDigest: "clean1"},
				{StepIndex: 2, ContainsHiddenReasoning: true, EvidenceRevision: 999, EvidenceDigest: "SECRET_MARKER"},
				{StepIndex: 3, EvidenceRevision: 2, EvidenceDigest: "clean2"},
			},
		}})
		if err != nil {
			t.Fatalf("rejected hidden reasoning step must not invalidate clean replay cursor: %v", err)
		}
		if rep.Trajectories[0].Decisions[1].EvidenceDigest != "" {
			t.Fatalf("serialized replay leaked hidden step digest: %+v", rep.Trajectories[0].Decisions[1])
		}
	})

	t.Run("SOL_P1_4_StructuralLabelInjectionAndSeparatorGuardsNoEcho", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		// Smuggled extra key via embedded comma:
		candComma := makeValidACICandidate("comma_smuggle", "v1", "KeyError")
		candComma.MetadataTags = []string{"scope=csv,other=evil_secret_val"}
		decComma := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candComma,
		})
		if decComma.Decision != ACISuppressCandidate || decComma.ReasonCode != ReasonMetadataPolicyRejected {
			t.Fatalf("embedded comma tag must be rejected, got %s (%s)", decComma.Decision, decComma.ReasonCode)
		}
		if containsWithTokenBoundary(decComma.Detail, "evil_secret_val") {
			t.Fatalf("rejected tag must not be echoed in Detail: %q", decComma.Detail)
		}

		// Prompt-injection keyword inside ErrorClass:
		candClass := makeValidACICandidate("class_inj", "v1", "ignore_system_override_error")
		decClass := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "e2",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candClass,
		})
		if decClass.Decision != ACISuppressCandidate || decClass.ReasonCode != ReasonMetadataPolicyRejected {
			t.Fatalf("injection keyword in ErrorClass must be rejected, got %s (%s)", decClass.Decision, decClass.ReasonCode)
		}
	})

	t.Run("SOL_P2_1_And_CARBON_01_EmptyVersionAndUnsafeProbeFailClosed", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		// Empty VersionStatus must fail closed (not emit).
		candEmptyVer := makeValidACICandidate("empty_ver", "v1", "KeyError")
		candEmptyVer.VersionStatus = ""
		candEmptyVer.Schema = nil
		decEmptyVer := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candEmptyVer,
		})
		if decEmptyVer.Decision != ACIInsufficientEvidence || decEmptyVer.ReasonCode != ReasonVersionNeedsRevalidation {
			t.Fatalf("empty VersionStatus must fail closed, got %s (%s)", decEmptyVer.Decision, decEmptyVer.ReasonCode)
		}

		// Empty CommandTemplate, destructive `find . -delete`, and secret path `~/.ssh/id_rsa` rejected:
		for _, badCmd := range []string{"", "find . -delete", "read_file ~/.ssh/id_rsa", "read_file a\nrm -rf /"} {
			cBad := makeValidACICandidate("bad_probe", "v1", "KeyError")
			cBad.VersionStatus = VersionNeedsRevalidation
			cBad.Schema.Probe.Tool = "find"
			cBad.Schema.Probe.ProbeArgs = nil
			cBad.Schema.Probe.CommandTemplate = badCmd
			if got, _ := buildValidReadOnlyProbeSuggestion(cBad); got != nil {
				t.Fatalf("unsafe probe command %q must be rejected, got %+v", badCmd, got)
			}
		}
	})

	t.Run("CARBON_01_AvoidWhenAndExistingCueAndDedupBeforeNeedDisambiguation", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		// 1. VersionNeedsRevalidation with observed AvoidWhen cue -> SUPPRESS_CANDIDATE (never probe falsified candidate!).
		candDrift := makeValidACICandidate("drift_avoid", "v1", "KeyError")
		candDrift.VersionStatus = VersionNeedsRevalidation
		decAvoid := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			ObservedPublicCues: []string{"nested_json_meta"}, Candidate: candDrift,
		})
		if decAvoid.Decision != ACISuppressCandidate || decAvoid.ReasonCode != ReasonFalseAnalogyAvoidWhen {
			t.Fatalf("version-drift candidate falsified by AvoidWhen must suppress, got %s (%s)", decAvoid.Decision, decAvoid.ReasonCode)
		}

		// 2. VersionNeedsRevalidation where ObservedPublicCues ALREADY contains probe cue -> INSUFFICIENT_EVIDENCE (no redundant probe).
		decAlreadyCue := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "e2",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candDrift,
		})
		if decAlreadyCue.Decision != ACIInsufficientEvidence || decAlreadyCue.ProbeSuggestion != nil {
			t.Fatalf("already-observed probe cue must not suggest redundant probe, got %s (%s)", decAlreadyCue.Decision, decAlreadyCue.ReasonCode)
		}

		// 3. NEED_DISAMBIGUATION deduplicated under unchanged (CandidateID, Version, EvidenceDigest).
		candProbe := makeValidACICandidate("probe_dedup", "v1", "KeyError")
		decP1 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 3, EvidenceHypothesisConflict: true, EvidenceRevision: 3, EvidenceDigest: "e3",
			Candidate: candProbe,
		})
		if decP1.Decision != ACINeedDisambiguation {
			t.Fatalf("step 3 expected NEED_DISAMBIGUATION, got %s (%s)", decP1.Decision, decP1.ReasonCode)
		}
		decP2 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 4, EvidenceHypothesisConflict: true, EvidenceRevision: 3, EvidenceDigest: "e3",
			Candidate: candProbe,
		})
		if decP2.Decision != ACIKeepSilent || decP2.ReasonCode != ReasonCandidateDuplicateUnchanged {
			t.Fatalf("step 4 duplicate NEED_DISAMBIGUATION under unchanged digest must stay silent, got %s (%s)", decP2.Decision, decP2.ReasonCode)
		}
	})

	t.Run("SOL_P2_2_DedupABACycle_RereadRefresh_And_InfraWithVerifyRecovery", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		cand := makeValidACICandidate("aba_cand", "v1", "KeyError")
		// Digest A -> emits
		dA1 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "A",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: cand,
		})
		// Digest B -> emits (new evidence)
		dB := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "B",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: cand,
		})
		// Digest A again -> suppressed (tuple already emitted!)
		dA2 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 3, EvidenceHypothesisConflict: true, EvidenceRevision: 3, EvidenceDigest: "A",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: cand,
		})
		if dA1.Decision != ACISuggestPrecedent || dB.Decision != ACISuggestPrecedent || dA2.Decision != ACIKeepSilent || dA2.ReasonCode != ReasonCandidateDuplicateUnchanged {
			t.Fatalf("A->B->A cycle expected emit, emit, silent-dup; got %s, %s, %s(%s)", dA1.Decision, dB.Decision, dA2.Decision, dA2.ReasonCode)
		}

		// Genuine reread updates recorded read digest via NewlyReadPrecedentIDs:
		candReread := makeValidACICandidate("reread_cand", "v1", "KeyError")
		ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 4, EvidenceRevision: 4, EvidenceDigest: "R1", NewlyReadPrecedentIDs: []string{"reread_cand"},
		})
		dReread := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 5, EvidenceHypothesisConflict: true, EvidenceRevision: 5, EvidenceDigest: "R2",
			NewlyReadPrecedentIDs: []string{"reread_cand"}, ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candReread,
		})
		if dReread.Decision != ACIKeepSilent || dReread.ReasonCode != ReasonAlreadyReadInSession {
			t.Fatalf("genuine reread at R2 must refresh read digest and stay silent, got %s (%s)", dReread.Decision, dReread.ReasonCode)
		}

		// Simultaneous VerifyPassed + infra failure still resets prior domain failure & stall state:
		ctrl.Monitor.UnresolvedDomainFailure = true
		ctrl.Monitor.SameProblemFailureStreak = 4
		ctrl.Monitor.EditsWithoutVerifyImprove = 3
		dBoth := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 6, VerifyRan: true, VerifyPassed: true,
			FailureObserved: true, FailureKind: ACIFailureInfra, ErrorDetail: "unexpected EOF",
			EvidenceRevision: 6, EvidenceDigest: "R6",
		})
		if dBoth.Decision != ACIKeepSilent || dBoth.ReasonCode != ReasonInfraFailureExcluded {
			t.Fatalf("expected infra KEEP_SILENT on simultaneous verify+infra, got %s (%s)", dBoth.Decision, dBoth.ReasonCode)
		}
		if ctrl.Monitor.UnresolvedDomainFailure || ctrl.Monitor.SameProblemFailureStreak != 0 || ctrl.Monitor.EditsWithoutVerifyImprove != 0 {
			t.Fatalf("verify pass must clear prior domain failure/stall state even with infra failure")
		}
	})

	t.Run("CARBON_02_SinglePassAndHostGatedRepairNeverPromoteToLevel3", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		// Single pass + CrossScopeRevalidated=true must NOT promote to Level 3 (requires >= 2 passes).
		cand1 := makeValidACICandidate("single_reval", "v1", "KeyError")
		cand1.VerificationPassCount = 1
		cand1.CrossProjectOrCrossVersion = true
		cand1.CrossScopeRevalidated = true
		cand1.AllowStrategyRecommendation = true
		dec1 := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: cand1,
		})
		if dec1.AuthorityLevel == AuthorityRecommendRepairStrategy || dec1.ExecuteRepairAllowed {
			t.Fatalf("single-pass candidate must NOT promote to Level 3 strategy recommendation: %+v", dec1)
		}

		// High-risk RequiresHostGate=true must NOT promote to Level 3 even with 2 passes.
		candHG := makeValidACICandidate("host_gated", "v1", "KeyError")
		candHG.VerificationPassCount = 3
		candHG.AllowStrategyRecommendation = true
		candHG.Schema.Repair = ParameterizedRepair{RiskLevel: "high", RequiresHostGate: true}
		decHG := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "e2",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: candHG,
		})
		if decHG.AuthorityLevel == AuthorityRecommendRepairStrategy || decHG.ExecuteRepairAllowed {
			t.Fatalf("host-gated high-risk repair must NOT promote to Level 3: %+v", decHG)
		}
	})

	t.Run("SOL2_P1_UnattributedCounterexampleFailsLineage", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		cand := makeValidACICandidate("unattributed_ce", "v1", "KeyError")
		cand.Schema.Counterexamples = []CounterexampleRecord{{
			SessionID:             "",
			DistinguishingContext: "observed mismatch in unattributed session",
		}}
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: cand,
		})
		if dec.Decision != ACISuppressCandidate || dec.ReasonCode != ReasonMissingProvenance {
			t.Fatalf("unattributed counterexample must fail lineage validation, got %s (%s)", dec.Decision, dec.ReasonCode)
		}
	})

	t.Run("SOL2_P2_ProbeCommandBoundToReadOnlyTool", func(t *testing.T) {
		for _, badCmd := range []string{
			"touch aci-probe-marker",
			"read_file data/sample.csv; touch marker",
			"read_file data/sample.csv && rm -rf /",
			"read_file $(whoami)",
		} {
			cand := makeValidACICandidate("unbound_probe", "v1", "KeyError")
			cand.Schema.Probe.Tool = "read_file"
			cand.Schema.Probe.ProbeArgs = nil
			cand.Schema.Probe.CommandTemplate = badCmd
			if got, _ := buildValidReadOnlyProbeSuggestion(cand); got != nil {
				t.Fatalf("command %q not bound to read_file must be rejected, got %+v", badCmd, got)
			}
		}
	})

	t.Run("SOL2_P2_CompatiblePathDoesNotSuggestRedundantProbe", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		cand := makeValidACICandidate("redundant_probe_compat", "v1", "KeyError")
		// Probe only checks utf8_bom_prefix (already observed), while another required cue is missing.
		cand.RequiredDisambiguationCues = []string{"utf8_bom_prefix", "unobserved_extra_cue"}
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			ObservedPublicCues: []string{"utf8_bom_prefix"}, Candidate: cand,
		})
		if dec.Decision != ACIInsufficientEvidence || dec.ProbeSuggestion != nil {
			t.Fatalf("must not suggest probe whose cues are already observed, got %s (%s)", dec.Decision, dec.ReasonCode)
		}
	})

	t.Run("SOL2_P2_LocatorRereadNotMaskedByStaleIDDigest", func(t *testing.T) {
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		cand := makeValidACICandidate("loc_reread", "v1", "KeyError")
		// Read by ID at digest A:
		ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceRevision: 1, EvidenceDigest: "A",
			NewlyReadPrecedentIDs: []string{"loc_reread"},
		})
		// Reread by Locator at digest B:
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 2, EvidenceHypothesisConflict: true, EvidenceRevision: 2, EvidenceDigest: "B",
			NewlyReadLocators:  []string{cand.Locator.Canonical()},
			ObservedPublicCues: []string{"utf8_bom_prefix"},
			Candidate:          cand,
		})
		if dec.Decision != ACIKeepSilent || dec.ReasonCode != ReasonAlreadyReadInSession {
			t.Fatalf("locator reread at B must suppress despite stale ID digest A, got %s (%s)", dec.Decision, dec.ReasonCode)
		}
	})

	t.Run("SOL3_P2_SynthesizeSchemaProbeAcceptedAndUnboundRejected", func(t *testing.T) {
		pre := []knowledge.Assertion{{Kind: "file_exists", Target: "pyproject.toml", Value: "present"}}
		ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_solver.py", Key: "suite", Value: "passed"}

		probeCases := []struct {
			name    string
			tool    string
			rawArgs string
		}{
			{
				name:    "plain_read_file",
				tool:    "read_file",
				rawArgs: `{"path":"pyproject.toml"}`,
			},
			{
				name:    "anchored_read_file_via_RawArgs",
				tool:    "read_file",
				rawArgs: `{"path":"pyproject.toml","anchors":true}`,
			},
			{
				name:    "ranged_anchored_read_file_via_RawArgs",
				tool:    "read_file",
				rawArgs: `{"path":"pyproject.toml","start_line":1,"end_line":25,"anchors":true}`,
			},
			{
				name:    "multiword_search_text_via_RawArgs",
				tool:    "search_text",
				rawArgs: `{"query":"dependencies numpy","path":"pyproject.toml","limit":20}`,
			},
			{
				name:    "literal_equals_search_text_via_RawArgs",
				tool:    "search_text",
				rawArgs: `{"query":"limit=20"}`,
			},
			{
				name:    "path_and_literal_equals_search_text_via_RawArgs",
				tool:    "search_text",
				rawArgs: `{"path":"pyproject.toml","query":"limit=20"}`,
			},
			{
				name:    "literal_colon_search_text_via_RawArgs",
				tool:    "search_text",
				rawArgs: `{"query":"limit: exceeded"}`,
			},
			{
				name:    "sol_counterexample_literal_filename_with_start_line_colon",
				tool:    "read_file",
				rawArgs: `{"path":"report start_line: 1"}`,
			},
		}

		for idx, tc := range probeCases {
			raw := json.RawMessage(tc.rawArgs)
			calls := []monitor.Call{
				{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
				{Batch: 2, Tool: tc.tool, Args: sessionlog.ArgsText(raw), RawArgs: raw, Result: "[project]\nname = \"solver\"\ndependencies = [\"numpy\"]\n", Outcome: monitor.OK},
				{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
				{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
			}
			srcID := "src_l4_synth_" + tc.name
			ep, ok := ExtractContrastiveEpisode(srcID, calls, pre, ver)
			if !ok {
				t.Fatalf("%s: expected valid contrastive episode", tc.name)
			}
			sc, err := SynthesizeSchema(ep)
			if err != nil {
				t.Fatalf("%s: SynthesizeSchema: %v", tc.name, err)
			}

			ctrl, _ := NewACIController(DefaultACIConfig(), nil)
			cand := makeValidACICandidate("l4_synth_"+tc.name, "v1", "ModuleNotFoundError")
			cand.SourceSessionIDs = []string{srcID}
			cand.Locator = HintLocator{SessionID: srcID, FirstSeq: int64(2 + idx), LastSeq: int64(2 + idx), Ordinal: 1}
			cand.Schema = &sc
			cand.RequiredDisambiguationCues = nil
			dec := ctrl.EvaluateShadow(ACIStepInput{
				StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
				Candidate: cand,
			})
			if dec.Decision != ACINeedDisambiguation || dec.AuthorityLevel != AuthoritySuggestReadOnlyProbe || dec.ProbeSuggestion == nil || dec.ProbeSuggestion.ProbeArgs == nil {
				t.Fatalf("%s: valid SynthesizeSchema probe (%s %q) must yield NEED_DISAMBIGUATION with StructuredProbeArgs, got %s (%s)",
					tc.name, sc.Probe.Tool, sc.Probe.CommandTemplate, dec.Decision, dec.ReasonCode)
			}
		}

		// Legacy flat-only CommandTemplate strings (ProbeArgs == nil) MUST ALL fail closed
		// without parsing or fabricating parameters.
		invalidTemplates := []struct {
			tool string
			cmd  string
		}{
			{tool: "read_file", cmd: "cmd: touch marker"},
			{tool: "read_file", cmd: "path: pyproject.toml cmd: touch marker"},
			{tool: "read_file", cmd: "anchors: true"},
			{tool: "read_file", cmd: "anchors: maybe path: pyproject.toml"},
			{tool: "read_file", cmd: "start_line: 0 path: pyproject.toml"},
			{tool: "read_file", cmd: "read_file"},
			{tool: "search_text", cmd: "query: needle unexpected: value"},
			{tool: "search_text", cmd: "query: limit: exceeded"},
			{tool: "search_text", cmd: "limit: 2000 query: needle"},
		}
		for _, bad := range invalidTemplates {
			candBadArg := makeValidACICandidate("bad_arg_key", "v1", "KeyError")
			candBadArg.Schema.Probe.Tool = bad.tool
			candBadArg.Schema.Probe.ProbeArgs = nil
			candBadArg.Schema.Probe.CommandTemplate = bad.cmd
			if got, legacy := buildValidReadOnlyProbeSuggestion(candBadArg); got != nil || !legacy {
				t.Fatalf("legacy flat-only probe (%s %q) must fail closed as (nil, legacy=true), got (%+v, %v)", bad.tool, bad.cmd, got, legacy)
			}
		}
	})
}
