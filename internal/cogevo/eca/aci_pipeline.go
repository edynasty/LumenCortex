package eca

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
)

// ACINEVIPolicyMode enforces strict separation between uncalibrated real replays (where
// incremental intervention value is UNKNOWN and MUST NEVER be fabricated) and controlled offline
// E2E integration tests with explicit uncalibrated research hypotheses (ACI-P2-03).
type ACINEVIPolicyMode string

const (
	// NEVIModeUncalibratedReal is the default for all real SQLite / historical session replays:
	// ObservedCost may be populated when observable, while BaseCompletionProb and IncrementalValue
	// remain explicitly Known=false (UNKNOWN), guaranteeing conservative fail-closed silence.
	NEVIModeUncalibratedReal ACINEVIPolicyMode = "UNCALIBRATED_REAL_UNKNOWN"

	// NEVIModeResearchHypothesis is an explicit opt-in ONLY for controlled offline E2E integration
	// tests verifying full pipeline decision coverage. Calibrated remains strictly false.
	NEVIModeResearchHypothesis ACINEVIPolicyMode = "RESEARCH_HYPOTHESIS_UNCALIBRATED"
)

// GroundedPrecedent binds one real historical session from Core's store to its L2 EpistemicItem
// and L4 DiagnosticRepairSchema (with versioned StructuredProbeArgs) for the grounded pipeline.
type GroundedPrecedent struct {
	CandidateID      string                  `json:"candidateId"`
	CandidateVersion string                  `json:"candidateVersion"`
	Session          *corpus.Session         `json:"-"`
	Locator          HintLocator             `json:"locator"`
	ErrorClass       string                  `json:"errorClass"`
	Schema           *DiagnosticRepairSchema `json:"schema,omitempty"`
	EpistemicItem    EpistemicItem           `json:"-"`
	VersionStatus    ACIVersionStatus        `json:"versionStatus"`

	VerificationPassCount      int      `json:"verificationPassCount"`
	CrossProjectOrCrossVersion bool     `json:"crossProjectOrCrossVersion,omitempty"`
	CrossScopeRevalidated      bool     `json:"crossScopeRevalidated,omitempty"`
	Poisoned                   bool     `json:"poisoned,omitempty"`
	RequiredDisambiguationCues []string `json:"requiredDisambiguationCues,omitempty"`
	AvoidWhenCues              []string `json:"avoidWhenCues,omitempty"`
	ContradictingCues          []string `json:"contradictingCues,omitempty"`
	MetadataTags               []string `json:"metadataTags,omitempty"`
	AllowStrategyRecommendation bool    `json:"allowStrategyRecommendation,omitempty"`

	// Explicit test-only research hypotheses (ignored under NEVIModeUncalibratedReal).
	ResearchHypothesisNEVI          *ACINEVIInput      `json:"-"`
	ResearchHypothesisProbeEstimate *ACIProbeCostValue `json:"-"`
}

// GroundedACIPipelineConfig configures the end-to-end offline grounded decision pipeline:
// Session Evidence -> Public Evidence Adapter -> L3 Monitor -> L1 NavIndex -> L2 EpistemicGraph /
// SnapshotWorld -> L4 SynthesizeSchema(StructuredProbeArgs) -> NEVI Conservative Gate -> ACI Shadow Decision.
type GroundedACIPipelineConfig struct {
	ACIConfig               ACIConfig
	NavConfig               NavConfig
	NEVIMode                ACINEVIPolicyMode
	SnapshotWorld           SnapshotWorld
	Precedents              []GroundedPrecedent
	CompetingEpistemicItems []EpistemicItem
	EvidenceOptions         PublicEvidenceOptions
}

// GroundedStepResult captures one causally grounded offline step evaluation with complete
// provenance, L1 retrieval IDs (non-fenced only), L2 snapshot revision, and ACI Shadow Decision.
type GroundedStepResult struct {
	StepIndex             int                              `json:"stepIndex"`
	StepInput             ACIStepInput                     `json:"stepInput"`
	L1Query               string                           `json:"l1Query,omitempty"`
	L1RetrievedSessionIDs []string                         `json:"l1RetrievedSessionIds,omitempty"`
	L2SnapshotRevision    SnapshotRevision                 `json:"l2SnapshotRevision"`
	L2SnapshotConsistent  bool                             `json:"l2SnapshotConsistent"`
	NEVIMode              ACINEVIPolicyMode                `json:"neviMode"`
	Decision              ACIShadowDecision                `json:"decision"`
	CompetitionOutcomes   []ACICandidateCompetitionOutcome `json:"competitionOutcomes,omitempty"`
}

