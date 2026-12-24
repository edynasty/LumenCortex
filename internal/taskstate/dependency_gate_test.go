package taskstate

import (
	"slices"
	"strings"
	"testing"
)

func seedUnits(t *testing.T, units ...WorkUnit) *WorkUnitManager {
	t.Helper()
	m := NewWorkUnitManager(nil)
	if err := m.Seed(units); err != nil {
		t.Fatal(err)
	}
	return m
}

func setStatus(t *testing.T, m *WorkUnitManager, id string, path ...WorkUnitStatus) {
	t.Helper()
	for _, s := range path {
		if _, err := m.Update(id, WorkUnitPatch{Status: &s}); err != nil {
			t.Fatalf("%s -> %s: %v", id, s, err)
		}
	}
}

// A dependency gates completion, not exploration: whatever state the dependency is in short of
// completed, its dependent may run but not complete, and it completes as soon as the dependency does.
func TestDependencyGatesCompletionNotActivation(t *testing.T) {
	for name, path := range map[string][]WorkUnitStatus{
		"active":    nil,
		"pending":   {WorkBlocked, WorkPending},
		"blocked":   {WorkBlocked},
		"verifying": {WorkVerifying},
		"failed":    {WorkFailed},
		"cancelled": {WorkCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			m := seedUnits(t, WorkUnit{ID: "a", Goal: "A"}, WorkUnit{ID: "b", Goal: "B", DependsOn: []string{"a"}})
			if name == "pending" {
				// b takes the active slot, so a stays pending.
				setStatus(t, m, "b", WorkActive)
			}
			setStatus(t, m, "a", path...)
			if m.State.Items["b"].Status == WorkPending {
				setStatus(t, m, "b", WorkActive)
			}
			done := WorkCompleted
			before := m.State.Items["b"]
			_, err := m.Update("b", WorkUnitPatch{Status: &done})
			if err == nil || !strings.Contains(err.Error(), "a (") {
				t.Fatalf("b completed over a %s dependency: err=%v", m.State.Items["a"].Status, err)
			}
			if after := m.State.Items["b"]; after.Status != before.Status || after.CompletedAt != nil {
				t.Fatalf("a refused completion changed the unit: %+v", after)
			}
			switch name {
			case "cancelled":
				return // a cancelled unit is terminal: it never discharges its dependents
			case "failed", "blocked", "pending":
				setStatus(t, m, "a", WorkActive)
			}
			setStatus(t, m, "a", WorkCompleted)
			setStatus(t, m, "b", WorkCompleted)
		})
	}
}

func TestDiamondDependencyNeedsEveryBranch(t *testing.T) {
	m := seedUnits(t, WorkUnit{ID: "root", Goal: "R"},
		WorkUnit{ID: "left", Goal: "L", DependsOn: []string{"root"}},
		WorkUnit{ID: "right", Goal: "R", DependsOn: []string{"root"}},
		WorkUnit{ID: "join", Goal: "J", DependsOn: []string{"left", "right"}})
	setStatus(t, m, "join", WorkActive)
	done := WorkCompleted
	for _, id := range []string{"root", "left", "right"} {
		if _, err := m.Update("join", WorkUnitPatch{Status: &done}); err == nil {
			t.Fatalf("join completed before %s", id)
		}
		if m.State.Items[id].Status != WorkActive {
			setStatus(t, m, id, WorkActive)
		}
		setStatus(t, m, id, WorkCompleted)
	}
	setStatus(t, m, "join", WorkCompleted)
}

// A state stored before the gate can hold a completed unit over an open dependency. The completed unit
// keeps its history, but it does not vouch for what it rests on.
func TestUnmetDependencySeenThroughACompletedUnit(t *testing.T) {
	m := NewWorkUnitManager(&WorkUnitState{Version: 1, Order: []string{"a", "b", "c"}, ActiveID: "c", Items: map[string]WorkUnit{
		"a": {ID: "a", Goal: "A", Status: WorkFailed},
		"b": {ID: "b", Goal: "B", Status: WorkCompleted, DependsOn: []string{"a"}},
		"c": {ID: "c", Goal: "C", Status: WorkActive, DependsOn: []string{"b"}},
	}})
	done := WorkCompleted
	if _, err := m.Update("c", WorkUnitPatch{Status: &done}); err == nil || !strings.Contains(err.Error(), "a (failed)") {
		t.Fatalf("err=%v", err)
	}
	if m.State.Items["b"].Status != WorkCompleted {
		t.Fatal("history was rewritten")
	}
}

func TestSeedRefusesACompletedUnitOverAnOpenDependency(t *testing.T) {
	m := NewWorkUnitManager(nil)
	units := []WorkUnit{{ID: "a", Goal: "A"}, {ID: "b", Goal: "B", Status: WorkCompleted, DependsOn: []string{"a"}}}
	if err := m.Seed(slices.Clone(units)); err == nil {
		t.Fatal("seeded a completed unit whose dependency is open")
	}
	if len(m.State.Order) != 0 {
		t.Fatal("a refused seed left units behind")
	}
	units[0].Status, units[1].DependsOn = WorkCompleted, []string{" a "}
	if err := m.Seed(units); err != nil {
		t.Fatal(err)
	}
	// The gate reads the dependency as it is stored, not as it was written.
	alias := []WorkUnit{{ID: "a", Goal: "A"}, {ID: " a ", Goal: "A2", Status: WorkCompleted}, {ID: "b", Goal: "B", Status: WorkCompleted, DependsOn: []string{" a "}}}
	if err := NewWorkUnitManager(nil).Seed(alias); err == nil {
		t.Fatal("a padded dependency passed the gate for another unit")
	}
}

func TestUnmetDependenciesEndsOnACycle(t *testing.T) {
	deps := map[string][]string{"a": {"b"}, "b": {"c", "missing"}, "c": {"a"}}
	got := UnmetDependencies("a", func(id string) []string { return deps[id] }, func(id string) bool { return id != "missing" })
	if !slices.Equal(got, []string{"missing"}) {
		t.Fatalf("unmet=%v", got)
	}
}
