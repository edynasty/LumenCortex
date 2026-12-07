package eca

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

// ACIDecisionKind enumerates the explainable Shadow Mode policy decisions for ACI Phase 1.
type ACIDecisionKind string

const (
	ACIKeepSilent           ACIDecisionKind = "KEEP_SILENT"
	ACIInsufficientEvidence ACIDecisionKind = "INSUFFICIENT_EVIDENCE"
	ACISuppressCandidate    ACIDecisionKind = "SUPPRESS_CANDIDATE"
	ACINeedDisambiguation   ACIDecisionKind = "NEED_DISAMBIGUATION"
	ACISuggestPrecedent     ACIDecisionKind = "SUGGEST_PRECEDENT"
)

// ACIAuthorityLevel strictly separates the four cognitive authority tiers (ACI-03).
// ACI Phase 1 NEVER grants AuthorityExecuteRepair; actual tool execution remains gated by Core.
type ACIAuthorityLevel string

const (
	AuthorityNone                    ACIAuthorityLevel = "NONE"
	AuthorityPointHistoricalEvidence ACIAuthorityLevel = "POINT_HISTORICAL_EVIDENCE"
	AuthoritySuggestReadOnlyProbe    ACIAuthorityLevel = "SUGGEST_READ_ONLY_PROBE"
	AuthorityRecommendRepairStrategy ACIAuthorityLevel = "RECOMMEND_REPAIR_STRATEGY"
	AuthorityExecuteRepair           ACIAuthorityLevel = "EXECUTE_REPAIR_CORE_ONLY"
)

// ACIReasonCode provides deterministic, machine-auditable explanations for every ACI decision.
type ACIReasonCode string

const (
	ReasonDefaultSilentNoTrigger            ACIReasonCode = "REASON_DEFAULT_SILENT_NO_TRIGGER"
	ReasonHiddenReasoningForbidden          ACIReasonCode = "REASON_HIDDEN_REASONING_FORBIDDEN"
	ReasonInfraFailureExcluded              ACIReasonCode = "REASON_INFRA_FAILURE_EXCLUDED"
	ReasonPermissionFailureExcluded         ACIReasonCode = "REASON_PERMISSION_FAILURE_EXCLUDED"
	ReasonNormalExplorationProgressing      ACIReasonCode = "REASON_NORMAL_EXPLORATION_PROGRESSING"
	ReasonIncompleteVerificationPending     ACIReasonCode = "REASON_INCOMPLETE_VERIFICATION_PENDING"
	ReasonVerificationRecovered             ACIReasonCode = "REASON_VERIFICATION_RECOVERED"
	ReasonPostInterventionFailureSuppressed ACIReasonCode = "REASON_POST_INTERVENTION_FAILURE_SUPPRESSED"
	ReasonNoCandidateAvailable              ACIReasonCode = "REASON_NO_CANDIDATE_AVAILABLE"
	ReasonPrivacyWithheld                   ACIReasonCode = "REASON_PRIVACY_WITHHELD"
	ReasonMissingProvenance                 ACIReasonCode = "REASON_MISSING_PROVENANCE"
	ReasonL2Withdrawn                       ACIReasonCode = "REASON_L2_WITHDRAWN"
	ReasonL2Conflicted                      ACIReasonCode = "REASON_L2_CONFLICTED"
	ReasonL2ContestedUnverified             ACIReasonCode = "REASON_L2_CONTESTED_UNVERIFIED"
	ReasonL2CounterexampleBlocked           ACIReasonCode = "REASON_L2_COUNTEREXAMPLE_BLOCKED"
	ReasonL2ConfirmedStale                  ACIReasonCode = "REASON_L2_CONFIRMED_STALE"
	ReasonVersionNeedsRevalidation          ACIReasonCode = "REASON_VERSION_NEEDS_REVALIDATION"
	ReasonUnverifiedOrPoisonedCandidate     ACIReasonCode = "REASON_UNVERIFIED_OR_POISONED_CANDIDATE"
	ReasonSinglePassCrossScopeUnqualified   ACIReasonCode = "REASON_SINGLE_PASS_NOT_CROSS_SCOPE_QUALIFIED"
	ReasonL2NotUsable                       ACIReasonCode = "REASON_L2_NOT_USABLE"
	ReasonCandidateDuplicateUnchanged       ACIReasonCode = "REASON_CANDIDATE_DUPLICATE_UNCHANGED_EVIDENCE"
	ReasonAlreadyReadInSession              ACIReasonCode = "REASON_ALREADY_READ_IN_SESSION"
	ReasonFalseAnalogyAvoidWhen             ACIReasonCode = "REASON_FALSE_ANALOGY_AVOID_WHEN"
	ReasonSymptomOnlyInsufficient           ACIReasonCode = "REASON_SYMPTOM_ONLY_INSUFFICIENT"
	ReasonNeedReadOnlyProbe                 ACIReasonCode = "REASON_NEED_READONLY_PROBE"
	ReasonLegacyProbeNeedsRevalidation      ACIReasonCode = "REASON_LEGACY_PROBE_NEEDS_REVALIDATION"
	ReasonDisambiguationInsufficient        ACIReasonCode = "REASON_DISAMBIGUATION_EVIDENCE_INSUFFICIENT"
	ReasonNEVIUnknownOrInsufficient         ACIReasonCode = "REASON_NEVI_UNKNOWN_OR_INSUFFICIENT"
	ReasonNEVINegativeConservative          ACIReasonCode = "REASON_NEVI_NEGATIVE_CONSERVATIVE"
	ReasonNEVIUncertainOverlap              ACIReasonCode = "REASON_NEVI_UNCERTAIN_OVERLAP"
	ReasonMetadataPolicyRejected            ACIReasonCode = "REASON_METADATA_POLICY_REJECTED"
	ReasonSuggestLocatorOnly                ACIReasonCode = "REASON_SUGGEST_LOCATOR_ONLY"
	ReasonSuggestValidatedRepairStrategy    ACIReasonCode = "REASON_SUGGEST_VALIDATED_REPAIR_STRATEGY"
)

