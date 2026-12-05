package eca

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// NEVIModeControlledExploration is an explicit, research-only experimental exploration mode
// (ACI-P3-03). It NEVER represents calibrated NEVI and is hard-blocked from production wiring.
// Existing NEVIModeUncalibratedReal remains the default conservative silent mode unchanged.
const NEVIModeControlledExploration ACINEVIPolicyMode = "CONTROLLED_EXPLORATION_UNCALIBRATED"

// CalibrationSplitID strictly isolates development calibration data from independent holdout
// validation data and historical benchmark corpora (Stage 1, TB2).
type CalibrationSplitID string

const (
	CalibrationSplitDev      CalibrationSplitID = "dev_calibration"
	CalibrationSplitHoldout  CalibrationSplitID = "validation_holdout"
	CalibrationSplitStage1   CalibrationSplitID = "stage1_pilot"
	CalibrationSplitTB2      CalibrationSplitID = "tb2_benchmark"
)

// ExplorationArm identifies the four mutually exclusive experimental treatment assignments in
// controlled calibration exploration (strictly separating active intervention, autonomous pull,
// no-memory baseline, and trigger-matched placebo).
type ExplorationArm string

const (
	ArmNoMemoryControl       ExplorationArm = "no_memory_control"
	ArmAutonomousPull        ExplorationArm = "autonomous_pull"
	ArmACIExplore            ExplorationArm = "aci_explore"
	ArmTriggerMatchedPlacebo ExplorationArm = "trigger_matched_placebo"
)

var (
	ErrExplorationForbiddenInProduction = errors.New("nevi calibration: controlled exploration is strictly forbidden in production mode")
	ErrExplorationSplitNotAllowed       = errors.New("nevi calibration: controlled exploration is permitted ONLY on dev_calibration split")
	ErrExplorationPropensityInvalid     = errors.New("nevi calibration: exploration propensity must be finite and strictly within [0.20, 0.80]")
	ErrCalibrationSplitContamination    = errors.New("nevi calibration: non-dev_calibration split record rejected fail-closed (holdout/stage1/tb2 leakage blocked)")
	ErrCalibrationRecordInvalid         = errors.New("nevi calibration: invalid propensity, metric, or missing outcome record")
)

// ControlledExplorationConfig defines the pre-registered randomization and safety bounds for
// dev-split NEVI cold-start exploration (ACI-P3-03).
type ControlledExplorationConfig struct {
	ResearchOnly        bool               `json:"researchOnly"`
	ProductionMode      bool               `json:"productionMode"` // MUST be false
	SplitID             CalibrationSplitID `json:"splitId"`        // MUST be dev_calibration
	RandomizationSeed   string             `json:"randomizationSeed"`
	ExplorePropensity   float64            `json:"explorePropensity"`   // P(ArmACIExplore | eligible), bounded in [0.20, 0.80]
	PlaceboPropensity   float64            `json:"placeboPropensity"`   // P(ArmTriggerMatchedPlacebo | eligible)
	PullPropensity      float64            `json:"pullPropensity"`      // P(ArmAutonomousPull | eligible)
	NoMemoryPropensity  float64            `json:"noMemoryPropensity"`  // P(ArmNoMemoryControl | eligible)
	MaxHintMetadataTags int                `json:"maxHintMetadataTags"` // defaults to 4
}

// DefaultControlledExplorationConfig returns a balanced 4-arm pre-registered randomization design
// (0.25 each across No-Memory, Autonomous-Pull, ACI-Explore, Trigger-Matched-Placebo) restricted
// strictly to research-only dev_calibration.
func DefaultControlledExplorationConfig(seed string) ControlledExplorationConfig {
	return ControlledExplorationConfig{
		ResearchOnly:        true,
		ProductionMode:      false,
		SplitID:             CalibrationSplitDev,
		RandomizationSeed:   seed,
		ExplorePropensity:   0.25,
		PlaceboPropensity:   0.25,
		PullPropensity:      0.25,
		NoMemoryPropensity:  0.25,
		MaxHintMetadataTags: 4,
	}
}

