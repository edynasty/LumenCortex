package eca

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// ACICandidateEmissionKey identifies a specific candidate + version pair for exact deduplication
// under unchanged evidence state (ACI-05). Never keys on errClass alone.
type ACICandidateEmissionKey struct {
	CandidateID      string
	CandidateVersion string
}

// ACISessionMonitor tracks public execution signals for ACI-01/ACI-05 while composing the existing
// L3SessionTracker (l3_metacog.go) without creating a parallel cognitive framework.
type ACISessionMonitor struct {
	Config ACIConfig
	// L3 retains compatibility with existing ECA L3SessionTracker & ApplyL2Verdicts suppression state.
	L3 *L3SessionTracker

	// Strictly separated public execution counters (ACI-01):
	StepsObserved              int
	ModelRequests              int
	ToolCalls                  int
	EditActions                int
	ProgressEvents             int
	InfraFailures              int
	DomainFailures             int
	UnresolvedDomainFailure    bool
	LastProblemKey             string
	SameProblemFailureStreak   int
	LastStrategyFingerprint    string
	RepeatedStrategyStreak     int
	EditsWithoutVerifyImprove  int
	ConsecutiveNoProgressSteps int
	LastVerifyPassedStep       int

	// Session-local read & emission state (ACI-05):
	// ReadPrecedentDigest / ReadLocatorDigest record the evidence digest at the time a precedent was read
	// so unchanged-evidence duplicates are suppressed while new evidence triggers clean re-evaluation.
	ReadPrecedentDigest map[string]string
	ReadLocatorDigest   map[string]string
	LastEmittedDigest   map[ACICandidateEmissionKey]string
	LastEmittedRev      map[ACICandidateEmissionKey]int64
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
		Config:              cfg,
		L3:                  tracker,
		ReadPrecedentDigest: make(map[string]string),
		ReadLocatorDigest:   make(map[string]string),
		LastEmittedDigest:   make(map[ACICandidateEmissionKey]string),
		LastEmittedRev:      make(map[ACICandidateEmissionKey]int64),
	}, nil
}

// ApplyL2Verdicts feeds L2 verdicts into the composed L3SessionTracker, reusing the exact existing
// L2->L3 Epistemic suppression boundary (SuppressedClaimKeys).
func (m *ACISessionMonitor) ApplyL2Verdicts(claimKeyByItemID map[string]string, verdicts map[string]EpistemicVerdict) {
	if m == nil || m.L3 == nil {
		return
	}
	m.L3.ApplyL2Verdicts(claimKeyByItemID, verdicts)
}