// ACIExecutionState explicitly separates the six public execution states (WP-B2).
type ACIExecutionState string

const (
	ExecStateNormalExploration        ACIExecutionState = "normal_exploration"
	ExecStateStalledExploration       ACIExecutionState = "stalled_exploration"
	ExecStateWrongHypothesis          ACIExecutionState = "wrong_hypothesis"
	ExecStateInfraOrPermissionFailure ACIExecutionState = "infra_or_permission_failure"
	ExecStateIncompleteVerification   ACIExecutionState = "incomplete_verification"
	ExecStateVerificationRecovered    ACIExecutionState = "verification_recovered"
)

// ACIExperienceClass explicitly classifies all seven L2 candidate experience states (WP-B4).
type ACIExperienceClass string

const (
	ExpClassVerifiedApplicable     ACIExperienceClass = "verified_applicable"
	ExpClassVerifiedSimilarSymptom ACIExperienceClass = "verified_similar_symptom"
	ExpClassStale                  ACIExperienceClass = "stale"
	ExpClassConflicted             ACIExperienceClass = "conflicted"
	ExpClassWithdrawn              ACIExperienceClass = "withdrawn"
	ExpClassWithheld               ACIExperienceClass = "withheld"
	ExpClassUnknown                ACIExperienceClass = "unknown"
)

// ACIVersionStatus distinguishes confirmed version incompatibility from unconfirmed version drift (ACI-04).
// Version change MUST NOT be equated automatically with confirmed invalidation.
type ACIVersionStatus string

const (
	VersionCompatible        ACIVersionStatus = "compatible"
	VersionConfirmedStale    ACIVersionStatus = "confirmed_stale"
	VersionNeedsRevalidation ACIVersionStatus = "needs_revalidation"
	VersionUnknown           ACIVersionStatus = "unknown"
)

// ACINEVIStatus classifies conservative interval net-benefit outcomes (ACI-02).
type ACINEVIStatus string

const (
	NEVIStatusUnknown              ACINEVIStatus = "unknown"
	NEVIStatusConservativeNegative ACINEVIStatus = "conservative_negative"
	NEVIStatusUncertainOverlap     ACINEVIStatus = "uncertain_overlap"
	NEVIStatusConservativePositive ACINEVIStatus = "conservative_positive"
)

// ACIInterval represents a conservative [Low, High] numerical range in a single explicit unit.
type ACIInterval struct {
	Known bool    `json:"known"`
	Low   float64 `json:"low"`
	High  float64 `json:"high"`
}

// Valid reports whether the interval is known, finite, and ordered (Low <= High).
func (iv ACIInterval) Valid() bool {
	if !iv.Known {
		return false
	}
	if math.IsNaN(iv.Low) || math.IsInf(iv.Low, 0) || math.IsNaN(iv.High) || math.IsInf(iv.High, 0) {
		return false
	}
	return iv.Low <= iv.High
}

// ValidNonNegative reports whether the interval is valid and strictly >= 0.
func (iv ACIInterval) ValidNonNegative() bool {
	return iv.Valid() && iv.Low >= 0
}

// ValidProbability reports whether the interval is valid and lies inside [0, 1].
func (iv ACIInterval) ValidProbability() bool {
	return iv.Valid() && iv.Low >= 0 && iv.High <= 1
}