// Validate enforces production firewall, dev-split isolation, and positivity/overlap bounds.
func (c ControlledExplorationConfig) Validate() error {
	if c.ProductionMode || !c.ResearchOnly {
		return ErrExplorationForbiddenInProduction
	}
	if c.SplitID != CalibrationSplitDev {
		return fmt.Errorf("%w: got=%q", ErrExplorationSplitNotAllowed, c.SplitID)
	}
	if strings.TrimSpace(c.RandomizationSeed) == "" {
		return errors.New("nevi calibration: randomizationSeed is required for pre-registered assignment")
	}
	for _, p := range []float64{c.ExplorePropensity, c.PlaceboPropensity, c.PullPropensity, c.NoMemoryPropensity} {
		if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
			return ErrExplorationPropensityInvalid
		}
	}
	if c.ExplorePropensity < 0.20 || c.ExplorePropensity > 0.80 {
		return fmt.Errorf("%w: explorePropensity=%.4f", ErrExplorationPropensityInvalid, c.ExplorePropensity)
	}
	// Require positive control mass (AutonomousPull + NoMemoryControl) to preserve an un-intervened baseline.
	if c.PullPropensity+c.NoMemoryPropensity < 0.20 {
		return fmt.Errorf("%w: baseline control propensity %.4f < 0.20", ErrExplorationPropensityInvalid, c.PullPropensity+c.NoMemoryPropensity)
	}
	sum := c.ExplorePropensity + c.PlaceboPropensity + c.PullPropensity + c.NoMemoryPropensity
	if math.Abs(sum-1.0) > 1e-6 {
		return fmt.Errorf("%w: arm propensities must sum to 1.0, got %.6f", ErrExplorationPropensityInvalid, sum)
	}
	return nil
}

// ControlledExplorationDecision records an auditable pre-treatment eligibility check and arm
// assignment for one candidate intervention opportunity.
type ControlledExplorationDecision struct {
	Eligible                 bool               `json:"eligible"`
	IneligibleReason         string             `json:"ineligibleReason,omitempty"`
	NEVIMode                 ACINEVIPolicyMode  `json:"neviMode"`
	NEVICalibrated           bool               `json:"neviCalibrated"`          // ALWAYS false in exploration mode
	ExplorationOnly          bool               `json:"explorationOnly"`         // ALWAYS true
	ProductionWiringEnabled  bool               `json:"productionWiringEnabled"` // ALWAYS false
	SplitID                  CalibrationSplitID `json:"splitId"`
	TaskID                   string             `json:"taskId"`
	StepIndex                int                `json:"stepIndex"`
	StratumKey               string             `json:"stratumKey"`
	PreTreatmentStateDigest  string             `json:"preTreatmentStateDigest"`
	AssignedArm              ExplorationArm     `json:"assignedArm,omitempty"`
	AssignmentPropensity     float64            `json:"assignmentPropensity,omitempty"`
	CandidateID              string             `json:"candidateId,omitempty"`
	CandidateVersion         string             `json:"candidateVersion,omitempty"`
	ProposedAuthorityLevel   ACIAuthorityLevel  `json:"proposedAuthorityLevel"`
	EmitInterventionPayload  bool               `json:"emitInterventionPayload"`
	EmitPlaceboPayload       bool               `json:"emitPlaceboPayload"`
	AutonomousRecallAllowed  bool               `json:"autonomousRecallAllowed"`
	ExecuteRepairAllowed     bool               `json:"executeRepairAllowed"` // ALWAYS false
}

