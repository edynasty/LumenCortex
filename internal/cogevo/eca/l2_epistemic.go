package eca

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
)

// Support bounds preventing DNF combinatorial explosion when combining derived clauses (DF-2).
const (
	MaxDNFClauses     = 8
	MaxDNFClauseWidth = 6
)

var (
	ErrDuplicateEpistemicID = errors.New("duplicate epistemic item id")
	ErrSupportBoundExceeded = errors.New("epistemic justification bound exceeded")
	ErrSnapshotInconsistent = errors.New("epistemic evidence snapshot inconsistent or unavailable")
	ErrSnapshotStale        = errors.New("epistemic snapshot revision advanced before exposure")
)

// LogicalStatus is the epistemic validity of a derived item's supporting evidence chain.
// Strictly orthogonal to PrivacyStatus (Owner frozen principle #7).
type LogicalStatus uint8

const (
	LogicApplicable  LogicalStatus = iota // At least one grounded clause holds with zero conflict in DF-2 LFP
	LogicUnknown                          // Missing/unobserved evidence, unhashable file, ungrounded cycle, conflicted/unknown premise, or inconsistent snapshot
	LogicStale                            // Non-truncated, non-withdrawn item where every clause has a definitely stale/changed/withdrawn premise
	LogicUnsupported                      // Item carries zero justification clauses (CE-09: NEVER Applicable)
	LogicConflicted                       // Grounded opposite-polarity party in committed C* or entangled undecided U* (DF-2)
	LogicWithdrawn                        // Explicitly logically withdrawn/superseded (distinct from privacy revocation; Owner §6)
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
	case LogicWithdrawn:
		return "withdrawn"
	default:
		return fmt.Sprintf("logic(%d)", s)
	}
}

// PrivacyStatus governs disclosure/use eligibility under ADR-0018 & ADR-0023.
// HARD INVARIANT (INV-3 / Owner principle #7): logical corroboration by another source S2 NEVER
// overrides a privacy fence/purge obligation on any source S1 reachable via ProvenanceSessions,
// Obs locators (OPUS-ECA-05), session-level derived edges (DF-2), or transitive Item dependencies.
type PrivacyStatus uint8

const (
	PrivacyClear    PrivacyStatus = iota // Zero reachable provenance sources are fenced/withdrawn/purged
	PrivacyWithheld                      // At least one reachable source is fenced/purged -> MUST withhold
)

func (p PrivacyStatus) String() string {
	if p == PrivacyWithheld {
		return "withheld_by_privacy"
	}
	return "clear"
}

// SnapshotRevision pins an evaluation to one consistent authoritative version (Owner §6 / Astra P4-06).
// Aligns directly with Core's existing session.Store SQLite WAL read transaction (`readCognition`)
// and monotonic `source_fences.epoch` without creating a second state store.
type SnapshotRevision struct {
	StoreEpoch           uint64    `json:"storeEpoch"`
	FenceEpoch           uint64    `json:"fenceEpoch"`
	WorkspaceFingerprint string    `json:"workspaceFingerprint,omitempty"`
	CapturedAt           time.Time `json:"capturedAt,omitempty"`
}

// SnapshotKeys names all authoritative keys required to capture a consistent EvidenceSnapshot.
type SnapshotKeys struct {
	Files    []string
	Checks   []string
	Obs      []string
	Revoked  []string
	Items    []string
	Sessions []string
}

// EvidenceSnapshot is an immutable point-in-time read view captured at one SnapshotRevision.
// Evaluating an EpistemicGraph strictly against an EvidenceSnapshot makes cross-version torn reads
// (Astra P4-06 TestCoherentPrivacySnapshot & snapshot_consistency) structurally impossible.
type EvidenceSnapshot struct {
	Revision           SnapshotRevision
	Consistent         bool
	Files              map[string]belief.FileState
	Checks             map[string]belief.CheckState
	Revoked            map[string]bool
	ObsExists          map[string]bool
	Versions           map[string]string
	WithdrawnItems     map[string]bool
	FencedSessions     map[string]bool
	SessionDerivedFrom map[string][]string // session-level derived provenance lower bound (DF-2)
}

// SnapshotWorld is the authoritative production-aligned L2 evaluation interface (Owner §6 / P4-06):
//   1. AcquireSnapshot captures all needed keys under one consistent Store/workspace revision.
//   2. ValidateExposure re-verifies at the exposure/commit boundary that FenceEpoch and relevant
//      source states did not advance before any Usable verdict is exposed to the model or persisted.
type SnapshotWorld interface {
	AcquireSnapshot(ctx context.Context, keys SnapshotKeys) (*EvidenceSnapshot, error)
	ValidateExposure(ctx context.Context, rev SnapshotRevision, effectiveSources []string) error
}

