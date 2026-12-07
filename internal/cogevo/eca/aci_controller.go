package eca

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// ACICandidateEmissionKey identifies a specific candidate + version pair for exact deduplication
// under unchanged evidence state (ACI-05). Never keys on errClass alone.
type ACICandidateEmissionKey struct {
	CandidateID      string
	CandidateVersion string
}

// aciPostInterventionFailureKey scopes post-intervention failure suppression to the exact
// (ProblemKey, CandidateID, CandidateVersion, EvidenceDigest) tuple so a failed intervention
// on problem A never suppresses the candidate on unrelated problem B or after new evidence arrives.
type aciPostInterventionFailureKey struct {
	ProblemKey       string
	CandidateID      string
	CandidateVersion string
	EvidenceDigest   string
}

// ACISessionMonitor tracks public execution signals for ACI-01/ACI-05 while composing the existing
// L3SessionTracker (l3_metacog.go) without creating a parallel cognitive framework.
type ACISessionMonitor struct {
	Config ACIConfig
	// L3 retains compatibility with existing ECA L3SessionTracker & ApplyL2Verdicts suppression state.
	L3 *L3SessionTracker

	// Strictly separated public execution counters (ACI-01 / WP-B2):
	StepsObserved              int
	ModelRequests              int
	ToolCalls                  int
	EditActions                int
	ProgressEvents             int
	InfraFailures              int
	PermissionFailures         int
	DomainFailures             int
	UnresolvedDomainFailure    bool
	LastProblemKey                 string
	SameProblemFailureStreak       int
	AlternatingDomainFailureStreak int
	LastStrategyFingerprint        string
	RepeatedStrategyStreak     int
	EditsWithoutVerifyImprove  int
	ConsecutiveNoProgressSteps int
	LastVerifyPassedStep       int
	LastEmittedCandidateID     string
	LastEmittedCandidateVer    string

	// Session-local read, emission & post-intervention failure suppression state (ACI-05 / WP-B2):
	// ReadPrecedentDigest / ReadLocatorDigest record the latest evidence digest at which a precedent
	// was read; EmittedEvidenceDigests tracks the full set of (candidateID, version, evidenceDigest)
	// tuples emitted (both SUGGEST_PRECEDENT and NEED_DISAMBIGUATION) so A->B->A cannot re-spam A.
	ReadPrecedentDigest               map[string]string
	ReadLocatorDigest                 map[string]string
	EmittedEvidenceDigests            map[ACICandidateEmissionKey]map[string]bool
	PostInterventionSuppressedProblem map[string]string
	FailedInterventionCandidates      map[aciPostInterventionFailureKey]bool
}

// NewACISessionMonitor initializes an ACI session monitor bound to an existing or fresh L3SessionTracker.
func NewACISessionMonitor(cfg ACIConfig, tracker *L3SessionTracker) (*ACISessionMonitor, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if tracker == nil {
		tracker = NewL3SessionTracker("aci-shadow-session", "aci-shadow-lineage")
	}
	return &ACISessionMonitor{
		Config:                            cfg,
		L3:                                tracker,
		ReadPrecedentDigest:               make(map[string]string),
		ReadLocatorDigest:                 make(map[string]string),
		EmittedEvidenceDigests:            make(map[ACICandidateEmissionKey]map[string]bool),
		PostInterventionSuppressedProblem: make(map[string]string),
		FailedInterventionCandidates:      make(map[aciPostInterventionFailureKey]bool),
	}, nil
}

func filterPublicL2Verdicts(claimKeyByItemID map[string]string, verdicts map[string]EpistemicVerdict) (map[string]string, map[string]EpistemicVerdict) {
	if len(verdicts) == 0 {
		return nil, nil
	}
	pubVerdicts := make(map[string]EpistemicVerdict, len(verdicts))
	pubClaims := make(map[string]string, len(verdicts))
	for id, v := range verdicts {
		if v.Privacy == PrivacyWithheld {
			continue
		}
		pubVerdicts[id] = v
		if ck, ok := claimKeyByItemID[id]; ok {
			pubClaims[id] = ck
		}
	}
	return pubClaims, pubVerdicts
}

// ApplyL2Verdicts feeds non-withheld L2 verdicts into the composed L3SessionTracker, reusing the
// existing L2->L3 Epistemic suppression boundary while enforcing strict privacy non-interference
// (a PrivacyWithheld item sharing a ClaimKey with a public precedent NEVER suppresses the public item).
func (m *ACISessionMonitor) ApplyL2Verdicts(claimKeyByItemID map[string]string, verdicts map[string]EpistemicVerdict) {
	if m == nil || m.L3 == nil {
		return
	}
	pubClaims, pubVerdicts := filterPublicL2Verdicts(claimKeyByItemID, verdicts)
	if len(pubVerdicts) == 0 {
		return
	}
	m.L3.ApplyL2Verdicts(pubClaims, pubVerdicts)
}

// RefreshL2Verdicts replaces SuppressedClaimKeys from a fresh L2 EvidenceSnapshot so arrival of
// new resolving evidence can symmetrically clear or newly activate suppression (ACI-04), while
// stripping PrivacyWithheld verdicts so fenced/revoked items NEVER leak via shared ClaimKeys.
func (m *ACISessionMonitor) RefreshL2Verdicts(claimKeyByItemID map[string]string, verdicts map[string]EpistemicVerdict) {
	if m == nil || m.L3 == nil {
		return
	}
	m.L3.SuppressedClaimKeys = make(map[string]bool)
	pubClaims, pubVerdicts := filterPublicL2Verdicts(claimKeyByItemID, verdicts)
	if len(pubVerdicts) == 0 {
		return
	}
	m.L3.ApplyL2Verdicts(pubClaims, pubVerdicts)
}

func (m *ACISessionMonitor) hasEmitted(key ACICandidateEmissionKey, evDigest string) bool {
	if m == nil || m.EmittedEvidenceDigests == nil {
		return false
	}
	return m.EmittedEvidenceDigests[key][evDigest]
}

func (m *ACISessionMonitor) recordEmission(key ACICandidateEmissionKey, evDigest string) {
	if m == nil {
		return
	}
	if m.EmittedEvidenceDigests == nil {
		m.EmittedEvidenceDigests = make(map[ACICandidateEmissionKey]map[string]bool)
	}
	if m.EmittedEvidenceDigests[key] == nil {
		m.EmittedEvidenceDigests[key] = make(map[string]bool)
	}
	m.EmittedEvidenceDigests[key][evDigest] = true
	m.LastEmittedCandidateID = key.CandidateID
	m.LastEmittedCandidateVer = key.CandidateVersion
}

func (m *ACISessionMonitor) hasFailedIntervention(probKey, candID, candVer, evDigest string) bool {
	if m == nil || len(m.FailedInterventionCandidates) == 0 || candID == "" {
		return false
	}
	if m.FailedInterventionCandidates[aciPostInterventionFailureKey{
		ProblemKey:       probKey,
		CandidateID:      candID,
		CandidateVersion: candVer,
		EvidenceDigest:   evDigest,
	}] {
		return true
	}
	if candVer != "" && m.FailedInterventionCandidates[aciPostInterventionFailureKey{
		ProblemKey:       probKey,
		CandidateID:      candID,
		CandidateVersion: "",
		EvidenceDigest:   evDigest,
	}] {
		return true
	}
	return false
}