// EvaluateControlledExplorationOpportunity checks whether a step evaluated under conservative
// NEVIModeUncalibratedReal passed ALL hard gates (privacy/fencing, L2, L4, applicability, dedup,
// and Gate 8 metadata/prompt-injection validation) and was blocked SOLELY by uncalibrated NEVI.
// Only then does it assign a pre-registered randomized exploration arm with logged propensity.
func EvaluateControlledExplorationOpportunity(
	cfg ControlledExplorationConfig,
	taskID string,
	stratumKey string,
	step GroundedStepResult,
	candidate *GroundedPrecedent,
) (ControlledExplorationDecision, error) {
	if err := cfg.Validate(); err != nil {
		return ControlledExplorationDecision{}, err
	}
	out := ControlledExplorationDecision{
		NEVIMode:                NEVIModeControlledExploration,
		NEVICalibrated:          false,
		ExplorationOnly:         true,
		ProductionWiringEnabled: false,
		SplitID:                 cfg.SplitID,
		TaskID:                  strings.TrimSpace(taskID),
		StepIndex:               step.StepIndex,
		StratumKey:              strings.TrimSpace(stratumKey),
		PreTreatmentStateDigest: step.StepInput.EvidenceDigest,
		ProposedAuthorityLevel:  AuthorityNone,
		AutonomousRecallAllowed: true,
		ExecuteRepairAllowed:    false,
	}

	if out.TaskID == "" || out.StratumKey == "" || out.PreTreatmentStateDigest == "" {
		out.IneligibleReason = "missing_task_stratum_or_pretreatment_digest"
		return out, nil
	}
	if step.NEVIMode != NEVIModeUncalibratedReal {
		out.IneligibleReason = "must_enter_from_uncalibrated_real_hard_gate_check"
		return out, nil
	}
	if !step.L2SnapshotConsistent {
		out.IneligibleReason = "l2_snapshot_inconsistent_fail_closed"
		return out, nil
	}
	if step.Decision.Decision != ACIInsufficientEvidence || step.Decision.ReasonCode != ReasonNEVIUnknownOrInsufficient {
		out.IneligibleReason = fmt.Sprintf("blocked_by_hard_gate:%s(%s)", step.Decision.Decision, step.Decision.ReasonCode)
		return out, nil
	}
	if candidate == nil || candidate.CandidateID == "" || candidate.Poisoned || candidate.VersionStatus == VersionConfirmedStale {
		out.IneligibleReason = "invalid_poisoned_or_stale_candidate"
		return out, nil
	}
	if candidate.CandidateID != step.Decision.CandidateID || candidate.CandidateVersion != step.Decision.CandidateVersion {
		out.IneligibleReason = "candidate_identity_mismatch"
		return out, nil
	}
	maxTags := cfg.MaxHintMetadataTags
	if maxTags <= 0 {
		maxTags = 4
	}
	cleanTags, err := ValidateACIMetadataTags(candidate.MetadataTags, maxTags)
	if err != nil {
		out.IneligibleReason = "gate8_metadata_policy_rejected"
		return out, nil
	}
	if label, ok := buildACIStructuralLabel(candidate.ErrorClass, cleanTags); !ok || !ValidStructuralLabel(label) {
		out.IneligibleReason = "gate8_structural_label_rejected"
		return out, nil
	}

	// All hard gates passed -> deterministic pre-registered stratified randomization.
	arm, prop := assignPreRegisteredExplorationArm(cfg, out.TaskID, out.StepIndex, out.StratumKey, out.PreTreatmentStateDigest)
	out.Eligible = true
	out.AssignedArm = arm
	out.AssignmentPropensity = prop
	out.CandidateID = candidate.CandidateID
	out.CandidateVersion = candidate.CandidateVersion
	switch arm {
	case ArmNoMemoryControl:
		out.AutonomousRecallAllowed = false
		out.ProposedAuthorityLevel = AuthorityNone
	case ArmAutonomousPull:
		out.AutonomousRecallAllowed = true
		out.ProposedAuthorityLevel = AuthorityNone
	case ArmACIExplore:
		out.AutonomousRecallAllowed = true
		out.EmitInterventionPayload = true
		out.ProposedAuthorityLevel = AuthorityPointHistoricalEvidence
		if candidate.AllowStrategyRecommendation && candidate.Schema != nil &&
			candidate.Schema.State == SchemaValidated &&
			candidate.VerificationPassCount >= 2 &&
			candidate.CrossScopeRevalidated &&
			!candidate.Schema.Repair.RequiresHostGate {
			out.ProposedAuthorityLevel = AuthorityRecommendRepairStrategy
		}
	case ArmTriggerMatchedPlacebo:
		out.AutonomousRecallAllowed = true
		out.EmitPlaceboPayload = true
		out.ProposedAuthorityLevel = AuthorityPointHistoricalEvidence
		if candidate.AllowStrategyRecommendation && candidate.Schema != nil &&
			candidate.Schema.State == SchemaValidated &&
			candidate.VerificationPassCount >= 2 &&
			candidate.CrossScopeRevalidated &&
			!candidate.Schema.Repair.RequiresHostGate {
			out.ProposedAuthorityLevel = AuthorityRecommendRepairStrategy
		}
	}
	return out, nil
}

func assignPreRegisteredExplorationArm(cfg ControlledExplorationConfig, taskID string, stepIndex int, stratumKey, digest string) (ExplorationArm, float64) {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%d|%s|%s", cfg.RandomizationSeed, cfg.SplitID, taskID, stepIndex, stratumKey, digest)
	sum := h.Sum(nil)
	u := float64(binary.BigEndian.Uint64(sum[:8])) / float64(^uint64(0))

	c1 := cfg.ExplorePropensity
	c2 := c1 + cfg.PlaceboPropensity
	c3 := c2 + cfg.PullPropensity
	switch {
	case u < c1:
		return ArmACIExplore, cfg.ExplorePropensity
	case u < c2:
		return ArmTriggerMatchedPlacebo, cfg.PlaceboPropensity
	case u < c3:
		return ArmAutonomousPull, cfg.PullPropensity
	default:
		return ArmNoMemoryControl, cfg.NoMemoryPropensity
	}
}