// RefreshL2Verdicts replaces SuppressedClaimKeys from a fresh L2 EvidenceSnapshot so arrival of
// new resolving evidence can symmetrically clear or newly activate suppression (ACI-04).
func (m *ACISessionMonitor) RefreshL2Verdicts(claimKeyByItemID map[string]string, verdicts map[string]EpistemicVerdict) {
	if m == nil || m.L3 == nil {
		return
	}
	m.L3.SuppressedClaimKeys = make(map[string]bool)
	m.L3.ApplyL2Verdicts(claimKeyByItemID, verdicts)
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

// EvaluateShadow evaluates one strictly causal step using ONLY public observations up to step t.
// It never touches live models, Core execution paths, or hidden reasoning.
func (c *ACIController) EvaluateShadow(in ACIStepInput) ACIShadowDecision {
	evDigest := effectiveEvidenceDigest(in)
	base := ACIShadowDecision{
		StepIndex:             in.StepIndex,
		Decision:              ACIKeepSilent,
		ReasonCode:            ReasonDefaultSilentNoTrigger,
		AuthorityLevel:        AuthorityNone,
		ExecuteRepairAllowed:  false, // Hard invariant: ACI NEVER grants direct repair execution.
		AllowAutonomousRecall: true,  // Hard invariant: ACI NEVER forbids normal autonomous recall.
		EvidenceRevision:      in.EvidenceRevision,
		EvidenceDigest:        evDigest,
	}

	if c == nil || c.Monitor == nil {
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNoCandidateAvailable
		base.Detail = "uninitialized ACI controller"
		return base
	}

	// Gate 0: Hidden-reasoning hard boundary (fail-closed, zero state mutation).
	if in.ContainsHiddenReasoning || strings.TrimSpace(in.PrivateReasoningPayload) != "" {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonHiddenReasoningForbidden
		base.HiddenReasoningRejected = true
		base.Detail = "hidden reasoning input rejected; ACI operates strictly on public execution signals"
		return base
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
	for _, id := range in.AlreadyReadPrecedentIDs {
		if id != "" {
			if _, exists := m.ReadPrecedentDigest[id]; !exists {
				m.ReadPrecedentDigest[id] = evDigest
			}
		}
	}
	for _, loc := range in.AlreadyReadLocators {
		if loc != "" {
			if _, exists := m.ReadLocatorDigest[loc]; !exists {
				m.ReadLocatorDigest[loc] = evDigest
			}
		}
	}

	// Gate 1: Strict separation of infrastructure vs domain failure (ACI-01).
	failureKind := ClassifyACIFailure(in.FailureKind, in.ErrorClass, in.ErrorDetail)
	if in.FailureObserved && failureKind == ACIFailureInfra {
		m.InfraFailures++
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonInfraFailureExcluded
		base.Detail = "infrastructure/transport/provider failure excluded from domain experience intervention"
		return base
	}

	// Gate 2: Verification pass resets unresolved failure & stall state (ACI-01).
	if in.VerifyRan && in.VerifyPassed {
		m.UnresolvedDomainFailure = false
		m.SameProblemFailureStreak = 0
		m.LastProblemKey = ""
		m.RepeatedStrategyStreak = 0
		m.LastStrategyFingerprint = ""
		m.EditsWithoutVerifyImprove = 0
		m.ConsecutiveNoProgressSteps = 0
		m.LastVerifyPassedStep = in.StepIndex
		m.ProgressEvents++
		if m.L3 != nil {
			m.L3.ObservedVerifyPass = true
			m.L3.UnresolvedDomainFail = false
			m.L3.TrailingDomainFailure = false
			m.L3.MutatedSinceLastVerify = false
			m.L3.ConsecDomainFails = 0
		}
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonVerificationRecovered
		base.Detail = "verification succeeded; failure and stall state reset"
		return base
	}

	// Update progress, edit-without-improvement, and domain failure counters.
	stepMadeProgress := in.ProgressObserved || (in.VerifyRan && in.VerifyImproved)
	if stepMadeProgress {
		m.ProgressEvents++
		m.ConsecutiveNoProgressSteps = 0
		if in.VerifyImproved {
			m.EditsWithoutVerifyImprove = 0
		}
	} else {
		m.ConsecutiveNoProgressSteps++
	}

	if in.EditActionDelta > 0 && !in.VerifyImproved {
		m.EditsWithoutVerifyImprove += in.EditActionDelta
		if m.L3 != nil {
			m.L3.MutatedSinceLastVerify = true
			if m.UnresolvedDomainFailure {
				m.L3.IterativeEditCycles += in.EditActionDelta
			}
		}
	}

	if in.FailureObserved && failureKind == ACIFailureDomain {
		m.DomainFailures++
		m.UnresolvedDomainFailure = true
		probKey := normalizedProblemKey(in)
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
		if fp == m.LastStrategyFingerprint && !stepMadeProgress {
			m.RepeatedStrategyStreak++
		} else {
			m.LastStrategyFingerprint = fp
			m.RepeatedStrategyStreak = 1
		}
	}

	// Gate 3: Adaptive trigger assessment (ACI-01: default silent; never trigger merely because a precedent exists).
	triggers := m.evaluateAdaptiveTriggers(in, stepMadeProgress)
	if len(triggers) == 0 {
		base.Decision = ACIKeepSilent
		if stepMadeProgress && m.StepsObserved > 1 {
			base.ReasonCode = ReasonNormalExplorationProgressing
			base.Detail = "normal exploration is progressing; staying silent"
		} else {
			base.ReasonCode = ReasonDefaultSilentNoTrigger
			base.Detail = "default silent; no adaptive intervention trigger met"
		}
		return base
	}
	base.TriggerReasons = triggers

	// No candidate available after trigger -> stay conservatively insufficient/silent.
	if in.Candidate == nil {
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNoCandidateAvailable
		base.Detail = "adaptive trigger met, but no candidate precedent available"
		return base
	}

	cand := in.Candidate
	// Gate 4A: Privacy & Provenance first (non-interference: never leak withheld candidate IDs!).
	if cand.L2Verdict.Privacy == PrivacyWithheld || cand.SourceFenced {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonPrivacyWithheld
		base.Detail = "candidate suppressed by L2 privacy/fence boundary"
		return base
	}
	if !validProvenanceSources(cand.SourceSessionIDs, cand.Locator) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMissingProvenance
		base.Detail = "candidate suppressed due to missing/invalid provenance sessions or invalid locator"
		return base
	}

	base.CandidateID = cand.CandidateID
	base.CandidateVersion = cand.CandidateVersion

	// Gate 4B: L2 Epistemic applicability, version drift, poisoning & single-pass guard (ACI-04).
	if decision, handled := c.evaluateKnowledgeApplicability(cand, base); handled {
		return decision
	}

	// Gate 5: Exact candidate+version+evidence deduplication & in-session reuse (ACI-05).
	// Never bans autonomous recall or permanently bans an entire error class.
	emKey := ACICandidateEmissionKey{
		CandidateID:      cand.CandidateID,
		CandidateVersion: cand.CandidateVersion,
	}
	if prevDigest, wasEmitted := m.LastEmittedDigest[emKey]; wasEmitted && prevDigest == evDigest {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonCandidateDuplicateUnchanged
		base.DereferenceRequired = false
		base.Detail = "same candidate+version already emitted under unchanged evidence state; autonomous recall remains allowed"
		return base
	}
	readDig, alreadyRead := lookupSessionReadDigest(m, cand)
	if alreadyRead && readDig == evDigest {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonAlreadyReadInSession
		base.DereferenceRequired = false
		base.Detail = "precedent already read in current session under unchanged evidence state; avoiding duplicate dereference"
		return base
	}

	// Gate 6: On-demand disambiguation — existing public execution evidence first (ACI-03).
	disambigDec, disambigOK, usedExisting := c.evaluateDisambiguation(cand, in, base)
	if !disambigOK {
		return disambigDec
	}
	base.DisambiguationViaExisting = usedExisting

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
		return base
	case NEVIStatusConservativeNegative:
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonNEVINegativeConservative
		base.Detail = "NEVI interval upper bound <= 0; intervention not net-beneficial"
		return base
	case NEVIStatusUncertainOverlap:
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNEVIUncertainOverlap
		base.Detail = "NEVI interval overlaps zero; staying conservatively silent until stronger evidence arrives"
		return base
	}

	// Gate 8: Low-overhead Locator-Only delivery & prompt-injection / P5-MEM-10 compliance (ACI-05).
	cleanTags, err := ValidateACIMetadataTags(cand.MetadataTags, m.Config.MaxHintMetadataTags)
	if err != nil {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMetadataPolicyRejected
		base.Detail = err.Error()
		return base
	}
	structuralLabel := buildACIStructuralLabel(cand.ErrorClass, cleanTags)
	if !ValidStructuralLabel(structuralLabel) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMetadataPolicyRejected
		base.Detail = "combined structural label exceeds ValidStructuralLabel boundary"
		return base
	}

	kind := "precedent_locator"
	recommendStrategy := cand.AllowStrategyRecommendation && isQualifiedForStrategyRecommendation(cand)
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
	// Preserve ALL co-source sessions (P6-ID10-07) and recompute deterministic HintID over complete lineage.
	env.SourceSessionIDs = mergeUniqueSortedSources(env.SourceSessionIDs, cand.SourceSessionIDs)
	env.HintID = computeHintID(env.Kind, env.TargetCallID, env.SourceSessionIDs, env.Locators, env.FenceEpoch, env.EmittedAtStep, env.Body, true)
	if !env.LineageComplete || !env.LocatorOnly || len(env.SourceSessionIDs) == 0 {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMissingProvenance
		base.Detail = "locator-only hint envelope failed lineage completeness invariant"
		return base
	}

	// Record emission for exact (candidateID, version, evidenceDigest) deduplication.
	m.LastEmittedDigest[emKey] = evDigest
	m.LastEmittedRev[emKey] = in.EvidenceRevision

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
	return base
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