func (m *ACISessionMonitor) resetFailureAndStallState(stepIndex int) {
	m.UnresolvedDomainFailure = false
	m.SameProblemFailureStreak = 0
	m.AlternatingDomainFailureStreak = 0
	m.LastProblemKey = ""
	m.RepeatedStrategyStreak = 0
	m.LastStrategyFingerprint = ""
	m.EditsWithoutVerifyImprove = 0
	m.ConsecutiveNoProgressSteps = 0
	m.LastVerifyPassedStep = stepIndex
	m.ProgressEvents++
	m.PostInterventionSuppressedProblem = make(map[string]string)
	m.FailedInterventionCandidates = make(map[aciPostInterventionFailureKey]bool)
	if m.L3 != nil {
		m.L3.ObservedVerifyPass = true
		m.L3.UnresolvedDomainFail = false
		m.L3.TrailingDomainFailure = false
		m.L3.MutatedSinceLastVerify = false
		m.L3.ConsecDomainFails = 0
	}
}

// ACIController implements the deterministic, default-silent Adaptive Cognitive Intervention
// state machine (ACI-01..ACI-05) for Shadow Mode evaluation and offline testing.
type ACIController struct {
	Monitor *ACISessionMonitor
}

// NewACIController constructs an ACIController with validated config and composed L3SessionTracker.
func NewACIController(cfg ACIConfig, tracker *L3SessionTracker) (*ACIController, error) {
	mon, err := NewACISessionMonitor(cfg, tracker)
	if err != nil {
		return nil, err
	}
	return &ACIController{Monitor: mon}, nil
}

func hasHiddenReasoningInput(in ACIStepInput) bool {
	return in.ContainsHiddenReasoning || strings.TrimSpace(in.PrivateReasoningPayload) != ""
}

// ACICandidateCompetitionOutcome records the non-leaking public evaluation result of one
// non-fenced candidate during multi-candidate competition (ACI-P2-03 / WP-B7). PrivacyWithheld and
// SourceFenced candidates are stripped BEFORE competition and NEVER appear here.
type ACICandidateCompetitionOutcome struct {
	CandidateID      string             `json:"candidateId"`
	CandidateVersion string             `json:"candidateVersion"`
	ExperienceClass  ACIExperienceClass `json:"experienceClass,omitempty"`
	EvidenceRank     int                `json:"evidenceRank,omitempty"`
	Decision         ACIDecisionKind    `json:"decision"`
	ReasonCode       ACIReasonCode      `json:"reasonCode"`
}

// ClassifyACIExperienceClass explicitly classifies a candidate into one of the seven L2 experience
// classes (WP-B4). Note: EvaluateShadowCandidates strips PrivacyWithheld/SourceFenced candidates
// BEFORE public competition so ExpClassWithheld NEVER leaks into public Shadow outputs.
func ClassifyACIExperienceClass(cand *ACICandidate, cuesMatched bool, l3Suppressed bool) ACIExperienceClass {
	if cand == nil {
		return ExpClassUnknown
	}
	if cand.L2Verdict.Privacy == PrivacyWithheld || cand.SourceFenced {
		return ExpClassWithheld
	}
	if cand.L2Verdict.Logical == LogicWithdrawn {
		return ExpClassWithdrawn
	}
	if cand.L2Verdict.Logical == LogicConflicted || l3Suppressed || cand.L2Verdict.ContestedUnverified || cand.UnmitigatedCounterexample {
		return ExpClassConflicted
	}
	if cand.VersionStatus == VersionConfirmedStale || cand.L2Verdict.Logical == LogicStale || cand.VersionStatus == VersionNeedsRevalidation {
		return ExpClassStale
	}
	if cand.Poisoned || cand.L2Verdict.Logical == LogicUnsupported || cand.L2Verdict.Logical == LogicUnknown ||
		cand.VersionStatus != VersionCompatible || cand.VerificationPassCount <= 0 || !cand.L2Verdict.Usable {
		return ExpClassUnknown
	}
	if !cuesMatched {
		return ExpClassVerifiedSimilarSymptom
	}
	return ExpClassVerifiedApplicable
}

// EvaluateShadow evaluates one strictly causal step using ONLY public observations up to step t.
// It never touches live models, Core execution paths, or hidden reasoning.
func (c *ACIController) EvaluateShadow(in ACIStepInput) ACIShadowDecision {
	var cands []*ACICandidate
	if in.Candidate != nil {
		cands = []*ACICandidate{in.Candidate}
	}
	dec, _ := c.EvaluateShadowCandidates(in, cands)
	return dec
}