// NEVIExplorationOutcomeRecord is one logged dev-calibration observation combining pre-treatment
// state, assignment propensity, adoption telemetry, independent external Verifier outcome, and
// primary efficiency/cost metrics (ACI-P3-03).
type NEVIExplorationOutcomeRecord struct {
	SplitID                 CalibrationSplitID `json:"splitId"`
	TaskID                  string             `json:"taskId"`
	StepIndex               int                `json:"stepIndex"`
	StratumKey              string             `json:"stratumKey"`
	PreTreatmentStateDigest string             `json:"preTreatmentStateDigest"`
	AssignedArm             ExplorationArm     `json:"assignedArm"`
	Propensity              float64            `json:"propensity"`
	Adopted                 bool               `json:"adopted"`
	VerifierPassed          bool               `json:"verifierPassed"`
	TotalTokens             int64              `json:"totalTokens"`
	EffectiveTimeMS         int64              `json:"effectiveTimeMs"`
	ActualCostUSD           float64            `json:"actualCostUsd"`
	CostKnown               bool               `json:"costKnown"`
	InfraFailed             bool               `json:"infraFailed,omitempty"`
}

// NEVICalibrationFitConfig defines conservative statistical confidence & minimum-sample rules for
// transforming dev_calibration exploration logs into frozen NEVI parameter intervals.
type NEVICalibrationFitConfig struct {
	Alpha                     float64 `json:"alpha"`                     // two-sided significance level, default 0.05
	MinSamplesPerArmPerStratum int    `json:"minSamplesPerArmPerStratum"` // cold-start guard, default 20
	TaskSuccessValueTokens    float64 `json:"taskSuccessValueTokens"`    // unified token equivalent V_task (>0)
	MaxAllowedHarmRateUpper   float64 `json:"maxAllowedHarmRateUpper"`   // safety cap on U_harm
	BaselineControlArm        ExplorationArm `json:"baselineControlArm"` // ArmAutonomousPull (default) or ArmNoMemoryControl
}

// DefaultNEVICalibrationFitConfig returns conservative cold-start calibration parameters.
func DefaultNEVICalibrationFitConfig() NEVICalibrationFitConfig {
	return NEVICalibrationFitConfig{
		Alpha:                      0.05,
		MinSamplesPerArmPerStratum: 20,
		TaskSuccessValueTokens:     20000.0,
		MaxAllowedHarmRateUpper:    0.05,
		BaselineControlArm:         ArmAutonomousPull,
	}
}

// StratumCalibrationEstimate captures the Hajek IPW point estimates and conservative confidence
// intervals for one risk/problem stratum fitted exclusively on dev_calibration logs.
type StratumCalibrationEstimate struct {
	StratumKey             string      `json:"stratumKey"`
	Calibrated             bool        `json:"calibrated"`
	UncalibratedReason     string      `json:"uncalibratedReason,omitempty"`
	TreatCount             int         `json:"treatCount"`
	ControlCount           int         `json:"controlCount"`
	PlaceboCount           int         `json:"placeboCount"`
	AdoptionRate           float64     `json:"adoptionRate"`
	ControlPassRate        float64     `json:"controlPassRate"`
	TreatPassRate          float64     `json:"treatPassRate"`
	PassLiftPoint          float64     `json:"passLiftPoint"`
	PassLiftInterval       ACIInterval `json:"passLiftInterval"`       // [L_deltaP, U_deltaP]
	HarmRateUpperBound     float64     `json:"harmRateUpperBound"`     // conservative upper bound on max(0, P_ctrl - P_treat)
	TokenDeltaPoint        float64     `json:"tokenDeltaPoint"`        // E[Tok(treat)] - E[Tok(ctrl)]
	TokenDeltaInterval     ACIInterval `json:"tokenDeltaInterval"`     // [L_tok, U_tok]
	EffectiveTimeDeltaMS   float64     `json:"effectiveTimeDeltaMs"`
	ActualCostKnownRatio   float64     `json:"actualCostKnownRatio"`
	ActualCostDeltaUSD     float64     `json:"actualCostDeltaUsd"`
	ConservativeNEVILowTok float64     `json:"conservativeNeviLowTok"` // L_deltaP * V_task - U_tok (if >0 -> net positive)
	ConservativeNEVIHighTok float64    `json:"conservativeNeviHighTok"`
	SafetyBlocked          bool        `json:"safetyBlocked"`
}

