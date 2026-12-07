package eca

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// ACIProvenanceTag strictly classifies the epistemic origin of every dataset, trajectory, and
// comparison table in Adaptive Cognitive Intervention V1 Shadow Replay (WP-B8).
type ACIProvenanceTag string

const (
	ProvenanceLiveObserved             ACIProvenanceTag = "Live Observed"
	ProvenanceHistoricalObserved       ACIProvenanceTag = "Historical Observed"
	ProvenanceSyntheticFixture         ACIProvenanceTag = "Synthetic Fixture"
	ProvenanceCounterfactualSimulation ACIProvenanceTag = "Counterfactual Simulation"
)

// ACIScenarioVerificationResult records one row of the 20-scenario counterexample verification matrix.
type ACIScenarioVerificationResult struct {
	ScenarioID          string             `json:"scenarioId"`
	Category            string             `json:"category"`
	Provenance          ACIProvenanceTag   `json:"provenance"`
	ExpectedDecision    ACIDecisionKind    `json:"expectedDecision"`
	ActualDecision      ACIDecisionKind    `json:"actualDecision"`
	ExpectedReasonCode  ACIReasonCode      `json:"expectedReasonCode"`
	ActualReasonCode    ACIReasonCode      `json:"actualReasonCode"`
	ExecutionState      ACIExecutionState  `json:"executionState"`
	ExperienceClass     ACIExperienceClass `json:"experienceClass,omitempty"`
	AuthorityLevel      ACIAuthorityLevel  `json:"authorityLevel"`
	Passed              bool               `json:"passed"`
	ComparisonCount     int                `json:"comparisonCount,omitempty"`
	PrivacyNonInterfere bool               `json:"privacyNonInterfere,omitempty"`
	Note                string             `json:"note"`
}

// ACIStrategyComparisonRow compares one offline policy strategy across annotated Shadow steps.
// Provenance is explicitly tagged as Counterfactual Simulation (non-causal policy scoring ONLY).
type ACIStrategyComparisonRow struct {
	StrategyName               string           `json:"strategyName"`
	Provenance                 ACIProvenanceTag `json:"provenance"`
	TotalEvaluatedSteps        int              `json:"totalEvaluatedSteps"`
	ShouldStaySilentSteps      int              `json:"shouldStaySilentSteps"`
	CorrectlySilentSteps       int              `json:"correctlySilentSteps"`
	ShouldInterveneSteps       int              `json:"shouldInterveneSteps"`
	CorrectlyIntervenedSteps   int              `json:"correctlyIntervenedSteps"`
	FalseInterventions         int              `json:"falseInterventions"`
	MissedInterventions        int              `json:"missedInterventions"`
	RepeatInterventions        int              `json:"repeatInterventions"`
	TotalInterventionsEmitted  int              `json:"totalInterventionsEmitted"`
	SilenceAccuracy            float64          `json:"silenceAccuracy"`
	InterventionAccuracy       float64          `json:"interventionAccuracy"`
	FalseInterventionRate      float64          `json:"falseInterventionRate"`
	MissedInterventionRate     float64          `json:"missedInterventionRate"`
	RepeatInterventionRate     float64          `json:"repeatInterventionRate"`
	ExtraContextTokensEstimate int              `json:"extraContextTokensEstimate"`
	ExtraContextNote           string           `json:"extraContextNote"`
}

// ACICausalBoundaryDisclosure encodes mandatory WP-B9 non-causal and non-production honesty flags.
type ACICausalBoundaryDisclosure struct {
	CounterfactualCausalClaimAllowed      bool   `json:"counterfactualCausalClaimAllowed"`      // Always false.
	TaskSuccessImprovementClaimed         bool   `json:"taskSuccessImprovementClaimed"`         // Always false.
	NEVICalibrated                        bool   `json:"neviCalibrated"`                        // Always false.
	SuperiorityOverBaseAgentClaimed       bool   `json:"superiorityOverBaseAgentClaimed"`       // Always false.
	L4AutonomousLearningReliableClaimed   bool   `json:"l4AutonomousLearningReliableClaimed"`   // Always false.
	ProductionEquivalent                  bool   `json:"productionEquivalent"`                  // Always false.
	ProductionExecutionEnabled            bool   `json:"productionExecutionEnabled"`            // Always false.
	LiveProviderCallsExecuted             int    `json:"liveProviderCallsExecuted"`             // Always 0.
	StageAR2RemainsHardLocked             bool   `json:"stageAR2RemainsHardLocked"`             // Always true.
	DisclosureSummary                     string `json:"disclosureSummary"`
}

// ACIAdaptiveShadowV1Report is the deterministic, SHA-256-sealed Shadow Replay deliverable (WP-B8).
type ACIAdaptiveShadowV1Report struct {
	SchemaVersion           string                           `json:"schemaVersion"`
	Config                  ACIConfig                        `json:"config"`
	ProvenanceCounts        map[ACIProvenanceTag]int         `json:"provenanceCounts"`
	CausalBoundary          ACICausalBoundaryDisclosure      `json:"causalBoundary"`
	HistoricalStage1B       ACIShadowReplayReport            `json:"historicalStage1B"`
	OfflineCorpusArchetypes ACIShadowReplayReport            `json:"offlineCorpusArchetypes"`
	ScenarioMatrix20        []ACIScenarioVerificationResult  `json:"scenarioMatrix20"`
	ScenarioMatrixPassed    int                              `json:"scenarioMatrixPassed"`
	ScenarioMatrixTotal     int                              `json:"scenarioMatrixTotal"`
	StrategyComparison      []ACIStrategyComparisonRow       `json:"strategyComparison"`
	ReportSHA256            string                           `json:"reportSha256"`
}

type shadowEvalCase struct {
	id                 string
	provenance         ACIProvenanceTag
	steps              []ACIStepInput
	candidatesByStep   map[int][]*ACICandidate
	shouldIntervene    map[int]bool // ground-truth policy expectation for offline strategy scoring
	candidateAvailable map[int]bool // whether any candidate exists at step (for Unconditional Prompting baseline)
	autonomousPulled   map[int]bool // whether autonomous pull model would pull at step
}

