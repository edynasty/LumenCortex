package runtime

import (
	"context"
	"testing"
)

// After a failed spawn, a reopened Engine sees only the parent: the failure left no child row, transcript or edge.
func TestSpawnRelationFailureLeavesNoResidueAfterReopen(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	e := openEngineAt(t, workspace)
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	p := &executionRetryProvider{}
	parent := newParentSession(t, e, p)
	faultSQL(t, e, `CREATE TRIGGER reject_child_edge BEFORE INSERT ON session_relations
		BEGIN SELECT RAISE(ABORT,'fixture child edge refused'); END`)
	c := &subagentController{supervisor: s, parentID: parent}
	if _, err := c.Spawn(ctx, "child with an uncommittable edge", "", ""); err == nil {
		t.Fatal("spawn with a refused edge succeeded")
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openEngineAt(t, workspace)
	defer reopened.Close()
	rows, err := reopened.ListSessions(ctx, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != parent || p.requests != 0 {
		t.Fatalf("reopened engine sees %d sessions and %d model calls after a failed spawn", len(rows), p.requests)
	}
}