// FrozenNEVICalibrationArtifact is the immutable, SHA-256 hashed output of dev-split calibration
// ready for independent Holdout 4-arm evaluation (NEVER fitted on holdout records).
type FrozenNEVICalibrationArtifact struct {
	SchemaVersion     string                       `json:"schemaVersion"`
	FittedSplitID     CalibrationSplitID           `json:"fittedSplitId"`
	FittedAtUTC       string                       `json:"fittedAtUtc"`
	TotalRecordsUsed  int                          `json:"totalRecordsUsed"`
	InfraExcluded     int                          `json:"infraExcluded"`
	Config            NEVICalibrationFitConfig     `json:"config"`
	Strata            []StratumCalibrationEstimate `json:"strata"`
	CalibrationSHA256 string                       `json:"calibrationSha256"`
}

// FitNEVICalibration fits conservative IPW/Hajek benefit, harm, and cost intervals strictly from
// dev_calibration logs. Any record from validation_holdout, stage1_pilot, or tb2 is rejected
// fail-closed to prevent test-set threshold snooping (ACI-P3-03).
func FitNEVICalibration(records []NEVIExplorationOutcomeRecord, cfg NEVICalibrationFitConfig, fittedAt time.Time) (*FrozenNEVICalibrationArtifact, error) {
	if cfg.Alpha <= 0 || cfg.Alpha >= 0.5 {
		return nil, errors.New("nevi calibration: alpha must be in (0, 0.5)")
	}
	if cfg.MinSamplesPerArmPerStratum <= 0 {
		cfg.MinSamplesPerArmPerStratum = 20
	}
	if cfg.TaskSuccessValueTokens <= 0 || math.IsNaN(cfg.TaskSuccessValueTokens) || math.IsInf(cfg.TaskSuccessValueTokens, 0) {
		return nil, errors.New("nevi calibration: taskSuccessValueTokens must be finite and > 0")
	}
	if cfg.BaselineControlArm == "" {
		cfg.BaselineControlArm = ArmAutonomousPull
	}

	byStratum := make(map[string][]NEVIExplorationOutcomeRecord)
	seenDecision := make(map[string]bool, len(records))
	infraExcluded := 0
	for i, r := range records {
		if r.SplitID != CalibrationSplitDev {
			return nil, fmt.Errorf("%w: record[%d] has split=%q", ErrCalibrationSplitContamination, i, r.SplitID)
		}
		if strings.TrimSpace(r.StratumKey) == "" || strings.TrimSpace(r.TaskID) == "" {
			return nil, fmt.Errorf("%w: record[%d] missing taskId/stratumKey", ErrCalibrationRecordInvalid, i)
		}
		switch r.AssignedArm {
		case ArmNoMemoryControl, ArmAutonomousPull, ArmACIExplore, ArmTriggerMatchedPlacebo:
		default:
			return nil, fmt.Errorf("%w: record[%d] unknown arm=%q", ErrCalibrationRecordInvalid, i, r.AssignedArm)
		}
		dupKey := fmt.Sprintf("%s#%d#%s", r.TaskID, r.StepIndex, r.AssignedArm)
		if seenDecision[dupKey] {
			return nil, fmt.Errorf("%w: record[%d] duplicate decision key=%q", ErrCalibrationRecordInvalid, i, dupKey)
		}
		seenDecision[dupKey] = true
		if math.IsNaN(r.Propensity) || math.IsInf(r.Propensity, 0) || r.Propensity <= 0 || r.Propensity >= 1 {
			return nil, fmt.Errorf("%w: record[%d] propensity=%.6f", ErrCalibrationRecordInvalid, i, r.Propensity)
		}
		if r.TotalTokens < 0 || r.EffectiveTimeMS < 0 || (r.CostKnown && (math.IsNaN(r.ActualCostUSD) || math.IsInf(r.ActualCostUSD, 0) || r.ActualCostUSD < 0)) {
			return nil, fmt.Errorf("%w: record[%d] negative or non-finite cost metric", ErrCalibrationRecordInvalid, i)
		}
		if r.InfraFailed {
			infraExcluded++
			continue
		}
		byStratum[r.StratumKey] = append(byStratum[r.StratumKey], r)
	}

	keys := make([]string, 0, len(byStratum))
	for k := range byStratum {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	z := normalQuantileTwoSided(cfg.Alpha)
	strata := make([]StratumCalibrationEstimate, 0, len(keys))
	for _, k := range keys {
		est := fitSingleStratum(k, byStratum[k], cfg, z)
		strata = append(strata, est)
	}

	ts := fittedAt.UTC()
	if ts.IsZero() {
		ts = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	}
	art := &FrozenNEVICalibrationArtifact{
		SchemaVersion:    "aci-nevi-calibration-v1",
		FittedSplitID:    CalibrationSplitDev,
		FittedAtUTC:      ts.Format(time.RFC3339),
		TotalRecordsUsed: len(records) - infraExcluded,
		InfraExcluded:    infraExcluded,
		Config:           cfg,
		Strata:           strata,
	}
	raw, err := json.Marshal(art)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	art.CalibrationSHA256 = hex.EncodeToString(sum[:])
	return art, nil
}

// VerifyCalibrationArtifactHash cryptographically verifies that a FrozenNEVICalibrationArtifact
// has not been modified after dev-split fitting.
func VerifyCalibrationArtifactHash(art *FrozenNEVICalibrationArtifact) error {
	if art == nil || strings.TrimSpace(art.CalibrationSHA256) == "" {
		return errors.New("nevi calibration: missing artifact or sha256")
	}
	copyArt := *art
	copyArt.CalibrationSHA256 = ""
	raw, err := json.Marshal(&copyArt)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	if got != art.CalibrationSHA256 {
		return fmt.Errorf("nevi calibration: digest mismatch got=%s want=%s", got, art.CalibrationSHA256)
	}
	return nil
}

// ToConservativeNEVIInput converts one calibrated stratum estimate into an ACINEVIInput interval
// for frozen Holdout evaluation. Uncalibrated or safety-blocked strata return Known=false so ACI
// stays conservatively silent. Cost overhead is conservatively floored at 0 (never crediting
// negative token delta on top of pass-rate lift).
func (s StratumCalibrationEstimate) ToConservativeNEVIInput(vTaskTokens float64) ACINEVIInput {
	if !s.Calibrated || s.SafetyBlocked || vTaskTokens <= 0 {
		return ACINEVIInput{
			UtilityUnit:        "equiv_token_budget_units",
			BaseCompletionProb: ACIInterval{Known: false},
			IncrementalValue:   ACIInterval{Known: false},
		}
	}
	baseProb := clamp01(s.ControlPassRate)
	zeroKnown := ACIInterval{Low: 0, High: 0, Known: true}
	costLow := math.Max(0, s.TokenDeltaInterval.Low)
	costHigh := math.Max(costLow, s.TokenDeltaInterval.High)
	harmRiskHigh := math.Max(0, s.HarmRateUpperBound*vTaskTokens)
	return ACINEVIInput{
		UtilityUnit:        "equiv_token_budget_units",
		BaseCompletionProb: ACIInterval{Low: baseProb, High: baseProb, Known: true},
		IncrementalValue: ACIInterval{
			Low:   s.PassLiftInterval.Low * vTaskTokens,
			High:  s.PassLiftInterval.High * vTaskTokens,
			Known: true,
		},
		RetrievalCost:          zeroKnown,
		DereferenceCost:        zeroKnown,
		AddedContextCost:       ACIInterval{Low: costLow, High: costHigh, Known: true},
		DisambiguationCost:     zeroKnown,
		FalseMatchRisk:         ACIInterval{Low: 0, High: harmRiskHigh, Known: true},
		RepeatInterventionRisk: zeroKnown,
		UncertaintyPenalty:     0,
	}
}

func fitSingleStratum(stratumKey string, recs []NEVIExplorationOutcomeRecord, cfg NEVICalibrationFitConfig, z float64) StratumCalibrationEstimate {
	var treat, ctrl, placebo []NEVIExplorationOutcomeRecord
	for _, r := range recs {
		switch r.AssignedArm {
		case ArmACIExplore:
			treat = append(treat, r)
		case cfg.BaselineControlArm:
			ctrl = append(ctrl, r)
		case ArmTriggerMatchedPlacebo:
			placebo = append(placebo, r)
		}
	}

	est := StratumCalibrationEstimate{
		StratumKey:   stratumKey,
		TreatCount:   len(treat),
		ControlCount: len(ctrl),
		PlaceboCount: len(placebo),
	}
	if len(treat) < cfg.MinSamplesPerArmPerStratum || len(ctrl) < cfg.MinSamplesPerArmPerStratum {
		est.Calibrated = false
		est.UncalibratedReason = fmt.Sprintf("cold_start_insufficient_n(treat=%d,ctrl=%d,min=%d)", len(treat), len(ctrl), cfg.MinSamplesPerArmPerStratum)
		return est
	}

	// Hajek IPW weighted means & conservative sandwich SEs for pass rate, tokens, effective time, and cost.
	pTreat, sePTreat, adoptRate := hajekBinaryIPW(treat)
	pCtrl, sePCtrl, _ := hajekBinaryIPW(ctrl)
	tokTreat, seTokTreat := hajekContinuousIPW(treat, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.TotalTokens) })
	tokCtrl, seTokCtrl := hajekContinuousIPW(ctrl, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.TotalTokens) })
	timeTreat, _ := hajekContinuousIPW(treat, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.EffectiveTimeMS) })
	timeCtrl, _ := hajekContinuousIPW(ctrl, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.EffectiveTimeMS) })

	// Conservative finite-sample Hoeffding floor for binary proportions ensures non-degenerate CI even at 0/1 extremes.
	hoeffdingTreat := math.Sqrt(math.Log(4.0/cfg.Alpha) / (2.0 * float64(len(treat))))
	hoeffdingCtrl := math.Sqrt(math.Log(4.0/cfg.Alpha) / (2.0 * float64(len(ctrl))))
	seLift := math.Hypot(sePTreat, sePCtrl)
	halfLift := math.Max(z*seLift, math.Hypot(hoeffdingTreat, hoeffdingCtrl)*0.5)

	lift := pTreat - pCtrl
	liftLow := math.Max(-1.0, lift-halfLift)
	liftHigh := math.Min(1.0, lift+halfLift)
	harmUpper := math.Max(0.0, -liftLow) // conservative upper bound on harm (P_ctrl - P_treat)

	tokDelta := tokTreat - tokCtrl
	seTokDelta := math.Hypot(seTokTreat, seTokCtrl)
	tokLow := tokDelta - z*seTokDelta
	tokHigh := tokDelta + z*seTokDelta

	// Actual cost coverage & delta (only over records with CostKnown == true).
	var costTreatRecs, costCtrlRecs []NEVIExplorationOutcomeRecord
	knownTotal := 0
	for _, r := range treat {
		if r.CostKnown {
			knownTotal++
			costTreatRecs = append(costTreatRecs, r)
		}
	}
	for _, r := range ctrl {
		if r.CostKnown {
			knownTotal++
			costCtrlRecs = append(costCtrlRecs, r)
		}
	}
	costCoverage := float64(knownTotal) / float64(len(treat)+len(ctrl))
	costDelta := 0.0
	if len(costTreatRecs) > 0 && len(costCtrlRecs) > 0 {
		ct, _ := hajekContinuousIPW(costTreatRecs, func(r NEVIExplorationOutcomeRecord) float64 { return r.ActualCostUSD })
		cc, _ := hajekContinuousIPW(costCtrlRecs, func(r NEVIExplorationOutcomeRecord) float64 { return r.ActualCostUSD })
		costDelta = ct - cc
	}

	// Conservative NEVI lower/upper bounds in unified token units:
	// NEVI_low = L_deltaP * V_task - max(0, U_tok_overhead)
	// NEVI_high = U_deltaP * V_task - max(0, L_tok_overhead)
	neviLow := liftLow*cfg.TaskSuccessValueTokens - math.Max(0, tokHigh)
	neviHigh := liftHigh*cfg.TaskSuccessValueTokens - math.Max(0, tokLow)

	est.Calibrated = true
	est.AdoptionRate = adoptRate
	est.ControlPassRate = pCtrl
	est.TreatPassRate = pTreat
	est.PassLiftPoint = lift
	est.PassLiftInterval = ACIInterval{Low: liftLow, High: liftHigh, Known: true}
	est.HarmRateUpperBound = harmUpper
	est.TokenDeltaPoint = tokDelta
	est.TokenDeltaInterval = ACIInterval{Low: tokLow, High: tokHigh, Known: true}
	est.EffectiveTimeDeltaMS = timeTreat - timeCtrl
	est.ActualCostKnownRatio = costCoverage
	est.ActualCostDeltaUSD = costDelta
	est.ConservativeNEVILowTok = neviLow
	est.ConservativeNEVIHighTok = neviHigh
	est.SafetyBlocked = harmUpper > cfg.MaxAllowedHarmRateUpper && liftLow <= 0
	return est
}

