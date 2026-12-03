package eca

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
)

// Admission bounds preventing DNF combinatorial explosion when combining derived clauses (DF-2).
// Phase 6 (P5-L2-01 / P5-L2-02 / ORACLE-A): bounds are enforced strictly at graph admission
// (`enforceBounds=true` returns `(nil, ErrSupportBoundExceeded)`). Evaluation NEVER silently
// truncates clauses or clause width at runtime, eliminating anti-conservative opponent drops
// and clause-order verdict flips.
const (
	MaxDNFClauses     = 8
	MaxDNFClauseWidth = 6
	MaxGraphItems     = 16384
	MaxGraphLocators  = 131072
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
	LogicApplicable  LogicalStatus = iota // At least one grounded clause holds and item is undefeated in WFS (L*, U*)
	LogicUnknown                          // Missing/unobserved evidence, unhashable file, ungrounded cycle, conflicted/unknown premise, or inconsistent snapshot
	LogicStale                            // Every clause has at least one definitely stale/changed/withdrawn premise
	LogicUnsupported                      // Item carries zero justification clauses (CE-09: NEVER Applicable)
	LogicConflicted                       // Grounded and attacked by a non-fenced opposing party of >= EvidenceRank in U* = Phi(L*)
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
// Converse (Owner §6 / P5-L2-04): fenced items are treated as non-existent in effective conflict
// checks so fenced sources never leak into or destabilize clean claims.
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
//  1. AcquireSnapshot captures all needed keys under one consistent Store/workspace revision.
//  2. ValidateExposure re-verifies at the exposure/commit boundary that FenceEpoch, WorkspaceFingerprint,
//     and relevant source states did not advance before any Usable verdict is exposed.
type SnapshotWorld interface {
	AcquireSnapshot(ctx context.Context, keys SnapshotKeys) (*EvidenceSnapshot, error)
	ValidateExposure(ctx context.Context, rev SnapshotRevision, effectiveSources []string) error
}

// EpistemicVerdict separates logical support from privacy obligation, snapshot integrity,
// closed-world contestation diagnostics, and WFS undecided-cycle diagnostics.
type EpistemicVerdict struct {
	Logical            LogicalStatus
	Privacy            PrivacyStatus
	Usable             bool // true IFF Logical == LogicApplicable && Privacy == PrivacyClear && SnapshotConsistent
	SnapshotConsistent bool
	SnapshotVerified   bool // true ONLY when evaluated against an authoritative EvidenceSnapshot + verified exposure
	Revision           SnapshotRevision
	// Truncated is always false in Phase 6 (eval-time truncation was removed per P5-L2-01/02);
	// Oversized records whether this item exceeded admission bounds under enforceBounds=false.
	Truncated bool
	Oversized bool
	// ContestedUnverified (P5-L2-03): true when Logical == LogicApplicable under closed-world
	// conflict semantics, while at least one non-fenced opposing party of >= EvidenceRank is LogicUnknown.
	ContestedUnverified bool
	// GraphHasUndecidedCycle (ORACLE-C): true when U* \ L* is non-empty (odd or even conflict cycle);
	// when false, L* == U* is a polynomial-time certificate of a UNIQUE stable model with 0 WFS omissions.
	GraphHasUndecidedCycle bool
	WFSUndecidedCount      int
	EffectiveSources       []string // full transitive session provenance closure used for privacy & exposure check
	Rounds                 int      // WFS alternating fixed-point rounds executed
}

// EpistemicWorld is the static/offline world interface retained for offline algorithm tests.
// WARNING (Astra P4-06 / P5-L2-05): bare unversioned EpistemicWorld implementations do NOT provide
// linearizable MVCC snapshot guarantees and MUST NEVER be wired directly to production authorization.
// EvalBoundedDNFWithPrivacy performs a best-effort Capture + Re-Verify double-read stability check on
// bare EpistemicWorld callers and keeps SnapshotVerified=false. Production callers MUST use
// SnapshotWorld + EvalWithExposureGate.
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
// optional claim key/value or polarity, and evidence-strength rank extending Core's AssessCognition
// (Owner §6: weaker evidence cannot override stronger evidence; fenced sources invisible in conflicts).
type EpistemicItem struct {
	ID      string
	Version string
	// ClaimKey identifies the assertion subject (e.g. Core Assertion.Ref() or symbolic key).
	// Conflict mode:
	//   - If ClaimValue != "": multi-valued Core Assertion semantics (two items on ClaimKey
	//     conflict iff ClaimValue differs).
	//   - Else if Polarity != 0: binary polarity semantics (+1 vs -1).
	//   - If ClaimKey == "" or both ClaimValue == "" and Polarity == 0: no conflict participation.
	ClaimKey   string
	Polarity   int8
	ClaimValue string
	// EvidenceRank maps directly from Core knowledge.EvidenceLevel(app) (Owner §6 / runtime/cognitive_assessment.go:225):
	// an opposing party v attacks u iff v.EvidenceRank >= u.EvidenceRank (default 0 = equal rank).
	EvidenceRank int
	// Withdrawn marks explicit logical retraction/supersession (orthogonal to PrivacyWithheld).
	Withdrawn bool
	// ProvenanceSessions lists source sessions declared by the writer.
	// Privacy propagation also unions all Obs locator sessions (OPUS-ECA-05), session-level
	// derived edges (DF-2), and transitive Item dependencies across ALL clauses.
	ProvenanceSessions []string
	// Justifications is a DNF: OR over clauses, AND within each clause.
	Justifications [][]belief.Locator
}

// EpistemicGraph holds epistemic items and records whether any individual item exceeded admission bounds.
type EpistemicGraph struct {
	items          map[string]*EpistemicItem
	order          []string
	oversizedItems map[string]bool
	oversized      bool
}

// NewEpistemicGraph builds an EpistemicGraph.
// Per Phase 6 (P5-L2-01 / P5-L2-02 / ORACLE-A):
//   - Duplicate IDs return (nil, ErrDuplicateEpistemicID).
//   - When enforceBounds is true, exceeding MaxDNFClauses (8), MaxDNFClauseWidth (6),
//     MaxGraphItems (16384), or MaxGraphLocators (131072) fails closed at admission by
//     returning (nil, ErrSupportBoundExceeded).
//   - When enforceBounds is false (diagnostic/adversarial evaluation), the graph is accepted,
//     oversized items are flagged, and evaluation inspects ALL clauses without runtime truncation.
func NewEpistemicGraph(items []EpistemicItem, enforceBounds bool) (*EpistemicGraph, error) {
	if enforceBounds && len(items) > MaxGraphItems {
		return nil, fmt.Errorf("%w: graph has %d items > %d", ErrSupportBoundExceeded, len(items), MaxGraphItems)
	}
	g := &EpistemicGraph{
		items:          make(map[string]*EpistemicItem, len(items)),
		order:          make([]string, 0, len(items)),
		oversizedItems: make(map[string]bool),
	}
	totalLocators := 0
	for i := range items {
		it := items[i]
		if _, dup := g.items[it.ID]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateEpistemicID, it.ID)
		}
		if len(it.Justifications) > MaxDNFClauses {
			g.oversizedItems[it.ID] = true
			g.oversized = true
			if enforceBounds {
				return nil, fmt.Errorf("%w: item %s has %d clauses > %d", ErrSupportBoundExceeded, it.ID, len(it.Justifications), MaxDNFClauses)
			}
		}
		for cIdx, cl := range it.Justifications {
			totalLocators += len(cl)
			if len(cl) > MaxDNFClauseWidth {
				g.oversizedItems[it.ID] = true
				g.oversized = true
				if enforceBounds {
					return nil, fmt.Errorf("%w: item %s clause %d has %d locators > %d", ErrSupportBoundExceeded, it.ID, cIdx, len(cl), MaxDNFClauseWidth)
				}
			}
		}
		if enforceBounds && totalLocators > MaxGraphLocators {
			return nil, fmt.Errorf("%w: graph has %d locators > %d", ErrSupportBoundExceeded, totalLocators, MaxGraphLocators)
		}
		cp := it
		g.items[it.ID] = &cp
		g.order = append(g.order, it.ID)
	}
	return g, nil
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