// EvaluateShadowCandidates evaluates one strictly causal step against a ranked list of competing
// candidates (ACI-P2-03), advancing ACISessionMonitor state EXACTLY ONCE and enforcing privacy
// non-interference (stripping PrivacyWithheld/SourceFenced candidates before public ranking/trace).
func (c *ACIController) EvaluateShadowCandidates(in ACIStepInput, candidates []*ACICandidate) (ACIShadowDecision, []ACICandidateCompetitionOutcome) {
	// Gate 0: Hidden-reasoning hard boundary BEFORE copying any evidence fields or mutating state.
	// Redacts EvidenceDigest & EvidenceRevision so sensitive markers cannot leak into output.
	if hasHiddenReasoningInput(in) {
		return ACIShadowDecision{
			StepIndex:                  in.StepIndex,
			ExecutionState:             ExecStateNormalExploration,
			Decision:                   ACIKeepSilent,
			ReasonCode:                 ReasonHiddenReasoningForbidden,
			AuthorityLevel:             AuthorityNone,
			ExecuteRepairAllowed:       false,
			ProductionExecutionEnabled: false,
			AllowAutonomousRecall:      true,
			HiddenReasoningRejected:    true,
			Detail:                     "hidden reasoning input rejected; ACI operates strictly on public execution signals",
		}, nil
	}

	evDigest := effectiveEvidenceDigest(in)
	dedupDigest := strings.TrimSpace(in.RelevantEvidenceDigest)
	if dedupDigest == "" {
		dedupDigest = evDigest
	}
	base := ACIShadowDecision{
		StepIndex:                  in.StepIndex,
		ExecutionState:             ExecStateNormalExploration,
		Decision:                   ACIKeepSilent,
		ReasonCode:                 ReasonDefaultSilentNoTrigger,
		AuthorityLevel:             AuthorityNone,
		ExecuteRepairAllowed:       false, // Hard invariant: ACI NEVER grants direct repair execution.
		ProductionExecutionEnabled: false, // Hard invariant: Shadow V1 NEVER enables production execution.
		AllowAutonomousRecall:      true,  // Hard invariant: ACI NEVER forbids normal autonomous recall.
		EvidenceRevision:           in.EvidenceRevision,
		EvidenceDigest:             evDigest,
	}

	if c == nil || c.Monitor == nil {
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNoCandidateAvailable
		base.Detail = "uninitialized ACI controller"
		return base, nil
	}

	m := c.Monitor
	m.StepsObserved++
	if in.ModelRequestDelta > 0 {
		m.ModelRequests += in.ModelRequestDelta
	}
	if in.ToolCallDelta > 0 {
		m.ToolCalls += in.ToolCallDelta
	}
	if in.EditActionDelta > 0 {
		m.EditActions += in.EditActionDelta
	}
	// Cumulative already-read lists establish initial digest only if unseen.
	for _, id := range in.AlreadyReadPrecedentIDs {
		if id != "" {
			if _, exists := m.ReadPrecedentDigest[id]; !exists {
				m.ReadPrecedentDigest[id] = dedupDigest
			}
		}
	}
	for _, loc := range in.AlreadyReadLocators {
		if loc != "" {
			if _, exists := m.ReadLocatorDigest[loc]; !exists {
				m.ReadLocatorDigest[loc] = dedupDigest
			}
		}
	}
	// Active reread events during this step explicitly refresh the recorded read digest.
	for _, id := range in.NewlyReadPrecedentIDs {
		if id != "" {
			m.ReadPrecedentDigest[id] = dedupDigest
		}
	}
	for _, loc := range in.NewlyReadLocators {
		if loc != "" {
			m.ReadLocatorDigest[loc] = dedupDigest
		}
	}

	// Gate 1 & Gate 2: Apply trusted verification recovery even if the same step also recorded an
	// infrastructure failure, while still excluding infrastructure failures from domain intervention.
	failureObserved := in.FailureObserved
	if in.FailureState == ObsUnknown {
		failureObserved = false
	}
	verifyRan := in.VerifyRan
	if in.VerifyRanState == ObsUnknown {
		verifyRan = false
	}
	verifyPassed := in.VerifyPassed
	if in.VerifyPassedState == ObsUnknown {
		verifyPassed = false
	}
	verifyImproved := in.VerifyImproved
	if in.VerifyImprovedState == ObsUnknown {
		verifyImproved = false
	}

	failureKind := ClassifyACIFailure(in.FailureKind, in.ErrorClass, in.ErrorDetail)
	if verifyRan && verifyPassed {
		m.resetFailureAndStallState(in.StepIndex)
		if failureObserved && failureKind == ACIFailureInfra {
			m.InfraFailures++
			base.ExecutionState = ExecStateInfraOrPermissionFailure
			base.Decision = ACIKeepSilent
			base.ReasonCode = ReasonInfraFailureExcluded
			base.Detail = "verification succeeded and reset domain failure state; infrastructure failure excluded from domain intervention"
			return base, nil
		}
		if in.PermissionDeniedObserved || (failureObserved && failureKind == ACIFailurePermission) {
			m.PermissionFailures++
			base.ExecutionState = ExecStateInfraOrPermissionFailure
			base.Decision = ACIKeepSilent
			base.ReasonCode = ReasonPermissionFailureExcluded
			base.Detail = "verification succeeded and reset domain failure state; tool permission denial excluded from domain intervention"
			return base, nil
		}
		base.ExecutionState = ExecStateVerificationRecovered
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonVerificationRecovered
		base.Detail = "verification succeeded; failure and stall state reset"
		return base, nil
	}

	if failureObserved && failureKind == ACIFailureInfra {
		m.InfraFailures++
		base.ExecutionState = ExecStateInfraOrPermissionFailure
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonInfraFailureExcluded
		base.Detail = "infrastructure/transport/provider failure excluded from domain experience intervention"
		return base, nil
	}
	applyProblemTransition := func(probKey string, hasDomainFailure bool) {
		if probKey == "" {
			return
		}
		if m.LastProblemKey != "" && probKey != m.LastProblemKey {
			m.SameProblemFailureStreak = 0
			m.RepeatedStrategyStreak = 0
			m.LastStrategyFingerprint = ""
			m.EditsWithoutVerifyImprove = 0
			m.ConsecutiveNoProgressSteps = 0
			if hasDomainFailure && m.UnresolvedDomainFailure {
				m.AlternatingDomainFailureStreak++
			} else if !hasDomainFailure {
				m.AlternatingDomainFailureStreak = 0
				m.UnresolvedDomainFailure = false
			}
		}
		m.LastProblemKey = probKey
	}

	if in.PermissionDeniedObserved || (failureObserved && failureKind == ACIFailurePermission) {
		m.PermissionFailures++
		// Apply shared problem-transition reset BEFORE retaining separately observed domain
		// failure state on mixed batches so a new problem never inherits a previous problem's
		// failure streak, while still enforcing the permission-silence rule (SOL-P2-3).
		if failureObserved && failureKind == ACIFailureDomain {
			applyProblemTransition(normalizedProblemKey(in), true)
			m.UnresolvedDomainFailure = true
		}
		base.ExecutionState = ExecStateInfraOrPermissionFailure
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonPermissionFailureExcluded
		base.Detail = "tool permission denial excluded from domain experience intervention"
		return base, nil
	}

	// Per-problem state isolation (ACI-P2-03): switching to a different explicit ProblemKey
	// isolates per-problem streaks so unrelated problems never cross-trigger each other.
	probKey := normalizedProblemKey(in)
	if probKey != "" && m.LastProblemKey != "" && probKey != m.LastProblemKey {
		applyProblemTransition(probKey, failureObserved && failureKind == ACIFailureDomain)
	}

	// Update progress, edit-without-improvement, and domain failure counters.
	// Tri-state observability (ACI-P2-02): ObsUnknown ("unobservable / missing record") NEVER
	// increments no-progress or edit-without-improve stall counters as if observed false.
	progressKnown := in.ProgressState != ObsUnknown || (verifyRan && verifyImproved)
	stepMadeProgress := (in.ProgressState != ObsUnknown && in.ProgressObserved) || (verifyRan && verifyImproved)
	if stepMadeProgress {
		m.ProgressEvents++
		m.ConsecutiveNoProgressSteps = 0
		m.AlternatingDomainFailureStreak = 0
		if verifyImproved {
			m.EditsWithoutVerifyImprove = 0
		}
	} else if progressKnown {
		m.ConsecutiveNoProgressSteps++
	}

	verifyImproveObservable := !(in.VerifyImprovedState == ObsUnknown && in.VerifyRanState == ObsUnknown)
	if in.EditActionDelta > 0 && !verifyImproved && (verifyImproveObservable || !stepMadeProgress) {
		m.EditsWithoutVerifyImprove += in.EditActionDelta
		if m.L3 != nil {
			m.L3.MutatedSinceLastVerify = true
			if m.UnresolvedDomainFailure {
				m.L3.IterativeEditCycles += in.EditActionDelta
			}
		}
	}

	if failureObserved && failureKind == ACIFailureDomain {
		m.DomainFailures++
		m.UnresolvedDomainFailure = true
		if probKey != "" && probKey == m.LastProblemKey {
			m.SameProblemFailureStreak++
		} else {
			m.LastProblemKey = probKey
			m.SameProblemFailureStreak = 1
		}
		if m.L3 != nil {
			m.L3.HadDomainFailure = true
			m.L3.UnresolvedDomainFail = true
			m.L3.TrailingDomainFailure = true
			m.L3.ConsecDomainFails++
			if in.ErrorClass != "" {
				m.L3.DomainClassFails[in.ErrorClass]++
			}
		}
	}

	if fp := strings.TrimSpace(in.StrategyFingerprint); fp != "" {
		if fp == m.LastStrategyFingerprint && progressKnown && !stepMadeProgress {
			m.RepeatedStrategyStreak++
		} else {
			m.LastStrategyFingerprint = fp
			m.RepeatedStrategyStreak = 1
		}
	}

	// Post-intervention failure suppression (WP-B2 / B7): if an immediately preceding
	// intervention failed to resolve the problem, record the failed candidate scoped to
	// (ProblemKey, CandidateID, CandidateVersion, EvidenceDigest) and suppress further
	// proactive intervention for this problem under the same unresolved evidence state.
	if in.PostInterventionFailed {
		failedID := strings.TrimSpace(in.FailedCandidateID)
		failedVer := strings.TrimSpace(in.FailedCandidateVersion)
		if failedID == "" {
			failedID = m.LastEmittedCandidateID
			if failedVer == "" {
				failedVer = m.LastEmittedCandidateVer
			}
		} else if failedVer == "" && failedID == m.LastEmittedCandidateID {
			failedVer = m.LastEmittedCandidateVer
		}
		if failedID != "" {
			if m.FailedInterventionCandidates == nil {
				m.FailedInterventionCandidates = make(map[aciPostInterventionFailureKey]bool)
			}
			m.FailedInterventionCandidates[aciPostInterventionFailureKey{
				ProblemKey:       probKey,
				CandidateID:      failedID,
				CandidateVersion: failedVer,
				EvidenceDigest:   dedupDigest,
			}] = true
		}
		if probKey != "" {
			if m.PostInterventionSuppressedProblem == nil {
				m.PostInterventionSuppressedProblem = make(map[string]string)
			}
			m.PostInterventionSuppressedProblem[probKey] = dedupDigest
		}
	}

	// Classify the current public execution state (WP-B2: 6 explicit execution states).
	triggers := m.evaluateAdaptiveTriggers(in, stepMadeProgress)
	switch {
	case in.EvidenceHypothesisConflict:
		base.ExecutionState = ExecStateWrongHypothesis
	case len(triggers) > 0:
		base.ExecutionState = ExecStateStalledExploration
	case !stepMadeProgress && in.EditActionDelta > 0 && !verifyRan && m.EditActions > 0:
		base.ExecutionState = ExecStateIncompleteVerification
	default:
		base.ExecutionState = ExecStateNormalExploration
	}

	// Post-intervention failure suppression gate: stay silent (while preserving autonomous recall)
	// while the same problem remains suppressed under the same relevant diagnostic evidence digest.
	if probKey != "" && m.PostInterventionSuppressedProblem != nil {
		if suppressedDigest, ok := m.PostInterventionSuppressedProblem[probKey]; ok && suppressedDigest == dedupDigest {
			base.Decision = ACIKeepSilent
			base.ReasonCode = ReasonPostInterventionFailureSuppressed
			base.Detail = "proactive intervention suppressed after preceding intervention failure on the same problem; autonomous recall remains allowed"
			return base, nil
		}
	}

	// Gate 3: Adaptive trigger assessment (ACI-01: default silent; never trigger merely because a precedent exists).
	if len(triggers) == 0 {
		base.Decision = ACIKeepSilent
		if stepMadeProgress && m.StepsObserved > 1 {
			base.ReasonCode = ReasonNormalExplorationProgressing
			base.Detail = "normal exploration is progressing; staying silent"
		} else {
			base.ReasonCode = ReasonDefaultSilentNoTrigger
			base.Detail = "default silent; no adaptive intervention trigger met"
		}
		return base, nil
	}
	base.TriggerReasons = triggers

	// Gate 4A: Privacy non-interference — filter out nil, PrivacyWithheld, and SourceFenced
	// candidates BEFORE public ranking or trace emission so public output never leaks whether
	// a protected candidate exists.
	publicCandidates := make([]*ACICandidate, 0, len(candidates))
	for _, cand := range candidates {
		if cand == nil || cand.L2Verdict.Privacy == PrivacyWithheld || cand.SourceFenced {
			continue
		}
		publicCandidates = append(publicCandidates, cand)
	}
	if len(publicCandidates) == 0 {
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNoCandidateAvailable
		base.Detail = "adaptive trigger met, but no usable candidate precedent available"
		return base, nil
	}

	outcomes := make([]ACICandidateCompetitionOutcome, 0, len(publicCandidates))
	var (
		bestSuggest      *ACIShadowDecision
		bestSuggestEmit  *ACICandidateEmissionKey
		bestProbe        *ACIShadowDecision
		bestProbeEmit    *ACICandidateEmissionKey
		bestDedup        *ACIShadowDecision
		bestVerifiedNEVI *ACIShadowDecision
		firstFallback    *ACIShadowDecision
	)

	for _, cand := range publicCandidates {
		dec, emitKey := c.evaluateSinglePublicCandidate(cand, in, dedupDigest, base)
		outcomes = append(outcomes, ACICandidateCompetitionOutcome{
			CandidateID:      cand.CandidateID,
			CandidateVersion: cand.CandidateVersion,
			ExperienceClass:  dec.ExperienceClass,
			EvidenceRank:     cand.EvidenceRank,
			Decision:         dec.Decision,
			ReasonCode:       dec.ReasonCode,
		})
		if firstFallback == nil {
			cp := dec
			firstFallback = &cp
		}
		switch dec.Decision {
		case ACISuggestPrecedent:
			if bestSuggest == nil {
				cp := dec
				bestSuggest = &cp
				bestSuggestEmit = emitKey
			}
		case ACINeedDisambiguation:
			if bestProbe == nil {
				cp := dec
				bestProbe = &cp
				bestProbeEmit = emitKey
			}
		case ACIKeepSilent:
			if bestDedup == nil && (dec.ReasonCode == ReasonCandidateDuplicateUnchanged || dec.ReasonCode == ReasonAlreadyReadInSession) {
				cp := dec
				bestDedup = &cp
			}
		case ACIInsufficientEvidence:
			if bestVerifiedNEVI == nil && (dec.ReasonCode == ReasonNEVIUnknownOrInsufficient || dec.ReasonCode == ReasonNEVIUncertainOverlap) {
				cp := dec
				bestVerifiedNEVI = &cp
			}
		}
	}

	attachComparisons := func(d ACIShadowDecision) ACIShadowDecision {
		if len(outcomes) > 1 {
			d.CandidateComparisons = outcomes
		}
		return d
	}

	if bestSuggest != nil {
		if bestSuggestEmit != nil {
			m.recordEmission(*bestSuggestEmit, dedupDigest)
		}
		return attachComparisons(*bestSuggest), outcomes
	}
	if bestProbe != nil {
		if bestProbeEmit != nil {
			m.recordEmission(*bestProbeEmit, dedupDigest)
		}
		return attachComparisons(*bestProbe), outcomes
	}
	if bestDedup != nil {
		return attachComparisons(*bestDedup), outcomes
	}
	if bestVerifiedNEVI != nil {
		return attachComparisons(*bestVerifiedNEVI), outcomes
	}
	return attachComparisons(*firstFallback), outcomes
}