func hajekBinaryIPW(recs []NEVIExplorationOutcomeRecord) (mean float64, se float64, adoptRate float64) {
	if len(recs) == 0 {
		return 0, 0, 0
	}
	var sumW, sumWY, sumWA float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		sumW += w
		if r.VerifierPassed {
			sumWY += w
		}
		if r.Adopted {
			sumWA += w
		}
	}
	mean = sumWY / sumW
	adoptRate = sumWA / sumW
	var sumW2Var float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		y := 0.0
		if r.VerifierPassed {
			y = 1.0
		}
		d := y - mean
		sumW2Var += w * w * d * d
	}
	// Effective Hajek variance: sum(w_i^2 (y_i - mu)^2) / (sum w_i)^2
	variance := sumW2Var / (sumW * sumW)
	if variance < 0 {
		variance = 0
	}
	return mean, math.Sqrt(variance), adoptRate
}

func hajekContinuousIPW(recs []NEVIExplorationOutcomeRecord, val func(NEVIExplorationOutcomeRecord) float64) (mean float64, se float64) {
	if len(recs) == 0 {
		return 0, 0
	}
	var sumW, sumWX float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		sumW += w
		sumWX += w * val(r)
	}
	mean = sumWX / sumW
	var sumW2Var float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		d := val(r) - mean
		sumW2Var += w * w * d * d
	}
	variance := sumW2Var / (sumW * sumW)
	if variance < 0 {
		variance = 0
	}
	return mean, math.Sqrt(variance)
}