func (c *ACIController) evaluateKnowledgeApplicability(cand *ACICandidate, base ACIShadowDecision) (ACIShadowDecision, bool) {
	// L2 Withdrawn / Conflicted / Unsupported suppression (reusing L2 EpistemicVerdict & L3 SuppressedClaimKeys).
	if cand.L2Verdict.Logical == LogicWithdrawn {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2Withdrawn
		base.Detail = "candidate suppressed: L2 status is withdrawn"
		return base, true
	}
	if cand.L2Verdict.Logical == LogicConflicted ||
		(c.Monitor.L3 != nil && cand.ClaimKey != "" && c.Monitor.L3.SuppressedClaimKeys[cand.ClaimKey]) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2Conflicted
		base.Detail = "candidate suppressed: L2 conflict or SuppressedClaimKeys match"
		return base, true
	}
	if cand.Poisoned || cand.L2Verdict.Logical == LogicUnsupported {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonUnverifiedOrPoisonedCandidate
		base.Detail = "candidate suppressed: poisoned or L2 unsupported"
		return base, true
	}
	if cand.Schema != nil && (cand.Schema.State == SchemaRejected || cand.Schema.State == SchemaNeedsRevision) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonUnverifiedOrPoisonedCandidate
		base.Detail = "candidate suppressed: L4 schema state is rejected or needs_revision"
		return base, true
	}

	// Version binding: explicitly separate confirmed_stale vs needs_revalidation (ACI-04).
	if cand.VersionStatus == VersionConfirmedStale ||
		(cand.L2Verdict.Logical == LogicStale && cand.VersionStatus != VersionNeedsRevalidation) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2ConfirmedStale
		base.Detail = "candidate suppressed: confirmed stale / superseded version"
		return base, true
	}
	if cand.VersionStatus == VersionNeedsRevalidation || cand.VersionStatus == VersionUnknown ||
		cand.L2Verdict.Logical == LogicUnknown {
		if probe := buildValidReadOnlyProbeSuggestion(cand); probe != nil && cand.ProbeEstimate.ConservativePositive() {
			base.Decision = ACINeedDisambiguation
			base.ReasonCode = ReasonVersionNeedsRevalidation
			base.AuthorityLevel = AuthoritySuggestReadOnlyProbe
			base.ProbeSuggestion = probe
			base.Detail = "version drifted (needs_revalidation, not confirmed stale); suggesting low-cost read-only probe"
			return base, true
		}
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonVersionNeedsRevalidation
		base.Detail = "version drifted (needs_revalidation, not confirmed stale); insufficient evidence to suggest precedent"
		return base, true
	}

	// Poisoning & multi-factor verification admission (ACI-04):
	// Single VerificationRecord=passed is partial evidence only and MUST NOT auto-promote to
	// cross-project / cross-version directly executable experience.
	if cand.VerificationPassCount <= 0 {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonUnverifiedOrPoisonedCandidate
		base.Detail = "candidate has zero verified passes; suppressing unverified precedent"
		return base, true
	}
	if cand.CrossProjectOrCrossVersion && !cand.CrossScopeRevalidated {
		if probe := buildValidReadOnlyProbeSuggestion(cand); probe != nil && cand.ProbeEstimate.ConservativePositive() {
			base.Decision = ACINeedDisambiguation
			base.ReasonCode = ReasonSinglePassCrossScopeUnqualified
			base.AuthorityLevel = AuthoritySuggestReadOnlyProbe
			base.ProbeSuggestion = probe
			base.Detail = "single-pass precedent lacks cross-project/cross-version revalidation; suggesting read-only local check"
			return base, true
		}
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonSinglePassCrossScopeUnqualified
		base.Detail = "single verification pass is partial evidence only and cannot auto-promote across project/version boundaries"
		return base, true
	}

	if !cand.L2Verdict.Usable {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2NotUsable
		base.Detail = "candidate L2 verdict is not usable"
		return base, true
	}
	return base, false
}