func (c *ACIController) evaluateSinglePublicCandidate(
	cand *ACICandidate,
	in ACIStepInput,
	evDigest string,
	base ACIShadowDecision,
) (ACIShadowDecision, *ACICandidateEmissionKey) {
	m := c.Monitor
	// Complete authoritative provenance closure: Candidate.SourceSessionIDs + Locator.SessionID +
	// L2Verdict.EffectiveSources + Schema.ProvenanceSessions + Schema.Counterexamples + ProbeArgs sessions.
	l3Suppressed := c.Monitor.L3 != nil && cand.ClaimKey != "" && c.Monitor.L3.SuppressedClaimKeys[cand.ClaimKey]
	completeSources, okSources := collectAuthoritativeSources(cand)
	if !okSources {
		base.ExperienceClass = ExpClassUnknown
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMissingProvenance
		base.Detail = "candidate suppressed due to missing/invalid provenance lineage or invalid locator"
		return base, nil
	}

	base.CandidateID = cand.CandidateID
	base.CandidateVersion = cand.CandidateVersion
	base.ExperienceClass = ClassifyACIExperienceClass(cand, false, l3Suppressed)

	// If this specific candidate failed in an earlier intervention for this exact unresolved
	// (ProblemKey, CandidateID/CanonicalLocator, CandidateVersion, EvidenceDigest), suppress it
	// without leaking suppression across unrelated problems or after new resolving evidence arrives.
	probKey := normalizedProblemKey(in)
	failedMatch := m.hasFailedIntervention(probKey, cand.CandidateID, cand.CandidateVersion, evDigest)
	if !failedMatch && cand.Locator.Valid() {
		failedMatch = m.hasFailedIntervention(probKey, cand.Locator.Canonical(), "", evDigest)
	}
	if failedMatch {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonPostInterventionFailureSuppressed
		base.Detail = "candidate suppressed: previously emitted intervention failed on current unresolved problem"
		return base, nil
	}

	emKey := ACICandidateEmissionKey{
		CandidateID:      cand.CandidateID,
		CandidateVersion: cand.CandidateVersion,
	}
	alreadyRead, readAtCurrentDigest := sessionReadStatus(m, cand, evDigest)

	// Gate 4B: L2 Epistemic applicability, version drift, poisoning & single-pass guard (ACI-04).
	if decision, emitKey, handled := c.evaluateKnowledgeApplicability(cand, in, emKey, evDigest, base); handled {
		return decision, emitKey
	}

	// Gate 5: Exact (CandidateID, CandidateVersion, EvidenceDigest) deduplication & in-session reuse (ACI-05).
	if m.hasEmitted(emKey, evDigest) {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonCandidateDuplicateUnchanged
		base.DereferenceRequired = false
		base.Detail = "same candidate+version already emitted under unchanged evidence state; autonomous recall remains allowed"
		return base, nil
	}
	if readAtCurrentDigest {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonAlreadyReadInSession
		base.DereferenceRequired = false
		base.Detail = "precedent already read in current session under unchanged evidence state; avoiding duplicate dereference"
		return base, nil
	}

	// Gate 6: On-demand disambiguation — existing public execution evidence first (ACI-03).
	disambigDec, emitKey, disambigOK, usedExisting := c.evaluateDisambiguation(cand, in, emKey, evDigest, base)
	if !disambigOK {
		return disambigDec, emitKey
	}
	base.DisambiguationViaExisting = usedExisting
	base.ExperienceClass = ClassifyACIExperienceClass(cand, true, l3Suppressed)

	// Gate 7: Conservative unified-unit interval NEVI gate (ACI-02).
	neviIn := cand.NEVIInput
	if alreadyRead {
		neviIn.DereferenceAvoidedAlreadyRead = true
	}
	if usedExisting {
		neviIn.DisambiguationUsedExistingInfo = true
	}
	neviRes := EvaluateACINEVI(neviIn)
	base.NEVI = &neviRes

	switch neviRes.Status {
	case NEVIStatusUnknown:
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNEVIUnknownOrInsufficient
		base.Detail = "NEVI inputs incomplete or unknown (" + neviRes.Detail + "); staying conservatively silent"
		return base, nil
	case NEVIStatusConservativeNegative:
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonNEVINegativeConservative
		base.Detail = "NEVI interval upper bound <= 0; intervention not net-beneficial"
		return base, nil
	case NEVIStatusUncertainOverlap:
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNEVIUncertainOverlap
		base.Detail = "NEVI interval overlaps zero; staying conservatively silent until stronger evidence arrives"
		return base, nil
	}

	// Gate 8: Low-overhead Locator-Only delivery & prompt-injection / P5-MEM-10 compliance (ACI-05).
	cleanTags, err := ValidateACIMetadataTags(cand.MetadataTags, m.Config.MaxHintMetadataTags)
	if err != nil {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMetadataPolicyRejected
		base.Detail = err.Error()
		return base, nil
	}
	structuralLabel, okLabel := buildACIStructuralLabel(cand.ErrorClass, cleanTags)
	if !okLabel || !ValidStructuralLabel(structuralLabel) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMetadataPolicyRejected
		base.Detail = "structural label rejected by non-prose or prompt-injection guard"
		return base, nil
	}

	kind := "precedent_locator"
	obsJoined := strings.Join(in.ObservedPublicCues, "\n")
	recommendStrategy := cand.AllowStrategyRecommendation && isQualifiedForStrategyRecommendation(cand, obsJoined)
	if recommendStrategy {
		kind = "diagnostic_schema"
	}
	emittedStep := in.StepIndex
	if emittedStep <= 0 {
		emittedStep = m.StepsObserved
	}
	env := BuildLocatorHintEnvelope(
		fmt.Sprintf("aci-shadow-%s-s%d", cand.CandidateID, emittedStep),
		kind,
		[]HintLocator{cand.Locator},
		cand.FenceEpoch,
		structuralLabel,
		emittedStep,
	)
	env.SourceSessionIDs = completeSources
	env.HintID = computeHintID(env.Kind, env.TargetCallID, env.SourceSessionIDs, env.Locators, env.FenceEpoch, env.EmittedAtStep, env.Body, true)
	if !env.LineageComplete || !env.LocatorOnly || len(env.SourceSessionIDs) == 0 {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMissingProvenance
		base.Detail = "locator-only hint envelope failed lineage completeness invariant"
		return base, nil
	}

	base.Decision = ACISuggestPrecedent
	base.HintEnvelope = env
	base.MetadataTags = cleanTags
	base.DereferenceRequired = !alreadyRead
	if recommendStrategy {
		base.AuthorityLevel = AuthorityRecommendRepairStrategy
		base.ReasonCode = ReasonSuggestValidatedRepairStrategy
		base.Detail = "validated candidate passed L2, existing-evidence disambiguation, and conservative NEVI gate (repair execution remains Core-gated)"
	} else {
		base.AuthorityLevel = AuthorityPointHistoricalEvidence
		base.ReasonCode = ReasonSuggestLocatorOnly
		base.Detail = "candidate passed L2, existing-evidence disambiguation, and conservative NEVI gate; emitting Locator-Only pointer"
	}
	return base, &emKey
}