// GroundedSessionReplayResult is the deterministic, auditable output of running the full grounded
// offline pipeline on one real Core session.
type GroundedSessionReplayResult struct {
	SessionID                          string                `json:"sessionId"`
	NEVIMode                           ACINEVIPolicyMode     `json:"neviMode"`
	NEVICalibrated                     bool                  `json:"neviCalibrated"`                     // Always false in Phase 2.
	CounterfactualBehaviorClaimAllowed bool                  `json:"counterfactualBehaviorClaimAllowed"` // Always false.
	LiveModelValidationClaimAllowed    bool                  `json:"liveModelValidationClaimAllowed"`    // Always false.
	StatisticalClaimAllowed            bool                  `json:"statisticalClaimAllowed"`            // Always false.
	ProductionWiringEnabled            bool                  `json:"productionWiringEnabled"`            // Always false.
	EngineID10Wired                    bool                  `json:"engineId10Wired"`                    // Always false.
	StepCount                          int                   `json:"stepCount"`
	DecisionCounts                     map[string]int        `json:"decisionCounts"`
	ReasonCounts                       map[string]int        `json:"reasonCounts"`
	Steps                              []GroundedStepResult  `json:"steps"`
	ReportSHA256                       string                `json:"reportSha256"`
}

// RunGroundedSessionPipeline executes the full offline grounded pipeline for one target session:
// Public Evidence Adapter -> L3 Monitor -> L1 NavIndex -> L2 EpistemicGraph(SnapshotWorld) ->
// L4 StructuredProbeArgs & AvoidWhen -> Conservative NEVI -> ACI Multi-Candidate Shadow Decision.
//
// Hard boundaries:
//   - Offline read-only only; zero live model calls; zero writes to Core SQLite.
//   - Strictly causal: excludes target session & future-created precedent sessions from L1.
//   - Privacy non-interference: fenced/derived sessions are excluded in both L1 and L2 before
//     ranking or trace emission.
//   - Uncalibrated NEVI honesty: under NEVIModeUncalibratedReal (default), incremental value
//     remains strictly UNKNOWN and never fabricates positive intervention probabilities.
func RunGroundedSessionPipeline(
	ctx context.Context,
	cfg GroundedACIPipelineConfig,
	target *PublicSessionRecord,
) (*GroundedSessionReplayResult, error) {
	if target == nil || target.Session == nil {
		return nil, errors.New("grounded aci pipeline: nil target session record")
	}
	if cfg.SnapshotWorld == nil {
		return nil, errors.New("grounded aci pipeline: nil L2 SnapshotWorld")
	}
	if cfg.NEVIMode == "" {
		cfg.NEVIMode = NEVIModeUncalibratedReal
	}
	if cfg.NEVIMode != NEVIModeUncalibratedReal && cfg.NEVIMode != NEVIModeResearchHypothesis {
		return nil, fmt.Errorf("grounded aci pipeline: unknown NEVIMode %q", cfg.NEVIMode)
	}

	// 1. Authoritative Public Evidence Adapter (ACI-P2-02): strictly causal committed prefix steps.
	steps, err := ConvertPublicSessionToACISteps(target, cfg.EvidenceOptions)
	if err != nil {
		return nil, err
	}

	// 2. Initialize ACIController composing existing L3SessionTracker.
	tracker := NewL3SessionTracker(target.Session.ID, "grounded-offline-"+target.Session.ID)
	ctrl, err := NewACIController(cfg.ACIConfig, tracker)
	if err != nil {
		return nil, err
	}

	// 3. Filter causally eligible precedents (strictly excluding target session and future sessions).
	eligiblePrecedents := make([]GroundedPrecedent, 0, len(cfg.Precedents))
	precedentSessions := make([]*corpus.Session, 0, len(cfg.Precedents))
	seenSessIDs := make(map[string]bool)
	bySessionID := make(map[string][]GroundedPrecedent)
	for _, p := range cfg.Precedents {
		if p.Session == nil || p.Session.ID == "" {
			continue
		}
		if p.Session.ID == target.Session.ID {
			continue
		}
		// Causal temporal guard: when both timestamps are recorded, never retrieve a precedent
		// created strictly after the target session started.
		if !target.Session.Created.IsZero() && !p.Session.Created.IsZero() && p.Session.Created.After(target.Session.Created) {
			continue
		}
		eligiblePrecedents = append(eligiblePrecedents, p)
		bySessionID[p.Session.ID] = append(bySessionID[p.Session.ID], p)
		if !seenSessIDs[p.Session.ID] {
			seenSessIDs[p.Session.ID] = true
			precedentSessions = append(precedentSessions, p.Session)
		}
	}
	for sid := range bySessionID {
		sort.SliceStable(bySessionID[sid], func(i, j int) bool {
			if bySessionID[sid][i].CandidateID != bySessionID[sid][j].CandidateID {
				return bySessionID[sid][i].CandidateID < bySessionID[sid][j].CandidateID
			}
			return bySessionID[sid][i].CandidateVersion < bySessionID[sid][j].CandidateVersion
		})
	}

	// 4. Build unified L2 EpistemicGraph over all eligible precedents + competing epistemic items.
	epistemicItems := make([]EpistemicItem, 0, len(eligiblePrecedents)+len(cfg.CompetingEpistemicItems))
	seenItemIDs := make(map[string]bool)
	claimKeyByItemID := make(map[string]string)
	for _, p := range eligiblePrecedents {
		item := p.EpistemicItem
		if item.ID == "" {
			item.ID = p.CandidateID
		}
		if !seenItemIDs[item.ID] {
			seenItemIDs[item.ID] = true
			epistemicItems = append(epistemicItems, item)
			if item.ClaimKey != "" {
				claimKeyByItemID[item.ID] = item.ClaimKey
			}
		}
	}
	for _, extra := range cfg.CompetingEpistemicItems {
		if extra.ID == "" || seenItemIDs[extra.ID] {
			continue
		}
		seenItemIDs[extra.ID] = true
		epistemicItems = append(epistemicItems, extra)
		if extra.ClaimKey != "" {
			claimKeyByItemID[extra.ID] = extra.ClaimKey
		}
	}
	var graph *EpistemicGraph
	if len(epistemicItems) > 0 {
		graph, err = NewEpistemicGraph(epistemicItems, true)
		if err != nil {
			return nil, fmt.Errorf("grounded aci pipeline: build L2 EpistemicGraph: %w", err)
		}
	}

	// 5. Build initial L1 NavIndex respecting current SQLite/SnapshotWorld fences & derived edges.
	initSnap, err := cfg.SnapshotWorld.AcquireSnapshot(ctx, SnapshotKeys{})
	if err != nil {
		return nil, fmt.Errorf("grounded aci pipeline: acquire initial snapshot: %w", err)
	}
	navCfg := cfg.NavConfig
	if navCfg.DerivedFrom == nil && len(initSnap.SessionDerivedFrom) > 0 {
		navCfg.DerivedFrom = initSnap.SessionDerivedFrom
	}
	initEpoch := initSnap.Revision.FenceEpoch
	if initEpoch == 0 {
		initEpoch = 1
	}
	nav := NewNavIndex(navCfg, precedentSessions, nil, initSnap.FencedSessions, initEpoch)

	res := &GroundedSessionReplayResult{
		SessionID:                          target.Session.ID,
		NEVIMode:                           cfg.NEVIMode,
		NEVICalibrated:                     false,
		CounterfactualBehaviorClaimAllowed: false,
		LiveModelValidationClaimAllowed:    false,
		StatisticalClaimAllowed:            false,
		ProductionWiringEnabled:            false,
		EngineID10Wired:                    false,
		StepCount:                          len(steps),
		DecisionCounts:                     make(map[string]int),
		ReasonCounts:                       make(map[string]int),
		Steps:                              make([]GroundedStepResult, 0, len(steps)),
	}

	// 6. Step-by-step strictly causal execution.
	for _, step := range steps {
		// Acquire fresh L2 Snapshot + evaluate EpistemicGraph + verify exposure gate.
		// When the precedent & epistemic pool is empty, reuse initSnap without reopening SQLite per step.
		var (
			verdicts       map[string]EpistemicVerdict
			snapRev        SnapshotRevision
			snapConsistent bool
			liveFenced     map[string]bool
			liveDerived    map[string][]string
		)
		if graph == nil && len(precedentSessions) == 0 {
			snapRev = initSnap.Revision
			snapConsistent = initSnap.Consistent
			liveFenced = initSnap.FencedSessions
			liveDerived = initSnap.SessionDerivedFrom
		} else {
			stepSnap, snapErr := cfg.SnapshotWorld.AcquireSnapshot(ctx, SnapshotKeys{})
			if snapErr == nil && stepSnap != nil && stepSnap.Consistent {
				snapRev = stepSnap.Revision
				liveFenced = stepSnap.FencedSessions
				liveDerived = stepSnap.SessionDerivedFrom
				if graph != nil {
					v, rev, evalErr := EvalWithExposureGate(ctx, graph, cfg.SnapshotWorld)
					if evalErr == nil {
						verdicts = v
						snapRev = rev
						snapConsistent = true
					} else {
						snapConsistent = false
					}
				} else {
					snapConsistent = true
				}
			}
		}

		if snapConsistent && len(verdicts) > 0 {
			ctrl.Monitor.RefreshL2Verdicts(claimKeyByItemID, verdicts)
		} else {
			ctrl.Monitor.RefreshL2Verdicts(nil, nil)
		}

		// Live privacy authorization callback backed by the fresh snapshot (blocks mid-session fences!).
		liveAuth := func(sid string) bool {
			if sid == "" || sid == target.Session.ID {
				return false
			}
			return !isTransitivelyFenced(sid, liveFenced, liveDerived)
		}

		// L1 NavIndex retrieval using strictly public step-t query (no future data, no hidden reasoning).
		l1Query := buildPublicL1Query(target.Session.Thread.Goal, step)
		var retrievedSessionIDs []string
		if l1Query != "" && len(precedentSessions) > 0 {
			navRes, navErr := nav.Navigate(ctx, l1Query, liveAuth)
			if navErr == nil {
				retrievedSessionIDs = extractRankedNavSessionIDs(navRes)
			}
		}

		// Materialize competing ACICandidates in L1 rank order with real L2 verdicts and honest NEVI.
		var candidates []*ACICandidate
		for _, sid := range retrievedSessionIDs {
			for _, p := range bySessionID[sid] {
				cand := materializeGroundedCandidate(p, verdicts, snapRev, snapConsistent, cfg.NEVIMode)
				candidates = append(candidates, cand)
			}
		}

		dec, outcomes := ctrl.EvaluateShadowCandidates(step, candidates)
		res.DecisionCounts[string(dec.Decision)]++
		res.ReasonCounts[string(dec.ReasonCode)]++

		// Zero wall-clock CapturedAt on SnapshotRevision for byte-deterministic replay hashing.
		detRev := snapRev
		detRev.CapturedAt = time.Time{}

		res.Steps = append(res.Steps, GroundedStepResult{
			StepIndex:             step.StepIndex,
			StepInput:             step,
			L1Query:               l1Query,
			L1RetrievedSessionIDs: retrievedSessionIDs,
			L2SnapshotRevision:    detRev,
			L2SnapshotConsistent:  snapConsistent,
			NEVIMode:              cfg.NEVIMode,
			Decision:              dec,
			CompetitionOutcomes:   outcomes,
		})
	}

	raw, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	res.ReportSHA256 = hex.EncodeToString(sum[:])
	return res, nil
}