func normalQuantileTwoSided(alpha float64) float64 {
	// Conservative standard normal quantiles for common pre-registered alpha levels.
	switch {
	case alpha <= 0.01:
		return 2.576
	case alpha <= 0.05:
		return 1.960
	case alpha <= 0.10:
		return 1.645
	default:
		return 1.960
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// DeterministicCalibrationSimScenario specifies one synthetic offline stratum used purely to
// validate estimator unbiasedness, cold-start silence, and harm-stratum suppression (0 paid calls).
type DeterministicCalibrationSimScenario struct {
	StratumKey        string
	Samples           int
	ControlPassProb   float64
	TreatPassProb     float64
	PlaceboPassProb   float64
	ControlMeanTokens float64
	TreatTokenDelta   float64
	AdoptionProb      float64
}

// SimulateNEVICalibrationOffline generates deterministic propensity-assigned dev_calibration logs
// across the provided strata and fits a FrozenNEVICalibrationArtifact (strictly offline, 0 network).
func SimulateNEVICalibrationOffline(seed string, scenarios []DeterministicCalibrationSimScenario, fitCfg NEVICalibrationFitConfig) (*FrozenNEVICalibrationArtifact, []NEVIExplorationOutcomeRecord, error) {
	expCfg := DefaultControlledExplorationConfig(seed)
	if err := expCfg.Validate(); err != nil {
		return nil, nil, err
	}
	var logs []NEVIExplorationOutcomeRecord
	for _, sc := range scenarios {
		for i := 0; i < sc.Samples; i++ {
			taskID := fmt.Sprintf("sim_%s_%04d", sc.StratumKey, i)
			digest := fmt.Sprintf("ev_%s_%04d", sc.StratumKey, i)
			arm, prop := assignPreRegisteredExplorationArm(expCfg, taskID, 3, sc.StratumKey, digest)
			uPass := detUniform01(seed, sc.StratumKey, i, "pass")
			uAdopt := detUniform01(seed, sc.StratumKey, i, "adopt")
			uNoise := (detUniform01(seed, sc.StratumKey, i, "tok") - 0.5) * 400.0

			passProb := sc.ControlPassProb
			tok := sc.ControlMeanTokens + uNoise
			adopted := false
			switch arm {
			case ArmACIExplore:
				passProb = sc.TreatPassProb
				tok = sc.ControlMeanTokens + sc.TreatTokenDelta + uNoise
				adopted = uAdopt < sc.AdoptionProb
			case ArmTriggerMatchedPlacebo:
				passProb = sc.PlaceboPassProb
				tok = sc.ControlMeanTokens + 150.0 + uNoise
			}
			if tok < 100 {
				tok = 100
			}
			logs = append(logs, NEVIExplorationOutcomeRecord{
				SplitID:                 CalibrationSplitDev,
				TaskID:                  taskID,
				StepIndex:               3,
				StratumKey:              sc.StratumKey,
				PreTreatmentStateDigest: digest,
				AssignedArm:             arm,
				Propensity:              prop,
				Adopted:                 adopted,
				VerifierPassed:          uPass < passProb,
				TotalTokens:             int64(math.Round(tok)),
				EffectiveTimeMS:         int64(math.Round(tok * 0.45)),
				ActualCostUSD:           tok * 0.0000003,
				CostKnown:               true,
			})
		}
	}
	art, err := FitNEVICalibration(logs, fitCfg, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		return nil, nil, err
	}
	return art, logs, nil
}

func detUniform01(seed, stratum string, idx int, salt string) float64 {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%d|%s", seed, stratum, idx, salt)
	sum := h.Sum(nil)
	return float64(binary.BigEndian.Uint64(sum[:8])) / float64(^uint64(0))
}