// ACINEVIInput carries explicit, caller-supplied interval estimates in ONE unified utility unit.
// ACI Phase 1 intentionally provides NO fabricated probability tables or hardcoded dollar constants:
// omitted or invalid intervals fail closed to NEVIStatusUnknown (conservative silence).
type ACINEVIInput struct {
	// UtilityUnit names the single shared scalar unit for all value/cost/risk intervals
	// (for example "equiv_token_budget_units"). Required and non-empty.
	UtilityUnit string `json:"utilityUnit"`

	// BaseCompletionProb is the estimated autonomous completion probability interval [0, 1].
	BaseCompletionProb ACIInterval `json:"baseCompletionProb"`

	// IncrementalValue is the marginal expected value of intervention ABOVE autonomous baseline
	// (expressed in UtilityUnit, avoiding double-counting with BaseCompletionProb).
	IncrementalValue ACIInterval `json:"incrementalValue"`

	// Mutually exclusive direct cost intervals (all >= 0 in UtilityUnit):
	RetrievalCost      ACIInterval `json:"retrievalCost"`
	DereferenceCost    ACIInterval `json:"dereferenceCost"`
	AddedContextCost   ACIInterval `json:"addedContextCost"`
	DisambiguationCost ACIInterval `json:"disambiguationCost"`
	// Optional WP-B6 extended cost terms & applicability interval (when Known==true or RequireExtendedCostTerms==true):
	VerificationCost         ACIInterval `json:"verificationCost,omitempty"`
	ExtraModelStepCost       ACIInterval `json:"extraModelStepCost,omitempty"`
	ApplicabilityInterval    ACIInterval `json:"applicabilityInterval,omitempty"`
	RequireExtendedCostTerms bool        `json:"requireExtendedCostTerms,omitempty"`

	// Risk loss intervals (all >= 0 in UtilityUnit):
	FalseMatchRisk         ACIInterval `json:"falseMatchRisk"`
	RepeatInterventionRisk ACIInterval `json:"repeatInterventionRisk"`

	// UncertaintyPenalty is an optional non-negative conservative margin (>= 0 in UtilityUnit).
	UncertaintyPenalty float64 `json:"uncertaintyPenalty"`

	// Sunk-cost guards preventing double-counting when a cost was already paid or avoided:
	RetrievalAlreadyPaid           bool `json:"retrievalAlreadyPaid,omitempty"`
	DereferenceAvoidedAlreadyRead  bool `json:"dereferenceAvoidedAlreadyRead,omitempty"`
	DisambiguationUsedExistingInfo bool `json:"disambiguationUsedExistingInfo,omitempty"`
}

// ACINEVIResult is the auditable output of conservative interval net-benefit evaluation.
type ACINEVIResult struct {
	Status                           ACINEVIStatus `json:"status"`
	UtilityUnit                      string        `json:"utilityUnit,omitempty"`
	NetLow                           float64       `json:"netLow"`
	NetHigh                          float64       `json:"netHigh"`
	TotalCostRiskLow                 float64       `json:"totalCostRiskLow"`
	TotalCostRiskHigh                float64       `json:"totalCostRiskHigh"`
	Calibrated                       bool          `json:"calibrated"`                       // Always false in V1.
	CalibrationStatus                string        `json:"calibrationStatus"`                // Always "uncalibrated" in V1.
	ProductionInterventionAuthorized bool          `json:"productionInterventionAuthorized"` // Always false in V1.
	NEVIProxyCalibrated              bool          `json:"neviProxyCalibrated"`              // Preserves L3 NEVIProxyScore uncalibrated status.
	InputEvidenceCompleteness        float64       `json:"inputEvidenceCompleteness"`
	MissingInputs                    []string      `json:"missingInputs,omitempty"`
	ApplicabilityInterval            ACIInterval   `json:"applicabilityInterval,omitempty"`
	CostInterval                     ACIInterval   `json:"costInterval,omitempty"`
	RiskInterval                     ACIInterval   `json:"riskInterval,omitempty"`
	RecommendationEligible           bool          `json:"recommendationEligible"`
	SilenceReason                    string        `json:"silenceReason,omitempty"`
	Detail                           string        `json:"detail"`
}

