package eca

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// CoreNodeAssessmentInput represents one Core knowledge.Node together with its Core-computed
// base applicability (before pairwise conflict resolution in runtime/cognitive_assessment.go:219-237).
//
// Owner §6 Ruling (Extend Core AssessCognition, Never Create a Second Cognitive Authority):
// Core remains the sole authority for:
//   - Node lifecycle, source versions, bound check evaluation, and Applicability -> EvidenceLevel(app);
//   - Structured Assertion{Kind, Target, Key, Value} identity (Assertion.Ref() + Value);
//   - Session fences (fenced nodes are absent/withheld and cannot contest clean claims).
//
// L2 extends Core AssessCognition purely to resolve multi-hop dependency graphs and multi-source DNF
// justifications while strictly preserving Core's EvidenceLevel dominance (levels[j] < levels[i] cannot
// defeat i) and privacy non-interference.
type CoreNodeAssessmentInput struct {
	Node              knowledge.Node
	BaseApplicability knowledge.Applicability
	// ExtraJustifications allows attaching multi-source DNF clauses (e.g., corroborating file/check
	// locators) in addition to Core's Dependencies and base evidence check.
	ExtraJustifications [][]belief.Locator
}

// ExtendCoreAssessment maps Core's AssessCognition base items into L2's Well-Founded Alternating
// Fixed Point evaluator, preserving Core's EvidenceLevel asymmetry and Assertion.Ref/Value conflict
// semantics while adding multi-hop conflict propagation and conjunctive privacy closure.
func ExtendCoreAssessment(inputs []CoreNodeAssessmentInput, fencedSessions map[string]bool, derivedFrom map[string][]string) (map[string]EpistemicVerdict, map[string]knowledge.Applicability, error) {
	items := make([]EpistemicItem, 0, len(inputs))
	checks := make(map[string]belief.CheckState, len(inputs))
	versions := make(map[string]string, len(inputs))
	withdrawn := make(map[string]bool)

	for _, in := range inputs {
		n := in.Node
		verStr := strconv.FormatInt(n.Version, 10)
		versions[n.ID] = verStr

		level := knowledge.EvidenceLevel(in.BaseApplicability)
		isWithdrawn := n.Status != "" && n.Status != "active" && n.Status != knowledge.StatusQualified
		if in.BaseApplicability == knowledge.Withdrawn {
			// Core marks fenced/privacy-withdrawn nodes as Withdrawn; track via provenance if possible,
			// or fall back to logical withdrawal when no session ID is present.
			if n.SessionID == "" && len(n.Sources) == 0 {
				isWithdrawn = true
			}
		}
		if isWithdrawn {
			withdrawn[n.ID] = true
		}

		// Collect provenance sessions from Core Node metadata.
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

		// Map Core BaseApplicability -> synthetic base check locator + Core Dependencies.
		baseCheckID := "core_app:" + n.ID
		switch in.BaseApplicability {
		case knowledge.Current, knowledge.CandidateOnly:
			checks[baseCheckID] = belief.CheckState{Known: true, Passed: true}
		case knowledge.Unknown:
			// Core treats Unknown (level 2, host-bound without fresh pass) as participating in
			// conflict checks against level <= 2 peers, while itself not yet Current.
			// When BaseApplicability == Unknown we represent its check as Known=true/Passed=true
			// with EvidenceRank=2 ONLY for conflict participation? Wait: if Unknown is NOT yet
			// Current, it must NEVER become LogicApplicable (Usable=true) on its own!
			// Keep Known=false so it stays LogicUnknown (and sets ContestedUnverified on peers),
			// matching strict epistemic safety (never promoting Unknown to Applicable/Current).
			checks[baseCheckID] = belief.CheckState{Known: false, Passed: false}
		case knowledge.Stale, knowledge.SourceMissing:
			checks[baseCheckID] = belief.CheckState{Known: true, Passed: false}
		default:
			checks[baseCheckID] = belief.CheckState{Known: false, Passed: false}
		}

		var just [][]belief.Locator
		if len(in.ExtraJustifications) > 0 {
			just = in.ExtraJustifications
		} else {
			baseClause := []belief.Locator{{Kind: belief.Check, Ref: baseCheckID}}
			for _, dep := range n.Dependencies {
				baseClause = append(baseClause, belief.Locator{
					Kind: belief.Item,
					Ref:  dep.ID,
					Pin:  strconv.FormatInt(dep.Version, 10),
				})
			}
			just = [][]belief.Locator{baseClause}
		}

		var claimKey, claimVal string
		if n.Assertion != nil && n.Assertion.Validate() == nil {
			// Exact match to Core knowledge.ClaimsConflict: same Scope + same Assertion.Ref() +
			// differing Assertion.ValueDigest() (internal/knowledge/semantics.go:332-334).
			scopeKey := fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s",
				n.Scope.Kind, n.Scope.OwnerID, n.Scope.ProjectID, n.Scope.WorkspaceID,
				n.Scope.SessionID, n.Scope.ReaderID, n.Scope.SourceID)
			claimKey = n.Assertion.Ref() + "@" + scopeKey
			claimVal = n.Assertion.ValueDigest()
		}

		items = append(items, EpistemicItem{
			ID:                 n.ID,
			Version:            verStr,
			ClaimKey:           claimKey,
			ClaimValue:         claimVal,
			EvidenceRank:       level,
			Withdrawn:          isWithdrawn,
			ProvenanceSessions: srcs,
			Justifications:     just,
		})
	}

	g, err := NewEpistemicGraph(items, true)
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

	// Project L2 verdicts back onto Core's knowledge.Applicability vocabulary (sole authority).
	projected := make(map[string]knowledge.Applicability, len(inputs))
	for _, in := range inputs {
		v := verdicts[in.Node.ID]
		switch {
		case v.Privacy == PrivacyWithheld:
			projected[in.Node.ID] = knowledge.Withdrawn
		case v.Logical == LogicWithdrawn:
			projected[in.Node.ID] = knowledge.Stale
		case v.Logical == LogicConflicted:
			projected[in.Node.ID] = knowledge.Conflict
		case v.Logical == LogicStale:
			projected[in.Node.ID] = knowledge.Stale
		case v.Logical == LogicApplicable:
			// Never promote a CandidateOnly (level 1) item to Core Current (level 3)!
			if in.BaseApplicability == knowledge.CandidateOnly {
				projected[in.Node.ID] = knowledge.CandidateOnly
			} else {
				projected[in.Node.ID] = knowledge.Current
			}
		default:
			projected[in.Node.ID] = knowledge.Unknown
		}
	}
	return verdicts, projected, nil
}
