package taskstate

import "testing"

func TestWorkUnitRejectsRoutingFields(t *testing.T) {
	_, err := ParseWorkUnits([]byte(`[{"id":"a","goal":"x","provider":"openrouter"}]`))
	if err == nil {
		t.Fatal("expected provider field rejection")
	}
}

// I8: a unit lists configured checks; neither a tool argument nor a seed can carry a result, and the
// model-written verification fields of earlier versions are refused, not silently dropped.
func TestWorkUnitsCannotCarryCheckResults(t *testing.T) {
	for _, payload := range []string{
		`[{"goal":"x","checks":["go-test"],"checkResults":[{"check":"go-test","status":"passed"}]}]`,
		`[{"goal":"x","check_results":[{"check":"go-test","status":"passed"}]}]`,
		`[{"goal":"x","verification":["tests pass"]}]`,
		`[{"goal":"x","verification_results":[{"check":"tests pass","status":"passed"}]}]`,
	} {
		if _, err := ParseWorkUnits([]byte(payload)); err == nil {
			t.Errorf("accepted %s", payload)
		}
	}
	units, err := ParseWorkUnits([]byte(`[{"goal":"x","checks":["go-test","go-test"]}]`))
	if err != nil || len(units) != 1 {
		t.Fatal(err)
	}
	m := NewWorkUnitManager(nil)
	seeded := []WorkUnit{{ID: "a", Goal: "x", Checks: []string{"go-test"}, CheckResults: []UnitCheck{{Check: "go-test", Status: "passed"}}}}
	if err := m.Seed(seeded); err != nil {
		t.Fatal(err)
	}
	if got := m.State.Items["a"]; len(got.CheckResults) != 0 {
		t.Fatalf("a seed carried check results: %+v", got.CheckResults)
	}
	if _, err := m.Add(WorkUnit{ID: "b", Goal: "y", Status: WorkCompleted}); err == nil {
		t.Fatal("a unit was created completed, bypassing its checks")
	}
	unit, err := m.Add(WorkUnit{ID: "c", Goal: "z", Checks: []string{"lint", "lint"}, CheckResults: []UnitCheck{{Check: "lint", Status: "passed"}}})
	if err != nil || len(unit.CheckResults) != 0 || len(unit.Checks) != 1 {
		t.Fatalf("Add: %+v %v", unit, err)
	}
}

// A Task State version written before M4.1 still decodes. Its units' model-written verification and
// verification results are dropped: they were never evaluator checks, so they neither gate nor accept.
func TestPreEvaluatorVersionDecodesWithoutModelVerdicts(t *testing.T) {
	raw := []byte(`{"workUnits":{"order":["u"],"items":{"u":{"id":"u","goal":"g","status":"completed","risk":"low",
		"verification":["tests pass"],"verificationResults":[{"check":"tests pass","status":"passed"}],
		"createdAt":"2026-10-01T00:00:00Z","updatedAt":"2026-10-01T00:00:00Z"}}},"resolution":{"state":"open"}}`)
	s, err := Decode(3, raw)
	if err != nil {
		t.Fatal(err)
	}
	u := s.WorkUnits.Items["u"]
	if u.Status != WorkCompleted || len(u.Checks) != 0 || len(u.CheckResults) != 0 {
		t.Fatalf("unit=%+v", u)
	}
	if s.AutoDone(Evidence{}, u.UpdatedAt) {
		t.Fatal("a model-written verification result counted as acceptance")
	}
}

