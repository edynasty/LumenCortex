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

	// Proven causal availability timestamp override (optional). When zero, availability is derived
	// as the maximum committed timestamp across Session.Created, Session.Thread.UpdatedAt,
	// Session.Calls[].At, and Schema.Counterexamples[].ObservedAt. Precedents with unproven (zero)
	// availability or availability strictly after the target session start are excluded fail-closed.
	AvailableAt time.Time `json:"-"`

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
	// Launcher-only binding of the selected candidate to the closure checked by ValidateExposure.
	selectedSources []string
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

	// 3. Filter causally eligible precedents with strict provenance closure & availability cutoff.
	// Never admit a precedent whose transcript, tool outcomes, or synthesized schema became available
	// strictly after the target session's causal cutoff, or whose availability timestamp is unproven.
	// Reject duplicate (CandidateID, CandidateVersion) keys or duplicate precedent epistemic item IDs
	// fail-closed before graph construction, and carry each accepted precedent's own immutable
	// provenance closure directly through L2, pre-L1 authorization, ranking, and delivery.
	type boundGroundedPrecedent struct {
		precedent GroundedPrecedent
		closure   []string
		itemID    string
	}
	targetCutoff := resolveTargetCausalCutoff(target, steps)
	eligiblePrecedents := make([]boundGroundedPrecedent, 0, len(cfg.Precedents))
	precedentSessions := make([]*corpus.Session, 0, len(cfg.Precedents))
	seenSessIDs := make(map[string]bool)
	seenCandKeys := make(map[string]bool)
	seenPrecItemIDs := make(map[string]bool)
	bySessionID := make(map[string][]boundGroundedPrecedent)
	for _, p := range cfg.Precedents {
		candKey := precedentKey(p)
		if p.CandidateID != "" {
			if seenCandKeys[candKey] {
				return nil, fmt.Errorf("grounded aci pipeline: duplicate candidate key %q", candKey)
			}
			seenCandKeys[candKey] = true
		}
		itemID := p.EpistemicItem.ID
		if itemID == "" {
			itemID = p.CandidateID
		}
		if itemID != "" {
			if seenPrecItemIDs[itemID] {
				return nil, fmt.Errorf("grounded aci pipeline: duplicate precedent epistemic item id %q", itemID)
			}
			seenPrecItemIDs[itemID] = true
		}
		if p.Session == nil || p.Session.ID == "" {
			continue
		}
		if p.Session.ID == target.Session.ID {
			continue
		}
		availAt, okAvail := resolvePrecedentAvailableAt(p)
		if !okAvail || targetCutoff.IsZero() || availAt.After(targetCutoff) {
			continue
		}
		closure, okClosure := collectPrecedentProvenanceClosure(p)
		if !okClosure || len(closure) == 0 || slices.Contains(closure, target.Session.ID) {
			continue
		}
		bp := boundGroundedPrecedent{
			precedent: p,
			closure:   closure,
			itemID:    itemID,
		}
		eligiblePrecedents = append(eligiblePrecedents, bp)
		bySessionID[p.Session.ID] = append(bySessionID[p.Session.ID], bp)
		if !seenSessIDs[p.Session.ID] {
			seenSessIDs[p.Session.ID] = true
			precedentSessions = append(precedentSessions, p.Session)
		}
	}
	for sid := range bySessionID {
		sort.SliceStable(bySessionID[sid], func(i, j int) bool {
			if bySessionID[sid][i].precedent.CandidateID != bySessionID[sid][j].precedent.CandidateID {
				return bySessionID[sid][i].precedent.CandidateID < bySessionID[sid][j].precedent.CandidateID
			}
			return bySessionID[sid][i].precedent.CandidateVersion < bySessionID[sid][j].precedent.CandidateVersion
		})
	}

	// 4. Build unified L2 EpistemicGraph over all eligible precedents + competing epistemic items.
	// Bind EVERY precedent's own complete provenance closure (including schema counterexamples and
	// StructuredProbeArgs sources) into EpistemicItem.ProvenanceSessions BEFORE building the graph
	// so L2 privacy evaluation can never miss a fenced co-source.
	epistemicItems := make([]EpistemicItem, 0, len(eligiblePrecedents)+len(cfg.CompetingEpistemicItems))
	seenItemIDs := make(map[string]bool)
	claimKeyByItemID := make(map[string]string)
	for _, bp := range eligiblePrecedents {
		item := bp.precedent.EpistemicItem
		if item.ID == "" {
			item.ID = bp.itemID
		}
		item.ProvenanceSessions = mergeUniqueSortedStrings(item.ProvenanceSessions, bp.closure)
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

	// 5. Acquire initial snapshot only for empty-precedent fast-path; when precedents exist,
	// L1 NavIndex is built STRICTLY AFTER complete-closure & L2 privacy authorization on each
	// step's verified snapshot (cached by authorized session set + fence epoch) so fenced
	// co-sources can NEVER enter L1 indexing, IDF counts, or TopK ranking!
	var initSnap *EvidenceSnapshot
	if graph == nil && len(precedentSessions) == 0 {
		initSnap, err = cfg.SnapshotWorld.AcquireSnapshot(ctx, SnapshotKeys{})
		if err != nil {
			return nil, fmt.Errorf("grounded aci pipeline: acquire initial snapshot: %w", err)
		}
	}
	var (
		cachedNavKey string
		cachedNav    *NavIndex
	)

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

	// 6. Step-by-step strictly causal execution using ONE verified consistent snapshot per step.
	for _, step := range steps {
		var (
			verdicts            map[string]EpistemicVerdict
			snapRev             SnapshotRevision
			snapConsistent      bool
			retrievedSessionIDs []string
			candidates          []*ACICandidate
		)
		l1Query := buildPublicL1Query(target.Session.Thread.Goal, step)

		if graph == nil && len(precedentSessions) == 0 {
			snapRev = initSnap.Revision
			snapConsistent = initSnap.Consistent
		} else {
			var keys SnapshotKeys
			if graph != nil {
				keys = graph.CollectKeys()
			}
			stepSnap, snapErr := cfg.SnapshotWorld.AcquireSnapshot(ctx, keys)
			if snapErr == nil && stepSnap != nil && stepSnap.Consistent {
				snapRev = stepSnap.Revision
				var evalErr error
				if graph != nil {
					if graph.oversized {
						evalErr = ErrSupportBoundExceeded
					} else {
						verdicts, _, evalErr = evalSnapshotCoreWithBounds(graph, stepSnap, true, MaxGraphDistinctSessions, MaxSourceClosureEntries)
						// Enforce strict ACI privacy non-interference BEFORE conflict verdicts feed public
						// decisions (SOL-P2-1): if any item in the graph is PrivacyWithheld (including a
						// mixed-clause opponent with one clean clause and one fenced clause), re-evaluate L2
						// on the strictly public-only subgraph so withheld opponents cannot alter a public
						// same-ClaimKey item's verdict, while preserving core L2 semantics for other callers.
						if evalErr == nil {
							hasWithheld := false
							for _, item := range epistemicItems {
								v, ok := verdicts[item.ID]
								if !ok || v.Privacy == PrivacyWithheld {
									hasWithheld = true
									break
								}
							}
							if hasWithheld {
								publicItems := make([]EpistemicItem, 0, len(epistemicItems))
								for _, item := range epistemicItems {
									v, ok := verdicts[item.ID]
									if ok && v.Privacy == PrivacyClear && v.SnapshotConsistent {
										publicItems = append(publicItems, item)
									}
								}
								if len(publicItems) == 0 {
									verdicts = make(map[string]EpistemicVerdict)
								} else {
									pubGraph, pubErr := NewEpistemicGraph(publicItems, true)
									if pubErr != nil {
										evalErr = pubErr
									} else {
										verdicts, _, evalErr = evalSnapshotCoreWithBounds(pubGraph, stepSnap, true, MaxGraphDistinctSessions, MaxSourceClosureEntries)
									}
								}
							}
						}
					}
				}
				if evalErr == nil {
					// Authorize EVERY source in the complete provenance closure (including ProbeArgs
					// sources, Schema.ProvenanceSessions, Counterexamples, Locator, and EpistemicItem)
					// against this single snapshot BEFORE building/indexing/ranking L1 NavIndex!
					liveAuth := func(sid string) bool {
						if sid == "" || sid == target.Session.ID {
							return false
						}
						return !isTransitivelyFenced(sid, stepSnap.FencedSessions, stepSnap.SessionDerivedFrom)
					}

					authorizedBySession := make(map[string][]boundGroundedPrecedent)
					authorizedSessions := make([]*corpus.Session, 0, len(precedentSessions))
					authorizedSessionIDs := make([]string, 0, len(precedentSessions))
					for _, ps := range precedentSessions {
						if ps == nil || !liveAuth(ps.ID) {
							continue
						}
						var authPrecs []boundGroundedPrecedent
						for _, bp := range bySessionID[ps.ID] {
							closureOK := len(bp.closure) > 0
							for _, src := range bp.closure {
								if !liveAuth(src) {
									closureOK = false
									break
								}
							}
							if !closureOK {
								continue
							}
							v, okV := verdicts[bp.itemID]
							if !okV || !v.SnapshotConsistent || v.Privacy == PrivacyWithheld {
								continue
							}
							authPrecs = append(authPrecs, bp)
						}
						if len(authPrecs) > 0 {
							authorizedBySession[ps.ID] = authPrecs
							authorizedSessions = append(authorizedSessions, ps)
							authorizedSessionIDs = append(authorizedSessionIDs, ps.ID)
						}
					}

					var rawRetrieved []string
					if l1Query != "" && len(authorizedSessions) > 0 {
						sortedAuthIDs := slices.Clone(authorizedSessionIDs)
						sort.Strings(sortedAuthIDs)
						epoch := stepSnap.Revision.FenceEpoch
						if epoch == 0 {
							epoch = 1
						}
						navKey := fmt.Sprintf("e=%d|%s", epoch, strings.Join(sortedAuthIDs, ","))
						if cachedNav == nil || cachedNavKey != navKey {
							stepNavCfg := cfg.NavConfig
							if stepNavCfg.DerivedFrom == nil && len(stepSnap.SessionDerivedFrom) > 0 {
								stepNavCfg.DerivedFrom = stepSnap.SessionDerivedFrom
							}
							cachedNav = NewNavIndex(stepNavCfg, authorizedSessions, nil, stepSnap.FencedSessions, epoch)
							cachedNavKey = navKey
						}
						navRes, navErr := cachedNav.Navigate(ctx, l1Query, liveAuth)
						if navErr == nil {
							rawRetrieved = extractRankedNavSessionIDs(navRes)
						}
					}

					// Materialize strictly from pre-authorized precedents & collect EVERY exposed source
					// in the complete lineage BEFORE exposure-gate verification.
					exposedSourceSet := make(map[string]bool)
					var preCandidates []*ACICandidate
					var filteredSessionIDs []string
					for _, sid := range rawRetrieved {
						authPrecs := authorizedBySession[sid]
						if len(authPrecs) == 0 {
							continue
						}
						sidHasAuthorized := false
						for _, bp := range authPrecs {
							v := verdicts[bp.itemID]
							for _, src := range bp.closure {
								exposedSourceSet[src] = true
							}
							for _, src := range v.EffectiveSources {
								exposedSourceSet[src] = true
							}
							cand := materializeGroundedCandidate(bp.precedent, bp.closure, verdicts, snapRev, true, cfg.NEVIMode)
							if cand.SourceFenced || cand.L2Verdict.Privacy == PrivacyWithheld {
								continue
							}
							preCandidates = append(preCandidates, cand)
							sidHasAuthorized = true
						}
						if sidHasAuthorized && !slices.Contains(filteredSessionIDs, sid) {
							filteredSessionIDs = append(filteredSessionIDs, sid)
						}
					}
					for _, v := range verdicts {
						if v.Usable {
							for _, src := range v.EffectiveSources {
								exposedSourceSet[src] = true
							}
						}
					}
					exposedSources := make([]string, 0, len(exposedSourceSet))
					for src := range exposedSourceSet {
						exposedSources = append(exposedSources, src)
					}
					sort.Strings(exposedSources)

					// Unconditional exposure gate over the EXACT same snapshot revision + complete closure.
					if expErr := cfg.SnapshotWorld.ValidateExposure(ctx, stepSnap.Revision, exposedSources); expErr == nil {
						snapConsistent = true
						retrievedSessionIDs = filteredSessionIDs
						candidates = preCandidates
					} else {
						// Fail closed completely on stale/revoked snapshot: leak ZERO session IDs or candidates.
						snapConsistent = false
						verdicts = nil
						retrievedSessionIDs = nil
						candidates = nil
					}
				}
			}
		}

		if snapConsistent && len(verdicts) > 0 {
			pubClaims, pubVerdicts := filterPublicL2Verdicts(claimKeyByItemID, verdicts)
			ctrl.Monitor.RefreshL2Verdicts(pubClaims, pubVerdicts)
		} else {
			ctrl.Monitor.RefreshL2Verdicts(nil, nil)
		}

		dec, outcomes := ctrl.EvaluateShadowCandidates(step, candidates)
		var selectedSources []string
		for _, cand := range candidates {
			if cand.CandidateID == dec.CandidateID && cand.CandidateVersion == dec.CandidateVersion {
				selectedSources, _ = collectAuthoritativeSources(cand)
				break
			}
		}
		res.DecisionCounts[string(dec.Decision)]++
		res.ReasonCounts[string(dec.ReasonCode)]++

		// Zero wall-clock CapturedAt on SnapshotRevision for deterministic audit recording.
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
			selectedSources:       selectedSources,
		})
	}

	// Compute ReportSHA256 over the public non-interfering projection (stripping global DB
	// FenceEpoch/StoreEpoch counters so unrelated revocations/purges never leak through the public digest).
	pubHashView := *res
	pubHashView.ReportSHA256 = ""
	pubHashView.Steps = make([]GroundedStepResult, len(res.Steps))
	for i, st := range res.Steps {
		stCopy := st
		stCopy.L2SnapshotRevision = SnapshotRevision{
			WorkspaceFingerprint: st.L2SnapshotRevision.WorkspaceFingerprint,
		}
		pubHashView.Steps[i] = stCopy
	}
	raw, err := json.Marshal(&pubHashView)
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

