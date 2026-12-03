package eca

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// CoreMaxNodeDependencies matches Core internal/knowledge/lifecycle.go:82 (16 dependencies per node).
const CoreMaxNodeDependencies = 16

// CoreNodeAssessmentInput represents one Core knowledge.Node together with its Core-computed
// base applicability (before pairwise conflict resolution in runtime/cognitive_assessment.go:219-237).
//
// Owner §6 Ruling (Extend Core AssessCognition, Never Create a Second Cognitive Authority):
// Core remains the sole authority for:
//   - Node lifecycle, source versions, bound check evaluation, and Applicability -> EvidenceLevel(app);
//   - Structured Assertion{Kind, Target, Key, Value} identity (Assertion.Ref() + ValueDigest() + Scope + ValidTime.Overlaps);
//   - Session fences (fenced nodes are absent/withheld and cannot contest clean claims).
//
// L2 extends Core AssessCognition purely to resolve multi-hop dependency graphs and multi-source DNF
// justifications while strictly preserving Core's EvidenceLevel dominance (levels[j] < levels[i] cannot
// defeat i), ValidTime overlap semantics, and privacy non-interference.
type CoreNodeAssessmentInput struct {
	Node              knowledge.Node
	BaseApplicability knowledge.Applicability
	// ExtraJustifications allows attaching multi-source DNF corroborating clauses (e.g., file/check
	// locators) CONJOINED with Core's baseCheckID and Dependencies (never replacing or overriding Core's
	// base Stale/Withdrawn applicability — fixes L2-P6-02(c)).
	ExtraJustifications [][]belief.Locator
}