// EvalWithExposureGate executes the authoritative L2 protocol (Owner §6 / Astra P4-06 / P5-L2-08):
//  1. Acquires one consistent EvidenceSnapshot at SnapshotRevision R.
//  2. Evaluates DNF + asymmetric/fenced-invisible Well-Founded Alternating Fixed Point + conjunctive privacy.
//  3. Re-validates at the exposure boundary that revision R (FenceEpoch, StoreEpoch, WorkspaceFingerprint)
//     and effective sources did not move before returning any Usable=true verdict.
//  4. On validation failure or context cancellation, fails closed on ALL verdicts (Usable=false,
//     SnapshotConsistent=false, SnapshotVerified=false) and wraps both ErrSnapshotStale and the underlying error
//     (preserving errors.Is(err, context.Canceled) / context.DeadlineExceeded).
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
		var rev SnapshotRevision
		if snap != nil {
			rev = snap.Revision
		}
		return failClosedVerdicts(g, rev), rev, err
	}
	out, _ := EvalSnapshot(g, snap)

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
				}
				v.SnapshotConsistent = false
				v.SnapshotVerified = false
				out[id] = v
			}
			if errors.Is(err, ErrSnapshotStale) {
				return out, snap.Revision, err
			}
			return out, snap.Revision, fmt.Errorf("%w: %w", ErrSnapshotStale, err)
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
			Oversized:          g.oversizedItems[id],
		}
	}
	return out
}