// EvaluateACINEVI computes a conservative net-benefit interval without fabricated constants
// or double-counting. Missing, malformed, or overlapping intervals fail closed (silent).
func EvaluateACINEVI(in ACINEVIInput) ACINEVIResult {
	res := ACINEVIResult{
		Status:                           NEVIStatusUnknown,
		UtilityUnit:                      strings.TrimSpace(in.UtilityUnit),
		Calibrated:                       false,
		CalibrationStatus:                "uncalibrated",
		ProductionInterventionAuthorized: false,
		NEVIProxyCalibrated:              false,
		RecommendationEligible:           false,
	}

	retrieval := in.RetrievalCost
	if in.RetrievalAlreadyPaid {
		retrieval = ACIInterval{Known: true, Low: 0, High: 0}
	}
	deref := in.DereferenceCost
	if in.DereferenceAvoidedAlreadyRead {
		deref = ACIInterval{Known: true, Low: 0, High: 0}
	}
	disambig := in.DisambiguationCost
	if in.DisambiguationUsedExistingInfo {
		disambig = ACIInterval{Known: true, Low: 0, High: 0}
	}

	var missing []string
	totalRequired := 10 // utilityUnit, baseCompletionProb, incrementalValue, uncertaintyPenalty, 4 direct costs, 2 risk terms
	validCount := 0
	if res.UtilityUnit == "" {
		missing = append(missing, "utilityUnit")
	} else {
		validCount++
	}
	if !in.BaseCompletionProb.ValidProbability() {
		missing = append(missing, "baseCompletionProb")
	} else {
		validCount++
	}
	if !in.IncrementalValue.Valid() {
		missing = append(missing, "incrementalValue")
	} else {
		validCount++
	}
	if math.IsNaN(in.UncertaintyPenalty) || math.IsInf(in.UncertaintyPenalty, 0) || in.UncertaintyPenalty < 0 {
		missing = append(missing, "uncertaintyPenalty")
	} else {
		validCount++
	}

	directTerms := []struct {
		name string
		iv   ACIInterval
	}{
		{"retrievalCost", retrieval},
		{"dereferenceCost", deref},
		{"addedContextCost", in.AddedContextCost},
		{"disambiguationCost", disambig},
	}
	if in.RequireExtendedCostTerms || in.VerificationCost.Known {
		totalRequired++
		directTerms = append(directTerms, struct {
			name string
			iv   ACIInterval
		}{"verificationCost", in.VerificationCost})
	}
	if in.RequireExtendedCostTerms || in.ExtraModelStepCost.Known {
		totalRequired++
		directTerms = append(directTerms, struct {
			name string
			iv   ACIInterval
		}{"extraModelStepCost", in.ExtraModelStepCost})
	}
	if in.RequireExtendedCostTerms || in.ApplicabilityInterval.Known {
		totalRequired++
		if !in.ApplicabilityInterval.ValidProbability() {
			missing = append(missing, "applicabilityInterval")
		} else {
			validCount++
			res.ApplicabilityInterval = in.ApplicabilityInterval
		}
	}

	riskTerms := []struct {
		name string
		iv   ACIInterval
	}{
		{"falseMatchRisk", in.FalseMatchRisk},
		{"repeatInterventionRisk", in.RepeatInterventionRisk},
	}

	var directLow, directHigh float64
	for _, term := range directTerms {
		if !term.iv.ValidNonNegative() {
			missing = append(missing, term.name)
		} else {
			validCount++
			directLow += term.iv.Low
			directHigh += term.iv.High
		}
	}
	var riskLow, riskHigh float64
	for _, term := range riskTerms {
		if !term.iv.ValidNonNegative() {
			missing = append(missing, term.name)
		} else {
			validCount++
			riskLow += term.iv.Low
			riskHigh += term.iv.High
		}
	}

	if totalRequired > 0 {
		res.InputEvidenceCompleteness = float64(validCount) / float64(totalRequired)
	}
	if len(missing) > 0 {
		res.MissingInputs = missing
		res.Detail = fmt.Sprintf("missing or invalid NEVI inputs: %s", strings.Join(missing, ", "))
		res.SilenceReason = res.Detail
		return res
	}

	costLow := directLow + riskLow
	costHigh := directHigh + riskHigh
	if math.IsNaN(costLow) || math.IsInf(costLow, 0) || math.IsNaN(costHigh) || math.IsInf(costHigh, 0) {
		res.Detail = "non-finite aggregate cost/risk interval"
		res.SilenceReason = res.Detail
		return res
	}

	// If an explicit ApplicabilityInterval is supplied, conservatively weight IncrementalValue by
	// [appLow, appHigh] (positive value scaled down by appLow on lower bound and up by appHigh on upper).
	valLow := in.IncrementalValue.Low
	valHigh := in.IncrementalValue.High
	if in.ApplicabilityInterval.Known {
		if valLow >= 0 {
			valLow *= in.ApplicabilityInterval.Low
		} else {
			valLow *= in.ApplicabilityInterval.High
		}
		if valHigh >= 0 {
			valHigh *= in.ApplicabilityInterval.High
		} else {
			valHigh *= in.ApplicabilityInterval.Low
		}
	}

	netLow := valLow - (costHigh + in.UncertaintyPenalty)
	netHigh := valHigh - costLow
	if math.IsNaN(netLow) || math.IsInf(netLow, 0) || math.IsNaN(netHigh) || math.IsInf(netHigh, 0) {
		res.Detail = "non-finite net benefit interval"
		res.SilenceReason = res.Detail
		return res
	}

	res.CostInterval = ACIInterval{Known: true, Low: directLow, High: directHigh}
	res.RiskInterval = ACIInterval{Known: true, Low: riskLow, High: riskHigh + in.UncertaintyPenalty}
	res.TotalCostRiskLow = costLow
	res.TotalCostRiskHigh = costHigh + in.UncertaintyPenalty
	res.NetLow = netLow
	res.NetHigh = netHigh

	switch {
	case netHigh <= 0:
		res.Status = NEVIStatusConservativeNegative
		res.Detail = "upper bound of net benefit is non-positive"
		res.SilenceReason = res.Detail
	case netLow <= 0:
		res.Status = NEVIStatusUncertainOverlap
		res.Detail = "conservative lower bound of net benefit is non-positive; defaulting silent"
		res.SilenceReason = res.Detail
	default:
		res.Status = NEVIStatusConservativePositive
		res.RecommendationEligible = true
		res.Detail = "conservative lower bound of net benefit is strictly positive (uncalibrated Shadow estimate)"
	}
	return res
}