func precedentKey(p GroundedPrecedent) string {
	return p.CandidateID + "\x00" + p.CandidateVersion
}

func resolveTargetCausalCutoff(target *PublicSessionRecord, steps []ACIStepInput) time.Time {
	if target != nil && target.Session != nil && !target.Session.Created.IsZero() {
		return target.Session.Created
	}
	for _, st := range steps {
		if st.TimestampUTC != "" {
			if ts, err := time.Parse(time.RFC3339Nano, st.TimestampUTC); err == nil && !ts.IsZero() {
				return ts
			}
		}
	}
	return time.Time{}
}

// resolvePrecedentAvailableAt returns the proven latest completion/availability timestamp across
// the precedent session, its tool outcomes, its schema revision/feedback/counterexamples, and any
// explicit AvailableAt. Missing (zero) availability or unproven revised/promoted schema availability
// returns ok=false so unproven precedents are excluded fail-closed.
func resolvePrecedentAvailableAt(p GroundedPrecedent) (time.Time, bool) {
	var latest time.Time
	consider := func(t time.Time) {
		if !t.IsZero() && t.After(latest) {
			latest = t
		}
	}
	if p.Session != nil {
		consider(p.Session.Created)
		consider(p.Session.Thread.UpdatedAt)
		for _, out := range p.Session.Calls {
			consider(out.At)
		}
	}
	consider(p.AvailableAt)
	if p.Schema != nil {
		if p.Schema.HasUnboundedRevision {
			return time.Time{}, false
		}
		consider(p.Schema.LastObservedAt)
		for _, ce := range p.Schema.Counterexamples {
			consider(ce.ObservedAt)
		}
		// Any schema revised, promoted, or citing provenance outside p.Session.ID MUST carry a
		// proven schema-revision availability timestamp (Schema.LastObservedAt or AvailableAt).
		needsRevisionBound := p.Schema.DefinitionVersion > 1 ||
			p.Schema.State == SchemaValidated ||
			len(p.Schema.ProvenanceSessions) > 1 ||
			len(p.Schema.Counterexamples) > 0
		if !needsRevisionBound && p.Session != nil {
			for _, sid := range p.Schema.ProvenanceSessions {
				if sid != "" && sid != p.Session.ID {
					needsRevisionBound = true
					break
				}
			}
			if !needsRevisionBound && p.Schema.Probe.ProbeArgs != nil {
				for _, sid := range p.Schema.Probe.ProbeArgs.SourceSessions {
					if sid != "" && sid != p.Session.ID {
						needsRevisionBound = true
						break
					}
				}
			}
		}
		if needsRevisionBound && p.Schema.LastObservedAt.IsZero() && p.AvailableAt.IsZero() {
			return time.Time{}, false
		}
	}
	return latest, !latest.IsZero()
}