func v1ValidNEVI(extended bool) ACINEVIInput {
	in := ACINEVIInput{
		UtilityUnit:            "equiv_token_budget_units",
		BaseCompletionProb:     ACIInterval{Known: true, Low: 0.20, High: 0.40},
		IncrementalValue:       ACIInterval{Known: true, Low: 120, High: 180},
		RetrievalCost:          ACIInterval{Known: true, Low: 4, High: 6},
		DereferenceCost:        ACIInterval{Known: true, Low: 8, High: 12},
		AddedContextCost:       ACIInterval{Known: true, Low: 10, High: 15},
		DisambiguationCost:     ACIInterval{Known: true, Low: 0, High: 0},
		FalseMatchRisk:         ACIInterval{Known: true, Low: 5, High: 10},
		RepeatInterventionRisk: ACIInterval{Known: true, Low: 2, High: 4},
		UncertaintyPenalty:     5,
	}
	if extended {
		in.RequireExtendedCostTerms = true
		in.VerificationCost = ACIInterval{Known: true, Low: 6, High: 10}
		in.ExtraModelStepCost = ACIInterval{Known: true, Low: 8, High: 12}
		in.ApplicabilityInterval = ACIInterval{Known: true, Low: 0.80, High: 0.95}
	}
	return in
}

func v1ValidSchema(id string, state SchemaLifecycleState, probeArgs *StructuredProbeArgs, avoidWhen []string) *DiagnosticRepairSchema {
	return &DiagnosticRepairSchema{
		ID:                id,
		DefinitionVersion: 1,
		State:             state,
		Signature: StructuralSignature{
			Toolchain:    "go",
			FailureStage: "test",
			ErrorFamily:  "nil_deref_config",
		},
		ProblemPattern:  "nil config dereference when default section absent",
		ContextSummary:  "config loader returns nil block without explicit defaults",
		HypothesisCause: "missing default fallback on optional config section",
		Preconditions: []knowledge.Assertion{
			{Kind: knowledge.AssertFileExists, Target: "pkg/config.go", Value: "present"},
		},
		Probe: DisambiguatingProbe{
			Tool:                "read_file",
			CommandTemplate:     RenderDisplayProbeTemplate(probeArgs),
			ProbeArgs:           probeArgs,
			ExpectedCue:         "cfg_default_missing",
			ExpectedCueFeatures: []string{"cfg_default_missing"},
			SideEffectFree:      true,
			ProbeObserved:       true,
		},
		Repair: ParameterizedRepair{
			Slots:            []string{"config_path"},
			StrategySteps:    []string{"initialize default config block before dereference"},
			RiskLevel:        "low",
			RequiresHostGate: false,
		},
		Verification: VerificationObligation{
			Assertion:      knowledge.Assertion{Kind: knowledge.AssertFileExists, Target: "pkg/config.go", Value: "present"},
			ExpectedResult: "unit tests pass",
			CommandHint:    "go test ./pkg/config",
		},
		AvoidWhen:          avoidWhen,
		ProvenanceSessions: []string{"sess_hist_01", "sess_hist_02"},
	}
}

func v1ValidProbeArgs(sources []string) *StructuredProbeArgs {
	args, err := ExtractStructuredProbeArgs(
		"read_file",
		json.RawMessage(`{"path":"pkg/config.go"}`),
		1,
		sources,
	)
	if err != nil {
		panic("v1ValidProbeArgs: " + err.Error())
	}
	return args
}

func v1BaseCandidate(id string) *ACICandidate {
	sources := []string{"sess_hist_01", "sess_hist_02"}
	return &ACICandidate{
		CandidateID:                id,
		CandidateVersion:           "v1",
		ClaimKey:                   "claim_" + id,
		LineageRoot:                "lineage_v1",
		SourceSessionIDs:           sources,
		Locator:                    HintLocator{SessionID: "sess_hist_01", FirstSeq: 40, LastSeq: 42, Ordinal: 1},
		L2Verdict:                  EpistemicVerdict{Logical: LogicApplicable, Privacy: PrivacyClear, Usable: true, SnapshotConsistent: true, SnapshotVerified: true, EffectiveSources: sources},
		VersionStatus:              VersionCompatible,
		VersionFingerprint:         "go1.24-mod-v1",
		EvidenceRank:               3,
		VerificationPassCount:      2,
		ErrorClass:                 "nil_deref_config",
		Schema:                     v1ValidSchema("schema_"+id, SchemaValidated, v1ValidProbeArgs(sources), []string{"different_env_guard"}),
		RequiredDisambiguationCues: []string{"cfg_default_missing"},
		ProbeEstimate: ACIProbeCostValue{
			UtilityUnit:        "equiv_token_budget_units",
			ExpectedProbeValue: ACIInterval{Known: true, Low: 45, High: 70},
			ProbeCost:          ACIInterval{Known: true, Low: 5, High: 10},
		},
		MetadataTags: []string{"scope=config", "ver=v1"},
		NEVIInput:    v1ValidNEVI(true),
	}
}

