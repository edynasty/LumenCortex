package eca

import (
	"errors"
	"fmt"
	"slices"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
)

// Support bounds preventing DNF combinatorial explosion when combining derived clauses (§6).
const (
	MaxDNFClauses     = 8
	MaxDNFClauseWidth = 6
)

var (
	ErrDuplicateEpistemicID = errors.New("duplicate epistemic item id")
	ErrSupportBoundExceeded = errors.New("epistemic justification bound exceeded")
)

// LogicalStatus is the epistemic validity of a derived item's supporting evidence chain.
// Strictly separated from PrivacyStatus (§6)!
type LogicalStatus uint8

const (
	LogicApplicable  LogicalStatus = iota // At least one grounded clause holds with zero contradiction
	LogicUnknown                          // Missing/unobserved evidence, unhashable file, or ungrounded cycle
	LogicStale                            // Every justification clause has at least one definitely changed/failed premise
	LogicUnsupported                      // Item carries zero justification clauses (CE-09 fix: NEVER Applicable!)
	LogicConflicted                       // Both this item and an opposite-polarity item on ClaimKey are grounded Applicable
)

func (s LogicalStatus) String() string {
	switch s {
	case LogicApplicable:
		return "applicable"
	case LogicUnknown:
		return "unknown"
	case LogicStale:
		return "stale"
	case LogicUnsupported:
		return "unsupported"
	case LogicConflicted:
		return "conflicted"
	default:
		return fmt.Sprintf("logic(%d)", s)
	}
}

// PrivacyStatus governs disclosure/use eligibility under ADR-0018 & ADR-0023.
// HARD INVARIANT (§6): Logical corroboration by another source S2 NEVER overrides a privacy
// fence/purge obligation on a source S1 that contributed to ProvenanceSessions!
type PrivacyStatus uint8

const (
	PrivacyClear    PrivacyStatus = iota // Zero provenance sources are withdrawn/purged/fenced
	PrivacyWithheld                      // At least one provenance source is withdrawn/purged -> MUST withhold
)

func (p PrivacyStatus) String() string {
	if p == PrivacyWithheld {
		return "withheld_by_privacy"
	}
	return "clear"
}

// EpistemicVerdict separates logical support from privacy obligation while exposing Usable.
type EpistemicVerdict struct {
	Logical LogicalStatus
	Privacy PrivacyStatus
	Usable  bool // true IFF Logical == LogicApplicable && Privacy == PrivacyClear
}

// EpistemicWorld extends belief.World with explicit observation existence checks (CE-09) and
// explicit privacy fence queries orthogonal to logical staleness (§6).
type EpistemicWorld interface {
	belief.World
	// ObsExists reports whether the referenced observation (e.g. "s1:10") was actually recorded
	// and authorized in the store. Returning false fixes CE-09 (never treats orphan obs as Applicable).
	ObsExists(ref string) bool
	// SessionPrivacyFenced reports whether sessionID has been withdrawn/purged/fenced under ADR-0018.
	SessionPrivacyFenced(sessionID string) bool
}

// EpistemicItem is a bounded DNF node with explicit provenance lineage and optional claim polarity
// for symmetric contradiction detection (§6).
type EpistemicItem struct {
	ID      string
	Version string
	// ClaimKey + Polarity (+1 affirms ClaimKey, -1 denies ClaimKey; 0 disables polarity conflict check).
	ClaimKey string
	Polarity int8
	// ProvenanceSessions lists ALL source sessions whose text/data contributed to creating this item.
	// Privacy propagation is strictly CONJUNCTIVE (AND) across ProvenanceSessions (and transitively
	// across referenced Item dependencies)!
	ProvenanceSessions []string
	// Justifications is a bounded DNF: OR over clauses, AND within each clause.
	// Empty Justifications yields LogicUnsupported (CE-09).
	Justifications [][]belief.Locator
}

// EpistemicGraph holds bounded DNF items.
type EpistemicGraph struct {
	items map[string]*EpistemicItem
	order []string
}

// NewEpistemicGraph validates uniqueness and clause bounds (MaxDNFClauses, MaxDNFClauseWidth).
func NewEpistemicGraph(items []EpistemicItem, enforceBounds bool) (*EpistemicGraph, error) {
	g := &EpistemicGraph{items: make(map[string]*EpistemicItem, len(items))}
	for i := range items {
		it := items[i]
		if _, dup := g.items[it.ID]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateEpistemicID, it.ID)
		}
		if enforceBounds {
			if len(it.Justifications) > MaxDNFClauses {
				return nil, fmt.Errorf("%w: item %s has %d clauses > %d", ErrSupportBoundExceeded, it.ID, len(it.Justifications), MaxDNFClauses)
			}
			for ci, cl := range it.Justifications {
				if len(cl) > MaxDNFClauseWidth {
					return nil, fmt.Errorf("%w: item %s clause %d has %d locators > %d", ErrSupportBoundExceeded, it.ID, ci, len(cl), MaxDNFClauseWidth)
				}
			}
		}
		g.items[it.ID] = &it
		g.order = append(g.order, it.ID)
	}
	return g, nil
}