// ACIProbeCostValue evaluates whether suggesting an extra read-only disambiguation probe is
// justified when existing public evidence is insufficient (ACI-03).
type ACIProbeCostValue struct {
	UtilityUnit        string      `json:"utilityUnit"`
	ExpectedProbeValue ACIInterval `json:"expectedProbeValue"`
	ProbeCost          ACIInterval `json:"probeCost"`
}

// ConservativePositive reports whether the probe value lower bound strictly exceeds probe cost upper bound.
func (p ACIProbeCostValue) ConservativePositive() bool {
	if strings.TrimSpace(p.UtilityUnit) == "" {
		return false
	}
	if !p.ExpectedProbeValue.ValidNonNegative() || !p.ProbeCost.ValidNonNegative() {
		return false
	}
	return p.ExpectedProbeValue.Low > p.ProbeCost.High
}

// ACIConfig holds explicit, UNCALIBRATED Phase 1 research defaults for adaptive triggering and delivery.
// None of these values are frozen universal laws; callers must treat them as research defaults.
type ACIConfig struct {
	SameProblemFailureThreshold  int     `json:"sameProblemFailureThreshold"`
	RepeatedStrategyThreshold    int     `json:"repeatedStrategyThreshold"`
	EditsWithoutImproveThreshold int     `json:"editsWithoutImproveThreshold"`
	StallNoProgressSteps         int     `json:"stallNoProgressSteps"`
	LowBudgetThresholdRatio      float64 `json:"lowBudgetThresholdRatio"`
	MaxHintMetadataTags          int     `json:"maxHintMetadataTags"`
	Calibrated                   bool    `json:"calibrated"`
}

// DefaultACIConfig returns conservative uncalibrated Phase 1 research defaults.
func DefaultACIConfig() ACIConfig {
	return ACIConfig{
		SameProblemFailureThreshold:  2,
		RepeatedStrategyThreshold:    2,
		EditsWithoutImproveThreshold: 2,
		StallNoProgressSteps:         3,
		LowBudgetThresholdRatio:      0.35,
		MaxHintMetadataTags:          6,
		Calibrated:                   false,
	}
}

// Validate checks configuration bounds and guarantees Calibrated remains honest.
func (c ACIConfig) Validate() error {
	if c.SameProblemFailureThreshold < 1 {
		return errors.New("aci config: SameProblemFailureThreshold must be >= 1")
	}
	if c.RepeatedStrategyThreshold < 1 {
		return errors.New("aci config: RepeatedStrategyThreshold must be >= 1")
	}
	if c.EditsWithoutImproveThreshold < 1 {
		return errors.New("aci config: EditsWithoutImproveThreshold must be >= 1")
	}
	if c.StallNoProgressSteps < 1 {
		return errors.New("aci config: StallNoProgressSteps must be >= 1")
	}
	if math.IsNaN(c.LowBudgetThresholdRatio) || c.LowBudgetThresholdRatio < 0 || c.LowBudgetThresholdRatio > 1 {
		return errors.New("aci config: LowBudgetThresholdRatio must be within [0, 1]")
	}
	if c.MaxHintMetadataTags < 0 || c.MaxHintMetadataTags > 16 {
		return errors.New("aci config: MaxHintMetadataTags must be within [0, 16]")
	}
	return nil
}

// ACIFailureKind explicitly separates infrastructure/provider/transport failures and tool permission
// denials from domain failures (ACI-01 / WP-B2).
type ACIFailureKind string

const (
	ACIFailureNone       ACIFailureKind = ""
	ACIFailureInfra      ACIFailureKind = "infra"
	ACIFailurePermission ACIFailureKind = "permission"
	ACIFailureDomain     ACIFailureKind = "domain"
)

var permissionFailureTokens = []string{
	"tool_permission_denied",
	"permission denied",
	"approval_denied",
	"denied_by_policy",
	"policy denied",
	"host_gate_denied",
	"forbidden_by_policy",
}

var infraFailureTokens = []string{
	"unexpected eof",
	"transport_error",
	"transport error",
	"connection reset",
	"connection refused",
	"broken pipe",
	"tls handshake",
	"context deadline exceeded",
	"i/o timeout",
	"gateway timeout",
	"bad gateway",
	"service unavailable",
	"rate limit exceeded",
	"rate_limit_exceeded",
	"too many requests",
	"http 429",
	"http 500",
	"http 502",
	"http 503",
	"http 504",
	"provider_failure",
	"provider_billing_unconfirmed",
	"sandbox_unavailable",
	"auth_failed",
	"http 401",
	"http 403",
}

