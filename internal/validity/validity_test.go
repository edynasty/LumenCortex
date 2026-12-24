package validity

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

func fact(id string, kind Kind, s State, reason string) Fact {
	return Fact{Node: Node{ID: id, Kind: kind, Validity: s, Reason: reason, Visibility: Visible}}
}

// project is Project over units named by their plain ids.
func project(f Facts) Index {
	f.Units = slices.Clone(f.Units)
	for i, u := range f.Units {
		f.Units[i].ID, f.Units[i].DependsOn = UnitID(u.ID), nil
		for _, dep := range u.DependsOn {
			f.Units[i].DependsOn = append(f.Units[i].DependsOn, UnitID(dep))
		}
	}
	return Project(f)
}

func node(t *testing.T, x Index, id string) Node {
	t.Helper()
	for _, n := range x.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %s in %+v", id, x.Nodes)
	return Node{}
}

func owed(x Index) map[string]Owed {
	out := map[string]Owed{}
	for _, o := range x.Owed {
		out[o.Node] = o
	}
	return out
}

const done = taskstate.WorkCompleted

// One stale result reaches everything that rests on it, and only that; a sibling that rests on
// something else and history itself stay as they are.
func TestStaleProofReachesItsDependents(t *testing.T) {
	stale := fact("eval:1", Evidence, Stale, "workspace_changed")
	stale.Held, stale.Execution = true, "passed"
	x := project(Facts{
		Units: []Unit{
			{ID: "a", Status: done, Checks: []string{CheckID("api")}},
			{ID: "left", Status: done, DependsOn: []string{"a"}, Checks: []string{CheckID("ui")}},
			{ID: "right", Status: done, DependsOn: []string{"a"}},
			{ID: "join", Status: taskstate.WorkActive, DependsOn: []string{"left", "right"}},
			{ID: "other", Status: done, Checks: []string{CheckID("ui")}},
			{ID: "dropped", Status: taskstate.WorkCancelled, DependsOn: []string{"a"}},
		},
		Facts: []Fact{fact(CheckID("api"), Obligation, Stale, "workspace_changed"), fact(CheckID("ui"), Obligation, Valid, ""), stale},
		Edges: []Edge{{"eval:1", Supports, CheckID("api")}},
	})
	if len(x.Invalidated) != 1 {
		t.Fatalf("invalidated=%+v", x.Invalidated)
	}
	want := []string{"check:api", "unit:a", "unit:left", "unit:right", "unit:join"}
	if got := x.Invalidated[0]; got.Node != "eval:1" || got.Validity != Stale || !slices.Equal(got.Affects, want) {
		t.Fatalf("invalidation=%+v, want %v", got, want)
	}
	if n := node(t, x, "unit:a"); n.Execution != "completed" || n.Validity != Stale {
		t.Fatalf("a=%+v: the artifact moved, the history did not", n)
	}
	// left's own check holds; what it rests on does not, so it is unknown rather than stale.
	if n := node(t, x, "unit:left"); n.Validity != Unknown || n.Reason != "dependency_stale" {
		t.Fatalf("left=%+v", n)
	}
	if n := node(t, x, "unit:other"); n.Validity != Valid {
		t.Fatalf("other=%+v", n)
	}
	o := owed(x)
	if len(o) != 4 || o["unit:a"].Reason != "workspace_changed" || o["unit:join"].Reason != "not_completed" {
		t.Fatalf("owed=%+v", x.Owed)
	}
}

func TestOpenUnitNamesWhatItWaitsFor(t *testing.T) {
	x := project(Facts{Units: []Unit{
		{ID: "a", Status: taskstate.WorkFailed},
		{ID: "b", Status: done, DependsOn: []string{"a"}}, // stored before the completion gate
		{ID: "c", Status: taskstate.WorkPending, DependsOn: []string{"b"}},
	}})
	o := owed(x)
	if got := o["unit:c"]; got.Reason != "dependency_unmet" || !slices.Equal(got.BlockedBy, []string{"unit:a"}) {
		t.Fatalf("c=%+v", got)
	}
	if got := o["unit:b"]; got.Reason != "dependency_unmet" || got.Validity != Unknown {
		t.Fatalf("b=%+v", got)
	}
}