func (c *ACIController) evaluateDisambiguation(cand *ACICandidate, in ACIStepInput, base ACIShadowDecision) (ACIShadowDecision, bool, bool) {
	obsJoined := strings.Join(in.ObservedPublicCues, "\n")
	obsSet := make(map[string]bool, len(in.ObservedPublicCues))
	for _, cue := range in.ObservedPublicCues {
		if trimmed := strings.TrimSpace(cue); trimmed != "" {
			obsSet[trimmed] = true
		}
	}

	// Stage 1A: Check AvoidWhen and contradicting public cues FIRST (blocks false analogy S1-07!).
	avoidList := slices.Clone(cand.AvoidWhenCues)
	if cand.Schema != nil {
		avoidList = append(avoidList, cand.Schema.AvoidWhen...)
	}
	for _, avoid := range avoidList {
		if strings.TrimSpace(avoid) != "" && (obsSet[avoid] || avoidWhenMatches(avoid, obsJoined)) {
			base.Decision = ACISuppressCandidate
			base.ReasonCode = ReasonFalseAnalogyAvoidWhen
			base.Detail = fmt.Sprintf("false analogy suppressed: observed public cue hit AvoidWhen guard %q", avoid)
			return base, false, false
		}
	}
	for _, contra := range cand.ContradictingCues {
		if strings.TrimSpace(contra) != "" && (obsSet[contra] || avoidWhenMatches(contra, obsJoined)) {
			base.Decision = ACISuppressCandidate
			base.ReasonCode = ReasonFalseAnalogyAvoidWhen
			base.Detail = fmt.Sprintf("false analogy suppressed: observed public cue contradicts precedent root cause (%q)", contra)
			return base, false, false
		}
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
		return base, false, false
	}

	// Check whether already-observed public execution evidence satisfies ALL required cues (zero extra probe!).
	allMatched := len(in.ObservedPublicCues) > 0
	if allMatched && cand.Schema != nil {
		matched, reason := EvaluateDisambiguatingProbe(*cand.Schema, obsJoined, obsJoined)
		if strings.HasPrefix(reason, "blocked_by_avoid_when:") {
			base.Decision = ACISuppressCandidate
			base.ReasonCode = ReasonFalseAnalogyAvoidWhen
			base.Detail = "false analogy suppressed by L4 EvaluateDisambiguatingProbe: " + reason
			return base, false, false
		}
		if !matched {
			allMatched = false
		}
	}
	if allMatched {
		normObs := normalizeProbeOutput(obsJoined)
		for _, rc := range reqCues {
			if obsSet[rc] {
				continue
			}
			normFeat := normalizeProbeLine(rc)
			if normFeat == "" || !containsWithTokenBoundary(normObs, normFeat) {
				allMatched = false
				break
			}
		}
	}
	if allMatched {
		return base, true, true
	}

	// Stage 2: Existing public evidence is insufficient -> suggest read-only probe ONLY if valid & value > cost.
	if probe := buildValidReadOnlyProbeSuggestion(cand); probe != nil && cand.ProbeEstimate.ConservativePositive() {
		base.Decision = ACINeedDisambiguation
		base.ReasonCode = ReasonNeedReadOnlyProbe
		base.AuthorityLevel = AuthoritySuggestReadOnlyProbe
		base.ProbeSuggestion = probe
		base.Detail = "existing public evidence insufficient for root-cause disambiguation; suggesting read-only probe whose conservative value exceeds cost"
		return base, false, false
	}

	base.Decision = ACIInsufficientEvidence
	base.ReasonCode = ReasonDisambiguationInsufficient
	base.Detail = "existing public evidence insufficient and no net-beneficial read-only probe available; staying silent"
	return base, false, false
}