func (m *ACISessionMonitor) evaluateAdaptiveTriggers(in ACIStepInput, stepMadeProgress bool) []string {
	var reasons []string
	// If the agent is actively making progress and there is no evidence-hypothesis conflict,
	// do not misclassify long-horizon exploration as a stall (ACI-01).
	if stepMadeProgress && !in.EvidenceHypothesisConflict {
		return nil
	}

	if in.EvidenceHypothesisConflict {
		reasons = append(reasons, "evidence_hypothesis_conflict")
	}
	if m.UnresolvedDomainFailure && m.SameProblemFailureStreak >= m.Config.SameProblemFailureThreshold {
		reasons = append(reasons, "repeated_unresolved_same_problem")
	}
	if m.UnresolvedDomainFailure && m.SameProblemFailureStreak < m.Config.SameProblemFailureThreshold && m.AlternatingDomainFailureStreak >= 2 {
		reasons = append(reasons, "alternating_unresolved_failures")
	}
	if m.UnresolvedDomainFailure && m.RepeatedStrategyStreak >= m.Config.RepeatedStrategyThreshold {
		reasons = append(reasons, "repeated_strategy_without_improvement")
	}
	if m.UnresolvedDomainFailure && m.EditsWithoutVerifyImprove >= m.Config.EditsWithoutImproveThreshold {
		reasons = append(reasons, "edits_without_verify_improvement")
	}
	if m.UnresolvedDomainFailure && m.ConsecutiveNoProgressSteps >= m.Config.StallNoProgressSteps {
		reasons = append(reasons, "stalled_no_progress")
	}
	if in.BudgetKnown && !math.IsNaN(in.BudgetRemainingRatio) &&
		in.BudgetRemainingRatio >= 0 && in.BudgetRemainingRatio <= 1 &&
		in.BudgetRemainingRatio <= m.Config.LowBudgetThresholdRatio &&
		m.UnresolvedDomainFailure && m.ConsecutiveNoProgressSteps >= 1 {
		reasons = append(reasons, "insufficient_progress_under_finite_budget")
	}
	return reasons
}

