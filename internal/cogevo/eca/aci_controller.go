package eca

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/toolset"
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
	// ReadPrecedentDigest / ReadLocatorDigest record the latest evidence digest at which a precedent
	// was read; EmittedEvidenceDigests tracks the full set of (candidateID, version, evidenceDigest)
	// tuples emitted (both SUGGEST_PRECEDENT and NEED_DISAMBIGUATION) so A->B->A cannot re-spam A.
	ReadPrecedentDigest    map[string]string
	ReadLocatorDigest      map[string]string
	EmittedEvidenceDigests map[ACICandidateEmissionKey]map[string]bool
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
		Config:                 cfg,
		L3:                     tracker,
		ReadPrecedentDigest:    make(map[string]string),
		ReadLocatorDigest:      make(map[string]string),
		EmittedEvidenceDigests: make(map[ACICandidateEmissionKey]map[string]bool),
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
}

func (m *ACISessionMonitor) resetFailureAndStallState(stepIndex int) {
	m.UnresolvedDomainFailure = false
	m.SameProblemFailureStreak = 0
	m.LastProblemKey = ""
	m.RepeatedStrategyStreak = 0
	m.LastStrategyFingerprint = ""
	m.EditsWithoutVerifyImprove = 0
	m.ConsecutiveNoProgressSteps = 0
	m.LastVerifyPassedStep = stepIndex
	m.ProgressEvents++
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

// EvaluateShadow evaluates one strictly causal step using ONLY public observations up to step t.
// It never touches live models, Core execution paths, or hidden reasoning.
func (c *ACIController) EvaluateShadow(in ACIStepInput) ACIShadowDecision {
	// Gate 0: Hidden-reasoning hard boundary BEFORE copying any evidence fields or mutating state.
	// Redacts EvidenceDigest & EvidenceRevision so sensitive markers cannot leak into output.
	if hasHiddenReasoningInput(in) {
		return ACIShadowDecision{
			StepIndex:               in.StepIndex,
			Decision:                ACIKeepSilent,
			ReasonCode:              ReasonHiddenReasoningForbidden,
			AuthorityLevel:          AuthorityNone,
			ExecuteRepairAllowed:    false,
			AllowAutonomousRecall:   true,
			HiddenReasoningRejected: true,
			Detail:                  "hidden reasoning input rejected; ACI operates strictly on public execution signals",
		}
	}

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
	// Active reread events during this step explicitly refresh the recorded read digest.
	for _, id := range in.NewlyReadPrecedentIDs {
		if id != "" {
			m.ReadPrecedentDigest[id] = evDigest
		}
	}
	for _, loc := range in.NewlyReadLocators {
		if loc != "" {
			m.ReadLocatorDigest[loc] = evDigest
		}
	}

	// Gate 1 & Gate 2: Apply trusted verification recovery even if the same step also recorded an
	// infrastructure failure, while still excluding infrastructure failures from domain intervention.
	failureKind := ClassifyACIFailure(in.FailureKind, in.ErrorClass, in.ErrorDetail)
	if in.VerifyRan && in.VerifyPassed {
		m.resetFailureAndStallState(in.StepIndex)
		if in.FailureObserved && failureKind == ACIFailureInfra {
			m.InfraFailures++
			base.Decision = ACIKeepSilent
			base.ReasonCode = ReasonInfraFailureExcluded
			base.Detail = "verification succeeded and reset domain failure state; infrastructure failure excluded from domain intervention"
			return base
		}
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonVerificationRecovered
		base.Detail = "verification succeeded; failure and stall state reset"
		return base
	}

	if in.FailureObserved && failureKind == ACIFailureInfra {
		m.InfraFailures++
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonInfraFailureExcluded
		base.Detail = "infrastructure/transport/provider failure excluded from domain experience intervention"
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

	// Gate 4A: Privacy non-interference — a PrivacyWithheld or SourceFenced candidate MUST produce
	// the EXACT SAME public decision, reason code, and detail as Candidate == nil so public output
	// never leaks whether a protected candidate exists.
	if in.Candidate == nil || in.Candidate.L2Verdict.Privacy == PrivacyWithheld || in.Candidate.SourceFenced {
		base.Decision = ACIInsufficientEvidence
		base.ReasonCode = ReasonNoCandidateAvailable
		base.Detail = "adaptive trigger met, but no usable candidate precedent available"
		return base
	}

	cand := in.Candidate
	// Complete authoritative provenance closure: Candidate.SourceSessionIDs + Locator.SessionID +
	// L2Verdict.EffectiveSources + Schema.ProvenanceSessions + Schema.Counterexamples sessions.
	completeSources, okSources := collectAuthoritativeSources(cand)
	if !okSources {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMissingProvenance
		base.Detail = "candidate suppressed due to missing/invalid provenance lineage or invalid locator"
		return base
	}

	base.CandidateID = cand.CandidateID
	base.CandidateVersion = cand.CandidateVersion

	emKey := ACICandidateEmissionKey{
		CandidateID:      cand.CandidateID,
		CandidateVersion: cand.CandidateVersion,
	}
	alreadyRead, readAtCurrentDigest := sessionReadStatus(m, cand, evDigest)

	// Gate 4B: L2 Epistemic applicability, version drift, poisoning & single-pass guard (ACI-04).
	// Checks AvoidWhen/existing cues AND exact (CandidateID, Version, EvidenceDigest) dedup before
	// ever emitting NEED_DISAMBIGUATION.
	if decision, handled := c.evaluateKnowledgeApplicability(cand, in, emKey, evDigest, base); handled {
		return decision
	}

	// Gate 5: Exact (CandidateID, CandidateVersion, EvidenceDigest) deduplication & in-session reuse (ACI-05).
	// Never bans autonomous recall or permanently bans an entire error class.
	if m.hasEmitted(emKey, evDigest) {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonCandidateDuplicateUnchanged
		base.DereferenceRequired = false
		base.Detail = "same candidate+version already emitted under unchanged evidence state; autonomous recall remains allowed"
		return base
	}
	if readAtCurrentDigest {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonAlreadyReadInSession
		base.DereferenceRequired = false
		base.Detail = "precedent already read in current session under unchanged evidence state; avoiding duplicate dereference"
		return base
	}

	// Gate 6: On-demand disambiguation — existing public execution evidence first (ACI-03).
	disambigDec, disambigOK, usedExisting := c.evaluateDisambiguation(cand, in, emKey, evDigest, base)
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
	structuralLabel, okLabel := buildACIStructuralLabel(cand.ErrorClass, cleanTags)
	if !okLabel || !ValidStructuralLabel(structuralLabel) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMetadataPolicyRejected
		base.Detail = "structural label rejected by non-prose or prompt-injection guard"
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
	// Bind COMPLETE authoritative provenance closure (Candidate + Locator + L2 EffectiveSources +
	// Schema ProvenanceSessions + Counterexamples) before computing deterministic HintID.
	env.SourceSessionIDs = completeSources
	env.HintID = computeHintID(env.Kind, env.TargetCallID, env.SourceSessionIDs, env.Locators, env.FenceEpoch, env.EmittedAtStep, env.Body, true)
	if !env.LineageComplete || !env.LocatorOnly || len(env.SourceSessionIDs) == 0 {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonMissingProvenance
		base.Detail = "locator-only hint envelope failed lineage completeness invariant"
		return base
	}

	// Record emission for exact (candidateID, version, evidenceDigest) deduplication.
	m.recordEmission(emKey, evDigest)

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

func (c *ACIController) evaluateKnowledgeApplicability(
	cand *ACICandidate,
	in ACIStepInput,
	emKey ACICandidateEmissionKey,
	evDigest string,
	base ACIShadowDecision,
) (ACIShadowDecision, bool) {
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

	// Version binding: explicitly separate confirmed_stale vs needs_revalidation, and fail closed
	// when VersionStatus is empty or unknown (must explicitly equal VersionCompatible to deliver).
	if cand.VersionStatus == VersionConfirmedStale ||
		(cand.L2Verdict.Logical == LogicStale && cand.VersionStatus != VersionNeedsRevalidation) {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2ConfirmedStale
		base.Detail = "candidate suppressed: confirmed stale / superseded version"
		return base, true
	}
	if cand.VersionStatus != VersionCompatible || cand.L2Verdict.Logical == LogicUnknown {
		return c.handleRevalidationOrInsufficient(
			cand, in, emKey, evDigest, base,
			ReasonVersionNeedsRevalidation,
			"version unconfirmed or drifted (needs_revalidation, not confirmed stale); suggesting low-cost read-only probe",
			"version unconfirmed or drifted (needs_revalidation, not confirmed stale); insufficient evidence to suggest precedent",
		), true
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
		return c.handleRevalidationOrInsufficient(
			cand, in, emKey, evDigest, base,
			ReasonSinglePassCrossScopeUnqualified,
			"single-pass precedent lacks cross-project/cross-version revalidation; suggesting read-only local check",
			"single verification pass is partial evidence only and cannot auto-promote across project/version boundaries",
		), true
	}

	if !cand.L2Verdict.Usable {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonL2NotUsable
		base.Detail = "candidate L2 verdict is not usable"
		return base, true
	}
	return base, false
}

// handleRevalidationOrInsufficient enforces ACI-03 & ACI-05 before emitting NEED_DISAMBIGUATION
// on version-drift or cross-scope revalidation paths:
//  1. Existing public AvoidWhen / contradicting cues suppress immediately (never probe a falsified candidate).
//  2. Exact (CandidateID, Version, EvidenceDigest) dedup prevents duplicate NEED_DISAMBIGUATION spam.
//  3. If ObservedPublicCues already satisfies the probe's expected cues, do not recommend a redundant probe.
//  4. Suggest a validated read-only probe ONLY if value conservatively exceeds cost, and record emission.
func (c *ACIController) handleRevalidationOrInsufficient(
	cand *ACICandidate,
	in ACIStepInput,
	emKey ACICandidateEmissionKey,
	evDigest string,
	base ACIShadowDecision,
	reason ACIReasonCode,
	probeDetail string,
	insuffDetail string,
) ACIShadowDecision {
	if contradicted, detail := checkObservedContradictions(cand, in.ObservedPublicCues); contradicted {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonFalseAnalogyAvoidWhen
		base.Detail = detail
		return base
	}
	if c.Monitor.hasEmitted(emKey, evDigest) {
		base.Decision = ACIKeepSilent
		base.ReasonCode = ReasonCandidateDuplicateUnchanged
		base.DereferenceRequired = false
		base.Detail = "same candidate+version already emitted under unchanged evidence state; autonomous recall remains allowed"
		return base
	}
	if probe := buildValidReadOnlyProbeSuggestion(cand); probe != nil &&
		cand.ProbeEstimate.ConservativePositive() &&
		!observedCuesSatisfyAll(in.ObservedPublicCues, probe.ExpectedCueFeatures) {
		c.Monitor.recordEmission(emKey, evDigest)
		base.Decision = ACINeedDisambiguation
		base.ReasonCode = reason
		base.AuthorityLevel = AuthoritySuggestReadOnlyProbe
		base.ProbeSuggestion = probe
		base.Detail = probeDetail
		return base
	}
	base.Decision = ACIInsufficientEvidence
	base.ReasonCode = reason
	base.Detail = insuffDetail
	return base
}

func (c *ACIController) evaluateDisambiguation(
	cand *ACICandidate,
	in ACIStepInput,
	emKey ACICandidateEmissionKey,
	evDigest string,
	base ACIShadowDecision,
) (ACIShadowDecision, bool, bool) {
	// Stage 1A: Check AvoidWhen and contradicting public cues FIRST (blocks false analogy S1-07!).
	if contradicted, detail := checkObservedContradictions(cand, in.ObservedPublicCues); contradicted {
		base.Decision = ACISuppressCandidate
		base.ReasonCode = ReasonFalseAnalogyAvoidWhen
		base.Detail = detail
		return base, false, false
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
	obsJoined := strings.Join(in.ObservedPublicCues, "\n")
	allMatched := len(in.ObservedPublicCues) > 0
	if allMatched && cand.Schema != nil {
		matched, reason := EvaluateDisambiguatingProbe(*cand.Schema, obsJoined, obsJoined)
		if strings.HasPrefix(reason, "blocked_by_avoid_when:") {
			base.Decision = ACISuppressCandidate
			base.ReasonCode = ReasonFalseAnalogyAvoidWhen
			base.Detail = "false analogy suppressed by L4 EvaluateDisambiguatingProbe"
			return base, false, false
		}
		if !matched {
			allMatched = false
		}
	}
	if allMatched && !observedCuesSatisfyAll(in.ObservedPublicCues, reqCues) {
		allMatched = false
	}
	if allMatched {
		return base, true, true
	}

	// Stage 2: Existing public evidence is insufficient -> suggest read-only probe ONLY if valid,
	// value > cost, AND the probe can still observe at least one cue not already present in ObservedPublicCues.
	if probe := buildValidReadOnlyProbeSuggestion(cand); probe != nil &&
		cand.ProbeEstimate.ConservativePositive() &&
		!observedCuesSatisfyAll(in.ObservedPublicCues, probe.ExpectedCueFeatures) {
		c.Monitor.recordEmission(emKey, evDigest)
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
	obsJoined := strings.Join(observedCues, "\n")
	obsSet := make(map[string]bool, len(observedCues))
	for _, cue := range observedCues {
		if trimmed := strings.TrimSpace(cue); trimmed != "" {
			obsSet[trimmed] = true
		}
	}
	normObs := normalizeProbeOutput(obsJoined)
	for _, rc := range requiredCues {
		if obsSet[rc] {
			continue
		}
		normFeat := normalizeProbeLine(rc)
		if normFeat == "" || !containsWithTokenBoundary(normObs, normFeat) {
			return false
		}
	}
	return true
}

func buildValidReadOnlyProbeSuggestion(cand *ACICandidate) *ACIProbeSuggestion {
	if cand == nil || cand.Schema == nil {
		return nil
	}
	p := cand.Schema.Probe
	cmd := strings.TrimSpace(p.CommandTemplate)
	cue := strings.TrimSpace(p.ExpectedCue)
	if !p.SideEffectFree || !p.ProbeObserved || !readProbeTools[p.Tool] || cmd == "" || cue == "" {
		return nil
	}
	// Enforce strict allowlist binding of CommandTemplate to the selected read-only tool,
	// forbidding shell metacharacters, subshells, redirections, multiline text, and non-read-only commands.
	if !isReadOnlyProbeCommandBoundToTool(p.Tool, cmd) {
		return nil
	}
	if !knowledge.SafeExperienceText(cmd, 256) || !knowledge.SafeExperienceText(cue, 256) {
		return nil
	}
	if reECAMutate.MatchString(cmd) || reDestructiveRepair.MatchString(cmd) {
		return nil
	}
	features := slices.Clone(p.ExpectedCueFeatures)
	if len(features) == 0 {
		features = []string{cue}
	}
	for _, feat := range features {
		if strings.TrimSpace(feat) == "" || !knowledge.SafeExperienceText(feat, 256) {
			return nil
		}
	}
	return &ACIProbeSuggestion{
		Tool:                p.Tool,
		CommandTemplate:     cmd,
		ExpectedCue:         cue,
		ExpectedCueFeatures: features,
		SideEffectFree:      true,
	}
}

type readProbePropSpec struct {
	Type   string
	HasMin bool
	Min    int
	HasMax bool
	Max    int
}

type readProbeToolSchema struct {
	Properties map[string]readProbePropSpec
	Required   []string
}

var readProbeToolCanonical = map[string]string{
	"read_file":   "read_file",
	"list_dir":    "list_dir",
	"find_files":  "find_files",
	"search_text": "search_text",
	"read":        "read_file",
	"glob":        "find_files",
	"find":        "find_files",
	"grep":        "search_text",
}

var (
	readProbeSchemasOnce sync.Once
	readProbeSchemas     map[string]readProbeToolSchema
)

func loadReadProbeToolSchemas() map[string]readProbeToolSchema {
	readProbeSchemasOnce.Do(func() {
		schemas := make(map[string]readProbeToolSchema)
		var ts *toolset.Set
		for _, ws := range []string{os.TempDir(), "."} {
			if ws == "" {
				continue
			}
			if s, err := toolset.New(toolset.Options{Workspace: ws, Policy: toolset.PolicyReadOnly}); err == nil {
				ts = s
				break
			}
		}
		if ts == nil {
			readProbeSchemas = schemas
			return
		}
		for _, spec := range ts.Specs(nil) {
			if spec.Permission != "read" || !readProbeTools[spec.Name] {
				continue
			}
			if parsed, ok := parseReadProbeToolSchema(spec.Parameters); ok {
				schemas[spec.Name] = parsed
			}
		}
		readProbeSchemas = schemas
	})
	return readProbeSchemas
}

func parseReadProbeToolSchema(params map[string]any) (readProbeToolSchema, bool) {
	rawProps, ok := params["properties"].(map[string]any)
	if !ok || len(rawProps) == 0 {
		return readProbeToolSchema{}, false
	}
	props := make(map[string]readProbePropSpec, len(rawProps))
	for name, raw := range rawProps {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := m["type"].(string)
		if typ == "" {
			continue
		}
		ps := readProbePropSpec{Type: strings.ToLower(typ)}
		if minVal, ok := schemaBoundInt(m["minimum"]); ok {
			ps.HasMin = true
			ps.Min = minVal
		}
		if maxVal, ok := schemaBoundInt(m["maximum"]); ok {
			ps.HasMax = true
			ps.Max = maxVal
		}
		props[strings.ToLower(name)] = ps
	}
	if len(props) == 0 {
		return readProbeToolSchema{}, false
	}
	var required []string
	switch req := params["required"].(type) {
	case []string:
		for _, r := range req {
			if r = strings.ToLower(strings.TrimSpace(r)); r != "" {
				required = append(required, r)
			}
		}
	case []any:
		for _, item := range req {
			if r, ok := item.(string); ok {
				if r = strings.ToLower(strings.TrimSpace(r)); r != "" {
					required = append(required, r)
				}
			}
		}
	}
	return readProbeToolSchema{Properties: props, Required: required}, true
}

func schemaBoundInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func schemaForReadProbeTool(tool string) (readProbeToolSchema, bool) {
	canonical, ok := readProbeToolCanonical[tool]
	if !ok || !readProbeTools[tool] {
		return readProbeToolSchema{}, false
	}
	schema, ok := loadReadProbeToolSchemas()[canonical]
	return schema, ok
}

func isReadOnlyProbeCommandBoundToTool(tool, cmd string) bool {
	schema, ok := schemaForReadProbeTool(tool)
	if !ok {
		return false
	}
	if strings.ContainsAny(cmd, "\r\n\x00;|&`$<>") {
		return false
	}
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return false
	}
	// Form 1: Structured read-only argument template (produced by L4 SynthesizeSchema from sessionlog.ArgsText),
	// validated directly against the selected read-only tool's Core toolset JSON schema (properties, types, bounds, required).
	if isStructuredReadProbeArgs(fields, schema) {
		return true
	}
	// Form 2: Tool-prefixed read-only command, e.g. "read_file {target_file}" or "read_file data/sample.csv".
	if fields[0] != tool || len(fields) < 2 {
		return false
	}
	if tool == "find" {
		for _, tok := range fields[1:] {
			switch strings.ToLower(tok) {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprintf", "-fls":
				return false
			}
		}
	}
	return true
}

func isStructuredReadProbeArgs(fields []string, schema readProbeToolSchema) bool {
	if len(fields) == 0 || len(schema.Properties) == 0 {
		return false
	}
	seen := make(map[string]bool, len(schema.Properties))
	// Colon format ("key: value", emitted by sessionlog.ArgsText) and equals format ("key=value")
	// are parsed separately so literal "=" inside a colon-formatted value (e.g. `query: limit=20`)
	// is never mistaken for a separate argument key.
	// Fail-closed ambiguity rule: because L4 SynthesizeSchema stores CommandTemplate as a flattened
	// whitespace-separated string without modifying existing L4 structs in ACI Phase 1, ANY token
	// ending in ":" inside colon format MUST start a valid unseen schema property; templates with
	// embedded unknown/ambiguous `token:` segments (e.g. `query: needle unexpected: value` or
	// `query: limit: exceeded`) are explicitly rejected fail-closed rather than swallowed as values.
	if strings.HasSuffix(fields[0], ":") {
		for i := 0; i < len(fields); {
			tok := fields[i]
			if !strings.HasSuffix(tok, ":") {
				return false
			}
			key := strings.ToLower(strings.TrimSuffix(tok, ":"))
			prop, ok := schema.Properties[key]
			if !ok || seen[key] || i+1 >= len(fields) {
				return false
			}
			i++
			if prop.Type == "string" {
				start := i
				for i < len(fields) && !strings.HasSuffix(fields[i], ":") {
					i++
				}
				val := strings.TrimSpace(strings.TrimSuffix(strings.Join(fields[start:i], " "), ","))
				if !validateReadProbePropValue(prop, val) {
					return false
				}
			} else {
				val := strings.TrimSuffix(fields[i], ",")
				if !validateReadProbePropValue(prop, val) {
					return false
				}
				i++
			}
			seen[key] = true
		}
	} else {
		for _, tok := range fields {
			k, v, hasEq := strings.Cut(tok, "=")
			if !hasEq {
				return false
			}
			key := strings.ToLower(k)
			prop, ok := schema.Properties[key]
			if !ok || seen[key] {
				return false
			}
			val := strings.TrimSuffix(v, ",")
			if !validateReadProbePropValue(prop, val) {
				return false
			}
			seen[key] = true
		}
	}
	for _, req := range schema.Required {
		if !seen[req] {
			return false
		}
	}
	return len(seen) > 0
}

func validateReadProbePropValue(prop readProbePropSpec, val string) bool {
	val = strings.TrimSpace(val)
	if val == "" || strings.HasSuffix(val, ":") {
		return false
	}
	switch prop.Type {
	case "string":
		return true
	case "boolean":
		lv := strings.ToLower(val)
		return lv == "true" || lv == "false"
	case "integer":
		if len(val) >= 3 && strings.HasPrefix(val, "{") && strings.HasSuffix(val, "}") {
			return true
		}
		n, err := strconv.Atoi(val)
		if err != nil {
			return false
		}
		if prop.HasMin && n < prop.Min {
			return false
		}
		if prop.HasMax && n > prop.Max {
			return false
		}
		return true
	default:
		return false
	}
}

func isQualifiedForStrategyRecommendation(cand *ACICandidate) bool {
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
	return cand.VerificationPassCount >= 2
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
	digLoc, okLoc := m.ReadLocatorDigest[cand.Locator.Canonical()]
	everRead = okID || okLoc
	readAtCurrentDigest = (okID && digID == currentDigest) || (okLoc && digLoc == currentDigest)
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