func TestWorkUnitCompletionGateAndDependencyOrder(t *testing.T) {
	manager := NewWorkUnitManager(nil)
	if err := manager.Seed([]WorkUnit{
		{
			ID: "inspect", Goal: "Inspect root cause",
			RequiredEvidence: []string{"production path"},
			Checks:           []string{"go-test"},
		},
		{
			ID: "repair", Goal: "Repair bug", DependsOn: []string{"inspect"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	active, err := manager.EnsureActive()
	if err != nil {
		t.Fatal(err)
	}
	if active == nil || active.ID != "inspect" {
		t.Fatalf("unexpected active unit %#v", active)
	}
	completed := WorkCompleted
	if _, err := manager.Update("inspect", WorkUnitPatch{Status: &completed}); err == nil {
		t.Fatal("expected evidence completion gate")
	}
	evidence := []EvidenceRef{{Requirement: "production path", Ref: "service.go:42"}}
	if _, err := manager.Update("inspect", WorkUnitPatch{Evidence: &evidence, Status: &completed}); err == nil {
		t.Fatal("a check without a verdict counted as passed")
	}
	failed := []UnitCheck{{Check: "go-test", Status: "failed", Provenance: "runtime", Seq: 1}}
	if _, err := manager.Update("inspect", WorkUnitPatch{CheckResults: &failed, Status: &completed}); err == nil {
		t.Fatal("a failed verdict completed the unit")
	}
	passed := []UnitCheck{{Check: "go-test", Status: "passed", Provenance: "runtime", Seq: 2}}
	if _, err := manager.Update("inspect", WorkUnitPatch{Evidence: &evidence, CheckResults: &passed, Status: &completed}); err != nil {
		t.Fatal(err)
	}
	active, err = manager.EnsureActive()
	if err != nil {
		t.Fatal(err)
	}
	if active == nil || active.ID != "repair" {
		t.Fatalf("expected repair to activate, got %#v", active)
	}
}

func TestCompletedSeedRequiresEvidenceAndCannotPreapproveChecks(t *testing.T) {
	for _, bad := range []WorkUnit{
		{Checks: []string{" test "}, CheckResults: []UnitCheck{{Check: "test", Status: "passed"}}},
		{RequiredEvidence: []string{"trace"}},
		{RequiredEvidence: []string{"trace"}, Evidence: []EvidenceRef{{Requirement: "trace", Ref: " \t", Summary: " "}}},
	} {
		bad.ID, bad.Goal, bad.Status = "b", "verify", WorkCompleted
		m := NewWorkUnitManager(nil)
		if err := m.Seed([]WorkUnit{{ID: "a", Goal: "prepare"}, bad}); err == nil || len(m.State.Items) != 0 || len(m.State.Order) != 0 {
			t.Fatalf("invalid completed seed %+v: err=%v state=%+v", bad, err, m.State)
		}
	}
	m := seedUnits(t, WorkUnit{ID: "a", Goal: "trace", Status: WorkCompleted,
		RequiredEvidence: []string{" path ", "path"}, Evidence: []EvidenceRef{{Requirement: "path", Ref: "main.go:42"}}},
		WorkUnit{ID: "b", Goal: "fix", DependsOn: []string{"a"}})
	if got := m.Current(); got == nil || got.ID != "b" {
		t.Fatalf("valid completed prerequisite did not release its dependent: %+v", got)
	}
}

func TestCompletedUnitKeepsRequiredEvidenceOnReplacement(t *testing.T) {
	m := seedUnits(t, WorkUnit{ID: "a", Goal: "inspect", RequiredEvidence: []string{"trace"}, Checks: []string{"test"}})
	done := WorkCompleted
	passed := []UnitCheck{{Check: "test", Status: "passed", Seq: 7}}
	before, err := m.Update("a", WorkUnitPatch{Status: &done, CheckResults: &passed,
		Evidence: &[]EvidenceRef{{Requirement: "trace", Summary: "caller skips rollback"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, patch := range []WorkUnitPatch{
		{Evidence: &[]EvidenceRef{}},
		{Status: &done, Evidence: &[]EvidenceRef{{Requirement: "trace"}}},
		{CheckResults: &[]UnitCheck{}},
	} {
		if _, err := m.Update("a", patch); err == nil {
			t.Fatalf("stripped completed proof with %+v", patch)
		}
	}
	got := m.State.Items["a"]
	if got.Status != WorkCompleted || got.UpdatedAt != before.UpdatedAt || len(got.Evidence) != 1 || got.Evidence[0].Summary != "caller skips rollback" || len(got.CheckResults) != 1 || got.CheckResults[0].Seq != 7 {
		t.Fatalf("refused patch changed completion: %+v", got)
	}
	after, err := m.Update("a", WorkUnitPatch{Evidence: &[]EvidenceRef{{Requirement: " trace ", Ref: "tx.go:18"}}})
	if err != nil || after.Evidence[0].Ref != "tx.go:18" || after.CompletedAt != before.CompletedAt || after.CheckResults[0].Seq != 7 {
		t.Fatalf("valid correction changed the decision: %+v %v", after, err)
	}
}

func TestWorkUnitDependencyCycle(t *testing.T) {
	manager := NewWorkUnitManager(nil)
	err := manager.Seed([]WorkUnit{
		{ID: "a", Goal: "A", DependsOn: []string{"b"}},
		{ID: "b", Goal: "B", DependsOn: []string{"a"}},
	})
	if err == nil {
		t.Fatal("expected dependency cycle")
	}
}