func (g *EpistemicGraph) IDs() []string { return slices.Clone(g.order) }

func evalEpistemicLocator(w EpistemicWorld, g *EpistemicGraph, l belief.Locator) (status LogicalStatus, depItem string) {
	switch l.Kind {
	case belief.File:
		f := w.File(l.Ref)
		switch {
		case !f.Exists:
			return LogicStale, ""
		case !f.Hashable:
			return LogicUnknown, ""
		case f.Blob != l.Pin:
			return LogicStale, ""
		}
		return LogicApplicable, ""
	case belief.Check:
		c := w.Check(l.Ref)
		switch {
		case !c.Known:
			return LogicUnknown, ""
		case !c.Passed || c.Fingerprint != l.Pin:
			return LogicStale, ""
		}
		return LogicApplicable, ""
	case belief.Obs:
		// CE-09 fix: non-existent/unobserved ref is NEVER Applicable!
		if !w.ObsExists(l.Ref) {
			return LogicUnknown, ""
		}
		if w.Revoked(l.Key()) {
			return LogicStale, ""
		}
		return LogicApplicable, ""
	case belief.Item:
		if w.Revoked(l.Key()) {
			return LogicStale, ""
		}
		if v, ok := w.Version(l.Ref); !ok || v != l.Pin {
			return LogicStale, ""
		}
		if g.items[l.Ref] == nil {
			return LogicStale, ""
		}
		return LogicApplicable, l.Ref
	}
	return LogicUnknown, ""
}