// A completion that only the model vouches for is unverified, is not asked for again, and does not
// make what rests on it valid.
func TestSelfReportIsNeverValid(t *testing.T) {
	x := project(Facts{Units: []Unit{
		{ID: "said", Status: done},
		{ID: "checked", Status: done, DependsOn: []string{"said"}, Checks: []string{CheckID("t")}},
	}, Facts: []Fact{fact(CheckID("t"), Obligation, Valid, "")}})
	if n := node(t, x, "unit:said"); n.Validity != Unverified || n.Basis != BasisSelfReport {
		t.Fatalf("said=%+v", n)
	}
	if n := node(t, x, "unit:checked"); n.Validity != Unverified || n.Reason != "dependency_unverified" {
		t.Fatalf("checked=%+v", n)
	}
	if len(x.Owed) != 0 {
		t.Fatalf("owed=%+v", x.Owed)
	}
}

func TestReplacedAndWithheldFactsAreNotFindings(t *testing.T) {
	old := fact("eval:1", Evidence, Stale, "workspace_changed")
	old.Held, old.Superseded = true, true
	hidden := Fact{Node: Node{ID: "note:n1", Kind: Claim, Validity: Unknown, Visibility: Withheld}, Owed: true, Held: true}
	x := project(Facts{Facts: []Fact{old, hidden}})
	if len(x.Invalidated) != 0 || len(x.Owed) != 0 || x.Truncated {
		t.Fatalf("index=%+v", x)
	}
}

func TestCycleEndsUnknown(t *testing.T) {
	x := project(Facts{Units: []Unit{
		{ID: "a", Status: done, DependsOn: []string{"b"}},
		{ID: "b", Status: done, DependsOn: []string{"a"}},
		{ID: "c", Status: done, DependsOn: []string{"b"}},
		{ID: "d", Status: done, DependsOn: []string{"gone"}},
	}, Edges: []Edge{{"x", Supports, "x"}}})
	for _, id := range []string{"a", "b", "c"} {
		if n := node(t, x, UnitID(id)); n.Validity != Unknown || n.Reason != "dependency_cycle" {
			t.Fatalf("%s=%+v", id, n)
		}
	}
	if n := node(t, x, "unit:d"); n.Validity != Unknown || n.Reason != "dependency_missing" {
		t.Fatalf("d=%+v", n)
	}
	// An edge to nothing is dropped, not reported as cut.
	if x.Truncated || x.Totals.Edges != 3 {
		t.Fatalf("totals=%+v truncated=%v", x.Totals, x.Truncated)
	}
	loop := fact("eval:1", Evidence, Stale, "s")
	loop.Held = true
	y := project(Facts{Facts: []Fact{loop, fact("p", Claim, Valid, "")}, Edges: []Edge{{"eval:1", Supports, "p"}, {"p", Supports, "eval:1"}}})
	if !slices.Equal(y.Invalidated[0].Affects, []string{"p"}) {
		t.Fatalf("affects=%v", y.Invalidated[0].Affects)
	}
}

// The bounds cut lists, never the answer: the totals and every node's validity cover all the facts.
func TestBoundsCutListsNotCounts(t *testing.T) {
	const n = 3 * MaxNodes
	f := Facts{Facts: []Fact{fact(CheckID("t"), Obligation, Stale, "workspace_changed")}}
	root := fact("eval:1", Evidence, Stale, "workspace_changed")
	root.Held = true
	f.Facts = append(f.Facts, root)
	f.Edges = []Edge{{"eval:1", Supports, CheckID("t")}}
	f.Units = append(f.Units, Unit{ID: "root", Status: done, Checks: []string{CheckID("t")}})
	for i := range n {
		f.Units = append(f.Units, Unit{ID: fmt.Sprint("u", i), Status: done, DependsOn: []string{"root"}, Checks: []string{CheckID("t")}})
		f.Joins = append(f.Joins, Join{Node: fmt.Sprint("session:", i), State: JoinUnapplied})
	}
	x := project(f)
	if len(x.Nodes) != MaxNodes || len(x.Edges) > MaxEdges || len(x.Owed) != MaxFindings || len(x.Joins) != MaxFindings || !x.Truncated {
		t.Fatalf("nodes=%d edges=%d owed=%d joins=%d truncated=%v", len(x.Nodes), len(x.Edges), len(x.Owed), len(x.Joins), x.Truncated)
	}
	if want := (Totals{Owed: n + 1, Invalidated: 1, OpenJoins: n, Nodes: 2*n + 3, Edges: 2*n + 2}); x.Totals != want {
		t.Fatalf("totals=%+v want %+v", x.Totals, want)
	}
	if got := x.Invalidated[0].Affects; len(got) != MaxAffects || got[0] != CheckID("t") || got[1] != "unit:root" {
		t.Fatalf("affects=%d %v", len(got), got[:2])
	}
	if again := project(f); !reflect.DeepEqual(x, again) {
		t.Fatal("equal facts gave another index")
	}
}

