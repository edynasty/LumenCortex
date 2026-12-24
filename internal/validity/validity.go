// Package validity derives which of a session's obligations and conclusions still hold. It is a pure
// projection over facts the runtime reads from their owners (Task State, eval_results, child
// relations, the workspace): it stores nothing, runs nothing and reads no model text.
//
// Four node kinds: obligations, claims, artifact versions and evidence. Four relations between them,
// all semantic. Who was exposed to what is a different graph (derived_origins) and never an edge here.
//
// Three axes are never folded into one another. Execution is history: what was recorded, unchanged by
// anything later. Validity is whether that still holds for the current artifact versions. Visibility
// is what the reader may see. A moved artifact makes a proof stale; it neither fails the unit that
// rested on it nor withholds anything.
package validity

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

type Kind string

const (
	Obligation Kind = "obligation"
	Claim      Kind = "claim"
	Artifact   Kind = "artifact"
	Evidence   Kind = "evidence"
)

// State is a node's validity now.
type State string

const (
	// Valid: a runtime verdict or a trusted person's decision, and nothing recorded since has moved
	// what it was decided on. It is not permission to skip a check: the gate decides again.
	Valid State = "valid"
	// Unverified: nothing independent ever decided it.
	Unverified State = "unverified"
	// Unknown: it was decided, but whether the decision still applies cannot be told.
	Unknown State = "unknown"
	// Stale: it was decided on a version that is no longer the current one.
	Stale State = "stale"
	// Refuted: it was decided against on the current version.
	Refuted State = "refuted"
)

// severity orders validity for a conjunction: the worst part decides the whole.
var severity = map[State]int{Valid: 0, Unverified: 1, Unknown: 2, Stale: 3, Refuted: 4}

// Worse reports whether s decides a conjunction with t.
func (s State) Worse(t State) bool { return severity[s] > severity[t] }

type Visibility string

const (
	Visible Visibility = "visible"
	// Withheld: one of the session's own entries derives from a withdrawn source. A claim keeps its id
	// only; an obligation keeps its place, which the session still owes, under an id that says nothing.
	// A withdrawn child session is not a node at all.
	Withheld Visibility = "withheld"
)

// Basis is who decided a node. Text a model wrote is self_report, whatever it cites.
type Basis string

const (
	BasisRuntime    Basis = "runtime"
	BasisAttested   Basis = "attested"
	BasisSelfReport Basis = "self_report"
)

type Relation string

const (
	Requires   Relation = "requires"
	Supports   Relation = "supports"
	Reads      Relation = "reads"
	Supersedes Relation = "supersedes"
)

// Node carries ids, codes and digests, never goals, statements, note text or error text.
type Node struct {
	ID         string     `json:"id"`
	Kind       Kind       `json:"kind"`
	Execution  string     `json:"execution,omitempty"`
	Validity   State      `json:"validity"`
	Visibility Visibility `json:"visibility"`
	Basis      Basis      `json:"basis,omitempty"`
	// Reason is a stable code for a validity other than valid.
	Reason string `json:"reason,omitempty"`
}

type Edge struct {
	From     string   `json:"from"`
	Relation Relation `json:"relation"`
	To       string   `json:"to"`
}

// Fact is a node its owner already classified.
type Fact struct {
	Node
	// Owed: the session must have it valid before it is finished.
	Owed bool
	// Held: it passed, was confirmed or was current when it was recorded.
	Held bool
	// Superseded: a later decision holds on the current version in its place, so nothing rests on it.
	Superseded bool
}

// Unit is a work unit as Task State holds it. Its ids are node ids: UnitID, or an opaque one for a
// withheld unit, and CheckID.
type Unit struct {
	ID        string
	Status    taskstate.WorkUnitStatus
	DependsOn []string
	// Checks are what the unit completes on.
	Checks   []string
	Withheld bool
}

// Cut names the versions of the session's own authorities one projection read. Children are read live:
// a Join carries its child's status.
type Cut struct {
	StateVersion int64 `json:"stateVersion"`
	// EndedEvals is how many of the session's check results have ended their episode.
	EndedEvals    int64 `json:"endedEvals"`
	ApprovalEpoch int64 `json:"approvalEpoch"`
	// UnknownEffectAt is when the session last finished work with an unknown effect (Unix milliseconds,
	// session.UnknownEffectAt), 0 for none.
	UnknownEffectAt int64 `json:"unknownEffectAt,omitempty"`
	// Workspace is an opaque digest of the workspace state, "" when it could not be fingerprinted.
	Workspace string `json:"workspace,omitempty"`
}