// EpistemicVerdict separates logical support from privacy obligation and snapshot integrity.
type EpistemicVerdict struct {
	Logical            LogicalStatus
	Privacy            PrivacyStatus
	Usable             bool // true IFF Logical == LogicApplicable && Privacy == PrivacyClear && SnapshotConsistent
	SnapshotConsistent bool
	SnapshotVerified   bool // true when evaluated against an authoritative EvidenceSnapshot + Revision
	Revision           SnapshotRevision
	Truncated          bool     // true if item had > MaxDNFClauses or clauses > MaxDNFClauseWidth
	EffectiveSources   []string // full transitive session provenance closure used for privacy & exposure check
	Rounds             int      // DF-2 fixed-point rounds executed
}

// EpistemicWorld is the static/offline world interface retained for offline algorithm tests.
// WARNING (Astra P4-06): bare unversioned EpistemicWorld implementations do NOT provide cross-key
// MVCC snapshot guarantees and MUST NEVER be wired directly to production authorization. Use
// SnapshotWorld + EvalWithExposureGate for authoritative evaluation.
type EpistemicWorld interface {
	belief.World
	ObsExists(ref string) bool
	SessionPrivacyFenced(sessionID string) bool
}

// DerivedSessionWorld is an optional extension supplying session-level derived edges as privacy
// lower bound (DF-2: if session S2 read S1, fencing S1 withholds items written by S2).
type DerivedSessionWorld interface {
	SessionDerivedFrom(sessionID string) []string
}

// WithdrawalWorld is an optional extension supplying explicit logical withdrawal status (Owner §6).
type WithdrawalWorld interface {
	ItemWithdrawn(itemID string) bool
}

// EpistemicItem is a bounded DNF node with explicit provenance lineage, optional logical withdrawal,
// and optional claim polarity for symmetric conflict detection (DF-2).
type EpistemicItem struct {
	ID      string
	Version string
	// ClaimKey + Polarity (+1 affirms ClaimKey, -1 denies ClaimKey; 0 disables conflict check).
	ClaimKey string
	Polarity int8
	// Withdrawn marks explicit logical retraction/supersession (orthogonal to PrivacyWithheld).
	Withdrawn bool
	// ProvenanceSessions lists source sessions declared by the writer.
	// Privacy propagation also unions all Obs locator sessions (OPUS-ECA-05), session-level
	// derived edges (DF-2), and transitive Item dependencies across ALL clauses.
	ProvenanceSessions []string
	// Justifications is a bounded DNF: OR over clauses, AND within each clause.
	Justifications [][]belief.Locator
}

// EpistemicGraph holds epistemic items and records whether any individual item exceeded bounds.
type EpistemicGraph struct {
	items     map[string]*EpistemicItem
	order     []string
	truncated map[string]bool
	oversized bool
}

// NewEpistemicGraph builds an EpistemicGraph.
// Per OPUS-ECA-19 & DF-2:
//   - Duplicate IDs return (nil, ErrDuplicateEpistemicID).
//   - An item exceeding MaxDNFClauses (8) or MaxDNFClauseWidth (6) NEVER invalidates the whole
//     graph: it is recorded as truncated (evaluated monotonically on its first 8 bounded clauses;
//     privacy spans ALL clauses). When enforceBounds is true, the non-nil graph is returned
//     alongside ErrSupportBoundExceeded so callers enforcing strict bounds observe the error while
//     graph-level callers can still evaluate unrelated items safely.
func NewEpistemicGraph(items []EpistemicItem, enforceBounds bool) (*EpistemicGraph, error) {
	g := &EpistemicGraph{
		items:     make(map[string]*EpistemicItem, len(items)),
		order:     make([]string, 0, len(items)),
		truncated: make(map[string]bool),
	}
	var boundErr error
	for i := range items {
		it := items[i]
		if _, dup := g.items[it.ID]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateEpistemicID, it.ID)
		}
		if len(it.Justifications) > MaxDNFClauses {
			g.truncated[it.ID] = true
			g.oversized = true
			if enforceBounds && boundErr == nil {
				boundErr = fmt.Errorf("%w: item %s has %d clauses > %d", ErrSupportBoundExceeded, it.ID, len(it.Justifications), MaxDNFClauses)
			}
		}
		for cIdx, cl := range it.Justifications {
			if len(cl) > MaxDNFClauseWidth {
				g.truncated[it.ID] = true
				g.oversized = true
				if enforceBounds && boundErr == nil {
					boundErr = fmt.Errorf("%w: item %s clause %d has %d locators > %d", ErrSupportBoundExceeded, it.ID, cIdx, len(cl), MaxDNFClauseWidth)
				}
			}
		}
		cp := it
		g.items[it.ID] = &cp
		g.order = append(g.order, it.ID)
	}
	return g, boundErr
}