// EvalBoundedDNFWithPrivacy evaluates g over w.
// If w implements SnapshotWorld, it runs the full authoritative snapshot + exposure gate.
// Otherwise it performs a Capture + Re-Verify double-read stability check on bare EpistemicWorld w
// (fixing P5-L2-05 torn reads), failing closed if any key changes between Pass 1 and Pass 2, and
// keeping SnapshotVerified=false to signal that no MVCC transaction was supplied.
func EvalBoundedDNFWithPrivacy(g *EpistemicGraph, w EpistemicWorld) (out map[string]EpistemicVerdict, evals int) {
	if g == nil || len(g.order) == 0 {
		return map[string]EpistemicVerdict{}, 0
	}
	if sw, ok := w.(SnapshotWorld); ok {
		res, _, _ := EvalWithExposureGate(context.Background(), g, sw)
		return res, len(g.order)
	}
	snap := captureFromStaticWorld(g, w)
	if !snap.Consistent {
		return failClosedVerdicts(g, snap.Revision), 0
	}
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

// captureFromStaticWorld captures all referenced keys from an unversioned EpistemicWorld and then
// executes a second Re-Verify pass (P5-L2-05). If ANY key's value differs between Capture and Re-Verify,
// Consistent is set to false so EvalBoundedDNFWithPrivacy fails closed.
// NOTE: Double-read catches mid-read drift on bare worlds but is NOT linearizable MVCC; production
// callers MUST use SnapshotWorld + EvalWithExposureGate.
func captureFromStaticWorld(g *EpistemicGraph, w EpistemicWorld) *EvidenceSnapshot {
	keys := g.CollectKeys()
	readOnce := func() (*EvidenceSnapshot, []string) {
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
					cp := slices.Clone(parents)
					slices.Sort(cp)
					snap.SessionDerivedFrom[sid] = cp
					for _, p := range cp {
						if p != "" && !seenSess[p] {
							seenSess[p] = true
							queue = append(queue, p)
						}
					}
				}
			}
		}
		slices.Sort(queue)
		for _, sid := range queue {
			if w.SessionPrivacyFenced(sid) {
				snap.FencedSessions[sid] = true
			}
		}
		return snap, queue
	}

	s1, q1 := readOnce()
	s2, q2 := readOnce()
	if !snapshotsEqual(keys, q1, s1, q2, s2) {
		s1.Consistent = false
	}
	return s1
}