// ClassifyACIFailure separates infrastructure/transport/provider failures from domain failures.
// Infrastructure failures MUST NEVER trigger domain experience intervention (ACI-01).
// Explicit ACIFailureInfra or ACIFailureDomain classifications are respected directly; substring
// classification runs only when FailureKind is unspecified (ACIFailureNone), preventing domain
// code assertions (such as a unit test on a "rate limiter") from being misclassified as infra.
func ClassifyACIFailure(explicit ACIFailureKind, errorClass, errorDetail string) ACIFailureKind {
	if explicit == ACIFailureInfra {
		return ACIFailureInfra
	}
	if explicit == ACIFailurePermission {
		return ACIFailurePermission
	}
	if explicit == ACIFailureDomain {
		return ACIFailureDomain
	}
	combined := strings.ToLower(strings.TrimSpace(errorClass) + " " + strings.TrimSpace(errorDetail))
	for _, tok := range permissionFailureTokens {
		if strings.Contains(combined, tok) {
			return ACIFailurePermission
		}
	}
	for _, tok := range infraFailureTokens {
		if strings.Contains(combined, tok) {
			return ACIFailureInfra
		}
	}
	if strings.TrimSpace(errorClass) != "" || strings.TrimSpace(errorDetail) != "" {
		return ACIFailureDomain
	}
	return ACIFailureNone
}

// ACICandidate captures one candidate precedent/schema evaluated by ACI using existing L1/L2/L4 structures.
type ACICandidate struct {
	CandidateID      string      `json:"candidateId"`
	CandidateVersion string      `json:"candidateVersion"`
	ClaimKey         string      `json:"claimKey,omitempty"`
	LineageRoot      string      `json:"lineageRoot"`
	SourceSessionIDs []string    `json:"sourceSessionIds"`
	SourceFenced     bool        `json:"sourceFenced,omitempty"`
	FenceEpoch       uint64      `json:"fenceEpoch,omitempty"`
	Locator          HintLocator `json:"locator"`

	// L2 Epistemic state (reusing eca/l2_epistemic.go).
	L2Verdict          EpistemicVerdict `json:"l2Verdict"`
	VersionStatus      ACIVersionStatus `json:"versionStatus"`
	VersionFingerprint string           `json:"versionFingerprint,omitempty"`
	EvidenceRank       int              `json:"evidenceRank,omitempty"`

	// Verification, counterexample & poisoning boundaries (ACI-04 / WP-B4).
	Poisoned                   bool `json:"poisoned,omitempty"`
	UnmitigatedCounterexample  bool `json:"unmitigatedCounterexample,omitempty"`
	CounterexampleCount        int  `json:"counterexampleCount,omitempty"`
	VerificationPassCount      int  `json:"verificationPassCount"`
	CrossProjectOrCrossVersion bool `json:"crossProjectOrCrossVersion,omitempty"`
	CrossScopeRevalidated      bool `json:"crossScopeRevalidated,omitempty"`

	// L4 Disambiguation & Schema guardrails (reusing eca/l4_learning.go).
	ErrorClass                  string                  `json:"errorClass"`
	Schema                      *DiagnosticRepairSchema `json:"schema,omitempty"`
	RequiredDisambiguationCues  []string                `json:"requiredDisambiguationCues,omitempty"`
	AvoidWhenCues               []string                `json:"avoidWhenCues,omitempty"`
	ContradictingCues           []string                `json:"contradictingCues,omitempty"`
	ProbeEstimate               ACIProbeCostValue       `json:"probeEstimate,omitempty"`
	AllowStrategyRecommendation bool                    `json:"allowStrategyRecommendation,omitempty"`

	// Bounded non-prose structured metadata tags (validated strictly by ValidStructuralLabel + allowlist).
	MetadataTags []string `json:"metadataTags,omitempty"`

	// Explicit unified-unit interval NEVI input (ACI-02).
	NEVIInput ACINEVIInput `json:"neviInput"`
}

// ACIObservationState explicitly distinguishes observed truth, observed falsity, and unobservable/missing
// records so missing historical data NEVER masquerades as zero-value negative observations (ACI-P2-02).
type ACIObservationState string

const (
	ObsUnknown ACIObservationState = "UNKNOWN"
	ObsTrue    ACIObservationState = "OBSERVED_TRUE"
	ObsFalse   ACIObservationState = "OBSERVED_FALSE"
)

// ACIFieldAudit documents the exact provenance, observability, causal boundary, uncertainty, and
// privacy scope for one field of an ACIStepInput extracted from real public records (ACI-P2-02).
type ACIFieldAudit struct {
	Field               string `json:"field"`
	AuthoritativeSource string `json:"authoritativeSource"`
	ExtractionRule      string `json:"extractionRule"`
	Observable          bool   `json:"observable"`
	Status              string `json:"status"` // "OBSERVED" | "UNKNOWN" | "MISSING_RECORD"
	CommittedBoundary   string `json:"committedBoundary"`
	UncertaintyNote     string `json:"uncertaintyNote,omitempty"`
	PrivacyScope        string `json:"privacyScope"`
}

// ACIStepEvidenceAudit attaches machine-auditable source mapping to one converted ACIStepInput.
type ACIStepEvidenceAudit struct {
	SessionID         string          `json:"sessionId"`
	BatchIndex        int             `json:"batchIndex"`
	MaxCommittedSeq   int64           `json:"maxCommittedSeq"`
	TaskStateVersion  int64           `json:"taskStateVersion"`
	CommittedAtUTC    string          `json:"committedAtUtc,omitempty"`
	Fields            []ACIFieldAudit `json:"fields"`
}