func (c *ACIController) evaluateKnowledgeApplicability(
	cand *ACICandidate,
	in ACIStepInput,
	emKey ACICandidateEmissionKey,
	evDigest string,
	base ACIShadowDecision,
) (ACIShadowDecision, *ACICandidateEmissionKey, bool) {
	// L2 Withdrawn / Conflicted / Unsupported suppression (reusing L2 EpistemicVerdict & L3 SuppressedClaimKeys).
	if cand.L2Verdict.Logical == LogicWithdrawn {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2Withdrawn
		base.Detail = "candidate suppressed: L2 status is withdrawn"
		return base, nil, true
	}
	if cand.L2Verdict.Logical == LogicConflicted ||
		(c.Monitor.L3 != nil && cand.ClaimKey != "" && c.Monitor.L3.SuppressedClaimKeys[cand.ClaimKey]) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2Conflicted
		base.Detail = "candidate suppressed: L2 conflict or SuppressedClaimKeys match"
		return base, nil, true
	}
	if cand.UnmitigatedCounterexample {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2CounterexampleBlocked
		base.Detail = "candidate suppressed: unmitigated counterexample recorded against precedent"
		return base, nil, true
	}
	if cand.L2Verdict.ContestedUnverified {
		dec, emitKey := c.handleRevalidationOrInsufficient(
			cand, in, emKey, evDigest, base,
			ReasonL2ContestedUnverified,
			"candidate is contested by an unverified opposing claim of >= EvidenceRank; suggesting read-only disambiguation probe",
			"candidate is contested by an unverified opposing claim of >= EvidenceRank; staying silent pending disambiguation",
		)
		return dec, emitKey, true
	}
	if cand.Poisoned || cand.L2Verdict.Logical == LogicUnsupported {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonUnverifiedOrPoisonedCandidate
		base.Detail = "candidate suppressed: poisoned or L2 unsupported"
		return base, nil, true
	}
	if cand.Schema != nil && (cand.Schema.State == SchemaRejected || cand.Schema.State == SchemaNeedsRevision) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonUnverifiedOrPoisonedCandidate
		base.Detail = "candidate suppressed: L4 schema state is rejected or needs_revision"
		return base, nil, true
	}

	// Version binding: explicitly separate confirmed_stale vs needs_revalidation, and fail closed
	// when VersionStatus is empty or unknown (must explicitly equal VersionCompatible to deliver).
	if cand.VersionStatus == VersionConfirmedStale ||
		(cand.L2Verdict.Logical == LogicStale && cand.VersionStatus != VersionNeedsRevalidation) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2ConfirmedStale
		base.Detail = "candidate suppressed: confirmed stale / superseded version"
		return base, nil, true
	}
	if cand.VersionStatus != VersionCompatible || cand.L2Verdict.Logical == LogicUnknown {
		dec, emitKey := c.handleRevalidationOrInsufficient(
			cand, in, emKey, evDigest, base,
			ReasonVersionNeedsRevalidation,
			"version unconfirmed or drifted (needs_revalidation, not confirmed stale); suggesting low-cost read-only probe",
			"version unconfirmed or drifted (needs_revalidation, not confirmed stale); insufficient evidence to suggest precedent",
		)
		return dec, emitKey, true
	}

	// Poisoning & multi-factor verification admission (ACI-04):
	// Single VerificationRecord=passed is partial evidence only and MUST NOT auto-promote to
	// cross-project / cross-version directly executable experience.
	if cand.VerificationPassCount <= 0 {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonUnverifiedOrPoisonedCandidate
		base.Detail = "candidate has zero verified passes; suppressing unverified precedent"
		return base, nil, true
	}
	if cand.CrossProjectOrCrossVersion && !cand.CrossScopeRevalidated {
		dec, emitKey := c.handleRevalidationOrInsufficient(
			cand, in, emKey, evDigest, base,
			ReasonSinglePassCrossScopeUnqualified,
			"single-pass precedent lacks cross-project/cross-version revalidation; suggesting read-only local check",
			"single verification pass is partial evidence only and cannot auto-promote across project/version boundaries",
		)
		return dec, emitKey, true
	}

	if !cand.L2Verdict.Usable {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2NotUsable
		base.Detail = "candidate L2 verdict is not usable"
		return base, nil, true
	}
	return base, nil, false
}

// handleRevalidationOrInsufficient enforces ACI-03 & ACI-05 before emitting NEED_DISAMBIGUATION
// on version-drift or cross-scope revalidation paths:
//  1. Existing public AvoidWhen / contradicting cues suppress immediately (never probe a falsified candidate).
//  2. Exact (CandidateID, Version, EvidenceDigest) dedup prevents duplicate NEED_DISAMBIGUATION spam.
//  3. If ObservedPublicCues already satisfies the probe's expected cues, do not recommend a redundant probe.
//  4. Suggest a validated read-only probe ONLY if value conservatively exceeds cost, returning emitKey for the winner.
func (c *ACIController) handleRevalidationOrInsufficient(
	cand *ACICandidate,
	in ACIStepInput,
	emKey ACICandidateEmissionKey,
	evDigest string,
	base ACIShadowDecision,
	reason ACIReasonCode,
	probeDetail string,
	insuffDetail string,
) (ACIShadowDecision, *ACICandidateEmissionKey) {
	if contradicted, detail := checkObservedContradictions(cand, in.ObservedPublicCues); contradicted {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonFalseAnalogyAvoidWhen
		base.Detail = detail
		return base, nil
	}
	if c.Monitor.hasEmitted(emKey, evDigest) {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonCandidateDuplicateUnchanged
		base.DereferenceRequired = false
		base.Detail = "same candidate+version already emitted under unchanged evidence state; autonomous recall remains allowed"
		return base, nil
	}
	probe, legacyUnstructured := buildValidReadOnlyProbeSuggestion(cand)
	if probe != nil &&
		cand.ProbeEstimate.ConservativePositive() &&
		!observedCuesSatisfyAll(in.ObservedPublicCues, probe.ExpectedCueFeatures) {
		base.Decision = ACINeedDisambiguation
		base.ReasonCode = reason
		base.AuthorityLevel = AuthoritySuggestReadOnlyProbe
		base.ProbeSuggestion = probe
		base.Detail = probeDetail
		return base, &emKey
	}
	base.Decision = ACIInsufficientEvidence
	base.ReasonCode = reason
	if legacyUnstructured {
		base.Detail = insuffDetail + "; legacy flat CommandTemplate lacks StructuredProbeArgs (needs_revalidation)"
	} else {
		base.Detail = insuffDetail
	}
	return base, nil
}