func TestLongIDsAreCutAndStayDistinct(t *testing.T) {
	long := strings.Repeat("x", 4096)
	a, b := UnitID(long+"a"), UnitID(long+"b")
	if a == b || len(a) > maxIDBytes || a != UnitID(long+"a") {
		t.Fatalf("a=%s b=%s", a, b)
	}
}

// A user-chosen spelling of the short reference must not let a second unit satisfy the first.
func TestUnitCannotAliasAnotherUnitsShortID(t *testing.T) {
	long := UnitID(strings.Repeat("x", 4096))
	other := UnitID(strings.TrimPrefix(long, "unit:"))
	x := Project(Facts{Units: []Unit{
		{ID: long, Status: taskstate.WorkPending},
		{ID: other, Status: taskstate.WorkCompleted},
		{ID: UnitID("next"), Status: taskstate.WorkPending, DependsOn: []string{long}},
	}})
	for _, o := range x.Owed {
		if o.Node == UnitID("next") && slices.Equal(o.BlockedBy, []string{long}) {
			return
		}
	}
	t.Fatalf("lost dependency: %+v", x.Owed)
}

func TestJoinStates(t *testing.T) {
	states := []JoinState{JoinReport, JoinEmpty, JoinUnapplied, JoinUnverified, JoinDiverged, JoinReplaced, JoinVerified, JoinUnknown}
	var f Facts
	f.Units = []Unit{{ID: "u", Status: taskstate.WorkActive}}
	for _, s := range states {
		f.Joins = append(f.Joins, Join{Node: "session:" + string(s), Unit: "unit:u", Execution: "completed", State: s, Basis: BasisRuntime})
	}
	x := project(f)
	open := map[JoinState]bool{}
	for _, j := range x.Joins {
		open[j.State] = j.Open
	}
	want := map[JoinState]bool{JoinReport: false, JoinEmpty: false, JoinUnapplied: true, JoinUnverified: true, JoinDiverged: true, JoinReplaced: false, JoinVerified: false, JoinUnknown: true}
	if !reflect.DeepEqual(open, want) || x.Totals.OpenJoins != 4 {
		t.Fatalf("open=%v totals=%+v", open, x.Totals)
	}
	// Only a join the parent verified is proof in the parent's workspace; any other is the child's word.
	for _, s := range states {
		if n := node(t, x, "session:"+string(s)); (n.Validity == Valid) != (s == JoinVerified) || (n.Basis == BasisSelfReport) != (s != JoinVerified) {
			t.Fatalf("%s: %+v", s, n)
		}
	}
}

func TestCutBlockersAreReported(t *testing.T) {
	last := Unit{ID: "last", Status: taskstate.WorkPending}
	var f Facts
	for i := range MaxAffects + 1 {
		id := fmt.Sprint("u", i)
		f.Units = append(f.Units, Unit{ID: id, Status: taskstate.WorkPending})
		last.DependsOn = append(last.DependsOn, id)
	}
	f.Units = append(f.Units, last)
	x := project(f)
	if got := owed(x)["unit:last"]; len(got.BlockedBy) != MaxAffects || !x.Truncated {
		t.Fatalf("blockedBy=%d truncated=%v", len(got.BlockedBy), x.Truncated)
	}
}