func snapshotsEqual(keys SnapshotKeys, q1 []string, s1 *EvidenceSnapshot, q2 []string, s2 *EvidenceSnapshot) bool {
	if !slices.Equal(q1, q2) {
		return false
	}
	for _, f := range keys.Files {
		if s1.Files[f] != s2.Files[f] {
			return false
		}
	}
	for _, c := range keys.Checks {
		if s1.Checks[c] != s2.Checks[c] {
			return false
		}
	}
	for _, o := range keys.Obs {
		if s1.ObsExists[o] != s2.ObsExists[o] {
			return false
		}
	}
	for _, rk := range keys.Revoked {
		if s1.Revoked[rk] != s2.Revoked[rk] {
			return false
		}
	}
	for _, id := range keys.Items {
		v1, ok1 := s1.Versions[id]
		v2, ok2 := s2.Versions[id]
		if ok1 != ok2 || v1 != v2 {
			return false
		}
		if s1.WithdrawnItems[id] != s2.WithdrawnItems[id] {
			return false
		}
	}
	for _, sid := range q1 {
		if s1.FencedSessions[sid] != s2.FencedSessions[sid] {
			return false
		}
		if !slices.Equal(s1.SessionDerivedFrom[sid], s2.SessionDerivedFrom[sid]) {
			return false
		}
	}
	return true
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

func itemClaimValue(it *EpistemicItem) (string, bool) {
	if it.ClaimKey == "" {
		return "", false
	}
	if it.ClaimValue != "" {
		return "v:" + it.ClaimValue, true
	}
	if it.Polarity > 0 {
		return "+", true
	}
	if it.Polarity < 0 {
		return "-", true
	}
	return "", false
}

// evalSnapshotCore runs:
//  1. Full clause compilation with ZERO runtime truncation (P5-L2-01/02/ORACLE-A).
//  2. Orthogonal Strict Conjunctive Privacy Closure (INV-3 / OPUS-ECA-05 / DF-2) via linear BFS
//     and iterative Tarjan SCC bitset DP for EffectiveSources (P5-L2-06 / ORACLE-B — O((n+E)*W),
//     all edge visits counted in evals).
//  3. Owner §6 Item-Level Well-Founded Alternating Fixed Point Phi(D) extending Core's AssessCognition:
//     - Fenced items (priv == PrivacyWithheld) are excluded from effective conflict participation (P5-L2-04).
//     - EvidenceRank asymmetry (v attacks u iff v.EvidenceRank >= u.EvidenceRank, matching Core EvidenceLevel).
//     - Supports both binary Polarity and multi-valued ClaimValue (Core Assertion.Value) in O(n) per round.
//     - Strictly anti-monotone Phi => unique (L*, U*) via Van Gelder (1993), 0 false-Applicable on all graphs
//     with >=1 stable model, 100% clause/item order-independent.
//  4. Pass 2 linear O(n+L) reverse-edge worklist Stale vs Unknown classification (P5-L2-06).
//  5. Closed-world ContestedUnverified annotation (P5-L2-03) and WFS undecided-cycle diagnostics (ORACLE-C).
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
	oversized := make([]bool, n)
	hasAnyJust := make([]bool, n)
	var allClauses []compiledClause
	itemClauses := make([][]int, n)     // item idx -> clause indices
	revAppClauses := make([][]int, n)   // dep item idx -> baseStatus==Applicable clauses depending on it
	revStaleClauses := make([][]int, n) // dep item idx -> ALL clauses (Applicable or Unknown) depending on it
	allItemRefs := make([][]int, n)     // item idx -> ALL referenced item indices across ALL clauses (for privacy)
	revPrivacyRefs := make([][]int, n)  // dep item idx -> dependent item indices (for privacy propagation)
	directItemSrcs := make([][]string, n)

	for i, id := range g.order {
		it := g.items[id]
		withdrawn[i] = it.Withdrawn || snap.WithdrawnItems[id]
		oversized[i] = g.oversizedItems[id]
		hasAnyJust[i] = len(it.Justifications) > 0

		// Fast path avoids per-item map allocations on typical small/chain items.
		var seenRef map[int]bool
		var seenSrc map[string]bool
		addSrc := func(sid string) {
			if sid == "" {
				return
			}
			if len(directItemSrcs[i]) == 0 {
				directItemSrcs[i] = append(directItemSrcs[i], sid)
				return
			}
			if len(directItemSrcs[i]) == 1 && directItemSrcs[i][0] == sid {
				return
			}
			if seenSrc == nil {
				seenSrc = make(map[string]bool, len(directItemSrcs[i])+2)
				for _, s := range directItemSrcs[i] {
					seenSrc[s] = true
				}
			}
			if !seenSrc[sid] {
				seenSrc[sid] = true
				directItemSrcs[i] = append(directItemSrcs[i], sid)
			}
		}
		addRef := func(depIdx int) {
			if len(allItemRefs[i]) == 0 {
				allItemRefs[i] = append(allItemRefs[i], depIdx)
				revPrivacyRefs[depIdx] = append(revPrivacyRefs[depIdx], i)
				return
			}
			if len(allItemRefs[i]) == 1 && allItemRefs[i][0] == depIdx {
				return
			}
			if seenRef == nil {
				seenRef = make(map[int]bool, len(allItemRefs[i])+2)
				for _, r := range allItemRefs[i] {
					seenRef[r] = true
				}
			}
			if !seenRef[depIdx] {
				seenRef[depIdx] = true
				allItemRefs[i] = append(allItemRefs[i], depIdx)
				revPrivacyRefs[depIdx] = append(revPrivacyRefs[depIdx], i)
			}
		}
		for _, sid := range it.ProvenanceSessions {
			addSrc(sid)
		}
		for _, cl := range it.Justifications {
			for _, l := range cl {
				if l.Kind == belief.Obs {
					addSrc(obsSessionID(l.Ref))
				} else if l.Kind == belief.Item {
					if depIdx, ok := idToIdx[l.Ref]; ok {
						addRef(depIdx)
					}
				}
			}
		}

		if withdrawn[i] || !hasAnyJust[i] {
			continue
		}

		// Phase 6 (P5-L2-01/02/ORACLE-A): evaluate ALL clauses and ALL locators without runtime truncation.
		for _, cl := range it.Justifications {
			if len(cl) == 0 {
				ccIdx := len(allClauses)
				allClauses = append(allClauses, compiledClause{owner: i, baseStatus: LogicUnsupported})
				itemClauses[i] = append(itemClauses[i], ccIdx)
				continue
			}
			base := LogicApplicable
			var seenDep map[int]bool
			var deps []int
			for _, l := range cl {
				evals++
				ls, depID := evalSnapshotLocator(snap, g, l)
				if depID != "" {
					depIdx := idToIdx[depID]
					if len(deps) == 0 {
						deps = append(deps, depIdx)
					} else if len(deps) == 1 && deps[0] == depIdx {
						// duplicate single dep
					} else {
						if seenDep == nil {
							seenDep = make(map[int]bool, len(deps)+2)
							for _, d := range deps {
								seenDep[d] = true
							}
						}
						if !seenDep[depIdx] {
							seenDep[depIdx] = true
							deps = append(deps, depIdx)
						}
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
					revAppClauses[d] = append(revAppClauses[d], ccIdx)
				}
			}
			if base == LogicApplicable || base == LogicUnknown {
				for _, d := range deps {
					revStaleClauses[d] = append(revStaleClauses[d], ccIdx)
				}
			}
		}
	}

	// Pass 1A (Orthogonal Strict Conjunctive Privacy Closure — INV-3 / OPUS-ECA-05 / DF-2):
	// Computed first because privacy depends strictly on static provenance + dependency edges
	// (never on logical conflict), and Owner §6 / P5-L2-04 require fenced items to be excluded
	// from effective conflict checks.
	effectiveFenced := computeTransitiveFencedSessions(snap.FencedSessions, snap.SessionDerivedFrom)
	priv := make([]PrivacyStatus, n)
	privQueue := make([]int, 0, n)
	for i := range n {
		for _, sid := range directItemSrcs[i] {
			evals++
			if effectiveFenced[sid] {
				priv[i] = PrivacyWithheld
				privQueue = append(privQueue, i)
				break
			}
		}
	}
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

	// Linear O(n+L) well-founded Horn grounding operator given blocked item set.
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
			for _, ci := range revAppClauses[u] {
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

	// Group clean, non-withdrawn conflict-participating items by ClaimKey.
	// Owner §6 / P5-L2-04: fenced items (priv[i] == PrivacyWithheld) are treated as non-existent
	// in effective conflict checks.
	cVal := make([]string, n)
	cRank := make([]int, n)
	byKey := map[string][]int{}
	for i, id := range g.order {
		if withdrawn[i] || priv[i] == PrivacyWithheld {
			continue
		}
		it := g.items[id]
		if val, ok := itemClaimValue(it); ok {
			cVal[i] = val
			cRank[i] = it.EvidenceRank
			byKey[it.ClaimKey] = append(byKey[it.ClaimKey], i)
		}
	}
	// Keep only keys with at least two distinct claim values.
	var activeKeys []string
	for k, idxs := range byKey {
		if len(idxs) < 2 {
			delete(byKey, k)
			continue
		}
		firstVal := cVal[idxs[0]]
		hasDiff := false
		for _, idx := range idxs[1:] {
			if cVal[idx] != firstVal {
				hasDiff = true
				break
			}
		}
		if hasDiff {
			activeKeys = append(activeKeys, k)
		} else {
			delete(byKey, k)
		}
	}
	slices.Sort(activeKeys)

	// Anti-monotone item-level attack operator Phi(M):
	// u ∈ Phi(M) iff supportedIn(u, M) AND exists non-fenced opposing party v on same ClaimKey
	// with supportedIn(v, M) AND v.EvidenceRank >= u.EvidenceRank (Core AssessCognition rule).
	// Runs in O(n) using exact top-1 / top-2 distinct-value rank tracking per ClaimKey.
	phiFromGrounded := func(valid []bool) ([]bool, int) {
		attacked := make([]bool, n)
		count := 0
		for _, k := range activeKeys {
			idxs := byKey[k]
			supported := make([]bool, len(idxs))
			top1Rank := math.MinInt
			top1Val := ""
			top2Rank := math.MinInt
			for pos, i := range idxs {
				if !hasClauseIn(i, valid) {
					continue
				}
				supported[pos] = true
				r := cRank[i]
				val := cVal[i]
				if top1Val == "" || val == top1Val {
					if r > top1Rank {
						top1Rank = r
						top1Val = val
					}
				} else {
					if r > top1Rank {
						top2Rank = top1Rank
						top1Rank = r
						top1Val = val
					} else if r > top2Rank {
						top2Rank = r
					}
				}
			}
			if top2Rank == math.MinInt {
				continue // only 0 or 1 distinct value supported on key k -> no conflict
			}
			for pos, i := range idxs {
				if !supported[pos] {
					continue
				}
				oppRank := top1Rank
				if cVal[i] == top1Val {
					oppRank = top2Rank
				}
				if oppRank >= cRank[i] {
					attacked[i] = true
					count++
				}
			}
		}
		return attacked, count
	}

	// Item-level Well-Founded Alternating Fixed Point (Van Gelder 1993):
	//   L_0 = ∅, U_1 = Phi(G(∅))
	//   L_t = Phi(G(U_t)), U_{t+1} = Phi(G(L_t))
	g0 := ground(nil)
	U, uCount := phiFromGrounded(g0)
	L := make([]bool, n)
	rounds := 0
	var mustFinal []bool

	if uCount == 0 {
		mustFinal = g0
	} else {
		for {
			rounds++
			mustG := ground(U)
			nextL, _ := phiFromGrounded(mustG)
			mayG := ground(nextL)
			nextU, _ := phiFromGrounded(mayG)
			if slices.Equal(nextL, nextU) {
				L, U = nextL, nextU
				mustFinal = ground(U)
				break
			}
			if slices.Equal(nextL, L) && slices.Equal(nextU, U) {
				L, U = nextL, nextU
				mustFinal = mustG
				break
			}
			L, U = nextL, nextU
		}
	}

	undecidedCount := 0
	for i := range n {
		if U[i] && !L[i] {
			undecidedCount++
		}
	}
	graphHasUndecided := undecidedCount > 0

	// Terminal logical classification at fixed point (L*, U*):
	// U* = Phi(G(L*)), mustFinal = G(U*).
	logic := make([]LogicalStatus, n)
	for i := range n {
		switch {
		case withdrawn[i]:
			logic[i] = LogicWithdrawn
		case !hasAnyJust[i]:
			logic[i] = LogicUnsupported
		case U[i]:
			logic[i] = LogicConflicted
		case mustFinal[i]:
			logic[i] = LogicApplicable
		default:
			logic[i] = LogicUnknown
		}
	}

	// Pass 2 (Linear O(n+L) Definite Stale propagation — fixes P5-L2-06 quadratic rescan):
	// An item currently LogicUnknown becomes LogicStale iff EVERY clause has at least one
	// definitely Stale or Withdrawn premise. Conflicted or Unknown premises keep dependents Unknown.
	clauseStale := make([]bool, len(allClauses))
	liveClausesLeft := make([]int, n)
	staleQueue := make([]int, 0, n)

	for ci, cc := range allClauses {
		evals++
		if cc.baseStatus == LogicStale {
			clauseStale[ci] = true
			continue
		}
		depWithdrawn := false
		for _, d := range cc.itemDeps {
			evals++
			if logic[d] == LogicWithdrawn {
				depWithdrawn = true
				break
			}
		}
		if depWithdrawn {
			clauseStale[ci] = true
			continue
		}
		liveClausesLeft[cc.owner]++
	}
	for i := range n {
		if logic[i] == LogicUnknown && len(itemClauses[i]) > 0 && liveClausesLeft[i] == 0 {
			logic[i] = LogicStale
			staleQueue = append(staleQueue, i)
		}
	}
	for head := 0; head < len(staleQueue); head++ {
		d := staleQueue[head]
		for _, ci := range revStaleClauses[d] {
			evals++
			if clauseStale[ci] {
				continue
			}
			clauseStale[ci] = true
			owner := allClauses[ci].owner
			liveClausesLeft[owner]--
			if liveClausesLeft[owner] == 0 && logic[owner] == LogicUnknown {
				logic[owner] = LogicStale
				staleQueue = append(staleQueue, owner)
			}
		}
	}

	// Pass 3 (Closed-world ContestedUnverified annotation — P5-L2-03):
	// Annotate any Applicable item that has a non-fenced LogicUnknown opposing party of >= EvidenceRank.
	contestedUnverified := make([]bool, n)
	for _, k := range activeKeys {
		idxs := byKey[k]
		unkTop1Rank := math.MinInt
		unkTop1Val := ""
		unkTop2Rank := math.MinInt
		for _, i := range idxs {
			if logic[i] != LogicUnknown {
				continue
			}
			r := cRank[i]
			val := cVal[i]
			if unkTop1Val == "" || val == unkTop1Val {
				if r > unkTop1Rank {
					unkTop1Rank = r
					unkTop1Val = val
				}
			} else {
				if r > unkTop1Rank {
					unkTop2Rank = unkTop1Rank
					unkTop1Rank = r
					unkTop1Val = val
				} else if r > unkTop2Rank {
					unkTop2Rank = r
				}
			}
		}
		if unkTop1Val == "" {
			continue
		}
		for _, i := range idxs {
			if logic[i] != LogicApplicable {
				continue
			}
			oppRank := unkTop1Rank
			if cVal[i] == unkTop1Val {
				oppRank = unkTop2Rank
			}
			if oppRank != math.MinInt && oppRank >= cRank[i] {
				contestedUnverified[i] = true
			}
		}
	}

	// Pass 4 (Linear Tarjan SCC + Bitset Topological DP for EffectiveSources — fixes P5-L2-06 & ORACLE-B):
	effectiveSourcesByItem, closureEvals := computeLinearEffectiveSources(n, directItemSrcs, allItemRefs, snap.SessionDerivedFrom)
	evals += closureEvals

	for i, id := range g.order {
		out[id] = EpistemicVerdict{
			Logical:                logic[i],
			Privacy:                priv[i],
			Usable:                 logic[i] == LogicApplicable && priv[i] == PrivacyClear && snap.Consistent,
			SnapshotConsistent:     snap.Consistent,
			SnapshotVerified:       snapshotVerified,
			Revision:               snap.Revision,
			Truncated:              false,
			Oversized:              oversized[i],
			ContestedUnverified:    contestedUnverified[i],
			GraphHasUndecidedCycle: graphHasUndecided,
			WFSUndecidedCount:      undecidedCount,
			EffectiveSources:       effectiveSourcesByItem[i],
			Rounds:                 rounds,
		}
	}
	return out, evals
}

// computeLinearEffectiveSources computes the exact sorted transitive session provenance closure
// (including snap.SessionDerivedFrom ancestors) for every item in O((n+E)*W + (S+E_S)*W) time using
// iterative Tarjan SCC condensation + topological bitset DP, counting all edge visits in evals.
// Fixes Astra ORACLE-B (15.5x quadratic scaling on 4x chains) and Opus P5-L2-06.
func computeLinearEffectiveSources(n int, directItemSrcs [][]string, allItemRefs [][]int, derivedFrom map[string][]string) ([][]string, int) {
	evals := 0
	// 1. Collect all reachable session IDs across items and derivedFrom edges.
	sessSet := map[string]bool{}
	var sessQueue []string
	for i := range n {
		for _, sid := range directItemSrcs[i] {
			if sid != "" && !sessSet[sid] {
				sessSet[sid] = true
				sessQueue = append(sessQueue, sid)
			}
		}
	}
	for head := 0; head < len(sessQueue); head++ {
		for _, p := range derivedFrom[sessQueue[head]] {
			evals++
			if p != "" && !sessSet[p] {
				sessSet[p] = true
				sessQueue = append(sessQueue, p)
			}
		}
	}
	numSess := len(sessQueue)
	if numSess == 0 {
		// Fast path: zero provenance sessions in graph; still walk edges linearly? No sources exist,
		// so every item has empty EffectiveSources in O(n) time and O(n) space!
		res := make([][]string, n)
		for i := range n {
			res[i] = []string{}
			evals++
		}
		return res, evals
	}

	slices.Sort(sessQueue)
	sessToIdx := make(map[string]int, numSess)
	for idx, sid := range sessQueue {
		sessToIdx[sid] = idx
	}
	words := (numSess + 63) / 64

	// Compute transitive ancestor bitset for each session via iterative BFS over SessionDerivedFrom.
	sessClosure := make([][]uint64, numSess)
	for si, sid := range sessQueue {
		bits := make([]uint64, words)
		bits[si/64] |= 1 << (uint(si) % 64)
		q := []string{sid}
		for head := 0; head < len(q); head++ {
			for _, p := range derivedFrom[q[head]] {
				evals++
				if pIdx, ok := sessToIdx[p]; ok {
					w, mask := pIdx/64, uint64(1)<<(uint(pIdx)%64)
					if bits[w]&mask == 0 {
						bits[w] |= mask
						q = append(q, p)
					}
				}
			}
		}
		sessClosure[si] = bits
	}

	// 2. Iterative Tarjan SCC condensation over (0..n-1, allItemRefs).
	// Tarjan emits SCCs in exact dependency-first topological order (if u -> v in different SCCs,
	// comp[v] is emitted BEFORE comp[u]), so SCC propagation needs only a single forward sweep!
	index := make([]int, n)
	lowlink := make([]int, n)
	onStack := make([]bool, n)
	comp := make([]int, n)
	for i := range n {
		index[i] = -1
		comp[i] = -1
	}
	var tarjanStack []int
	var sccMembers [][]int
	nextIdx := 0

	type frame struct {
		u       int
		edgePos int
	}
	callStack := make([]frame, 0, 64)

	for start := range n {
		if index[start] != -1 {
			continue
		}
		index[start] = nextIdx
		lowlink[start] = nextIdx
		nextIdx++
		tarjanStack = append(tarjanStack, start)
		onStack[start] = true
		callStack = append(callStack, frame{u: start, edgePos: 0})

		for len(callStack) > 0 {
			top := &callStack[len(callStack)-1]
			u := top.u
			edges := allItemRefs[u]
			if top.edgePos < len(edges) {
				v := edges[top.edgePos]
				top.edgePos++
				evals++
				if index[v] == -1 {
					index[v] = nextIdx
					lowlink[v] = nextIdx
					nextIdx++
					tarjanStack = append(tarjanStack, v)
					onStack[v] = true
					callStack = append(callStack, frame{u: v, edgePos: 0})
				} else if onStack[v] && index[v] < lowlink[u] {
					lowlink[u] = index[v]
				}
				continue
			}
			// Post-order for u:
			if lowlink[u] == index[u] {
				cid := len(sccMembers)
				var members []int
				for {
					w := tarjanStack[len(tarjanStack)-1]
					tarjanStack = tarjanStack[:len(tarjanStack)-1]
					onStack[w] = false
					comp[w] = cid
					members = append(members, w)
					if w == u {
						break
					}
				}
				sccMembers = append(sccMembers, members)
			}
			callStack = callStack[:len(callStack)-1]
			if len(callStack) > 0 {
				parent := callStack[len(callStack)-1].u
				if lowlink[u] < lowlink[parent] {
					lowlink[parent] = lowlink[u]
				}
			}
		}
	}

	// 3. Single topological forward sweep over SCCs using one contiguous bitset slab (zero per-SCC heap alloc).
	numSCC := len(sccMembers)
	sccBitsFlat := make([]uint64, numSCC*words)
	sccSlices := make([][]string, numSCC)
	emptySlice := []string{}

	for cid := 0; cid < numSCC; cid++ {
		bits := sccBitsFlat[cid*words : (cid+1)*words]
		anyBit := false
		for _, u := range sccMembers[cid] {
			for _, sid := range directItemSrcs[u] {
				if si, ok := sessToIdx[sid]; ok {
					sc := sessClosure[si]
					for w := 0; w < words; w++ {
						if sc[w] != 0 {
							bits[w] |= sc[w]
							anyBit = true
						}
					}
				}
			}
		}
		matchedChild := -1
		multipleChildren := false
		for _, u := range sccMembers[cid] {
			for _, v := range allItemRefs[u] {
				depC := comp[v]
				if depC == cid {
					continue
				}
				evals++
				if matchedChild == -1 {
					matchedChild = depC
				} else if matchedChild != depC {
					multipleChildren = true
				}
				depBits := sccBitsFlat[depC*words : (depC+1)*words]
				for w := 0; w < words; w++ {
					if depBits[w] != 0 {
						bits[w] |= depBits[w]
						anyBit = true
					}
				}
			}
		}
		if !anyBit {
			sccSlices[cid] = emptySlice
			continue
		}
		// Reuse immutable child slice directly when bitset is identical (O(1) space on deep chains!).
		if matchedChild != -1 && !multipleChildren && slices.Equal(bits, sccBitsFlat[matchedChild*words:(matchedChild+1)*words]) {
			sccSlices[cid] = sccSlices[matchedChild]
			continue
		}
		var list []string
		for w := 0; w < words; w++ {
			word := bits[w]
			for word != 0 {
				bit := word & -word
				tz := trailingZeros64(word)
				list = append(list, sessQueue[w*64+tz])
				word ^= bit
			}
		}
		sccSlices[cid] = list
	}

	out := make([][]string, n)
	for i := range n {
		out[i] = sccSlices[comp[i]]
	}
	return out, evals
}

func trailingZeros64(x uint64) int {
	if x == 0 {
		return 64
	}
	n := 0
	if (x & 0x00000000FFFFFFFF) == 0 {
		n += 32
		x >>= 32
	}
	if (x & 0x000000000000FFFF) == 0 {
		n += 16
		x >>= 16
	}
	if (x & 0x00000000000000FF) == 0 {
		n += 8
		x >>= 8
	}
	if (x & 0x000000000000000F) == 0 {
		n += 4
		x >>= 4
	}
	if (x & 0x0000000000000003) == 0 {
		n += 2
		x >>= 2
	}
	if (x & 0x0000000000000001) == 0 {
		n++
	}
	return n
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