func (c *ACIController) evaluateDisambiguation(
	cand *ACICandidate,
	in ACIStepInput,
	emKey ACICandidateEmissionKey,
	evDigest string,
	base ACIShadowDecision,
) (ACIShadowDecision, *ACICandidateEmissionKey, bool, bool) {
	// Stage 1A: Check AvoidWhen and contradicting public cues FIRST (blocks false analogy S1-07!).
	if contradicted, detail := checkObservedContradictions(cand, in.ObservedPublicCues); contradicted {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonFalseAnalogyAvoidWhen
		base.Detail = detail
		return base, nil, false, false
	}

	// Stage 1B: Collect required non-symptom disambiguating cues.
	// Symptom similarity alone NEVER establishes identical root cause (ACI-03).
	var reqCues []string
	if cand.Schema != nil {
		if len(cand.Schema.Probe.ExpectedCueFeatures) > 0 {
			reqCues = append(reqCues, cand.Schema.Probe.ExpectedCueFeatures...)
		} else if strings.TrimSpace(cand.Schema.Probe.ExpectedCue) != "" {
			reqCues = append(reqCues, cand.Schema.Probe.ExpectedCue)
		}
	}
	for _, rc := range cand.RequiredDisambiguationCues {
		if trimmed := strings.TrimSpace(rc); trimmed != "" && !slices.Contains(reqCues, trimmed) {
			reqCues = append(reqCues, trimmed)
		}
	}
	if len(reqCues) == 0 {
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonSymptomOnlyInsufficient
		base.Detail = "symptom similarity alone is insufficient; candidate defines no root-cause disambiguation cues"
		return base, nil, false, false
	}

	// Check whether already-observed public execution evidence satisfies ALL required cues (zero extra probe!).
	obsJoined := strings.Join(in.ObservedPublicCues, "\n")
	allMatched := len(in.ObservedPublicCues) > 0
	if allMatched && cand.Schema != nil {
		matched, reason := EvaluateDisambiguatingProbe(*cand.Schema, obsJoined, obsJoined)
		if strings.HasPrefix(reason, "blocked_by_avoid_when:") {
			base.Decision = ACISuppressCandidate
			base.ReasonCode = ReasonFalseAnalogyAvoidWhen
			base.Detail = "false analogy suppressed by L4 EvaluateDisambiguatingProbe"
			return base, nil, false, false
		}
		if !matched {
			allMatched = false
		}
	}
	if allMatched && !observedCuesSatisfyAll(in.ObservedPublicCues, reqCues) {
		allMatched = false
	}
	if allMatched {
		return base, nil, true, true
	}

	// Stage 2: Existing public evidence is insufficient -> suggest read-only probe ONLY if backed
	// by validated versioned StructuredProbeArgs, value > cost, AND at least one cue not yet observed.
	// Legacy flat-only CommandTemplate probes fail closed with REASON_LEGACY_PROBE_NEEDS_REVALIDATION.
	probe, legacyUnstructured := buildValidReadOnlyProbeSuggestion(cand)
	if probe != nil &&
		cand.ProbeEstimate.ConservativePositive() &&
		!observedCuesSatisfyAll(in.ObservedPublicCues, probe.ExpectedCueFeatures) {
		base.Decision = ACINeedDisambiguation
		base.ReasonCode = ReasonNeedReadOnlyProbe
		base.AuthorityLevel = AuthoritySuggestReadOnlyProbe
		base.ProbeSuggestion = probe
		base.Detail = "existing public evidence insufficient for root-cause disambiguation; suggesting structured read-only probe whose conservative value exceeds cost"
		return base, &emKey, false, false
	}

	base.Decision = ACIInsufficientEvidence
	if legacyUnstructured {
		base.ReasonCode = ReasonLegacyProbeNeedsRevalidation
		base.Detail = "legacy unstructured CommandTemplate lacks versioned StructuredProbeArgs; marked needs_revalidation and withheld fail-closed"
		return base, nil, false, false
	}
	base.ReasonCode = ReasonDisambiguationInsufficient
	base.Detail = "existing public evidence insufficient and no net-beneficial read-only probe available; staying silent"
	return base, nil, false, false
}

func checkObservedContradictions(cand *ACICandidate, observedCues []string) (bool, string) {
	if cand == nil || len(observedCues) == 0 {
		return false, ""
	}
	obsJoined := strings.Join(observedCues, "\n")
	obsSet := make(map[string]bool, len(observedCues))
	for _, cue := range observedCues {
		if trimmed := strings.TrimSpace(cue); trimmed != "" {
			obsSet[trimmed] = true
		}
	}
	avoidList := slices.Clone(cand.AvoidWhenCues)
	if cand.Schema != nil {
		avoidList = append(avoidList, cand.Schema.AvoidWhen...)
	}
	for _, avoid := range avoidList {
		if strings.TrimSpace(avoid) != "" && (obsSet[avoid] || avoidWhenMatches(avoid, obsJoined)) {
			return true, "false analogy suppressed: observed public cue hit AvoidWhen guard"
		}
	}
	for _, contra := range cand.ContradictingCues {
		if strings.TrimSpace(contra) != "" && (obsSet[contra] || avoidWhenMatches(contra, obsJoined)) {
			return true, "false analogy suppressed: observed public cue contradicts precedent root cause"
		}
	}
	return false, ""
}

func observedCuesSatisfyAll(observedCues, requiredCues []string) bool {
	if len(observedCues) == 0 || len(requiredCues) == 0 {
		return false
	}
	for _, rc := range requiredCues {
		if !observedCuesPositivelyMatch(observedCues, rc) {
			return false
		}
	}
	return true
}

func normalizeCueSeparators(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	s = strings.ReplaceAll(s, "-", " ")
	return normalizeProbeLine(s)
}

func observedCuesPositivelyMatch(observedCues []string, requiredCue string) bool {
	rcTrim := strings.TrimSpace(requiredCue)
	if rcTrim == "" {
		return false
	}
	normFeat := normalizeProbeLine(rcTrim)
	normSepFeat := normalizeCueSeparators(rcTrim)
	if normFeat == "" && normSepFeat == "" {
		return false
	}
	for _, rawCue := range observedCues {
		for _, line := range strings.Split(rawCue, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			matched := trimmed == rcTrim
			normLine := normalizeProbeLine(trimmed)
			normSepLine := normalizeCueSeparators(trimmed)
			if !matched && normFeat != "" && containsWithTokenBoundary(normLine, normFeat) {
				matched = true
			}
			if !matched && normSepFeat != "" && containsWithTokenBoundary(normSepLine, normSepFeat) {
				matched = true
			}
			if !matched {
				continue
			}
			if cueLineIsNegated(normSepLine, normSepFeat) {
				continue
			}
			return true
		}
	}
	return false
}