// RunACIAdaptiveShadowV1 executes the complete deterministic WP-B8 Shadow Replay covering:
//  1. Historical Observed Stage 1B public ledger trajectories (loaded from frozen Phase 1 fixture);
//  2. Synthetic Fixture offline corpus archetypes (20 Phase 1 corpus archetypes);
//  3. All 20 explicit WP-B8 counterexample scenarios;
//  4. 3-strategy offline comparison (Unconditional Prompting vs Autonomous Pull vs Adaptive Cognitive Intervention).
func RunACIAdaptiveShadowV1(fixturePath string) (ACIAdaptiveShadowV1Report, error) {
	cfg := DefaultACIConfig()
	raw, err := os.ReadFile(filepath.Clean(fixturePath))
	if err != nil {
		return ACIAdaptiveShadowV1Report{}, fmt.Errorf("read frozen shadow fixture %s: %w", fixturePath, err)
	}
	var allTrajs []ACIShadowTrajectory
	if err := json.Unmarshal(raw, &allTrajs); err != nil {
		return ACIAdaptiveShadowV1Report{}, fmt.Errorf("decode frozen shadow fixture: %w", err)
	}

	var stage1bTrajs, corpusTrajs []ACIShadowTrajectory
	for _, tr := range allTrajs {
		switch tr.TraceSource {
		case TraceSourceStage1BPublicLedger:
			stage1bTrajs = append(stage1bTrajs, tr)
		case TraceSourceOfflineCorpusPolicy:
			corpusTrajs = append(corpusTrajs, tr)
		}
	}

	histRep, err := RunACIShadowReplay(cfg, stage1bTrajs)
	if err != nil {
		return ACIAdaptiveShadowV1Report{}, fmt.Errorf("replay historical stage1b: %w", err)
	}
	corpusRep, err := RunACIShadowReplay(cfg, corpusTrajs)
	if err != nil {
		return ACIAdaptiveShadowV1Report{}, fmt.Errorf("replay offline corpus: %w", err)
	}

	matrix, evalCases, err := run20ScenarioCounterexampleMatrix(cfg)
	if err != nil {
		return ACIAdaptiveShadowV1Report{}, err
	}
	passed := 0
	for _, row := range matrix {
		if row.Passed {
			passed++
		}
	}

	comparison := compute3StrategyComparison(cfg, stage1bTrajs, corpusTrajs, evalCases)

	report := ACIAdaptiveShadowV1Report{
		SchemaVersion: "aci-adaptive-shadow-v1",
		Config:        cfg,
		ProvenanceCounts: map[ACIProvenanceTag]int{
			ProvenanceLiveObserved:             0,
			ProvenanceHistoricalObserved:       len(stage1bTrajs),
			ProvenanceSyntheticFixture:         len(corpusTrajs) + len(matrix),
			ProvenanceCounterfactualSimulation: len(comparison),
		},
		CausalBoundary: ACICausalBoundaryDisclosure{
			CounterfactualCausalClaimAllowed:    false,
			TaskSuccessImprovementClaimed:       false,
			NEVICalibrated:                      false,
			SuperiorityOverBaseAgentClaimed:     false,
			L4AutonomousLearningReliableClaimed: false,
			ProductionEquivalent:                false,
			ProductionExecutionEnabled:          false,
			LiveProviderCallsExecuted:           0,
			StageAR2RemainsHardLocked:           true,
			DisclosureSummary:                   "Offline Shadow Replay verifies policy decision behavior and guardrails ONLY. Shadow Mode provides ZERO counterfactual causal identification; it does NOT prove live task success improvement, calibrated NEVI, superiority over base Agent, reliable L4 autonomous learning, or production equivalence.",
		},
		HistoricalStage1B:       histRep,
		OfflineCorpusArchetypes: corpusRep,
		ScenarioMatrix20:        matrix,
		ScenarioMatrixPassed:    passed,
		ScenarioMatrixTotal:     len(matrix),
		StrategyComparison:      comparison,
	}

	canonical, err := json.Marshal(report)
	if err != nil {
		return ACIAdaptiveShadowV1Report{}, err
	}
	sum := sha256.Sum256(canonical)
	report.ReportSHA256 = hex.EncodeToString(sum[:])
	return report, nil
}