// CollectKeys gathers all referenced authoritative keys in deterministic sorted order for
// single-snapshot acquisition (SnapshotWorld.AcquireSnapshot).
func (g *EpistemicGraph) CollectKeys() SnapshotKeys {
	files := map[string]bool{}
	checks := map[string]bool{}
	obs := map[string]bool{}
	revoked := map[string]bool{}
	items := map[string]bool{}
	sessions := map[string]bool{}

	for _, id := range g.order {
		it := g.items[id]
		items[id] = true
		for _, sid := range it.ProvenanceSessions {
			if sid != "" {
				sessions[sid] = true
			}
		}
		for _, cl := range it.Justifications {
			for _, l := range cl {
				revoked[l.Key()] = true
				switch l.Kind {
				case belief.File:
					files[l.Ref] = true
				case belief.Check:
					checks[l.Ref] = true
				case belief.Obs:
					obs[l.Ref] = true
					if sid := obsSessionID(l.Ref); sid != "" {
						sessions[sid] = true
					}
				case belief.Item:
					items[l.Ref] = true
				}
			}
		}
	}
	sortedKeys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	return SnapshotKeys{
		Files:    sortedKeys(files),
		Checks:   sortedKeys(checks),
		Obs:      sortedKeys(obs),
		Revoked:  sortedKeys(revoked),
		Items:    sortedKeys(items),
		Sessions: sortedKeys(sessions),
	}
}

// obsSessionID extracts the source session ID prefix from an Obs locator ref ("sid:seq" or "sid#seq").
// Closes OPUS-ECA-05 so every Obs locator participates in conjunctive privacy propagation even if
// the writer omitted that session from ProvenanceSessions.
func obsSessionID(ref string) string {
	if i := strings.IndexAny(ref, ":#"); i > 0 {
		return ref[:i]
	}
	return ""
}

// EvalWithExposureGate executes the full P0 authoritative L2 protocol (Owner §6 / Astra P4-06):
//  1. Acquires one consistent EvidenceSnapshot at SnapshotRevision R.
//  2. Evaluates bounded DNF + DF-2 unique least fixed point + conjunctive privacy on that snapshot.
//  3. Re-validates at the exposure boundary that revision R and effective sources have not changed
//     before returning any Usable=true verdict. If snapshot capture or exposure validation fails,
//     all verdicts fail closed (Usable=false, SnapshotConsistent=false).
func EvalWithExposureGate(ctx context.Context, g *EpistemicGraph, sw SnapshotWorld) (map[string]EpistemicVerdict, SnapshotRevision, error) {
	if g == nil || len(g.order) == 0 {
		return map[string]EpistemicVerdict{}, SnapshotRevision{}, nil
	}
	if sw == nil {
		return failClosedVerdicts(g, SnapshotRevision{}), SnapshotRevision{}, ErrSnapshotInconsistent
	}
	keys := g.CollectKeys()
	snap, err := sw.AcquireSnapshot(ctx, keys)
	if err != nil || snap == nil || !snap.Consistent {
		if err == nil {
			err = ErrSnapshotInconsistent
		}
		return failClosedVerdicts(g, SnapshotRevision{}), SnapshotRevision{}, err
	}
	out, _ := EvalSnapshot(g, snap)

	// Exposure/commit permission check boundary: verify every Usable item's effective provenance
	// closure is still valid at the authoritative revision before exposing any verdict.
	var exposedSources []string
	seen := map[string]bool{}
	anyUsable := false
	for _, id := range g.order {
		v := out[id]
		if !v.Usable {
			continue
		}
		anyUsable = true
		for _, sid := range v.EffectiveSources {
			if !seen[sid] {
				seen[sid] = true
				exposedSources = append(exposedSources, sid)
			}
		}
	}
	if anyUsable {
		slices.Sort(exposedSources)
		if err := sw.ValidateExposure(ctx, snap.Revision, exposedSources); err != nil {
			for id, v := range out {
				if v.Usable {
					v.Logical = LogicUnknown
					v.Privacy = PrivacyWithheld
					v.Usable = false
					v.SnapshotConsistent = false
					out[id] = v
				}
			}
			return out, snap.Revision, fmt.Errorf("%w: %v", ErrSnapshotStale, err)
		}
	}
	return out, snap.Revision, nil
}

func failClosedVerdicts(g *EpistemicGraph, rev SnapshotRevision) map[string]EpistemicVerdict {
	out := make(map[string]EpistemicVerdict, len(g.order))
	for _, id := range g.order {
		out[id] = EpistemicVerdict{
			Logical:            LogicUnknown,
			Privacy:            PrivacyWithheld,
			Usable:             false,
			SnapshotConsistent: false,
			SnapshotVerified:   false,
			Revision:           rev,
			Truncated:          g.truncated[id],
		}
	}
	return out
}

// EvalBoundedDNFWithPrivacy evaluates g over w.
// If w implements SnapshotWorld, it runs the full authoritative snapshot + exposure gate.
// Otherwise it captures one pass from static EpistemicWorld w and evaluates deterministically with
// SnapshotVerified=false (marking that the unversioned caller did not supply an MVCC snapshot).
func EvalBoundedDNFWithPrivacy(g *EpistemicGraph, w EpistemicWorld) (out map[string]EpistemicVerdict, evals int) {
	if g == nil || len(g.order) == 0 {
		return map[string]EpistemicVerdict{}, 0
	}
	if sw, ok := w.(SnapshotWorld); ok {
		res, _, _ := EvalWithExposureGate(context.Background(), g, sw)
		return res, len(g.order)
	}
	snap := captureFromStaticWorld(g, w)
	out, evals = evalSnapshotCore(g, snap, false)
	return out, evals
}