// ACIStepInput contains strictly public, causal observations up to the current step.
// Future outcomes, hidden verifiers, and hidden model reasoning are structurally excluded.
type ACIStepInput struct {
	StepIndex                  int    `json:"stepIndex"`
	TimestampUTC               string `json:"timestampUtc,omitempty"`
	ModelRequestDelta          int    `json:"modelRequestDelta"`
	ToolCallDelta              int    `json:"toolCallDelta"`
	EditActionDelta            int    `json:"editActionDelta"`
	ProgressObserved           bool   `json:"progressObserved"`
	VerifyRan                  bool   `json:"verifyRan"`
	VerifyPassed               bool   `json:"verifyPassed"`
	VerifyImproved             bool   `json:"verifyImproved"`
	EvidenceHypothesisConflict bool   `json:"evidenceHypothesisConflict,omitempty"`

	// Explicit tri-state observation semantics (ACI-P2-02): when populated, distinguishes
	// OBSERVED_FALSE ("no progress / no failure") from UNKNOWN ("cannot observe / missing record").
	ProgressState       ACIObservationState `json:"progressState,omitempty"`
	FailureState        ACIObservationState `json:"failureState,omitempty"`
	VerifyRanState      ACIObservationState `json:"verifyRanState,omitempty"`
	VerifyPassedState   ACIObservationState `json:"verifyPassedState,omitempty"`
	VerifyImprovedState ACIObservationState `json:"verifyImprovedState,omitempty"`

	// Machine-auditable source mapping produced by the Phase 2 public evidence adapter.
	EvidenceAudit *ACIStepEvidenceAudit `json:"evidenceAudit,omitempty"`

	// Failure classification (ACI-01: infra vs permission vs domain strictly separated).
	FailureObserved          bool           `json:"failureObserved"`
	FailureKind              ACIFailureKind `json:"failureKind,omitempty"`
	PermissionDeniedObserved bool           `json:"permissionDeniedObserved,omitempty"`
	ProblemKey               string         `json:"problemKey,omitempty"`
	ErrorClass          string         `json:"errorClass,omitempty"`
	ErrorDetail         string         `json:"errorDetail,omitempty"`
	StrategyFingerprint string         `json:"strategyFingerprint,omitempty"`

	// Finite budget observation (explicit BudgetKnown prevents zero-value mis-triggering).
	BudgetKnown          bool    `json:"budgetKnown,omitempty"`
	BudgetRemainingRatio float64 `json:"budgetRemainingRatio,omitempty"`

	// Public evidence state & causal revision (ACI-03 / ACI-04 / ACI-05).
	EvidenceRevision int64  `json:"evidenceRevision"`
	EvidenceDigest   string `json:"evidenceDigest"`
	// RelevantEvidenceDigest hashes strictly the diagnostic facts (error class, problem key,
	// observed public cues, verification recovery, and read precedents) without advancing on
	// repeated failed retries, so dedup and post-intervention suppression hold under real transcripts.
	RelevantEvidenceDigest  string   `json:"relevantEvidenceDigest,omitempty"`
	ObservedPublicCues      []string `json:"observedPublicCues,omitempty"`
	// NewlyReadPrecedentIDs / NewlyReadLocators record precedents actively read during this step,
	// updating the session's recorded read digest to the current evidence state.
	NewlyReadPrecedentIDs []string `json:"newlyReadPrecedentIds,omitempty"`
	NewlyReadLocators     []string `json:"newlyReadLocators,omitempty"`
	// AlreadyReadPrecedentIDs / AlreadyReadLocators record cumulative precedents known to have been
	// read earlier in the session without overwriting an existing read digest.
	AlreadyReadPrecedentIDs []string `json:"alreadyReadPrecedentIds,omitempty"`
	AlreadyReadLocators     []string `json:"alreadyReadLocators,omitempty"`

	// Hidden-reasoning fail-closed guard (ACI Phase 1 hard boundary).
	ContainsHiddenReasoning bool   `json:"containsHiddenReasoning,omitempty"`
	PrivateReasoningPayload string `json:"privateReasoningPayload,omitempty"`

	// Post-intervention failure suppression signal (WP-B2 / B7):
	// When true, an immediately preceding intervention failed to resolve the problem,
	// triggering proactive suppression until verification recovers or new resolving evidence arrives.
	PostInterventionFailed bool   `json:"postInterventionFailed,omitempty"`
	FailedCandidateID      string `json:"failedCandidateId,omitempty"`
	FailedCandidateVersion string `json:"failedCandidateVersion,omitempty"`

	// Candidate under consideration at this step (nil when no candidate matched).
	Candidate *ACICandidate `json:"candidate,omitempty"`
}

