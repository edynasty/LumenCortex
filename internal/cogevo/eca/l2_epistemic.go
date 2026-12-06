package eca

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// Admission bounds preventing DNF combinatorial explosion when combining derived clauses (DF-2).
// Phase 6 (P5-L2-01 / P5-L2-02 / ORACLE-A): bounds are enforced strictly at graph admission
// (`enforceBounds=true` returns `(nil, ErrSupportBoundExceeded)`). Evaluation NEVER silently
// truncates clauses or clause width at runtime, eliminating anti-conservative opponent drops
// and clause-order verdict flips.
const (
	MaxDNFClauses            = 8
	MaxDNFClauseWidth        = 6
	MaxGraphItems            = 16384
	MaxGraphLocators         = 131072
	MaxGraphDistinctSessions = 1024   // Production EvalWithExposureGate distinct-session cap (4x Core MaxRevokeSessions=256)
	MaxSourceClosureEntries  = 262144 // Production EvalWithExposureGate materialized EffectiveSources cap (bounds deep-chain memory fail-closed)
)

var (
	ErrDuplicateEpistemicID  = errors.New("duplicate epistemic item id")
	ErrSupportBoundExceeded  = errors.New("epistemic justification bound exceeded")
	ErrResourceLimitExceeded = errors.New("epistemic evaluation resource limit exceeded")
	ErrSnapshotInconsistent  = errors.New("epistemic evidence snapshot inconsistent or unavailable")
	ErrSnapshotStale         = errors.New("epistemic snapshot revision advanced before exposure")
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

// SnapshotKeys names all directly referenced authoritative keys required to capture a consistent
// EvidenceSnapshot.
//
// Contract (L2-P6-08): keys.Sessions lists direct graph sessions only. Any SnapshotWorld implementation
// that filters by keys.Sessions MUST expand transitive DerivedSessionWorld ancestors (e.g. via
// ExpandSessionKeys or full-table SQLite read) before constructing FencedSessions & SessionDerivedFrom.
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
	// ValidTime optionally restricts conflict checks to overlapping half-open intervals [From, Until)
	// matching Core knowledge.ClaimsConflict (L2-P6-02). Zero endpoints are unbounded.
	ValidTime knowledge.ValidTime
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
	return newEpistemicGraphWithMaxWidth(items, MaxDNFClauseWidth, enforceBounds)
}

func newEpistemicGraphWithMaxWidth(items []EpistemicItem, maxClauseWidth int, enforceBounds bool) (*EpistemicGraph, error) {
	if enforceBounds && len(items) > MaxGraphItems {
		return nil, fmt.Errorf("%w: graph has %d items > %d", ErrSupportBoundExceeded, len(items), MaxGraphItems)
	}
	g := &EpistemicGraph{
		items:          make(map[string]*EpistemicItem, len(items)),
		order:          make([]string, 0, len(items)),
		oversizedItems: make(map[string]bool),
		oversized:      len(items) > MaxGraphItems,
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
			if len(cl) > maxClauseWidth {
				g.oversizedItems[it.ID] = true
				g.oversized = true
				if enforceBounds {
					return nil, fmt.Errorf("%w: item %s clause %d has %d locators > %d", ErrSupportBoundExceeded, it.ID, cIdx, len(cl), maxClauseWidth)
				}
			}
		}
		if totalLocators > MaxGraphLocators {
			g.oversized = true
			if enforceBounds {
				return nil, fmt.Errorf("%w: graph has %d locators > %d", ErrSupportBoundExceeded, totalLocators, MaxGraphLocators)
			}
		}
		// L2-P6-09(b): deep-copy mutable slices so post-admission caller mutations cannot
		// alter admitted clauses or erase provenance/fenced sessions.
		cp := it
		if len(it.ProvenanceSessions) > 0 {
			cp.ProvenanceSessions = slices.Clone(it.ProvenanceSessions)
		}
		if len(it.Justifications) > 0 {
			cp.Justifications = make([][]belief.Locator, len(it.Justifications))
			for ci, cl := range it.Justifications {
				if len(cl) > 0 {
					cp.Justifications[ci] = slices.Clone(cl)
				}
			}
		}
		g.items[it.ID] = &cp
		g.order = append(g.order, it.ID)
	}
	return g, nil
}