func buildValidReadOnlyProbeSuggestion(cand *ACICandidate) *ACIProbeSuggestion {
	if cand == nil || cand.Schema == nil {
		return nil
	}
	p := cand.Schema.Probe
	if !p.SideEffectFree || !p.ProbeObserved || !readProbeTools[p.Tool] || strings.TrimSpace(p.ExpectedCue) == "" {
		return nil
	}
	features := slices.Clone(p.ExpectedCueFeatures)
	if len(features) == 0 {
		features = []string{p.ExpectedCue}
	}
	return &ACIProbeSuggestion{
		Tool:                p.Tool,
		CommandTemplate:     p.CommandTemplate,
		ExpectedCue:         p.ExpectedCue,
		ExpectedCueFeatures: features,
		SideEffectFree:      true,
	}
}

func isQualifiedForStrategyRecommendation(cand *ACICandidate) bool {
	if cand == nil || cand.Schema == nil {
		return false
	}
	if cand.Schema.State != SchemaValidated {
		return false
	}
	if cand.CrossProjectOrCrossVersion && !cand.CrossScopeRevalidated {
		return false
	}
	return cand.VerificationPassCount >= 2 || cand.CrossScopeRevalidated
}

func validProvenanceSources(sources []string, loc HintLocator) bool {
	if !loc.Valid() || len(sources) == 0 {
		return false
	}
	for _, s := range sources {
		if !reSafeLocatorID.MatchString(s) {
			return false
		}
	}
	return true
}

func mergeUniqueSortedSources(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range base {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, s := range extra {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

func buildACIStructuralLabel(errClass string, cleanTags []string) string {
	parts := make([]string, 0, 1+len(cleanTags))
	if cls := normalizeStructuralClassToken(errClass); cls != "" && cls != "unknown" {
		parts = append(parts, "class="+cls)
	}
	parts = append(parts, cleanTags...)
	return strings.Join(parts, ",")
}

func lookupSessionReadDigest(m *ACISessionMonitor, cand *ACICandidate) (string, bool) {
	if dig, ok := m.ReadPrecedentDigest[cand.CandidateID]; ok {
		return dig, true
	}
	if dig, ok := m.ReadLocatorDigest[cand.Locator.Canonical()]; ok {
		return dig, true
	}
	return "", false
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