func buildPublicL1Query(goal string, step ACIStepInput) string {
	var parts []string
	if cls := strings.TrimSpace(step.ErrorClass); cls != "" {
		parts = append(parts, cls)
	}
	if det := strings.TrimSpace(step.ErrorDetail); det != "" {
		parts = append(parts, det)
	}
	for _, cue := range step.ObservedPublicCues {
		if cue = strings.TrimSpace(cue); cue != "" {
			parts = append(parts, cue)
		}
	}
	if g := strings.TrimSpace(goal); g != "" {
		if len(g) > 160 {
			g = cutUTF8Head(g, 160)
		}
		parts = append(parts, g)
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func extractRankedNavSessionIDs(navRes NavResult) []string {
	var out []string
	add := func(sid string) {
		if sid != "" && !slices.Contains(out, sid) {
			out = append(out, sid)
		}
	}
	for _, r := range navRes.Raw {
		if r.Authorized {
			add(r.SessionID)
		}
	}
	for _, th := range navRes.Threads {
		if th.Authorized {
			add(th.SessionID)
		}
	}
	return out
}

func materializeGroundedCandidate(
	p GroundedPrecedent,
	verdicts map[string]EpistemicVerdict,
	snapRev SnapshotRevision,
	snapConsistent bool,
	neviMode ACINEVIPolicyMode,
) *ACICandidate {
	itemID := p.EpistemicItem.ID
	if itemID == "" {
		itemID = p.CandidateID
	}
	verdict, ok := verdicts[itemID]
	if !ok || !snapConsistent {
		verdict = EpistemicVerdict{
			Logical:            LogicUnknown,
			Privacy:            PrivacyClear,
			Usable:             false,
			SnapshotConsistent: snapConsistent,
			SnapshotVerified:   false,
			Revision:           snapRev,
		}
	}

	// Merge authoritative provenance closure.
	var sources []string
	addSrc := func(s string) {
		if s != "" && !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	if p.Session != nil {
		addSrc(p.Session.ID)
		for _, ps := range p.Session.ProvenanceSources {
			addSrc(ps)
		}
	}
	addSrc(p.Locator.SessionID)
	for _, s := range p.EpistemicItem.ProvenanceSessions {
		addSrc(s)
	}
	for _, s := range verdict.EffectiveSources {
		addSrc(s)
	}
	sort.Strings(sources)

	// Strict NEVI honesty separation:
	// - NEVIModeUncalibratedReal: NEVER fabricates positive BaseCompletionProb or IncrementalValue!
	// - NEVIModeResearchHypothesis: uses explicit caller-supplied uncalibrated hypothesis intervals.
	neviIn := ACINEVIInput{
		UtilityUnit:            "equiv_k_tokens",
		BaseCompletionProb:     ACIInterval{Known: false},
		IncrementalValue:       ACIInterval{Known: false},
		RetrievalCost:          ACIInterval{Known: true, Low: 0.0, High: 0.5},
		DereferenceCost:        ACIInterval{Known: true, Low: 0.5, High: 2.0},
		AddedContextCost:       ACIInterval{Known: true, Low: 0.5, High: 2.0},
		DisambiguationCost:     ACIInterval{Known: true, Low: 0.0, High: 1.0},
		FalseMatchRisk:         ACIInterval{Known: false},
		RepeatInterventionRisk: ACIInterval{Known: false},
	}
	var probeEst ACIProbeCostValue
	if neviMode == NEVIModeResearchHypothesis {
		if p.ResearchHypothesisNEVI != nil {
			neviIn = *p.ResearchHypothesisNEVI
		}
		if p.ResearchHypothesisProbeEstimate != nil {
			probeEst = *p.ResearchHypothesisProbeEstimate
		}
	}

	var schemaCopy *DiagnosticRepairSchema
	if p.Schema != nil {
		cp := *p.Schema
		if p.Schema.Probe.ProbeArgs != nil {
			cp.Probe.ProbeArgs = p.Schema.Probe.ProbeArgs.Clone()
		}
		schemaCopy = &cp
	}

	return &ACICandidate{
		CandidateID:                 p.CandidateID,
		CandidateVersion:            p.CandidateVersion,
		ClaimKey:                    p.EpistemicItem.ClaimKey,
		LineageRoot:                 "lineage:" + p.CandidateID,
		SourceSessionIDs:            sources,
		SourceFenced:                verdict.Privacy == PrivacyWithheld,
		FenceEpoch:                  snapRev.FenceEpoch,
		Locator:                     p.Locator,
		L2Verdict:                   verdict,
		VersionStatus:               p.VersionStatus,
		Poisoned:                    p.Poisoned,
		VerificationPassCount:       p.VerificationPassCount,
		CrossProjectOrCrossVersion:  p.CrossProjectOrCrossVersion,
		CrossScopeRevalidated:       p.CrossScopeRevalidated,
		ErrorClass:                  p.ErrorClass,
		Schema:                      schemaCopy,
		RequiredDisambiguationCues:  slices.Clone(p.RequiredDisambiguationCues),
		AvoidWhenCues:               slices.Clone(p.AvoidWhenCues),
		ContradictingCues:           slices.Clone(p.ContradictingCues),
		ProbeEstimate:               probeEst,
		AllowStrategyRecommendation: p.AllowStrategyRecommendation,
		MetadataTags:                slices.Clone(p.MetadataTags),
		NEVIInput:                   neviIn,
	}
}