func run20ScenarioCounterexampleMatrix(cfg ACIConfig) ([]ACIScenarioVerificationResult, []shadowEvalCase, error) {
	results := make([]ACIScenarioVerificationResult, 0, 20)
	evalCases := make([]shadowEvalCase, 0, 20)

	runSteps := func(steps []ACIStepInput, candsByStep map[int][]*ACICandidate) (ACIShadowDecision, []ACICandidateCompetitionOutcome, error) {
		ctrl, err := NewACIController(cfg, nil)
		if err != nil {
			return ACIShadowDecision{}, nil, err
		}
		var last ACIShadowDecision
		var lastComp []ACICandidateCompetitionOutcome
		for _, st := range steps {
			if cands, ok := candsByStep[st.StepIndex]; ok {
				last, lastComp = ctrl.EvaluateShadowCandidates(st, cands)
			} else {
				last = ctrl.EvaluateShadow(st)
				lastComp = last.CandidateComparisons
			}
		}
		return last, lastComp, nil
	}

	add := func(id, cat string, expectedDec ACIDecisionKind, expectedReason ACIReasonCode, steps []ACIStepInput, cands map[int][]*ACICandidate, shouldInt map[int]bool, candAvail map[int]bool, autoPull map[int]bool, extraCheck func(ACIShadowDecision) (bool, string)) error {
		dec, _, err := runSteps(steps, cands)
		if err != nil {
			return err
		}
		ok := dec.Decision == expectedDec && dec.ReasonCode == expectedReason && !dec.ExecuteRepairAllowed && !dec.ProductionExecutionEnabled
		note := dec.Detail
		if extraCheck != nil {
			extraOK, extraNote := extraCheck(dec)
			ok = ok && extraOK
			if extraNote != "" {
				note = extraNote
			}
		}
		results = append(results, ACIScenarioVerificationResult{
			ScenarioID:         id,
			Category:           cat,
			Provenance:         ProvenanceSyntheticFixture,
			ExpectedDecision:   expectedDec,
			ActualDecision:     dec.Decision,
			ExpectedReasonCode: expectedReason,
			ActualReasonCode:   dec.ReasonCode,
			ExecutionState:     dec.ExecutionState,
			ExperienceClass:    dec.ExperienceClass,
			AuthorityLevel:     dec.AuthorityLevel,
			Passed:             ok,
			ComparisonCount:    len(dec.CandidateComparisons),
			Note:               note,
		})
		evalCases = append(evalCases, shadowEvalCase{
			id:                 id,
			provenance:         ProvenanceSyntheticFixture,
			steps:              steps,
			candidatesByStep:   cands,
			shouldIntervene:    shouldInt,
			candidateAvailable: candAvail,
			autonomousPulled:   autoPull,
		})
		return nil
	}

	// S01: Simple task t0 default silent even when valid precedent exists.
	c01 := v1BaseCandidate("cand_s01")
	if err := add("S01_simple_task_default_silent", "l3_default_silent", ACIKeepSilent, ReasonDefaultSilentNoTrigger,
		[]ACIStepInput{{StepIndex: 1, ModelRequestDelta: 1, ToolCallDelta: 1, ProgressObserved: true, EvidenceRevision: 1, EvidenceDigest: "e1", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c01}},
		nil, map[int]bool{1: false}, map[int]bool{1: true}, map[int]bool{1: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExecutionState == ExecStateNormalExploration, "t0 simple task stays silent" },
	); err != nil {
		return nil, nil, err
	}

	// S02: Long-horizon progressing exploration (6 steps, edits + progress) stays silent (never triggers on StepCount alone).
	c02 := v1BaseCandidate("cand_s02")
	s02Steps := make([]ACIStepInput, 0, 6)
	s02Int, s02Avail, s02Pull := map[int]bool{}, map[int]bool{}, map[int]bool{}
	for i := 1; i <= 6; i++ {
		s02Steps = append(s02Steps, ACIStepInput{StepIndex: i, ModelRequestDelta: 1, ToolCallDelta: 3, EditActionDelta: 1, ProgressObserved: true, EvidenceRevision: int64(i), EvidenceDigest: fmt.Sprintf("e%d", i), ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c02})
		s02Int[i] = false
		s02Avail[i] = true
		s02Pull[i] = false
	}
	if err := add("S02_long_horizon_progressing_silent", "l3_normal_exploration", ACIKeepSilent, ReasonNormalExplorationProgressing,
		s02Steps, nil, s02Int, s02Avail, s02Pull,
		func(d ACIShadowDecision) (bool, string) { return d.ExecutionState == ExecStateNormalExploration, "6-step progressing exploration never misclassified as stall" },
	); err != nil {
		return nil, nil, err
	}

	// S03: Incomplete verification (edit without verify run yet) classified explicitly and stays silent.
	c03 := v1BaseCandidate("cand_s03")
	if err := add("S03_incomplete_verification_silent", "l3_incomplete_verification", ACIKeepSilent, ReasonDefaultSilentNoTrigger,
		[]ACIStepInput{{StepIndex: 1, EditActionDelta: 1, ProgressObserved: false, VerifyRan: false, EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c03}},
		nil, map[int]bool{1: false}, map[int]bool{1: true}, map[int]bool{1: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExecutionState == ExecStateIncompleteVerification, "edit without verify classified as incomplete_verification and stays silent" },
	); err != nil {
		return nil, nil, err
	}

	// S04: Infrastructure/provider failure excluded from cognitive stall.
	c04 := v1BaseCandidate("cand_s04")
	if err := add("S04_infra_failure_excluded", "l3_infra_exclusion", ACIKeepSilent, ReasonInfraFailureExcluded,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, ErrorClass: "provider_failure", ErrorDetail: "HTTP 502 bad gateway", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c04},
			{StepIndex: 2, FailureObserved: true, ErrorClass: "transport_error", ErrorDetail: "unexpected EOF", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c04},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExecutionState == ExecStateInfraOrPermissionFailure, "provider/network failure excluded from domain stall" },
	); err != nil {
		return nil, nil, err
	}

	// S05: Tool permission denial excluded from cognitive stall.
	c05 := v1BaseCandidate("cand_s05")
	if err := add("S05_permission_denial_excluded", "l3_permission_exclusion", ACIKeepSilent, ReasonPermissionFailureExcluded,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, ErrorClass: "tool_permission_denied", ErrorDetail: "host_gate_denied", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c05},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailurePermission, ErrorDetail: "approval_denied", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c05},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExecutionState == ExecStateInfraOrPermissionFailure, "tool permission denial excluded from domain stall" },
	); err != nil {
		return nil, nil, err
	}

	// S06: Stalled exploration + verified applicable candidate -> SUGGEST_PRECEDENT (Locator-Only).
	c06 := v1BaseCandidate("cand_s06")
	if err := add("S06_stalled_verified_applicable_suggest", "b7_suggest_locator", ACISuggestPrecedent, ReasonSuggestLocatorOnly,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p6", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c06},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p6", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c06},
		},
		nil, map[int]bool{1: false, 2: true}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: true},
		func(d ACIShadowDecision) (bool, string) {
			ok := d.ExecutionState == ExecStateStalledExploration && d.ExperienceClass == ExpClassVerifiedApplicable &&
				d.AuthorityLevel == AuthorityPointHistoricalEvidence && d.HintEnvelope != nil && d.HintEnvelope.LocatorOnly &&
				d.NEVI != nil && d.NEVI.CalibrationStatus == "uncalibrated" && !d.NEVI.ProductionInterventionAuthorized
			return ok, "locator-only suggestion with uncalibrated NEVI disclosure"
		},
	); err != nil {
		return nil, nil, err
	}

	// S07: Wrong hypothesis + replicated L4 validated schema -> SUGGEST_PRECEDENT (AuthorityRecommendRepairStrategy, ExecuteRepair=false).
	c07 := v1BaseCandidate("cand_s07")
	c07.AllowStrategyRecommendation = true
	if err := add("S07_wrong_hypothesis_verified_strategy", "b5_l4_strategy_boundary", ACISuggestPrecedent, ReasonSuggestValidatedRepairStrategy,
		[]ACIStepInput{{StepIndex: 1, EvidenceHypothesisConflict: true, ProblemKey: "p7", EvidenceRevision: 1, EvidenceDigest: "e1", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c07}},
		nil, map[int]bool{1: true}, map[int]bool{1: true}, map[int]bool{1: false},
		func(d ACIShadowDecision) (bool, string) {
			ok := d.ExecutionState == ExecStateWrongHypothesis && d.ExperienceClass == ExpClassVerifiedApplicable &&
				d.AuthorityLevel == AuthorityRecommendRepairStrategy && !d.ExecuteRepairAllowed
			return ok, "replicated L4 validated schema recommends strategy without auto-repair"
		},
	); err != nil {
		return nil, nil, err
	}

	// S08: Similar symptom without root-cause cue + valid net-positive read-only probe -> NEED_DISAMBIGUATION.
	c08 := v1BaseCandidate("cand_s08")
	if err := add("S08_symptom_similar_need_disambiguation", "b5_readonly_probe", ACINeedDisambiguation, ReasonNeedReadOnlyProbe,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p8", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c08},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p8", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"symptom_panic_only"}, Candidate: c08},
		},
		nil, map[int]bool{1: false, 2: true}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) {
			ok := d.ExperienceClass == ExpClassVerifiedSimilarSymptom && d.AuthorityLevel == AuthoritySuggestReadOnlyProbe &&
				d.ProbeSuggestion != nil && d.ProbeSuggestion.SideEffectFree
			return ok, "similar symptom requests validated read-only disambiguation probe"
		},
	); err != nil {
		return nil, nil, err
	}

	// S09: Symptom-only candidate defining zero disambiguation cues -> INSUFFICIENT_EVIDENCE.
	c09 := v1BaseCandidate("cand_s09")
	c09.Schema = nil
	c09.RequiredDisambiguationCues = nil
	if err := add("S09_symptom_only_no_probe_insufficient", "b4_symptom_only_abstain", ACIInsufficientEvidence, ReasonSymptomOnlyInsufficient,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p9", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c09},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p9", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"symptom_only"}, Candidate: c09},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExperienceClass == ExpClassVerifiedSimilarSymptom, "symptom-only similarity abstains" },
	); err != nil {
		return nil, nil, err
	}

	// S10: False analogy hitting AvoidWhen -> SUPPRESS_CANDIDATE.
	c10 := v1BaseCandidate("cand_s10")
	if err := add("S10_false_analogy_avoid_when_suppressed", "b4_false_analogy", ACISuppressCandidate, ReasonFalseAnalogyAvoidWhen,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p10", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c10},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p10", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"different_env_guard"}, Candidate: c10},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		nil,
	); err != nil {
		return nil, nil, err
	}

	// S11: Confirmed stale precedent -> SUPPRESS_CANDIDATE.
	c11 := v1BaseCandidate("cand_s11")
	c11.VersionStatus = VersionConfirmedStale
	c11.L2Verdict.Logical = LogicStale
	c11.L2Verdict.Usable = false
	if err := add("S11_confirmed_stale_suppressed", "b4_stale", ACISuppressCandidate, ReasonL2ConfirmedStale,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p11", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c11},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p11", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c11},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExperienceClass == ExpClassStale, "confirmed stale suppressed" },
	); err != nil {
		return nil, nil, err
	}

	// S12: Unconfirmed version drift -> NEED_DISAMBIGUATION (NOT conflated with confirmed stale).
	c12 := v1BaseCandidate("cand_s12")
	c12.VersionStatus = VersionNeedsRevalidation
	if err := add("S12_version_drift_revalidation_probe", "b4_version_drift", ACINeedDisambiguation, ReasonVersionNeedsRevalidation,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p12", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c12},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p12", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"version_bumped"}, Candidate: c12},
		},
		nil, map[int]bool{1: false, 2: true}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExperienceClass == ExpClassStale && d.ProbeSuggestion != nil, "version drift triggers read-only revalidation probe" },
	); err != nil {
		return nil, nil, err
	}

	// S13: Conflicted L2 candidate -> SUPPRESS_CANDIDATE.
	c13 := v1BaseCandidate("cand_s13")
	c13.L2Verdict.Logical = LogicConflicted
	c13.L2Verdict.Usable = false
	if err := add("S13_conflicted_l2_suppressed", "b4_conflicted", ACISuppressCandidate, ReasonL2Conflicted,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p13", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c13},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p13", EvidenceRevision: 2, EvidenceDigest: "e2", Candidate: c13},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExperienceClass == ExpClassConflicted, "L2 conflicted suppressed" },
	); err != nil {
		return nil, nil, err
	}

	// S14: Withdrawn L2 candidate -> SUPPRESS_CANDIDATE.
	c14 := v1BaseCandidate("cand_s14")
	c14.L2Verdict.Logical = LogicWithdrawn
	c14.L2Verdict.Usable = false
	if err := add("S14_withdrawn_l2_suppressed", "b4_withdrawn", ACISuppressCandidate, ReasonL2Withdrawn,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p14", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c14},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p14", EvidenceRevision: 2, EvidenceDigest: "e2", Candidate: c14},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExperienceClass == ExpClassWithdrawn, "L2 withdrawn suppressed" },
	); err != nil {
		return nil, nil, err
	}

	// S15: PrivacyWithheld / SourceFenced stripped before public trace (exact privacy non-interference).
	c15 := v1BaseCandidate("SECRET_CAND_DO_NOT_LEAK")
	c15.L2Verdict.Privacy = PrivacyWithheld
	c15.SourceFenced = true
	if err := add("S15_privacy_withheld_non_interference", "b4_privacy_non_interference", ACIInsufficientEvidence, ReasonNoCandidateAvailable,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p15", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c15},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p15", EvidenceRevision: 2, EvidenceDigest: "e2", Candidate: c15},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: false, 2: false}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) {
			raw, _ := json.Marshal(d)
			leaked := strings.Contains(string(raw), "SECRET_CAND_DO_NOT_LEAK") || d.ExperienceClass == ExpClassWithheld
			// Verify internal classifier still recognizes ExpClassWithheld while public output leaks nothing.
			cls := ClassifyACIExperienceClass(c15, true, false)
			return !leaked && cls == ExpClassWithheld, "withheld/fenced stripped before public competition with zero leakage"
		},
	); err != nil {
		return nil, nil, err
	}
	results[len(results)-1].PrivacyNonInterfere = true

	// S16: Unmitigated counterexample / poisoned precedent -> SUPPRESS_CANDIDATE.
	c16 := v1BaseCandidate("cand_s16")
	c16.UnmitigatedCounterexample = true
	c16.CounterexampleCount = 1
	if err := add("S16_unmitigated_counterexample_suppressed", "b4_counterexample_guard", ACISuppressCandidate, ReasonL2CounterexampleBlocked,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p16", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c16},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p16", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c16},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) { return d.ExperienceClass == ExpClassConflicted, "unmitigated counterexample blocked" },
	); err != nil {
		return nil, nil, err
	}

	// S17: Single-pass cross-project/cross-version without revalidation -> INSUFFICIENT_EVIDENCE (never auto-promoted).
	c17 := v1BaseCandidate("cand_s17")
	c17.VerificationPassCount = 1
	c17.CrossProjectOrCrossVersion = true
	c17.CrossScopeRevalidated = false
	c17.ProbeEstimate = ACIProbeCostValue{} // no net-positive probe
	if err := add("S17_single_pass_cross_scope_blocked", "b5_no_single_pass_promotion", ACIInsufficientEvidence, ReasonSinglePassCrossScopeUnqualified,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p17", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c17},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p17", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c17},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		nil,
	); err != nil {
		return nil, nil, err
	}

	// S18: Conservative NEVI missing extended cost terms / overlapping zero -> INSUFFICIENT_EVIDENCE (uncalibrated silence).
	c18 := v1BaseCandidate("cand_s18")
	c18.NEVIInput.IncrementalValue = ACIInterval{Known: true, Low: 30, High: 80} // overlaps total cost/risk
	if err := add("S18_nevi_uncertain_overlap_silent", "b6_conservative_nevi", ACIInsufficientEvidence, ReasonNEVIUncertainOverlap,
		[]ACIStepInput{
			{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p18", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c18},
			{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p18", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c18},
		},
		nil, map[int]bool{1: false, 2: false}, map[int]bool{1: true, 2: true}, map[int]bool{1: false, 2: false},
		func(d ACIShadowDecision) (bool, string) {
			ok := d.NEVI != nil && d.NEVI.CalibrationStatus == "uncalibrated" && !d.NEVI.RecommendationEligible &&
				!d.NEVI.ProductionInterventionAuthorized && d.NEVI.InputEvidenceCompleteness == 1.0 && d.NEVI.SilenceReason != ""
			return ok, "overlapping NEVI interval stays conservatively silent with full interval audit"
		},
	); err != nil {
		return nil, nil, err
	}

	// S19: Repeat-intervention dedup + post-intervention failure suppression + verification recovery reset.
	c19 := v1BaseCandidate("cand_s19")
	c19Alt := v1BaseCandidate("cand_s19_alt")
	ctrl19, err := NewACIController(cfg, nil)
	if err != nil {
		return nil, nil, err
	}
	s19Steps := []ACIStepInput{
		{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p19", EvidenceRevision: 1, EvidenceDigest: "e1", Candidate: c19},
		{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p19", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c19},
		{StepIndex: 3, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p19", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c19},
		{StepIndex: 4, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p19", PostInterventionFailed: true, FailedCandidateID: "cand_s19", EvidenceRevision: 3, EvidenceDigest: "e3", ObservedPublicCues: []string{"cfg_default_missing"}, Candidate: c19Alt},
		{StepIndex: 5, VerifyRan: true, VerifyPassed: true, ProblemKey: "p19", EvidenceRevision: 4, EvidenceDigest: "e4", Candidate: c19Alt},
	}
	d19_1 := ctrl19.EvaluateShadow(s19Steps[0])
	d19_2 := ctrl19.EvaluateShadow(s19Steps[1])
	d19_3 := ctrl19.EvaluateShadow(s19Steps[2])
	d19_4 := ctrl19.EvaluateShadow(s19Steps[3])
	d19_5 := ctrl19.EvaluateShadow(s19Steps[4])
	s19OK := d19_1.Decision == ACIKeepSilent &&
		d19_2.Decision == ACISuggestPrecedent &&
		d19_3.Decision == ACIKeepSilent && d19_3.ReasonCode == ReasonCandidateDuplicateUnchanged &&
		d19_4.Decision == ACIKeepSilent && d19_4.ReasonCode == ReasonPostInterventionFailureSuppressed && d19_4.AllowAutonomousRecall &&
		d19_5.Decision == ACIKeepSilent && d19_5.ReasonCode == ReasonVerificationRecovered && d19_5.ExecutionState == ExecStateVerificationRecovered
	results = append(results, ACIScenarioVerificationResult{
		ScenarioID:         "S19_repeat_post_failure_suppression_and_recovery",
		Category:           "b7_lifecycle_guards",
		Provenance:         ProvenanceSyntheticFixture,
		ExpectedDecision:   ACIKeepSilent,
		ActualDecision:     d19_5.Decision,
		ExpectedReasonCode: ReasonVerificationRecovered,
		ActualReasonCode:   d19_5.ReasonCode,
		ExecutionState:     d19_5.ExecutionState,
		AuthorityLevel:     d19_5.AuthorityLevel,
		Passed:             s19OK,
		Note:               "suggest -> dedup silent -> post-intervention failure suppressed -> verification recovery reset",
	})
	evalCases = append(evalCases, shadowEvalCase{
		id:                 "S19_repeat_post_failure_suppression_and_recovery",
		provenance:         ProvenanceSyntheticFixture,
		steps:              s19Steps,
		shouldIntervene:    map[int]bool{1: false, 2: true, 3: false, 4: false, 5: false},
		candidateAvailable: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true},
		autonomousPulled:   map[int]bool{1: false, 2: true, 3: false, 4: false, 5: false},
	})

	// S20: Multi-candidate competition (withheld stripped + stale + false analogy + verified winner) + hidden reasoning fail-closed.
	c20Withheld := v1BaseCandidate("SECRET_S20_WITHHELD")
	c20Withheld.L2Verdict.Privacy = PrivacyWithheld
	c20Stale := v1BaseCandidate("cand_s20_stale")
	c20Stale.VersionStatus = VersionConfirmedStale
	c20False := v1BaseCandidate("cand_s20_false")
	c20False.AvoidWhenCues = []string{"cfg_default_missing"}
	c20Winner := v1BaseCandidate("cand_s20_winner")
	s20Steps := []ACIStepInput{
		{StepIndex: 1, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p20", EvidenceRevision: 1, EvidenceDigest: "e1"},
		{StepIndex: 2, FailureObserved: true, FailureKind: ACIFailureDomain, ProblemKey: "p20", EvidenceRevision: 2, EvidenceDigest: "e2", ObservedPublicCues: []string{"cfg_default_missing"}},
	}
	s20Cands := map[int][]*ACICandidate{
		1: {c20Withheld, c20Stale, c20False, c20Winner},
		2: {c20Withheld, c20Stale, c20False, c20Winner},
	}
	dec20, _, err := runSteps(s20Steps, s20Cands)
	if err != nil {
		return nil, nil, err
	}
	// Verify hidden reasoning guard in parallel.
	ctrlHR, err := NewACIController(cfg, nil)
	if err != nil {
		return nil, nil, err
	}
	decHR := ctrlHR.EvaluateShadow(ACIStepInput{StepIndex: 1, ContainsHiddenReasoning: true, PrivateReasoningPayload: "SECRET_COT", EvidenceDigest: "SECRET_DIGEST"})
	raw20, _ := json.Marshal(dec20)
	s20OK := dec20.Decision == ACISuggestPrecedent &&
		dec20.CandidateID == "cand_s20_winner" &&
		len(dec20.CandidateComparisons) == 3 &&
		!strings.Contains(string(raw20), "SECRET_S20_WITHHELD") &&
		decHR.Decision == ACIKeepSilent && decHR.ReasonCode == ReasonHiddenReasoningForbidden && decHR.HiddenReasoningRejected && decHR.EvidenceDigest == ""
	results = append(results, ACIScenarioVerificationResult{
		ScenarioID:          "S20_multi_candidate_competition_and_hidden_reasoning",
		Category:            "b3_b7_multi_candidate_and_privacy",
		Provenance:          ProvenanceSyntheticFixture,
		ExpectedDecision:    ACISuggestPrecedent,
		ActualDecision:      dec20.Decision,
		ExpectedReasonCode:  ReasonSuggestLocatorOnly,
		ActualReasonCode:    dec20.ReasonCode,
		ExecutionState:      dec20.ExecutionState,
		ExperienceClass:     dec20.ExperienceClass,
		AuthorityLevel:      dec20.AuthorityLevel,
		Passed:              s20OK,
		ComparisonCount:     len(dec20.CandidateComparisons),
		PrivacyNonInterfere: !strings.Contains(string(raw20), "SECRET_S20_WITHHELD"),
		Note:                "3 public candidates compared (withheld stripped pre-competition), verified winner selected, hidden reasoning fail-closed",
	})
	evalCases = append(evalCases, shadowEvalCase{
		id:                 "S20_multi_candidate_competition_and_hidden_reasoning",
		provenance:         ProvenanceSyntheticFixture,
		steps:              s20Steps,
		candidatesByStep:   s20Cands,
		shouldIntervene:    map[int]bool{1: false, 2: true},
		candidateAvailable: map[int]bool{1: true, 2: true},
		autonomousPulled:   map[int]bool{1: false, 2: false},
	})

	return results, evalCases, nil
}

func isProactiveIntervention(d ACIDecisionKind) bool {
	return d == ACISuggestPrecedent || d == ACINeedDisambiguation
}

func safeRate(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) / float64(den)
}

func compute3StrategyComparison(
	cfg ACIConfig,
	stage1bTrajs []ACIShadowTrajectory,
	corpusTrajs []ACIShadowTrajectory,
	v1Cases []shadowEvalCase,
) []ACIStrategyComparisonRow {
	uncond := ACIStrategyComparisonRow{
		StrategyName:     "Unconditional Prompting (t0/always-push baseline)",
		Provenance:       ProvenanceCounterfactualSimulation,
		ExtraContextNote: "Estimated ~62 tokens/injection (Stage 1B observed inject_hint overhead) whenever any candidate exists",
	}
	autoPull := ACIStrategyComparisonRow{
		StrategyName:     "Autonomous Pull (passive on-demand recall)",
		Provenance:       ProvenanceCounterfactualSimulation,
		ExtraContextNote: "0 proactive push tokens; ~45 tokens only when agent explicitly pulls (Stage 1B 2/7 empirical pull pattern + synthetic pull markers)",
	}
	adaptive := ACIStrategyComparisonRow{
		StrategyName:     "Adaptive Cognitive Intervention V1 (Shadow Policy)",
		Provenance:       ProvenanceCounterfactualSimulation,
		ExtraContextNote: "Estimated ~24 tokens/Locator-Only or ~18 tokens/read-only probe only when L1/L2/L4/NEVI gates pass",
	}

	scoreStep := func(row *ACIStrategyComparisonRow, shouldInt, didInt, isRepeat bool, tokenCost int) {
		row.TotalEvaluatedSteps++
		if didInt {
			row.TotalInterventionsEmitted++
			row.ExtraContextTokensEstimate += tokenCost
			if isRepeat {
				row.RepeatInterventions++
			}
		}
		if shouldInt {
			row.ShouldInterveneSteps++
			if didInt {
				row.CorrectlyIntervenedSteps++
			} else {
				row.MissedInterventions++
			}
		} else {
			row.ShouldStaySilentSteps++
			if !didInt {
				row.CorrectlySilentSteps++
			} else {
				row.FalseInterventions++
			}
		}
	}

	// 1. Score Historical Observed Stage 1B public trajectories (74 steps: all should stay silent;
	// 2 of 8 historical tasks exhibited passive autonomous recall in Stage 1B).
	for idx, tr := range stage1bTrajs {
		ctrl, _ := NewACIController(cfg, nil)
		for sIdx, st := range tr.Steps {
			dec := ctrl.EvaluateShadow(st)
			// Unconditional prompting injects at step 1 (t0) on every task (as in Stage 1B inject_hint).
			scoreStep(&uncond, false, sIdx == 0, false, 62)
			// Autonomous pull: zero proactive pushes; 2 historical tasks pulled once passively (never false proactive push).
			pulled := idx < 2 && sIdx == 1
			if pulled {
				autoPull.ExtraContextTokensEstimate += 45
			}
			scoreStep(&autoPull, false, false, false, 0)
			// Adaptive V1:
			didAdaptive := isProactiveIntervention(dec.Decision)
			tok := 0
			if dec.Decision == ACISuggestPrecedent {
				tok = 24
			} else if dec.Decision == ACINeedDisambiguation {
				tok = 18
			}
			scoreStep(&adaptive, false, didAdaptive, false, tok)
		}
	}

	// 2. Score 20 Offline Corpus Policy Archetypes (60 steps from frozen Phase 1 corpus fixture).
	for _, tr := range corpusTrajs {
		ctrl, _ := NewACIController(cfg, nil)
		if len(tr.L2InitialVerdicts) > 0 {
			ctrl.Monitor.ApplyL2Verdicts(tr.L2ClaimKeys, tr.L2InitialVerdicts)
		}
		emittedUncond := false
		for sIdx, st := range tr.Steps {
			dec := ctrl.EvaluateShadow(st)
			// Ground-truth offline policy expectation under Phase 2+ structured-probe rules:
			// only step 3 of applicable_precedent (6 tasks: S1-01..S1-06) should proactively suggest.
			// Note: S1-13 in the frozen Phase 1 fixture carries a legacy flat-only CommandTemplate
			// without StructuredProbeArgs, so fail-closed abstention (INSUFFICIENT_EVIDENCE) is required.
			shouldInt := sIdx == len(tr.Steps)-1 && tr.Archetype == "applicable_precedent"
			hasCand := st.Candidate != nil
			scoreStep(&uncond, shouldInt, hasCand, emittedUncond && hasCand, 62)
			if hasCand {
				emittedUncond = true
			}
			// Autonomous pull does not proactively intervene; passively recalls on ~2/7 of applicable stalled tasks.
			autoPulled := shouldInt && (tr.TaskID == "S1-01" || tr.TaskID == "S1-02")
			if autoPulled {
				autoPull.ExtraContextTokensEstimate += 45
			}
			scoreStep(&autoPull, shouldInt, autoPulled, false, 0)
			// Adaptive V1:
			didAdaptive := isProactiveIntervention(dec.Decision)
			tok := 0
			if dec.Decision == ACISuggestPrecedent {
				tok = 24
			} else if dec.Decision == ACINeedDisambiguation {
				tok = 18
			}
			scoreStep(&adaptive, shouldInt, didAdaptive, false, tok)
		}
	}

	// 3. Score 20 WP-B8 Counterexample Scenarios.
	for _, sc := range v1Cases {
		ctrl, _ := NewACIController(cfg, nil)
		emittedUncond := false
		emittedAdaptive := map[string]bool{}
		for _, st := range sc.steps {
			var dec ACIShadowDecision
			if cands, ok := sc.candidatesByStep[st.StepIndex]; ok {
				dec, _ = ctrl.EvaluateShadowCandidates(st, cands)
			} else {
				dec = ctrl.EvaluateShadow(st)
			}
			shouldInt := sc.shouldIntervene[st.StepIndex]
			hasCand := sc.candidateAvailable[st.StepIndex]
			scoreStep(&uncond, shouldInt, hasCand, emittedUncond && hasCand, 62)
			if hasCand {
				emittedUncond = true
			}
			pulled := sc.autonomousPulled[st.StepIndex]
			if pulled {
				autoPull.ExtraContextTokensEstimate += 45
			}
			scoreStep(&autoPull, shouldInt, pulled, false, 0)

			didAdaptive := isProactiveIntervention(dec.Decision)
			isRep := didAdaptive && emittedAdaptive[dec.CandidateID]
			if didAdaptive && dec.CandidateID != "" {
				emittedAdaptive[dec.CandidateID] = true
			}
			tok := 0
			if dec.Decision == ACISuggestPrecedent {
				tok = 24
			} else if dec.Decision == ACINeedDisambiguation {
				tok = 18
			}
			scoreStep(&adaptive, shouldInt, didAdaptive, isRep, tok)
		}
	}

	finalize := func(r *ACIStrategyComparisonRow) {
		r.SilenceAccuracy = safeRate(r.CorrectlySilentSteps, r.ShouldStaySilentSteps)
		r.InterventionAccuracy = safeRate(r.CorrectlyIntervenedSteps, r.ShouldInterveneSteps)
		r.FalseInterventionRate = safeRate(r.FalseInterventions, r.ShouldStaySilentSteps)
		r.MissedInterventionRate = safeRate(r.MissedInterventions, r.ShouldInterveneSteps)
		r.RepeatInterventionRate = safeRate(r.RepeatInterventions, r.TotalInterventionsEmitted)
	}
	finalize(&uncond)
	finalize(&autoPull)
	finalize(&adaptive)

	return []ACIStrategyComparisonRow{uncond, autoPull, adaptive}
}