// Owed is an obligation the session has not met.
type Owed struct {
	Node     string `json:"node"`
	Validity State  `json:"validity"`
	Reason   string `json:"reason"`
	// BlockedBy are the units that must complete first.
	BlockedBy []string `json:"blockedBy,omitempty"`
}

// Invalidation is a conclusion or proof that held once and does not hold now.
type Invalidation struct {
	Node     string `json:"node"`
	Validity State  `json:"validity"`
	Reason   string `json:"reason"`
	// Affects are the nodes that rest on it, nearest first: what it supports, then what requires that.
	Affects []string `json:"affects,omitempty"`
}

// JoinState is where a finished child's product stands in the parent's current workspace.
type JoinState string

const (
	// JoinReport: a read-only child returned text; there is nothing to apply.
	JoinReport JoinState = "report_only"
	// JoinEmpty: the child changed no file.
	JoinEmpty JoinState = "no_product"
	// JoinUnapplied: some of its commits or files are not in the parent's workspace.
	JoinUnapplied JoinState = "unapplied"
	// JoinUnverified: the product is in the parent's workspace, and no parent check covers the
	// workspace as it is now.
	JoinUnverified JoinState = "unverified"
	// JoinDiverged: applied, but the parent's files are no longer the ones the child produced, and no
	// parent check covers them.
	JoinDiverged JoinState = "diverged"
	// JoinReplaced: as diverged, and the parent's checks pass on the files as they are now. That proves
	// the parent's version, not the child's product.
	JoinReplaced JoinState = "replaced"
	// JoinVerified: the product is in the parent's workspace as the child left it, and the parent's
	// checks pass there now.
	JoinVerified JoinState = "verified"
	JoinUnknown  JoinState = "unknown"
)