// CollectKeys gathers all referenced authoritative keys in deterministic sorted order for
// single-snapshot acquisition (SnapshotWorld.AcquireSnapshot).
func (g *EpistemicGraph) CollectKeys() SnapshotKeys {
	if g == nil {
		return SnapshotKeys{}
	}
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

// ExpandSessionKeys computes the sorted transitive closure of base session IDs over a
// DerivedSessionWorld (cycle-safe) so key-filtering SnapshotWorld adapters can deterministically
// acquire all ancestor fence/derivation edges (L2-P6-08).
func ExpandSessionKeys(base []string, w DerivedSessionWorld) []string {
	seen := make(map[string]bool, len(base))
	queue := make([]string, 0, len(base))
	for _, s := range base {
		if s != "" && !seen[s] {
			seen[s] = true
			queue = append(queue, s)
		}
	}
	if w != nil {
		for head := 0; head < len(queue); head++ {
			for _, parent := range w.SessionDerivedFrom(queue[head]) {
				if parent != "" && !seen[parent] {
					seen[parent] = true
					queue = append(queue, parent)
				}
			}
		}
	}
	slices.Sort(queue)
	return queue
}

// obsSessionID extracts the source session ID prefix from an Obs locator ref ("sid:seq",
// "sid#seq", or "sid#seq@ord[callID]").
// L2-P6-01: Core session/provenance.go:108 allows ':' inside valid session IDs (e.g. "ws:s_secret"),
// so we strip any optional "[callID]" and "@ordinal" suffix first and then split on the LAST ':' or '#'.
func obsSessionID(ref string) string {
	s := ref
	if b := strings.IndexByte(s, '['); b >= 0 {
		s = s[:b]
	}
	if a := strings.LastIndexByte(s, '@'); a >= 0 {
		s = s[:a]
	}
	if i := strings.LastIndexAny(s, ":#"); i > 0 {
		return s[:i]
	}
	return ""
}

// EvalWithExposureGate executes the authoritative L2 protocol (Owner §6 / Astra P4-06 / P5-L2-08 / L2-P6-07/09):
//  1. Rejects oversized graphs admitted via enforceBounds=false with ErrSupportBoundExceeded.
//  2. Acquires one consistent EvidenceSnapshot at SnapshotRevision R.
//  3. Evaluates DNF + asymmetric/clean-clause Well-Founded Alternating Fixed Point + conjunctive privacy.
//  4. Unconditionally re-validates at the exposure boundary that revision R (FenceEpoch, StoreEpoch,
//     WorkspaceFingerprint) and effective sources did not move and ctx was not canceled.
//  5. On validation failure or context cancellation, fails closed on ALL verdicts (Usable=false,
//     SnapshotConsistent=false, SnapshotVerified=false) and wraps both ErrSnapshotStale and the underlying error
//     (preserving errors.Is(err, context.Canceled) / context.DeadlineExceeded).
func EvalWithExposureGate(ctx context.Context, g *EpistemicGraph, sw SnapshotWorld) (map[string]EpistemicVerdict, SnapshotRevision, error) {
	out, rev, _, err := evalWithExposureGate(ctx, g, sw)
	return out, rev, err
}

func evalWithExposureGate(ctx context.Context, g *EpistemicGraph, sw SnapshotWorld) (map[string]EpistemicVerdict, SnapshotRevision, int, error) {
	if g == nil || len(g.order) == 0 {
		return map[string]EpistemicVerdict{}, SnapshotRevision{}, 0, nil
	}
	if g.oversized {
		return failClosedVerdicts(g, SnapshotRevision{}), SnapshotRevision{}, 0, ErrSupportBoundExceeded
	}
	if sw == nil {
		return failClosedVerdicts(g, SnapshotRevision{}), SnapshotRevision{}, 0, ErrSnapshotInconsistent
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
		return failClosedVerdicts(g, rev), rev, 0, err
	}
	out, evals, rerr := evalSnapshotCoreWithBounds(g, snap, true, MaxGraphDistinctSessions, MaxSourceClosureEntries)
	if rerr != nil {
		return failClosedVerdicts(g, snap.Revision), snap.Revision, evals, rerr
	}

	var exposedSources []string
	seen := map[string]bool{}
	for _, id := range g.order {
		v := out[id]
		if !v.Usable {
			continue
		}
		for _, sid := range v.EffectiveSources {
			if !seen[sid] {
				seen[sid] = true
				exposedSources = append(exposedSources, sid)
			}
		}
	}
	slices.Sort(exposedSources)
	// L2-P6-07: ALWAYS run ValidateExposure even when !anyUsable so mid-flight context.Canceled,
	// FenceEpoch movement, and WorkspaceFingerprint drift are never swallowed with SnapshotVerified=true.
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
			return out, snap.Revision, evals, err
		}
		return out, snap.Revision, evals, fmt.Errorf("%w: %w", ErrSnapshotStale, err)
	}
	return out, snap.Revision, evals, nil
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
	if w == nil {
		return failClosedVerdicts(g, SnapshotRevision{}), 0
	}
	if sw, ok := w.(SnapshotWorld); ok {
		res, _, ev, _ := evalWithExposureGate(context.Background(), g, sw)
		return res, ev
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
		if snap.Revoked[l.Key()] {
			return LogicStale, ""
		}
		if !snap.ObsExists[l.Ref] {
			return LogicUnknown, ""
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
	out, evals, _ = evalSnapshotCoreWithBounds(g, snap, snapshotVerified, 0, 0)
	return out, evals
}

func evalSnapshotCoreWithBounds(g *EpistemicGraph, snap *EvidenceSnapshot, snapshotVerified bool, maxSessions, maxClosureEntries int) (out map[string]EpistemicVerdict, evals int, rerr error) {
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
		fencedObs  bool          // true iff any Obs locator in this clause references a fenced session
	}

	effectiveFenced := computeTransitiveFencedSessions(snap.FencedSessions, snap.SessionDerivedFrom)

	withdrawn := make([]bool, n)
	ownFenced := make([]bool, n)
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
			if effectiveFenced[sid] {
				ownFenced[i] = true
			}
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

		// Phase 6/7 (P5-L2-01/02/ORACLE-A): evaluate ALL clauses and ALL locators without runtime truncation.
		for _, cl := range it.Justifications {
			if len(cl) == 0 {
				ccIdx := len(allClauses)
				allClauses = append(allClauses, compiledClause{owner: i, baseStatus: LogicUnsupported})
				itemClauses[i] = append(itemClauses[i], ccIdx)
				continue
			}
			base := LogicApplicable
			fencedObs := false
			var seenDep map[int]bool
			var deps []int
			for _, l := range cl {
				evals++
				if l.Kind == belief.Obs && effectiveFenced[obsSessionID(l.Ref)] {
					fencedObs = true
				}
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
			allClauses = append(allClauses, compiledClause{owner: i, baseStatus: base, itemDeps: deps, fencedObs: fencedObs})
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
	// (never on logical conflict).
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
	// When cleanOnly is true (L2-P6-06), only clauses free of fenced Obs locators and items whose
	// own write session is unfenced participate — so an opponent with 1 clean clause + 1 fenced
	// corroborating clause still contests clean peers via its clean clause, while an opponent whose
	// ONLY support path goes through a fenced session/item stays invisible.
	groundMode := func(blocked []bool, cleanOnly bool) []bool {
		grounded := make([]bool, n)
		rem := make([]int, len(allClauses))
		queue := make([]int, 0, n)
		for ci, cc := range allClauses {
			evals++
			if cc.baseStatus != LogicApplicable || withdrawn[cc.owner] || (blocked != nil && blocked[cc.owner]) ||
				(cleanOnly && (ownFenced[cc.owner] || cc.fencedObs)) {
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
					if !grounded[owner] && !withdrawn[owner] && (blocked == nil || !blocked[owner]) &&
						(!cleanOnly || !ownFenced[owner]) {
						grounded[owner] = true
						queue = append(queue, owner)
					}
				}
			}
		}
		return grounded
	}

	hasClauseMode := func(itemIdx int, valid []bool, cleanOnly bool) bool {
		if cleanOnly && ownFenced[itemIdx] {
			return false
		}
		for _, ci := range itemClauses[itemIdx] {
			evals++
			cc := allClauses[ci]
			if cc.baseStatus != LogicApplicable || (cleanOnly && cc.fencedObs) {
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

	// Group non-withdrawn, non-ownFenced conflict-participating items by ClaimKey.
	// L2-P6-06: an item whose OWN write session is fenced (ownFenced[i]) is excluded from
	// effective conflict checks; an item with clean write session + mixed clauses can still
	// contest via its purely clean clauses while remaining PrivacyWithheld (Usable=false) itself.
	cVal := make([]string, n)
	cRank := make([]int, n)
	cValidTime := make([]knowledge.ValidTime, n)
	byKey := map[string][]int{}
	keyHasBoundedTime := map[string]bool{}
	for i, id := range g.order {
		if withdrawn[i] || ownFenced[i] {
			continue
		}
		it := g.items[id]
		if val, ok := itemClaimValue(it); ok {
			cVal[i] = val
			cRank[i] = it.EvidenceRank
			cValidTime[i] = it.ValidTime
			if !it.ValidTime.From.IsZero() || !it.ValidTime.Until.IsZero() {
				keyHasBoundedTime[it.ClaimKey] = true
			}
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

	// Standard Van Gelder (1991) / Dung (1995) unilateral anti-monotone defeat operator Phi_std(M)
	// (fixes L2-P6-05 unnecessary conservatism on OPUS-ECA-37 & 79.7% unique-model misses,
	// L2-P6-10 math.MinInt sentinel bug, and L2-P6-02(b) ValidTime overlap parity):
	// u ∈ Phi_std(M) iff exists a cleanly supported opposing party v on same ClaimKey with
	// cVal[v] != cVal[u], cRank[v] >= cRank[u], and overlapping ValidTime.
	// Binary stable models are 100% bijective with the previous bilateral operator while 3-valued
	// alternating iteration is strictly simpler and tighter.
	phiFromGrounded := func(validClean []bool) ([]bool, int) {
		attacked := make([]bool, n)
		count := 0
		for _, k := range activeKeys {
			idxs := byKey[k]
			if keyHasBoundedTime[k] {
				// Exact pairwise check when any item on key k carries a bounded ValidTime window.
				sup := make([]int, 0, len(idxs))
				for _, v := range idxs {
					if hasClauseMode(v, validClean, true) {
						sup = append(sup, v)
					}
				}
				if len(sup) == 0 {
					continue
				}
				for _, u := range idxs {
					for _, v := range sup {
						evals++
						if cVal[v] != cVal[u] && cRank[v] >= cRank[u] && cValidTime[v].Overlaps(cValidTime[u]) {
							attacked[u] = true
							count++
							break
						}
					}
				}
				continue
			}

			// Fast O(|idxs|) path when all items on key k have unbounded ValidTime.
			hasTop1 := false
			top1Rank := 0
			top1Val := ""
			hasTop2 := false
			top2Rank := 0
			for _, i := range idxs {
				if !hasClauseMode(i, validClean, true) {
					continue
				}
				r := cRank[i]
				val := cVal[i]
				if !hasTop1 {
					hasTop1 = true
					top1Rank = r
					top1Val = val
				} else if val == top1Val {
					if r > top1Rank {
						top1Rank = r
					}
				} else {
					if r > top1Rank {
						hasTop2 = true
						top2Rank = top1Rank
						top1Rank = r
						top1Val = val
					} else if !hasTop2 || r > top2Rank {
						hasTop2 = true
						top2Rank = r
					}
				}
			}
			if !hasTop1 {
				continue
			}
			for _, i := range idxs {
				var hasOpp bool
				var oppRank int
				if cVal[i] == top1Val {
					hasOpp = hasTop2
					oppRank = top2Rank
				} else {
					hasOpp = true
					oppRank = top1Rank
				}
				if hasOpp && oppRank >= cRank[i] {
					attacked[i] = true
					count++
				}
			}
		}
		return attacked, count
	}

	// Standard 3-valued Well-Founded Alternating Fixed Point (Van Gelder 1991/1993):
	//   L_0 = ∅, U_1 = Phi_std(G_clean(∅))
	//   L_t = Phi_std(G_clean(U_t)), U_{t+1} = Phi_std(G_clean(L_t))
	g0Clean := groundMode(nil, true)
	U, uCount := phiFromGrounded(g0Clean)
	L := make([]bool, n)
	rounds := 0

	if uCount > 0 {
		for {
			rounds++
			mustGClean := groundMode(U, true)
			nextL, _ := phiFromGrounded(mustGClean)
			mayGClean := groundMode(nextL, true)
			nextU, _ := phiFromGrounded(mayGClean)
			if slices.Equal(nextL, nextU) {
				L, U = nextL, nextU
				break
			}
			if slices.Equal(nextL, L) && slices.Equal(nextU, U) {
				L, U = nextL, nextU
				break
			}
			L, U = nextL, nextU
		}
	}

	// Evaluate final logical applicability & optimistic support orthogonally to PrivacyStatus (Owner principle #7):
	// PrivacyWithheld items still get Usable=false at verdict construction regardless of logical state.
	mustFinal := groundMode(U, false)
	mayFinal := groundMode(L, false)

	undecidedCount := 0
	for i := range n {
		if U[i] && !L[i] && hasClauseMode(i, mayFinal, false) {
			undecidedCount++
		}
	}
	graphHasUndecided := undecidedCount > 0

	// Terminal logical classification at fixed point (L*, U*):
	// An item is LogicConflicted iff defeated in U* AND optimistically supportable in mayFinal=G(L*).
	// Unsupportable/stale items fall through to LogicUnknown -> Pass 2 LogicStale.
	logic := make([]LogicalStatus, n)
	for i := range n {
		switch {
		case withdrawn[i]:
			logic[i] = LogicWithdrawn
		case !hasAnyJust[i]:
			logic[i] = LogicUnsupported
		case U[i] && hasClauseMode(i, mayFinal, false):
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

	// Pass 3 (Closed-world ContestedUnverified annotation — P5-L2-03 / L2-P6-10 / L2-P6-02(b) / P7-L2-02):
	// Annotate any Applicable item that has a non-fenced LogicUnknown opposing party of >= EvidenceRank
	// (with overlapping ValidTime and at least one non-fenced-obs, non-withheld-dep, non-stale clause).
	hasCleanNonStaleClause := func(itemIdx int) bool {
		if ownFenced[itemIdx] {
			return false
		}
		for _, ci := range itemClauses[itemIdx] {
			if clauseStale[ci] || allClauses[ci].fencedObs {
				continue
			}
			depWithheld := false
			for _, d := range allClauses[ci].itemDeps {
				if priv[d] == PrivacyWithheld {
					depWithheld = true
					break
				}
			}
			if !depWithheld {
				return true
			}
		}
		return false
	}
	contestedUnverified := make([]bool, n)
	for _, k := range activeKeys {
		idxs := byKey[k]
		if keyHasBoundedTime[k] {
			var unk []int
			for _, i := range idxs {
				if logic[i] == LogicUnknown && hasCleanNonStaleClause(i) {
					unk = append(unk, i)
				}
			}
			if len(unk) == 0 {
				continue
			}
			for _, i := range idxs {
				if logic[i] != LogicApplicable {
					continue
				}
				for _, u := range unk {
					if cVal[u] != cVal[i] && cRank[u] >= cRank[i] && cValidTime[u].Overlaps(cValidTime[i]) {
						contestedUnverified[i] = true
						break
					}
				}
			}
			continue
		}
		hasTop1 := false
		unkTop1Rank := 0
		unkTop1Val := ""
		hasTop2 := false
		unkTop2Rank := 0
		for _, i := range idxs {
			if logic[i] != LogicUnknown || !hasCleanNonStaleClause(i) {
				continue
			}
			r := cRank[i]
			val := cVal[i]
			if !hasTop1 {
				hasTop1 = true
				unkTop1Rank = r
				unkTop1Val = val
			} else if val == unkTop1Val {
				if r > unkTop1Rank {
					unkTop1Rank = r
				}
			} else {
				if r > unkTop1Rank {
					hasTop2 = true
					unkTop2Rank = unkTop1Rank
					unkTop1Rank = r
					unkTop1Val = val
				} else if !hasTop2 || r > unkTop2Rank {
					hasTop2 = true
					unkTop2Rank = r
				}
			}
		}
		if !hasTop1 {
			continue
		}
		for _, i := range idxs {
			if logic[i] != LogicApplicable {
				continue
			}
			var hasOpp bool
			var oppRank int
			if cVal[i] == unkTop1Val {
				hasOpp = hasTop2
				oppRank = unkTop2Rank
			} else {
				hasOpp = true
				oppRank = unkTop1Rank
			}
			if hasOpp && oppRank >= cRank[i] {
				contestedUnverified[i] = true
			}
		}
	}

	// Pass 4 (Tarjan SCC + Bitset Topological DP for BOTH session & item graphs — L2-P6-04):
	// Complexity is honestly O((S + E_S + n + E)*W + sum_i |EffectiveSources(i)|), where W = ceil(|S|/64).
	// All bitset word ops and slice materializations are counted in evals.
	// When maxSessions > 0 or maxClosureEntries > 0 (production EvalWithExposureGate), fail closed
	// with ErrResourceLimitExceeded BEFORE allocating unbounded arena memory.
	effectiveSourcesByItem, closureEvals, cerr := computeEffectiveSourcesBounded(n, directItemSrcs, allItemRefs, snap.SessionDerivedFrom, maxSessions, maxClosureEntries)
	evals += closureEvals
	if cerr != nil {
		return nil, evals, cerr
	}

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
	return out, evals, nil
}

// tarjanSCC computes strongly connected components of a directed graph (0..n-1, adj) iteratively.
// Components are emitted in dependency-first topological order: if u -> v across distinct SCCs,
// comp[v] < comp[u], enabling a single forward DP sweep.
func tarjanSCC(n int, adj [][]int) (comp []int, sccMembers [][]int, edgeVisits int) {
	index := make([]int, n)
	lowlink := make([]int, n)
	onStack := make([]bool, n)
	comp = make([]int, n)
	for i := range n {
		index[i] = -1
		comp[i] = -1
	}
	var tarjanStack []int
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
			edges := adj[u]
			if top.edgePos < len(edges) {
				v := edges[top.edgePos]
				top.edgePos++
				edgeVisits++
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
	return comp, sccMembers, edgeVisits
}

// computeEffectiveSources computes the exact sorted transitive session provenance closure
// (including snap.SessionDerivedFrom ancestors) for every item using iterative Tarjan SCC
// condensation + flat-slab bitset DP on BOTH the session graph and the item graph (fixing L2-P6-04).
//
// Performance contract (redefined honestly in 09-belief-revision.md Theorem 4):
//   - Bitset closure time/space: O((S + E_S + n + E) * W) where W = ceil(|S|/64).
//   - Materializing per-item EffectiveSources []string: O(sum_c |EffSrc(c)|) <= O(n * |S|)
//     allocated in one contiguous arena (reusing identical child slices in O(1)).
//   - Linear in n when |S| = O(1) (e.g., Core MaxRevokeSessions = 256 => W <= 4);
//     explicitly output-sensitive O(n * |S|) when |S| = Theta(n).
//   - All word loops and materialized string elements are counted honestly in evals.
func computeEffectiveSourcesBounded(n int, directItemSrcs [][]string, allItemRefs [][]int, derivedFrom map[string][]string, maxSessions, maxClosureEntries int) ([][]string, int, error) {
	evals := 0
	// 1. Collect all reachable session IDs across items and derivedFrom edges.
	sessSet := map[string]bool{}
	var sessQueue []string
	for i := range n {
		for _, sid := range directItemSrcs[i] {
			if sid != "" && !sessSet[sid] {
				sessSet[sid] = true
				sessQueue = append(sessQueue, sid)
				if maxSessions > 0 && len(sessQueue) > maxSessions {
					return nil, evals, fmt.Errorf("%w: reachable sessions > %d", ErrResourceLimitExceeded, maxSessions)
				}
			}
		}
	}
	for head := 0; head < len(sessQueue); head++ {
		for _, p := range derivedFrom[sessQueue[head]] {
			evals++
			if p != "" && !sessSet[p] {
				sessSet[p] = true
				sessQueue = append(sessQueue, p)
				if maxSessions > 0 && len(sessQueue) > maxSessions {
					return nil, evals, fmt.Errorf("%w: reachable sessions > %d", ErrResourceLimitExceeded, maxSessions)
				}
			}
		}
	}
	numSess := len(sessQueue)
	if numSess == 0 {
		res := make([][]string, n)
		empty := []string{}
		for i := range n {
			res[i] = empty
			evals++
		}
		return res, evals, nil
	}

	slices.Sort(sessQueue)
	sessToIdx := make(map[string]int, numSess)
	for idx, sid := range sessQueue {
		sessToIdx[sid] = idx
	}
	words := (numSess + 63) / 64

	// 2. Tarjan SCC condensation + topological bitset DP over the session derivation graph
	// (fixes L2-P6-04 O(S^2) per-session BFS on derived chains -> O((S + E_S) * W)).
	sessAdj := make([][]int, numSess)
	for si, sid := range sessQueue {
		for _, p := range derivedFrom[sid] {
			if pIdx, ok := sessToIdx[p]; ok {
				sessAdj[si] = append(sessAdj[si], pIdx)
			}
		}
	}
	sessComp, sessSCCMembers, sessEdgeVisits := tarjanSCC(numSess, sessAdj)
	evals += sessEdgeVisits
	numSessSCC := len(sessSCCMembers)
	sessSCCBits := make([]uint64, numSessSCC*words)
	for cid := 0; cid < numSessSCC; cid++ {
		b := sessSCCBits[cid*words : (cid+1)*words]
		for _, si := range sessSCCMembers[cid] {
			b[si/64] |= 1 << (uint(si) % 64)
			for _, pIdx := range sessAdj[si] {
				depC := sessComp[pIdx]
				if depC == cid {
					continue
				}
				depB := sessSCCBits[depC*words : (depC+1)*words]
				for w := 0; w < words; w++ {
					b[w] |= depB[w]
				}
				evals += words
			}
		}
	}

	// 3. Tarjan SCC condensation + topological bitset DP over the item dependency graph.
	comp, sccMembers, itemEdgeVisits := tarjanSCC(n, allItemRefs)
	evals += itemEdgeVisits

	numSCC := len(sccMembers)
	sccBitsFlat := make([]uint64, numSCC*words)
	sccReusedChild := make([]int, numSCC)
	sccPopCount := make([]int, numSCC)
	totalMaterialized := 0

	for cid := 0; cid < numSCC; cid++ {
		sccReusedChild[cid] = -1
		b := sccBitsFlat[cid*words : (cid+1)*words]
		for _, u := range sccMembers[cid] {
			for _, sid := range directItemSrcs[u] {
				if si, ok := sessToIdx[sid]; ok {
					sc := sessSCCBits[sessComp[si]*words : (sessComp[si]+1)*words]
					for w := 0; w < words; w++ {
						b[w] |= sc[w]
					}
					evals += words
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
				if matchedChild == -1 {
					matchedChild = depC
				} else if matchedChild != depC {
					multipleChildren = true
				}
				depBits := sccBitsFlat[depC*words : (depC+1)*words]
				for w := 0; w < words; w++ {
					b[w] |= depBits[w]
				}
				evals += words
			}
		}
		pop := 0
		for w := 0; w < words; w++ {
			pop += bits.OnesCount64(b[w])
		}
		sccPopCount[cid] = pop
		if pop == 0 {
			continue
		}
		if matchedChild != -1 && !multipleChildren && sccPopCount[matchedChild] == pop &&
			slices.Equal(b, sccBitsFlat[matchedChild*words:(matchedChild+1)*words]) {
			evals += words
			sccReusedChild[cid] = matchedChild
			continue
		}
		totalMaterialized += pop
		if maxClosureEntries > 0 && totalMaterialized > maxClosureEntries {
			return nil, evals, fmt.Errorf("%w: effective source closure entries %d > %d", ErrResourceLimitExceeded, totalMaterialized, maxClosureEntries)
		}
	}

	// 4. Materialize all distinct non-reused SCC slices from a single contiguous arena
	// (eliminates O(N log N) slice-doubling heap churn and counts exact output work in evals).
	arena := make([]string, totalMaterialized)
	arenaPos := 0
	sccSlices := make([][]string, numSCC)
	emptySlice := []string{}

	for cid := 0; cid < numSCC; cid++ {
		if sccPopCount[cid] == 0 {
			sccSlices[cid] = emptySlice
			continue
		}
		if child := sccReusedChild[cid]; child != -1 {
			sccSlices[cid] = sccSlices[child]
			continue
		}
		start := arenaPos
		b := sccBitsFlat[cid*words : (cid+1)*words]
		for w := 0; w < words; w++ {
			word := b[w]
			for word != 0 {
				tz := bits.TrailingZeros64(word)
				arena[arenaPos] = sessQueue[w*64+tz]
				arenaPos++
				word &= word - 1
			}
		}
		sccSlices[cid] = arena[start:arenaPos:arenaPos]
		evals += arenaPos - start
	}

	out := make([][]string, n)
	for i := range n {
		out[i] = sccSlices[comp[i]]
	}
	return out, evals, nil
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