func collectPrecedentProvenanceClosure(p GroundedPrecedent) ([]string, bool) {
	var sources []string
	addSrc := func(s string) bool {
		s = strings.TrimSpace(s)
		if s == "" {
			return true
		}
		if !reSafeLocatorID.MatchString(s) {
			return false
		}
		if !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
		return true
	}
	if p.Session != nil {
		if !addSrc(p.Session.ID) {
			return nil, false
		}
		for _, ps := range p.Session.ProvenanceSources {
			if !addSrc(ps) {
				return nil, false
			}
		}
	}
	if !addSrc(p.Locator.SessionID) {
		return nil, false
	}
	for _, s := range p.EpistemicItem.ProvenanceSessions {
		if !addSrc(s) {
			return nil, false
		}
	}
	if p.Schema != nil {
		schemaProv, err := collectSchemaProvenanceClosure(*p.Schema)
		if err != nil {
			return nil, false
		}
		for _, s := range schemaProv {
			if !addSrc(s) {
				return nil, false
			}
		}
		// Explicitly include ProbeArgs.SourceSessions so probe-only co-sources can NEVER bypass
		// L1/L2 authorization or exposure validation!
		if p.Schema.Probe.ProbeArgs != nil {
			for _, s := range p.Schema.Probe.ProbeArgs.SourceSessions {
				if strings.TrimSpace(s) == "" || !addSrc(s) {
					return nil, false
				}
			}
		}
	}
	sort.Strings(sources)
	return sources, len(sources) > 0
}