// EvalSnapshot evaluates g strictly over an immutable EvidenceSnapshot (SnapshotVerified=true).
func EvalSnapshot(g *EpistemicGraph, snap *EvidenceSnapshot) (out map[string]EpistemicVerdict, evals int) {
	if g == nil || len(g.order) == 0 {
		return map[string]EpistemicVerdict{}, 0
	}
	if snap == nil || !snap.Consistent {
		var rev SnapshotRevision
		if snap != nil {
			rev = snap.Revision
		}
		return failClosedVerdicts(g, rev), 0
	}
	return evalSnapshotCore(g, snap, true)
}

func captureFromStaticWorld(g *EpistemicGraph, w EpistemicWorld) *EvidenceSnapshot {
	keys := g.CollectKeys()
	snap := &EvidenceSnapshot{
		Consistent:         true,
		Files:              make(map[string]belief.FileState, len(keys.Files)),
		Checks:             make(map[string]belief.CheckState, len(keys.Checks)),
		Revoked:            make(map[string]bool, len(keys.Revoked)),
		ObsExists:          make(map[string]bool, len(keys.Obs)),
		Versions:           make(map[string]string, len(keys.Items)),
		WithdrawnItems:     make(map[string]bool, len(keys.Items)),
		FencedSessions:     make(map[string]bool, len(keys.Sessions)),
		SessionDerivedFrom: map[string][]string{},
	}
	for _, f := range keys.Files {
		snap.Files[f] = w.File(f)
	}
	for _, c := range keys.Checks {
		snap.Checks[c] = w.Check(c)
	}
	for _, o := range keys.Obs {
		snap.ObsExists[o] = w.ObsExists(o)
	}
	for _, rk := range keys.Revoked {
		if w.Revoked(rk) {
			snap.Revoked[rk] = true
		}
	}
	ww, hasWW := w.(WithdrawalWorld)
	for _, id := range keys.Items {
		if v, ok := w.Version(id); ok {
			snap.Versions[id] = v
		}
		if hasWW && ww.ItemWithdrawn(id) {
			snap.WithdrawnItems[id] = true
		}
	}
	dw, hasDW := w.(DerivedSessionWorld)
	// Expand transitive session-level derived edges (DF-2) before querying fences once per session.
	queue := slices.Clone(keys.Sessions)
	seenSess := make(map[string]bool, len(queue))
	for _, s := range queue {
		seenSess[s] = true
	}
	for head := 0; head < len(queue); head++ {
		sid := queue[head]
		if hasDW {
			parents := dw.SessionDerivedFrom(sid)
			if len(parents) > 0 {
				snap.SessionDerivedFrom[sid] = slices.Clone(parents)
				for _, p := range parents {
					if p != "" && !seenSess[p] {
						seenSess[p] = true
						queue = append(queue, p)
					}
				}
			}
		}
	}
	for _, sid := range queue {
		if w.SessionPrivacyFenced(sid) {
			snap.FencedSessions[sid] = true
		}
	}
	return snap
}

func evalSnapshotLocator(snap *EvidenceSnapshot, g *EpistemicGraph, l belief.Locator) (LogicalStatus, string) {
	switch l.Kind {
	case belief.File:
		if snap.Revoked[l.Key()] {
			return LogicStale, ""
		}
		f := snap.Files[l.Ref]
		if !f.Exists {
			return LogicStale, ""
		}
		if !f.Hashable {
			return LogicUnknown, ""
		}
		if f.Blob != l.Pin {
			return LogicStale, ""
		}
		return LogicApplicable, ""
	case belief.Check:
		if snap.Revoked[l.Key()] {
			return LogicStale, ""
		}
		c := snap.Checks[l.Ref]
		if !c.Known {
			return LogicUnknown, ""
		}
		if !c.Passed {
			return LogicStale, ""
		}
		if l.Pin != "" && c.Fingerprint != l.Pin {
			return LogicStale, ""
		}
		return LogicApplicable, ""
	case belief.Obs:
		if !snap.ObsExists[l.Ref] {
			return LogicUnknown, ""
		}
		if snap.Revoked[l.Key()] {
			return LogicStale, ""
		}
		return LogicApplicable, ""
	case belief.Item:
		if snap.Revoked[l.Key()] {
			return LogicStale, ""
		}
		v, ok := snap.Versions[l.Ref]
		if !ok || v != l.Pin {
			return LogicStale, ""
		}
		target := g.items[l.Ref]
		if target == nil || target.Withdrawn || snap.WithdrawnItems[l.Ref] {
			return LogicStale, ""
		}
		return LogicApplicable, l.Ref
	}
	return LogicUnknown, ""
}

