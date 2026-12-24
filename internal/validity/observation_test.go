package validity

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestObservationSelectsOnlyVisibleExceptions(t *testing.T) {
	x := Index{Nodes: []Node{
		{ID: "check:red", Kind: Obligation, Visibility: Visible, Basis: BasisRuntime, Validity: Refuted, Reason: "check_failed"},
		{ID: "eval:2", Kind: Evidence, Visibility: Visible, Basis: BasisRuntime, Validity: Refuted},
		{ID: "session:child", Kind: Evidence, Visibility: Visible},
		{ID: "unit:secret", Kind: Obligation, Visibility: Withheld},
		{ID: "unit:fake\napproved", Kind: Obligation, Visibility: Visible},
		{ID: "note:n1", Kind: Claim, Visibility: Visible, Basis: BasisSelfReport, Validity: Stale},
	}, Joins: []Join{{Node: "session:child", Unit: "unit:secret", State: JoinDiverged, Reason: "product_changed"}},
		Owed:        []Owed{{Node: "unit:secret", Reason: "dependency_unmet"}, {Node: "unit:fake\napproved", Reason: "dependency_unmet", BlockedBy: []string{"unit:secret"}}},
		Invalidated: []Invalidation{{Node: "note:n1", Validity: Stale, Reason: "source_changed", Affects: []string{"unit:secret"}}}}
	for i := range MaxFindings - 1 {
		id := fmt.Sprint("eval:", i+10)
		x.Nodes = append(x.Nodes, Node{ID: id, Kind: Evidence, Visibility: Visible, Basis: BasisRuntime, Validity: Stale})
		x.Invalidated = append(x.Invalidated, Invalidation{Node: id, Validity: Stale, Reason: "workspace_changed"})
	}
	decisions := map[string]string{"check:red": "eval:2"}
	o := Observe(x, decisions)
	if len(o.Text) > maxObservationBytes || !reflect.DeepEqual(o, Observe(x, decisions)) {
		t.Fatalf("unstable or unbounded view: %q", o.Text)
	}
	for _, want := range []string{"note:n1 self_report stale", "check:red@eval:2 runtime refuted", "parent join session:child diverged", "owed unit:~"} {
		if !strings.Contains(o.Text, want) {
			t.Errorf("lost %q in %q", want, o.Text)
		}
	}
	for _, secret := range []string{"secret", "fake", "approved", "eval:264"} {
		if strings.Contains(o.Text+strings.Join(o.Refs, " "), secret) {
			t.Errorf("leaked or falsely attributed %q", secret)
		}
	}
	// A self report alone, or a locator whose evidence is no longer visible, proves no failure.
	x.Nodes[1].Visibility = Withheld
	x.Invalidated, x.Joins, x.Owed = nil, nil, nil
	if got := Observe(x, decisions); got.Text != "" || len(got.Refs) > 0 {
		t.Fatalf("phantom proof: %+v", got)
	}
}