// cueLineIsNegated rejects affirmative cue satisfaction when the matched clause explicitly
// negates the required cue (e.g., "<cue> is not present", "without <cue>", "no <cue>"),
// while allowing required cues that themselves name a missing/negative condition.
func cueLineIsNegated(normSepLine, normSepFeat string) bool {
	if normSepLine == "" || normSepFeat == "" {
		return false
	}
	negMarkers := []string{
		"is not present", "not present", "is not enabled", "not enabled",
		"is not found", "not found", "is not set", "not set",
		"is not configured", "not configured", "is not active", "not active",
		"is not supported", "not supported", "is not available", "not available",
		"is not used", "not used", "does not exist", "do not exist",
		"is absent", "is false", "is disabled",
	}
	for _, marker := range negMarkers {
		if strings.Contains(normSepFeat, marker) {
			continue
		}
		if containsWithTokenBoundary(normSepLine, marker) {
			return true
		}
	}
	prefixNegs := []string{"no ", "not ", "without ", "never "}
	for _, pref := range prefixNegs {
		if strings.HasPrefix(normSepFeat, pref) {
			continue
		}
		if containsWithTokenBoundary(normSepLine, pref+normSepFeat) {
			return true
		}
	}
	return false
}

// buildValidReadOnlyProbeSuggestion validates a candidate's read-only disambiguating probe
// strictly via versioned StructuredProbeArgs (ACI-P2-01). Flattened CommandTemplate strings are
// NEVER parsed back as machine arguments; legacy flat-only schemas return (nil, true) fail-closed.
func buildValidReadOnlyProbeSuggestion(cand *ACICandidate) (suggestion *ACIProbeSuggestion, legacyUnstructured bool) {
	if cand == nil || cand.Schema == nil {
		return nil, false
	}
	p := cand.Schema.Probe
	cue := strings.TrimSpace(p.ExpectedCue)
	if !p.SideEffectFree || !p.ProbeObserved || !readProbeTools[p.Tool] || cue == "" {
		return nil, false
	}
	if p.LegacyUnstructured || p.ProbeArgs == nil {
		if p.LegacyUnstructured || strings.TrimSpace(p.CommandTemplate) != "" {
			return nil, true
		}
		return nil, false
	}
	schemaProv, err := collectSchemaProvenanceClosure(*cand.Schema)
	if err != nil {
		return nil, false
	}
	if err := ValidateStructuredProbeArgs(p.ProbeArgs, p.Tool, cand.Schema.DefinitionVersion, schemaProv); err != nil {
		return nil, false
	}
	if !knowledge.SafeExperienceText(cue, 256) {
		return nil, false
	}
	features := slices.Clone(p.ExpectedCueFeatures)
	if len(features) == 0 {
		features = []string{cue}
	}
	for _, feat := range features {
		if strings.TrimSpace(feat) == "" || !knowledge.SafeExperienceText(feat, 256) {
			return nil, false
		}
	}
	displayCmd := RenderDisplayProbeTemplate(p.ProbeArgs)
	return &ACIProbeSuggestion{
		Tool:                p.Tool,
		ProbeArgs:           p.ProbeArgs.Clone(),
		CommandTemplate:     displayCmd,
		ExpectedCue:         cue,
		ExpectedCueFeatures: features,
		SideEffectFree:      true,
	}, false
}

func isQualifiedForStrategyRecommendation(cand *ACICandidate, obsJoined string) bool {
	if cand == nil || cand.Schema == nil {
		return false
	}
	if cand.Schema.State != SchemaValidated {
		return false
	}
	if cand.Schema.Repair.RequiresHostGate {
		return false
	}
	if cand.CrossProjectOrCrossVersion && !cand.CrossScopeRevalidated {
		return false
	}
	// Single VerificationRecord=passed (count < 2) NEVER promotes to Level 3 strategy recommendation.
	if cand.VerificationPassCount < 2 {
		return false
	}
	// Strictly reuse L4 SelectApplicableSchemaForExecution (hostApproved=false in Shadow Mode).
	// Schemas missing StrategySteps or failing L4 Validate() NEVER receive Level 3 strategy authority.
	selected, _ := SelectApplicableSchemaForExecution(*cand.Schema, obsJoined, obsJoined, false)
	return selected
}

// collectAuthoritativeSources validates and merges the complete conjunctive provenance closure:
// Candidate.SourceSessionIDs, Locator.SessionID, L2Verdict.EffectiveSources, Schema.ProvenanceSessions,
// and Schema.Counterexamples sessions. Fails closed if any declared source is empty or unsafe.
func collectAuthoritativeSources(cand *ACICandidate) ([]string, bool) {
	if cand == nil || !cand.Locator.Valid() || len(cand.SourceSessionIDs) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(cand.SourceSessionIDs)+len(cand.L2Verdict.EffectiveSources)+2)
	addStrict := func(s string) bool {
		if !reSafeLocatorID.MatchString(s) {
			return false
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
		return true
	}
	if !addStrict(cand.Locator.SessionID) {
		return nil, false
	}
	for _, s := range cand.SourceSessionIDs {
		if !addStrict(s) {
			return nil, false
		}
	}
	for _, s := range cand.L2Verdict.EffectiveSources {
		if !addStrict(s) {
			return nil, false
		}
	}
	if cand.Schema != nil {
		for _, s := range cand.Schema.ProvenanceSessions {
			if !addStrict(s) {
				return nil, false
			}
		}
		for _, ce := range cand.Schema.Counterexamples {
			if !addStrict(ce.SessionID) {
				return nil, false
			}
		}
		if cand.Schema.Probe.ProbeArgs != nil {
			for _, s := range cand.Schema.Probe.ProbeArgs.SourceSessions {
				if !addStrict(s) {
					return nil, false
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	slices.Sort(out)
	return out, true
}

func buildACIStructuralLabel(errClass string, cleanTags []string) (string, bool) {
	parts := make([]string, 0, 1+len(cleanTags))
	if strings.TrimSpace(errClass) != "" {
		cls := normalizeStructuralClassToken(errClass)
		if cls != "" && cls != "unknown" {
			if !isSafeACIMetadataToken(cls) {
				return "", false
			}
			parts = append(parts, "class="+cls)
		}
	}
	parts = append(parts, cleanTags...)
	return strings.Join(parts, ","), true
}

func sessionReadStatus(m *ACISessionMonitor, cand *ACICandidate, currentDigest string) (everRead bool, readAtCurrentDigest bool) {
	digID, okID := m.ReadPrecedentDigest[cand.CandidateID]
	digSess, okSess := m.ReadPrecedentDigest[cand.Locator.SessionID]
	digLoc, okLoc := m.ReadLocatorDigest[cand.Locator.Canonical()]
	everRead = okID || okSess || okLoc
	readAtCurrentDigest = (okID && digID == currentDigest) || (okSess && digSess == currentDigest) || (okLoc && digLoc == currentDigest)
	return everRead, readAtCurrentDigest
}

func effectiveEvidenceDigest(in ACIStepInput) string {
	if d := strings.TrimSpace(in.EvidenceDigest); d != "" {
		return d
	}
	return fmt.Sprintf("rev:%d", in.EvidenceRevision)
}

func normalizedProblemKey(in ACIStepInput) string {
	if k := strings.TrimSpace(in.ProblemKey); k != "" {
		return k
	}
	return strings.TrimSpace(in.ErrorClass)
}