// evalSnapshotCore runs:
//   1. Linear reverse-edge worklist compilation over bounded clauses (first MaxDNFClauses of width
//      <= MaxDNFClauseWidth per item; monotonic for oversized items per DF-2 / OPUS-ECA-19/25).
//   2. DF-2 Knaster-Tarski unique least-fixed-point conflict resolution on (C_t, R_t):
//      - Strictly monotone, strictly order-independent, terminates in <= |K0|+1 rounds,
//      - O((K+1)*(n+L)) worst case, Round-1 linear O(n+L) on OPUS-ECA-38 redundant chains,
//      - Proven sound w.r.t. the All-Order Reference Oracle C (0 false-Applicable verdicts).
//   3. Pass 2 reverse-edge Stale vs Unknown classification (never marks truncated items Stale).
//   4. Orthogonal strict conjunctive privacy closure across ProvenanceSessions, ALL clauses' Obs
//      locator sessions (OPUS-ECA-05), session-level derived edges (DF-2), and transitive Item refs.
func evalSnapshotCore(g *EpistemicGraph, snap *EvidenceSnapshot, snapshotVerified bool) (out map[string]EpistemicVerdict, evals int) {
	n := len(g.order)
	out = make(map[string]EpistemicVerdict, n)
	idToIdx := make(map[string]int, n)
	for i, id := range g.order {
		idToIdx[id] = i
	}

	type compiledClause struct {
		owner      int
		baseStatus LogicalStatus // Applicable, Unknown, Stale, or Unsupported
		itemDeps   []int         // unique valid item indices referenced by this clause
	}

	withdrawn := make([]bool, n)
	truncated := make([]bool, n)
	hasAnyJust := make([]bool, n)
	var allClauses []compiledClause
	itemClauses := make([][]int, n)     // item idx -> kept clause indices
	revItemClauses := make([][]int, n)  // dep item idx -> kept clause indices depending on it
	allItemRefs := make([][]int, n)     // item idx -> ALL referenced item indices across ALL clauses (for privacy)
	revPrivacyRefs := make([][]int, n)  // dep item idx -> dependent item indices (for privacy propagation)

	for i, id := range g.order {
		it := g.items[id]
		withdrawn[i] = it.Withdrawn || snap.WithdrawnItems[id]
		truncated[i] = g.truncated[id]
		hasAnyJust[i] = len(it.Justifications) > 0

		// Privacy dependency graph spans ALL clauses (including oversized clauses > MaxDNFClauses).
		seenRef := map[int]bool{}
		for _, cl := range it.Justifications {
			for _, l := range cl {
				if l.Kind == belief.Item {
					if depIdx, ok := idToIdx[l.Ref]; ok && !seenRef[depIdx] {
						seenRef[depIdx] = true
						allItemRefs[i] = append(allItemRefs[i], depIdx)
						revPrivacyRefs[depIdx] = append(revPrivacyRefs[depIdx], i)
					}
				}
			}
		}

		if withdrawn[i] || !hasAnyJust[i] {
			continue
		}

		// Monotonic bounded logic clauses (DF-2 / OPUS-ECA-19/25): inspect up to MaxDNFClauses.
		clauseLimit := min(len(it.Justifications), MaxDNFClauses)
		for cIdx := 0; cIdx < clauseLimit; cIdx++ {
			cl := it.Justifications[cIdx]
			if len(cl) == 0 {
				ccIdx := len(allClauses)
				allClauses = append(allClauses, compiledClause{owner: i, baseStatus: LogicUnsupported})
				itemClauses[i] = append(itemClauses[i], ccIdx)
				continue
			}
			if len(cl) > MaxDNFClauseWidth {
				// Clause exceeds width bound; cannot ground, and item is marked truncated so it
				// conservatively avoids Stale.
				continue
			}
			base := LogicApplicable
			seenDep := map[int]bool{}
			var deps []int
			for _, l := range cl {
				evals++
				ls, depID := evalSnapshotLocator(snap, g, l)
				if depID != "" {
					depIdx := idToIdx[depID]
					if !seenDep[depIdx] {
						seenDep[depIdx] = true
						deps = append(deps, depIdx)
					}
				} else if ls > base {
					base = ls
				}
			}
			ccIdx := len(allClauses)
			allClauses = append(allClauses, compiledClause{owner: i, baseStatus: base, itemDeps: deps})
			itemClauses[i] = append(itemClauses[i], ccIdx)
			if base == LogicApplicable {
				for _, d := range deps {
					revItemClauses[d] = append(revItemClauses[d], ccIdx)
				}
			}
		}
	}

	// Linear O(n+L) well-founded grounding operator given blocked item set.
	ground := func(blocked []bool) []bool {
		grounded := make([]bool, n)
		rem := make([]int, len(allClauses))
		queue := make([]int, 0, n)
		for ci, cc := range allClauses {
			evals++
			if cc.baseStatus != LogicApplicable || withdrawn[cc.owner] || (blocked != nil && blocked[cc.owner]) {
				rem[ci] = -1
				continue
			}
			rem[ci] = len(cc.itemDeps)
			if rem[ci] == 0 && !grounded[cc.owner] {
				grounded[cc.owner] = true
				queue = append(queue, cc.owner)
			}
		}
		for head := 0; head < len(queue); head++ {
			u := queue[head]
			for _, ci := range revItemClauses[u] {
				evals++
				if rem[ci] <= 0 {
					continue
				}
				rem[ci]--
				if rem[ci] == 0 {
					owner := allClauses[ci].owner
					if !grounded[owner] && !withdrawn[owner] && (blocked == nil || !blocked[owner]) {
						grounded[owner] = true
						queue = append(queue, owner)
					}
				}
			}
		}
		return grounded
	}

	// Group polarity items by ClaimKey.
	type keyParties struct {
		pos []int
		neg []int
	}
	byKey := map[string]*keyParties{}
	for i, id := range g.order {
		it := g.items[id]
		if it.ClaimKey == "" || it.Polarity == 0 || withdrawn[i] {
			continue
		}
		kp := byKey[it.ClaimKey]
		if kp == nil {
			kp = &keyParties{}
			byKey[it.ClaimKey] = kp
		}
		if it.Polarity > 0 {
			kp.pos = append(kp.pos, i)
		} else {
			kp.neg = append(kp.neg, i)
		}
	}

	// Initial grounding G0 = Ground(∅) to determine initial contested keys K0.
	g0 := ground(nil)
	undecided := map[string]bool{}
	for k, kp := range byKey {
		hasPos, hasNeg := false, false
		for _, idx := range kp.pos {
			if g0[idx] {
				hasPos = true
				break
			}
		}
		for _, idx := range kp.neg {
			if g0[idx] {
				hasNeg = true
				break
			}
		}
		if hasPos && hasNeg {
			undecided[k] = true
		}
	}

	// DF-2 Knaster-Tarski unique least-fixed-point conflict resolution on (C_t, R_t).
	committed := map[string]bool{}
	released := map[string]bool{}
	rounds := 0

	hasClauseIn := func(itemIdx int, valid []bool) bool {
		for _, ci := range itemClauses[itemIdx] {
			evals++
			cc := allClauses[ci]
			if cc.baseStatus != LogicApplicable {
				continue
			}
			ok := true
			for _, d := range cc.itemDeps {
				evals++
				if !valid[d] {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}

	if len(undecided) > 0 {
		for {
			rounds++
			// (i) Pessimistic lower bound: Ground(Parties(C ∪ U)).
			blockCU := make([]bool, n)
			for k := range committed {
				for _, idx := range byKey[k].pos {
					blockCU[idx] = true
				}
				for _, idx := range byKey[k].neg {
					blockCU[idx] = true
				}
			}
			for k := range undecided {
				for _, idx := range byKey[k].pos {
					blockCU[idx] = true
				}
				for _, idx := range byKey[k].neg {
					blockCU[idx] = true
				}
			}
			mustGround := ground(blockCU)

			var deltaC []string
			for k := range undecided {
				kp := byKey[k]
				posIndep, negIndep := false, false
				for _, idx := range kp.pos {
					if hasClauseIn(idx, mustGround) {
						posIndep = true
						break
					}
				}
				if !posIndep {
					continue
				}
				for _, idx := range kp.neg {
					if hasClauseIn(idx, mustGround) {
						negIndep = true
						break
					}
				}
				if posIndep && negIndep {
					deltaC = append(deltaC, k)
				}
			}

			// (ii) Optimistic upper bound: Ground(Parties(C)).
			var blockC []bool
			if len(committed) > 0 {
				blockC = make([]bool, n)
				for k := range committed {
					for _, idx := range byKey[k].pos {
						blockC[idx] = true
					}
					for _, idx := range byKey[k].neg {
						blockC[idx] = true
					}
				}
			}
			mayGround := ground(blockC)

			var deltaR []string
			for k := range undecided {
				kp := byKey[k]
				posMay, negMay := false, false
				for _, idx := range kp.pos {
					if mayGround[idx] {
						posMay = true
						break
					}
				}
				for _, idx := range kp.neg {
					if mayGround[idx] {
						negMay = true
						break
					}
				}
				if !posMay || !negMay {
					deltaR = append(deltaR, k)
				}
			}

			if len(deltaC) == 0 && len(deltaR) == 0 {
				break
			}
			for _, k := range deltaC {
				committed[k] = true
				delete(undecided, k)
			}
			for _, k := range deltaR {
				released[k] = true
				delete(undecided, k)
			}
			if len(undecided) == 0 {
				break
			}
		}
	}

	// Final grounded boundaries at fixed point (C*, R*, U*).
	var finalBlockC []bool
	if len(committed) > 0 {
		finalBlockC = make([]bool, n)
		for k := range committed {
			for _, idx := range byKey[k].pos {
				finalBlockC[idx] = true
			}
			for _, idx := range byKey[k].neg {
				finalBlockC[idx] = true
			}
		}
	}
	mayFinal := ground(finalBlockC)

	var finalBlockCU []bool
	if len(committed) > 0 || len(undecided) > 0 {
		finalBlockCU = make([]bool, n)
		for k := range committed {
			for _, idx := range byKey[k].pos {
				finalBlockCU[idx] = true
			}
			for _, idx := range byKey[k].neg {
				finalBlockCU[idx] = true
			}
		}
		for k := range undecided {
			for _, idx := range byKey[k].pos {
				finalBlockCU[idx] = true
			}
			for _, idx := range byKey[k].neg {
				finalBlockCU[idx] = true
			}
		}
	}
	mustFinal := ground(finalBlockCU)

	logic := make([]LogicalStatus, n)
	for i, id := range g.order {
		it := g.items[id]
		switch {
		case withdrawn[i]:
			logic[i] = LogicWithdrawn
		case !hasAnyJust[i]:
			logic[i] = LogicUnsupported
		case it.ClaimKey != "" && it.Polarity != 0 && (committed[it.ClaimKey] || undecided[it.ClaimKey]) && hasClauseIn(i, mayFinal):
			logic[i] = LogicConflicted
		case mustFinal[i]:
			logic[i] = LogicApplicable
		default:
			logic[i] = LogicUnknown
		}
	}

	// Pass 2 (Definite Stale propagation): non-truncated items currently LogicUnknown become
	// LogicStale iff EVERY kept clause has at least one definitely Stale/Withdrawn premise.
	// Conflicted or Unknown premises keep dependents LogicUnknown (not Stale).
	for changed := true; changed; {
		changed = false
		for i := range n {
			if logic[i] != LogicUnknown || truncated[i] {
				continue
			}
			cList := itemClauses[i]
			if len(cList) == 0 {
				continue
			}
			allStale := true
			for _, ci := range cList {
				evals++
				cc := allClauses[ci]
				clauseStale := cc.baseStatus == LogicStale
				if !clauseStale {
					for _, d := range cc.itemDeps {
						if logic[d] == LogicStale || logic[d] == LogicWithdrawn {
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
				logic[i] = LogicStale
				changed = true
			}
		}
	}

	// Pass 4 (Orthogonal Strict Conjunctive Privacy Closure — INV-3 / OPUS-ECA-05 / DF-2):
	// Computes full transitive session provenance (direct ProvenanceSessions + ALL Obs locator
	// sessions + session-level derived edges + transitive Item references) and propagates
	// PrivacyWithheld conjunctively regardless of logical DNF corroboration.
	effectiveFenced := computeTransitiveFencedSessions(snap.FencedSessions, snap.SessionDerivedFrom)
	priv := make([]PrivacyStatus, n)
	itemSources := make([]map[string]bool, n)
	privQueue := make([]int, 0, n)

	for i, id := range g.order {
		it := g.items[id]
		srcs := map[string]bool{}
		for _, sid := range it.ProvenanceSessions {
			if sid != "" {
				srcs[sid] = true
			}
		}
		for _, cl := range it.Justifications {
			for _, l := range cl {
				if l.Kind == belief.Obs {
					if sid := obsSessionID(l.Ref); sid != "" {
						srcs[sid] = true
					}
				}
			}
		}
		itemSources[i] = srcs
		for sid := range srcs {
			if effectiveFenced[sid] {
				priv[i] = PrivacyWithheld
				privQueue = append(privQueue, i)
				break
			}
		}
	}
	// Propagate PrivacyWithheld forward along ALL Item dependencies (O(n+L)).
	for head := 0; head < len(privQueue); head++ {
		u := privQueue[head]
		for _, dep := range revPrivacyRefs[u] {
			evals++
			if priv[dep] != PrivacyWithheld {
				priv[dep] = PrivacyWithheld
				privQueue = append(privQueue, dep)
			}
		}
	}
	// Collect transitive session sources per item (for ValidateExposure boundary check).
	for i := range n {
		visited := map[int]bool{i: true}
		q := []int{i}
		allSrcs := map[string]bool{}
		for head := 0; head < len(q); head++ {
			cur := q[head]
			for sid := range itemSources[cur] {
				allSrcs[sid] = true
			}
			for _, ref := range allItemRefs[cur] {
				if !visited[ref] {
					visited[ref] = true
					q = append(q, ref)
				}
			}
		}
		// Include derived parent sessions so exposure validation checks the full session closure.
		sQueue := make([]string, 0, len(allSrcs))
		for sid := range allSrcs {
			sQueue = append(sQueue, sid)
		}
		for head := 0; head < len(sQueue); head++ {
			for _, p := range snap.SessionDerivedFrom[sQueue[head]] {
				if p != "" && !allSrcs[p] {
					allSrcs[p] = true
					sQueue = append(sQueue, p)
				}
			}
		}
		sortedSrcs := make([]string, 0, len(allSrcs))
		for sid := range allSrcs {
			sortedSrcs = append(sortedSrcs, sid)
		}
		slices.Sort(sortedSrcs)

		id := g.order[i]
		out[id] = EpistemicVerdict{
			Logical:            logic[i],
			Privacy:            priv[i],
			Usable:             logic[i] == LogicApplicable && priv[i] == PrivacyClear && snap.Consistent,
			SnapshotConsistent: snap.Consistent,
			SnapshotVerified:   snapshotVerified,
			Revision:           snap.Revision,
			Truncated:          truncated[i],
			EffectiveSources:   sortedSrcs,
			Rounds:             rounds,
		}
	}
	return out, evals
}

// computeTransitiveFencedSessions marks any session S2 derived from a fenced session S1 as
// effectively fenced (DF-2 session-level derived edge privacy lower bound).
func computeTransitiveFencedSessions(directFenced map[string]bool, derivedFrom map[string][]string) map[string]bool {
	eff := make(map[string]bool, len(directFenced))
	for s, f := range directFenced {
		if f {
			eff[s] = true
		}
	}
	if len(eff) == 0 || len(derivedFrom) == 0 {
		return eff
	}
	// Invert parent -> children derived edges for O(S+E) BFS propagation.
	children := map[string][]string{}
	for child, parents := range derivedFrom {
		for _, p := range parents {
			children[p] = append(children[p], child)
		}
	}
	q := make([]string, 0, len(eff))
	for s := range eff {
		q = append(q, s)
	}
	for head := 0; head < len(q); head++ {
		for _, ch := range children[q[head]] {
			if !eff[ch] {
				eff[ch] = true
				q = append(q, ch)
			}
		}
	}
	return eff
}

// EvalNaiveDNFWithoutPrivacy is an independent Phase 3 counterexample baseline (does NOT call
// EvalBoundedDNFWithPrivacy; fixes Astra P4-04) showing why pure logical DNF without orthogonal
// privacy propagation violates ADR-0018/0023 when one corroborating session is fenced.
func EvalNaiveDNFWithoutPrivacy(g *EpistemicGraph, w EpistemicWorld) map[string]EpistemicVerdict {
	out := make(map[string]EpistemicVerdict, len(g.order))
	if g == nil || len(g.order) == 0 {
		return out
	}
	snap := captureFromStaticWorld(g, w)
	// Evaluate pure logical DNF (first 8 clauses) while naively treating privacy as just another
	// per-clause check (so if clause 2 is unfenced, the item leaks as Usable=true!).
	n := len(g.order)
	logic := make(map[string]LogicalStatus, n)
	for _, id := range g.order {
		if len(g.items[id].Justifications) == 0 {
			logic[id] = LogicUnsupported
		} else {
			logic[id] = LogicUnknown
		}
	}
	for changed := true; changed; {
		changed = false
		for _, id := range g.order {
			if logic[id] != LogicUnknown {
				continue
			}
			it := g.items[id]
			for _, cl := range it.Justifications {
				if len(cl) == 0 {
					continue
				}
				ok := true
				for _, l := range cl {
					ls, dep := evalSnapshotLocator(snap, g, l)
					if dep != "" {
						if logic[dep] != LogicApplicable {
							ok = false
							break
						}
					} else if ls != LogicApplicable {
						ok = false
						break
					}
				}
				if ok {
					logic[id] = LogicApplicable
					changed = true
					break
				}
			}
		}
	}
	for _, id := range g.order {
		out[id] = EpistemicVerdict{
			Logical:            logic[id],
			Privacy:            PrivacyClear, // BUG intentionally reproduced: omits orthogonal conjunctive privacy!
			Usable:             logic[id] == LogicApplicable,
			SnapshotConsistent: true,
		}
	}
	return out
}

// EvalSimpleSourceCounter is the simpler non-graph baseline: counts direct live clauses per item
// without transitive dependency propagation (fails shared diamond & cycle well-foundedness).
func EvalSimpleSourceCounter(g *EpistemicGraph, w EpistemicWorld) map[string]EpistemicVerdict {
	out := make(map[string]EpistemicVerdict, len(g.order))
	if g == nil {
		return out
	}
	snap := captureFromStaticWorld(g, w)
	for _, id := range g.order {
		it := g.items[id]
		pStat := PrivacyClear
		for _, sid := range it.ProvenanceSessions {
			if snap.FencedSessions[sid] {
				pStat = PrivacyWithheld
				break
			}
		}
		if len(it.Justifications) == 0 {
			out[id] = EpistemicVerdict{Logical: LogicUnsupported, Privacy: pStat, Usable: false, SnapshotConsistent: true}
			continue
		}
		liveClauses := 0
		staleClauses := 0
		for _, cl := range it.Justifications {
			if len(cl) == 0 {
				continue
			}
			clOK := true
			clStale := false
			for _, l := range cl {
				ls, dep := evalSnapshotLocator(snap, g, l)
				if dep != "" {
					// Naive direct-only counter treats any existing Item ref with matching version as OK!
					continue
				}
				if ls != LogicApplicable {
					clOK = false
					if ls == LogicStale {
						clStale = true
					}
				}
			}
			if clOK {
				liveClauses++
			} else if clStale {
				staleClauses++
			}
		}
		lStat := LogicUnknown
		if liveClauses > 0 {
			lStat = LogicApplicable
		} else if staleClauses == len(it.Justifications) {
			lStat = LogicStale
		}
		out[id] = EpistemicVerdict{
			Logical:            lStat,
			Privacy:            pStat,
			Usable:             lStat == LogicApplicable && pStat == PrivacyClear,
			SnapshotConsistent: true,
		}
	}
	return out
}