// ACIProbeSuggestion describes a read-only disambiguation probe recommendation (Level 2 authority).
// ProbeArgs is the validated, versioned, provenance-bound machine authority; CommandTemplate is display-only.
type ACIProbeSuggestion struct {
	Tool                string               `json:"tool"`
	ProbeArgs           *StructuredProbeArgs `json:"probeArgs"`
	CommandTemplate     string               `json:"commandTemplate"` // display-only summary
	ExpectedCue         string               `json:"expectedCue"`
	ExpectedCueFeatures []string             `json:"expectedCueFeatures"`
	SideEffectFree      bool                 `json:"sideEffectFree"`
}

// ACIShadowDecision is the complete, explainable Shadow Mode output for one causal step.
type ACIShadowDecision struct {
	StepIndex                  int                              `json:"stepIndex"`
	ExecutionState             ACIExecutionState                `json:"executionState,omitempty"`
	Decision                   ACIDecisionKind                  `json:"decision"`
	ReasonCode                 ACIReasonCode                    `json:"reasonCode"`
	AuthorityLevel             ACIAuthorityLevel                `json:"authorityLevel"`
	ExecuteRepairAllowed       bool                             `json:"executeRepairAllowed"`       // Always false in ACI.
	ProductionExecutionEnabled bool                             `json:"productionExecutionEnabled"` // Always false in Shadow V1.
	AllowAutonomousRecall      bool                             `json:"allowAutonomousRecall"`      // Always true in ACI.
	TriggerReasons             []string                         `json:"triggerReasons,omitempty"`
	CandidateID                string                           `json:"candidateId,omitempty"`
	CandidateVersion           string                           `json:"candidateVersion,omitempty"`
	ExperienceClass            ACIExperienceClass               `json:"experienceClass,omitempty"`
	EvidenceRevision           int64                            `json:"evidenceRevision"`
	EvidenceDigest             string                           `json:"evidenceDigest,omitempty"`
	DisambiguationViaExisting  bool                             `json:"disambiguationViaExisting,omitempty"`
	DereferenceRequired        bool                             `json:"dereferenceRequired,omitempty"`
	HiddenReasoningRejected    bool                             `json:"hiddenReasoningRejected,omitempty"`
	NEVI                       *ACINEVIResult                   `json:"nevi,omitempty"`
	ProbeSuggestion            *ACIProbeSuggestion              `json:"probeSuggestion,omitempty"`
	HintEnvelope               *CognitiveHintEnvelope           `json:"hintEnvelope,omitempty"`
	MetadataTags               []string                         `json:"metadataTags,omitempty"`
	CandidateComparisons       []ACICandidateCompetitionOutcome `json:"candidateComparisons,omitempty"`
	Detail                     string                           `json:"detail"`
}

var allowedACIMetadataKeys = map[string]bool{
	"scope":     true,
	"ver":       true,
	"cue":       true,
	"avoid":     true,
	"check":     true,
	"kind":      true,
	"rev":       true,
	"lifecycle": true,
}

var forbiddenMetadataInjectionSubstrings = []string{
	"ignore",
	"override",
	"system",
	"assistant",
	"execute",
	"bypass",
	"shell",
	"eval",
	"exec",
	"curl",
	"wget",
	"rm_rf",
	"prompt",
	"instruction",
}

var reSafeMetadataTokenValue = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,64}$`)

// isSafeACIMetadataToken validates a single non-prose metadata value (or class token) against
// embedded separators (',' / '=') and prompt-injection substrings without echoing raw input.
func isSafeACIMetadataToken(val string) bool {
	if !reSafeMetadataTokenValue.MatchString(val) {
		return false
	}
	lower := strings.ToLower(val)
	for _, bad := range forbiddenMetadataInjectionSubstrings {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	return true
}

// ValidateACIMetadataTags enforces P5-MEM-10 non-prose structural labeling and prompt-injection guards
// on bounded applicability metadata attached alongside Locator-Only hints (ACI-05).
// Rejected input is NEVER echoed in error messages.
func ValidateACIMetadataTags(tags []string, maxTags int) ([]string, error) {
	if len(tags) > maxTags {
		return nil, errors.New("aci metadata: tag count exceeds configured maximum")
	}
	clean := make([]string, 0, len(tags))
	for _, raw := range tags {
		if raw == "" || !ValidStructuralLabel(raw) {
			return nil, errors.New("aci metadata: tag rejected by structural label guard")
		}
		// Forbid embedded commas or multiple '=' so a single tag cannot smuggle unapproved fields.
		if strings.Contains(raw, ",") {
			return nil, errors.New("aci metadata: tag rejected due to embedded separator")
		}
		k, v, ok := strings.Cut(raw, "=")
		if !ok || !allowedACIMetadataKeys[k] || strings.Contains(v, "=") || !isSafeACIMetadataToken(v) {
			return nil, errors.New("aci metadata: tag rejected by allowlist or prompt-injection guard")
		}
		if !slices.Contains(clean, raw) {
			clean = append(clean, raw)
		}
	}
	slices.Sort(clean)
	return clean, nil
}