// ExtendCoreAssessment maps Core's AssessCognition base items into L2's Well-Founded Alternating
// Fixed Point evaluator, preserving all five Core semantics (L2-P6-02):
//  1. Accepts legal Core nodes with up to 16 Dependencies (rejects >16 or >MaxDNFClauses/Width ExtraJustifications).
//  2. Enforces knowledge.ClaimsConflict parity: JSON-encoded collision-free Scope + Assertion.Ref/ValueDigest + ValidTime.Overlaps.
//  3. Conjoins ExtraJustifications with Core's baseCheckID + Dependencies so Stale can NEVER be promoted to Current.
//  4. Preserves Core EvidenceLevel(Current=3 > Unknown=2 > CandidateOnly=1 > 0) dominance in conflict resolution
//     while clamping unverified CandidateOnly/Unknown verdicts to Usable=false.
//  5. Preserves non-session knowledge.Withdrawn (e.g. scope_denied) as Withdrawn instead of downgrading to Unknown.
func ExtendCoreAssessment(inputs []CoreNodeAssessmentInput, fencedSessions map[string]bool, derivedFrom map[string][]string) (map[string]EpistemicVerdict, map[string]knowledge.Applicability, error) {
	items := make([]EpistemicItem, 0, len(inputs))
	checks := make(map[string]belief.CheckState, len(inputs))
	versions := make(map[string]string, len(inputs))
	withdrawn := make(map[string]bool)
	maxWidth := MaxDNFClauseWidth

	// P7-L2-01: compute multi-hop weakest-premise EvidenceLevel along Dependencies so a Current (3)
	// node depending on CandidateOnly (1) or Unknown (2) cannot outrank an independent Current (3)
	// peer or project to Current/Usable=true.
	effLevel := make(map[string]int, len(inputs))
	nodeVersions := make(map[string]int64, len(inputs))
	for _, in := range inputs {
		effLevel[in.Node.ID] = knowledge.EvidenceLevel(in.BaseApplicability)
		nodeVersions[in.Node.ID] = in.Node.Version
	}
	for changed := true; changed; {
		changed = false
		for _, in := range inputs {
			cur := effLevel[in.Node.ID]
			for _, dep := range in.Node.Dependencies {
				depLvl, ok := effLevel[dep.ID]
				if !ok {
					continue
				}
				if dep.Version != 0 && nodeVersions[dep.ID] != dep.Version {
					continue
				}
				if depLvl < cur {
					cur = depLvl
				}
			}
			if cur < effLevel[in.Node.ID] {
				effLevel[in.Node.ID] = cur
				changed = true
			}
		}
	}

	for _, in := range inputs {
		n := in.Node
		if len(n.Dependencies) > CoreMaxNodeDependencies {
			return nil, nil, fmt.Errorf("extend core assessment: %w: node %s has %d dependencies > %d",
				ErrSupportBoundExceeded, n.ID, len(n.Dependencies), CoreMaxNodeDependencies)
		}
		if len(in.ExtraJustifications) > MaxDNFClauses {
			return nil, nil, fmt.Errorf("extend core assessment: %w: node %s has %d extra clauses > %d",
				ErrSupportBoundExceeded, n.ID, len(in.ExtraJustifications), MaxDNFClauses)
		}
		for cIdx, cl := range in.ExtraJustifications {
			if len(cl) > MaxDNFClauseWidth {
				return nil, nil, fmt.Errorf("extend core assessment: %w: node %s extra clause %d has %d locators > %d",
					ErrSupportBoundExceeded, n.ID, cIdx, len(cl), MaxDNFClauseWidth)
			}
		}

		verStr := strconv.FormatInt(n.Version, 10)
		versions[n.ID] = verStr

		level := effLevel[n.ID]
		// P7-L2-01: align with Core runtime/cognitive_assessment.go:144 (only Status=="active" is active;
		// StatusQualified is NOT exempted as active). Empty Status is permitted only for callers that
		// already resolved lifecycle into BaseApplicability.
		isLifecycleInactive := n.Status != "" && n.Status != "active"
		// L2-P6-02(e): any Core BaseApplicability==Withdrawn (whether session-fenced or scope_denied)
		// MUST withdraw the node from contesting peers and project back as knowledge.Withdrawn.
		isWithdrawn := isLifecycleInactive || in.BaseApplicability == knowledge.Withdrawn
		if isWithdrawn {
			withdrawn[n.ID] = true
		}

		// Collect provenance sessions from Core Node metadata (incl. Experience origin/validation/uses — P7-L2-01).
		var srcs []string
		addSrc := func(s string) {
			if s != "" && !slices.Contains(srcs, s) {
				srcs = append(srcs, s)
			}
		}
		addSrc(n.SessionID)
		for _, s := range n.Sources {
			addSrc(s.SessionID)
		}
		for _, ev := range n.Evidence {
			addSrc(ev.Source.SessionID)
		}
		if n.Experience != nil {
			addSrc(n.Experience.Origin.Source.SessionID)
			for _, cond := range n.Experience.Validation.Conditions {
				addSrc(cond.Evidence.Source.SessionID)
			}
			if n.Experience.Validation.Outcome != nil {
				addSrc(n.Experience.Validation.Outcome.Evidence.Source.SessionID)
			}
			for _, use := range n.Experience.Uses {
				for _, cond := range use.Conditions {
					addSrc(cond.Evidence.Source.SessionID)
				}
				if use.Feedback != nil {
					addSrc(use.Feedback.Source.SessionID)
					if use.Feedback.Observation != nil {
						addSrc(use.Feedback.Observation.Evidence.Source.SessionID)
					}
				}
			}
		}

		// Map Core BaseApplicability -> synthetic base check locator + Core Dependencies.
		// L2-P6-02(d): Core AssessCognition:225 lets level>0 items (Current=3, Unknown=2, CandidateOnly=1)
		// contest peers with levels[j] >= levels[i], while only Current is Usable=true on output.
		baseCheckID := "core_app:" + n.ID
		switch in.BaseApplicability {
		case knowledge.Current, knowledge.Unknown, knowledge.CandidateOnly:
			checks[baseCheckID] = belief.CheckState{Known: true, Passed: true}
		case knowledge.Stale, knowledge.SourceMissing:
			checks[baseCheckID] = belief.CheckState{Known: true, Passed: false}
		default:
			checks[baseCheckID] = belief.CheckState{Known: false, Passed: false}
		}

		baseClause := make([]belief.Locator, 0, 1+len(n.Dependencies))
		baseClause = append(baseClause, belief.Locator{Kind: belief.Check, Ref: baseCheckID})
		for _, dep := range n.Dependencies {
			baseClause = append(baseClause, belief.Locator{
				Kind: belief.Item,
				Ref:  dep.ID,
				Pin:  strconv.FormatInt(dep.Version, 10),
			})
		}

		// L2-P6-02(c): ExtraJustifications are strictly CONJOINED with baseClause (baseCheckID + Dependencies),
		// never replacing baseClause so a Core Stale/Withdrawn check can NEVER be promoted to Current.
		var just [][]belief.Locator
		if len(in.ExtraJustifications) == 0 {
			just = [][]belief.Locator{baseClause}
			if len(baseClause) > maxWidth {
				maxWidth = len(baseClause)
			}
		} else {
			just = make([][]belief.Locator, 0, len(in.ExtraJustifications))
			for _, extra := range in.ExtraJustifications {
				combined := make([]belief.Locator, 0, len(baseClause)+len(extra))
				combined = append(combined, baseClause...)
				combined = append(combined, extra...)
				if len(combined) > maxWidth {
					maxWidth = len(combined)
				}
				just = append(just, combined)
			}
		}

		var claimKey, claimVal string
		if n.Assertion != nil && n.Assertion.Validate() == nil {
			// L2-P6-02(b): collision-free JSON encoding of all 7 Scope fields + Assertion.Ref() + ValueDigest().
			scopeJSON, _ := json.Marshal([7]string{
				string(n.Scope.Kind), n.Scope.OwnerID, n.Scope.ProjectID, n.Scope.WorkspaceID,
				n.Scope.SessionID, n.Scope.ReaderID, n.Scope.SourceID,
			})
			claimKey = n.Assertion.Ref() + "@" + string(scopeJSON)
			claimVal = n.Assertion.ValueDigest()
		}

		items = append(items, EpistemicItem{
			ID:                 n.ID,
			Version:            verStr,
			ClaimKey:           claimKey,
			ClaimValue:         claimVal,
			EvidenceRank:       level,
			ValidTime:          n.Times.Valid,
			Withdrawn:          isWithdrawn,
			ProvenanceSessions: srcs,
			Justifications:     just,
		})
	}

	g, err := newEpistemicGraphWithMaxWidth(items, maxWidth, true)
	if err != nil {
		return nil, nil, fmt.Errorf("extend core assessment: %w", err)
	}
	snap := &EvidenceSnapshot{
		Consistent:         true,
		Checks:             checks,
		Versions:           versions,
		WithdrawnItems:     withdrawn,
		FencedSessions:     fencedSessions,
		SessionDerivedFrom: derivedFrom,
	}
	verdicts, _ := EvalSnapshot(g, snap)

	// Project L2 verdicts back onto Core's knowledge.Applicability vocabulary (sole authority)
	// and clamp unverified CandidateOnly/Unknown items (including multi-hop weakest-premise chains,
	// P7-L2-01) to Usable=false (L2-P6-02(d/e)).
	projected := make(map[string]knowledge.Applicability, len(inputs))
	for _, in := range inputs {
		v := verdicts[in.Node.ID]
		isLifecycleInactive := in.Node.Status != "" && in.Node.Status != "active"
		switch {
		case v.Privacy == PrivacyWithheld:
			projected[in.Node.ID] = knowledge.Withdrawn
		case in.BaseApplicability == knowledge.Withdrawn:
			projected[in.Node.ID] = knowledge.Withdrawn
			v.Usable = false
			verdicts[in.Node.ID] = v
		case v.Logical == LogicWithdrawn || isLifecycleInactive:
			projected[in.Node.ID] = knowledge.Stale
			v.Usable = false
			verdicts[in.Node.ID] = v
		case v.Logical == LogicConflicted:
			projected[in.Node.ID] = knowledge.Conflict
			v.Usable = false
			verdicts[in.Node.ID] = v
		case v.Logical == LogicStale:
			if in.BaseApplicability == knowledge.SourceMissing {
				projected[in.Node.ID] = knowledge.SourceMissing
			} else {
				projected[in.Node.ID] = knowledge.Stale
			}
			v.Usable = false
			verdicts[in.Node.ID] = v
		case v.Logical == LogicApplicable:
			switch {
			case in.BaseApplicability == knowledge.CandidateOnly || effLevel[in.Node.ID] <= 1:
				projected[in.Node.ID] = knowledge.CandidateOnly
				v.Logical = LogicUnknown
				v.Usable = false
				verdicts[in.Node.ID] = v
			case in.BaseApplicability == knowledge.Unknown || effLevel[in.Node.ID] == 2:
				projected[in.Node.ID] = knowledge.Unknown
				v.Logical = LogicUnknown
				v.Usable = false
				verdicts[in.Node.ID] = v
			default:
				projected[in.Node.ID] = knowledge.Current
			}
		default:
			projected[in.Node.ID] = knowledge.Unknown
			v.Usable = false
			verdicts[in.Node.ID] = v
		}
	}
	return verdicts, projected, nil
}