// Join is one finished child session. Its own passing checks prove its worktree, never the parent's.
type Join struct {
	Node string `json:"node"`
	// Unit is the work unit the child was assigned, "" for none.
	Unit      string    `json:"unit,omitempty"`
	Execution string    `json:"execution"`
	State     JoinState `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	// Basis is who decided the parent's checks a verified join rests on; any other is the child's word.
	Basis Basis `json:"basis"`
	// Open: the parent still has to apply the product or verify what is in its place.
	Open bool `json:"open"`
}

func (s JoinState) open() bool {
	return s != JoinReport && s != JoinEmpty && s != JoinReplaced && s != JoinVerified
}

// validity is what the join says about the child's result in the parent's workspace.
func (s JoinState) validity() State {
	switch s {
	case JoinVerified:
		return Valid
	case JoinDiverged, JoinReplaced:
		return Stale
	case JoinUnknown:
		return Unknown
	}
	return Unverified
}

// Totals count the whole answer, including what the bounds cut from the lists.
type Totals struct {
	Owed        int `json:"owed"`
	Invalidated int `json:"invalidated"`
	OpenJoins   int `json:"openJoins"`
	Nodes       int `json:"nodes"`
	Edges       int `json:"edges"`
}

// Bounds of one index. Validity is always computed over every fact; only the output is cut.
const (
	MaxNodes    = 512
	MaxEdges    = 1024
	MaxFindings = 256
	MaxAffects  = 64
)

// Index answers what the session still owes, what stopped holding and which children are not joined.
type Index struct {
	SessionID   string         `json:"sessionId"`
	Cut         Cut            `json:"cut"`
	Owed        []Owed         `json:"owed"`
	Invalidated []Invalidation `json:"invalidated"`
	Joins       []Join         `json:"joins"`
	Nodes       []Node         `json:"nodes"`
	Edges       []Edge         `json:"edges"`
	Totals      Totals         `json:"totals"`
	// Truncated: a list was cut; Totals has the full counts.
	Truncated bool `json:"truncated"`
}

// Facts are everything one projection reads. Every slice is in a stable order chosen by its owner; the
// index keeps it, so equal facts give an equal index.
type Facts struct {
	SessionID string
	Cut       Cut
	Units     []Unit
	Facts     []Fact
	Joins     []Join
	Edges     []Edge
}

const maxIDBytes = 160

// ID is a node id: a kind prefix and its owner's id. A model may choose a unit id of any length, so a
// long one is cut and keeps its digest. Reserve the digest namespace even for short user input.
func ID(kind, id string) string {
	out := kind + ":" + id
	if len(out) <= maxIDBytes && (len(id) == 0 || id[0] != '~') {
		return out
	}
	sum := sha256.Sum256([]byte(id))
	return kind + ":~" + hex.EncodeToString(sum[:])
}

func UnitID(id string) string  { return ID("unit", id) }
func CheckID(id string) string { return ID("check", id) }

// Project derives the index.
func Project(f Facts) Index {
	facts := make(map[string]Fact, len(f.Facts))
	for _, fact := range f.Facts {
		facts[fact.ID] = fact
	}
	units, waits := projectUnits(f.Units, facts)

	edges := make([]Edge, 0, len(f.Edges)+2*len(f.Units)+len(f.Joins))
	cancelled := map[string]bool{}
	for _, u := range f.Units {
		if u.Status == taskstate.WorkCancelled {
			cancelled[u.ID] = true
		}
		for _, dep := range u.DependsOn {
			edges = append(edges, Edge{u.ID, Requires, dep})
		}
		for _, check := range u.Checks {
			edges = append(edges, Edge{u.ID, Requires, check})
		}
	}
	edges = append(edges, f.Edges...)

	out := Index{SessionID: f.SessionID, Cut: f.Cut, Owed: []Owed{}, Invalidated: []Invalidation{},
		Joins: []Join{}, Nodes: []Node{}, Edges: []Edge{}}
	nodes := make([]Node, 0, len(units)+len(f.Facts)+len(f.Joins))
	nodes = append(nodes, units...)
	for i, n := range units {
		u := f.Units[i]
		// Completed on the model's word alone is not owed again: it never had proof, and its node says so.
		switch {
		case u.Status == taskstate.WorkCancelled:
		case len(waits[i]) > 0:
			out.Truncated = out.Truncated || len(waits[i]) > MaxAffects
			out.Owed = append(out.Owed, Owed{Node: n.ID, Validity: n.Validity, Reason: "dependency_unmet", BlockedBy: head(waits[i], MaxAffects)})
		case u.Status != taskstate.WorkCompleted:
			out.Owed = append(out.Owed, Owed{Node: n.ID, Validity: n.Validity, Reason: "not_completed"})
		case n.Validity.Worse(Unverified):
			out.Owed = append(out.Owed, Owed{Node: n.ID, Validity: n.Validity, Reason: n.Reason})
		}
	}
	dependents := reverse(edges, cancelled)
	for _, fact := range f.Facts {
		nodes = append(nodes, fact.Node)
		if fact.Visibility == Withheld {
			continue
		}
		if fact.Owed && fact.Validity != Valid {
			out.Owed = append(out.Owed, Owed{Node: fact.ID, Validity: fact.Validity, Reason: fact.Reason})
		}
		if fact.Held && !fact.Superseded && fact.Validity.Worse(Unverified) {
			affects, cut := closure(fact.ID, dependents)
			out.Truncated = out.Truncated || cut
			out.Invalidated = append(out.Invalidated, Invalidation{Node: fact.ID, Validity: fact.Validity, Reason: fact.Reason, Affects: affects})
		}
	}
	for _, j := range f.Joins {
		if j.Open = j.State.open(); j.State != JoinVerified {
			j.Basis = BasisSelfReport
		}
		if j.Open {
			out.Totals.OpenJoins++
		}
		out.Joins = append(out.Joins, j)
		nodes = append(nodes, Node{ID: j.Node, Kind: Evidence, Execution: j.Execution, Validity: j.State.validity(),
			Visibility: Visible, Basis: j.Basis, Reason: j.Reason})
		if j.Unit != "" {
			edges = append(edges, Edge{j.Node, Supports, j.Unit})
		}
	}

	out.Totals.Owed, out.Totals.Invalidated = len(out.Owed), len(out.Invalidated)
	out.Totals.Nodes = len(nodes)
	out.Nodes = head(nodes, MaxNodes)
	// An edge to something that is not a node (a unit a corrupt state names) is no edge; one to a node
	// the bound cut is counted and left out.
	place := make(map[string]int, len(nodes))
	for i, n := range nodes {
		place[n.ID] = i
	}
	for _, e := range edges {
		from, okFrom := place[e.From]
		to, okTo := place[e.To]
		if !okFrom || !okTo {
			continue
		}
		out.Totals.Edges++
		if from < MaxNodes && to < MaxNodes && len(out.Edges) < MaxEdges {
			out.Edges = append(out.Edges, e)
		}
	}
	out.Truncated = out.Truncated || len(out.Nodes) < len(nodes) || len(out.Edges) < out.Totals.Edges ||
		max(len(out.Owed), len(out.Invalidated), len(out.Joins)) > MaxFindings
	out.Owed, out.Invalidated, out.Joins = head(out.Owed, MaxFindings), head(out.Invalidated, MaxFindings), head(out.Joins, MaxFindings)
	return out
}

// projectUnits derives each unit's validity: the conjunction of the checks it completed on and the
// units it depends on. It also returns what each unit still waits for. A stale or refuted dependency
// leaves its dependent unknown, not stale or refuted: the dependent's own proof may still stand.
func projectUnits(units []Unit, facts map[string]Fact) ([]Node, [][]string) {
	index := make(map[string]int, len(units))
	for i, u := range units {
		index[u.ID] = i
	}
	nodes := make([]Node, len(units))
	for i, u := range units {
		nodes[i] = unitNode(u, facts)
	}

	waits := make([][]string, len(units))
	dependsOn := func(id string) []string {
		if i, ok := index[id]; ok {
			return units[i].DependsOn
		}
		return nil
	}
	completed := func(id string) bool {
		i, ok := index[id]
		return ok && units[i].Status == taskstate.WorkCompleted
	}
	for i, u := range units {
		// A completed unit over completed dependencies waits for nothing itself: a gap deeper down (a
		// state stored before the completion gate) is reported at the unit right above it.
		if u.Status == taskstate.WorkCancelled || u.Status == taskstate.WorkCompleted && !slices.ContainsFunc(u.DependsOn, func(id string) bool { return !completed(id) }) {
			continue
		}
		waits[i] = taskstate.UnmetDependencies(u.ID, dependsOn, completed)
	}

	// Dependencies first. What is left when no unit is ready is on, or behind, a cycle.
	pending := make([]int, len(units))
	above := make([][]int, len(units))
	var ready []int
	for i, u := range units {
		for _, dep := range u.DependsOn {
			if d, ok := index[dep]; ok {
				pending[i]++
				above[d] = append(above[d], i)
			} else {
				worsen(&nodes[i], Unknown, "dependency_missing")
			}
		}
		if pending[i] == 0 {
			ready = append(ready, i)
		}
	}
	for next := 0; next < len(ready); next++ { // ready grows while it is walked
		d := ready[next]
		for _, i := range above[d] {
			if units[i].Status == taskstate.WorkCompleted {
				switch dep := nodes[d].Validity; {
				case units[d].Status != taskstate.WorkCompleted:
					worsen(&nodes[i], Unknown, "dependency_unmet")
				case dep == Unverified:
					worsen(&nodes[i], Unverified, "dependency_unverified")
				case dep != Valid:
					worsen(&nodes[i], Unknown, "dependency_"+string(dep))
				}
			}
			if pending[i]--; pending[i] == 0 {
				ready = append(ready, i)
			}
		}
	}
	for i := range units {
		if pending[i] > 0 {
			nodes[i].Validity, nodes[i].Reason = Unknown, "dependency_cycle"
		}
	}
	return nodes, waits
}

// unitNode is a unit's validity on its own checks.
func unitNode(u Unit, facts map[string]Fact) Node {
	n := Node{ID: u.ID, Kind: Obligation, Execution: string(u.Status), Visibility: Visible, Validity: Unverified, Reason: "not_completed"}
	if u.Withheld {
		n.Visibility = Withheld
	}
	if u.Status != taskstate.WorkCompleted {
		return n
	}
	if len(u.Checks) == 0 {
		// Its evidence refs and summary are the model's own words.
		n.Basis, n.Reason = BasisSelfReport, "self_report"
		return n
	}
	n.Validity, n.Basis, n.Reason = Valid, BasisRuntime, ""
	for _, check := range u.Checks {
		fact, ok := facts[check]
		if !ok {
			worsen(&n, Unknown, "check_not_configured")
			continue
		}
		if fact.Basis == BasisAttested {
			n.Basis = BasisAttested
		}
		worsen(&n, fact.Validity, fact.Reason)
	}
	return n
}

func worsen(n *Node, s State, reason string) {
	if s.Worse(n.Validity) {
		n.Validity, n.Reason = s, reason
	}
}

// reverse lists, for each node, what directly rests on it: what it supports and what requires it. A
// cancelled unit rests on nothing.
func reverse(edges []Edge, cancelled map[string]bool) map[string][]string {
	out := map[string][]string{}
	for _, e := range edges {
		switch e.Relation {
		case Supports:
			out[e.From] = append(out[e.From], e.To)
		case Requires:
			if !cancelled[e.From] {
				out[e.To] = append(out[e.To], e.From)
			}
		}
	}
	return out
}

// closure walks the dependents of id breadth first, each once, up to MaxAffects.
func closure(id string, dependents map[string][]string) ([]string, bool) {
	seen := map[string]bool{id: true}
	var out []string
	for at, next := id, 0; ; next++ {
		for _, d := range dependents[at] {
			if seen[d] {
				continue
			}
			if len(out) == MaxAffects {
				return out, true
			}
			seen[d] = true
			out = append(out, d)
		}
		if next == len(out) {
			return out, false
		}
		at = out[next]
	}
}

func head[T any](s []T, n int) []T { return s[:min(len(s), n)] }