func mergeUniqueSortedStrings(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, s := range list {
			s = strings.TrimSpace(s)
			if s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func materializeGroundedCandidate(
	p GroundedPrecedent,
	closure []string,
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
	if !ok || !snapConsistent || !verdict.SnapshotConsistent {
		verdict = EpistemicVerdict{
			Logical:            LogicUnknown,
			Privacy:            PrivacyWithheld,
			Usable:             false,
			SnapshotConsistent: false,
			SnapshotVerified:   false,
			Revision:           snapRev,
		}
	} else {
		verdict.SnapshotVerified = true
	}

	// Merge authoritative provenance closure.
	sources := mergeUniqueSortedStrings(closure, verdict.EffectiveSources)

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

	var (
		schemaCopy                *DiagnosticRepairSchema
		counterexampleCount       int
		unmitigatedCounterexample bool
	)
	if p.Schema != nil {
		cp := *p.Schema
		if p.Schema.Probe.ProbeArgs != nil {
			cp.Probe.ProbeArgs = p.Schema.Probe.ProbeArgs.Clone()
		}
		schemaCopy = &cp
		counterexampleCount = len(cp.Counterexamples)
		unmitigatedCounterexample = hasUnmitigatedSchemaCounterexample(&cp)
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
		UnmitigatedCounterexample:   unmitigatedCounterexample,
		CounterexampleCount:         counterexampleCount,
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

// hasUnmitigatedSchemaCounterexample reports whether a schema carries any genuine failed
// counterexample that has not been mitigated by revision/AvoidWhen guards.
func hasUnmitigatedSchemaCounterexample(s *DiagnosticRepairSchema) bool {
	if s == nil || len(s.Counterexamples) == 0 {
		return false
	}
	for _, ce := range s.Counterexamples {
		if !strings.EqualFold(strings.TrimSpace(ce.VerifyOutcome), "failed") {
			continue
		}
		if s.State != SchemaValidated {
			return true
		}
		ctxGuard := strings.TrimSpace(ce.DistinguishingContext)
		if ctxGuard == "" || !slices.Contains(s.AvoidWhen, ctxGuard) {
			return true
		}
	}
	return false
}