// EvalBoundedDNFWithPrivacy is ECA L2's recommended read-time epistemic evaluator (§6):
//  1. Empty justifications -> LogicUnsupported (fixes CE-09).
//  2. Non-existent Obs -> LogicUnknown (fixes CE-09).
//  3. Well-founded DNF fixed point (Pass 1 grounded Applicable, Pass 2 definite Stale) handles
//     multi-source independent corroboration, necessary-vs-sufficient combinations, shared diamond
//     dependencies, version drift, and cycles (ungrounded cycles -> LogicUnknown).
//  4. Symmetric contradiction pass: opposite-polarity grounded Applicable items on the same
//     ClaimKey both transition to LogicConflicted.
//  5. STRICT CONJUNCTIVE PRIVACY PASS (orthogonal to DNF!): if ANY session in an item's own
//     ProvenanceSessions (or transitively in ANY referenced Item dependency) is privacy-fenced,
//     Privacy = PrivacyWithheld and Usable = false, EVEN IF other independent logical clauses
//     remain LogicApplicable!
func EvalBoundedDNFWithPrivacy(g *EpistemicGraph, w EpistemicWorld) (out map[string]EpistemicVerdict, evals int) {
	out = make(map[string]EpistemicVerdict, len(g.order))
	if len(g.order) == 0 {
		return out, 0
	}

	type preClause struct {
		baseStatus LogicalStatus
		itemDeps   []string
	}
	pre := make(map[string][]preClause, len(g.order))
	logic := make(map[string]LogicalStatus, len(g.order))
	allItemRefs := make(map[string][]string, len(g.order))

	for _, id := range g.order {
		it := g.items[id]
		if len(it.Justifications) == 0 {
			logic[id] = LogicUnsupported
			continue
		}
		clauses := make([]preClause, len(it.Justifications))
		for k, cl := range it.Justifications {
			if len(cl) == 0 {
				// An empty clause inside Justifications is treated conservatively as unsupported.
				clauses[k] = preClause{baseStatus: LogicUnsupported}
				continue
			}
			cs := LogicApplicable
			var deps []string
			for _, l := range cl {
				evals++
				if l.Kind == belief.Item {
					allItemRefs[id] = append(allItemRefs[id], l.Ref)
				}
				ls, dep := evalEpistemicLocator(w, g, l)
				if dep != "" {
					deps = append(deps, dep)
				} else if ls > cs {
					cs = ls
				}
			}
			clauses[k] = preClause{baseStatus: cs, itemDeps: deps}
		}
		pre[id] = clauses
		logic[id] = LogicUnknown
	}

	// Pass 1: Well-founded least fixed point for LogicApplicable (eliminates cyclic self-bootstrapping).
	for changed := true; changed; {
		changed = false
		for _, id := range g.order {
			if logic[id] != LogicUnknown {
				continue
			}
			for _, cl := range pre[id] {
				if cl.baseStatus != LogicApplicable {
					continue
				}
				allApp := true
				for _, dep := range cl.itemDeps {
					if logic[dep] != LogicApplicable {
						allApp = false
						break
					}
				}
				if allApp {
					logic[id] = LogicApplicable
					changed = true
					break
				}
			}
		}
	}

	// Pass 2: Definite staleness when EVERY clause is definitely Stale.
	for changed := true; changed; {
		changed = false
		for _, id := range g.order {
			if logic[id] != LogicUnknown {
				continue
			}
			allStale := true
			for _, cl := range pre[id] {
				clauseStale := cl.baseStatus == LogicStale
				if !clauseStale {
					for _, dep := range cl.itemDeps {
						if logic[dep] == LogicStale {
							clauseStale = true
							break
						}
					}
				}
				if !clauseStale {
					allStale = false
					break
				}
			}
			if allStale {
				logic[id] = LogicStale
				changed = true
			}
		}
	}

	// Pass 3: Symmetric equal-grounding contradiction detection across ClaimKey polarity.
	posByClaim := map[string][]string{}
	negByClaim := map[string][]string{}
	for _, id := range g.order {
		it := g.items[id]
		if logic[id] == LogicApplicable && it.ClaimKey != "" {
			if it.Polarity > 0 {
				posByClaim[it.ClaimKey] = append(posByClaim[it.ClaimKey], id)
			} else if it.Polarity < 0 {
				negByClaim[it.ClaimKey] = append(negByClaim[it.ClaimKey], id)
			}
		}
	}
	for ck, posIDs := range posByClaim {
		if negIDs := negByClaim[ck]; len(negIDs) > 0 {
			for _, id := range posIDs {
				logic[id] = LogicConflicted
			}
			for _, id := range negIDs {
				logic[id] = LogicConflicted
			}
		}
	}

	// Pass 4: STRICT CONJUNCTIVE PRIVACY PROPAGATION (ADR-0018/0023, §6).
	// If ANY provenance session of an item OR ANY transitively referenced dependency item is
	// privacy-fenced, this item MUST be PrivacyWithheld regardless of remaining logical clauses!
	priv := make(map[string]PrivacyStatus, len(g.order))
	for _, id := range g.order {
		priv[id] = PrivacyClear
		for _, sid := range g.items[id].ProvenanceSessions {
			if w.SessionPrivacyFenced(sid) {
				priv[id] = PrivacyWithheld
				break
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, id := range g.order {
			if priv[id] == PrivacyWithheld {
				continue
			}
			for _, dep := range allItemRefs[id] {
				if priv[dep] == PrivacyWithheld {
					priv[id] = PrivacyWithheld
					changed = true
					break
				}
			}
		}
	}

	for _, id := range g.order {
		out[id] = EpistemicVerdict{
			Logical: logic[id],
			Privacy: priv[id],
			Usable:  logic[id] == LogicApplicable && priv[id] == PrivacyClear,
		}
	}
	return out, evals
}

// EvalNaiveDNFWithoutPrivacy represents Carbon's Phase 3 oversight (used in EXP-010 Part 2 as a
// negative control demonstrating why logical DNF alone violates privacy propagation when S1 is purged!).
func EvalNaiveDNFWithoutPrivacy(g *EpistemicGraph, w EpistemicWorld) map[string]EpistemicVerdict {
	v, _ := EvalBoundedDNFWithPrivacy(g, w)
	for id, res := range v {
		// Deliberate flaw under test: ignores PrivacyWithheld if Logical == LogicApplicable!
		res.Privacy = PrivacyClear
		res.Usable = res.Logical == LogicApplicable
		v[id] = res
	}
	return v
}

// EvalSimpleSourceCounter represents a simpler non-graph alternative (§6 comparison):
// counts how many clauses have all direct non-Item locators holding, ignoring transitive Item
// dependencies and shared diamond premises.
func EvalSimpleSourceCounter(g *EpistemicGraph, w EpistemicWorld) map[string]EpistemicVerdict {
	out := make(map[string]EpistemicVerdict, len(g.order))
	for _, id := range g.order {
		it := g.items[id]
		priv := PrivacyClear
		for _, sid := range it.ProvenanceSessions {
			if w.SessionPrivacyFenced(sid) {
				priv = PrivacyWithheld
				break
			}
		}
		if len(it.Justifications) == 0 {
			out[id] = EpistemicVerdict{Logical: LogicUnsupported, Privacy: priv, Usable: false}
			continue
		}
		validClauses := 0
		anyUnknown := false
		for _, cl := range it.Justifications {
			clOK := len(cl) > 0
			for _, l := range cl {
				if l.Kind == belief.Item {
					// Simpler counter only checks direct pinned version, NOT transitive item staleness!
					if v, ok := w.Version(l.Ref); !ok || v != l.Pin || w.Revoked(l.Key()) {
						clOK = false
					}
					continue
				}
				ls, _ := evalEpistemicLocator(w, g, l)
				if ls == LogicUnknown {
					anyUnknown = true
					clOK = false
				} else if ls != LogicApplicable {
					clOK = false
				}
			}
			if clOK {
				validClauses++
			}
		}
		ls := LogicStale
		if validClauses > 0 {
			ls = LogicApplicable
		} else if anyUnknown {
			ls = LogicUnknown
		}
		out[id] = EpistemicVerdict{Logical: ls, Privacy: priv, Usable: ls == LogicApplicable && priv == PrivacyClear}
	}
	return out
}
