package runtime

import (
	"context"
	"strings"
	"testing"
)

func TestSpawnRelationFailurePublishesNoPartialChild(t *testing.T) {
	ctx := context.Background()
	e := openEngineAt(t, t.TempDir())
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := &executionRetryProvider{}
	parent := newParentSession(t, e, p)
	events, unsubscribe := e.Events(64)
	defer unsubscribe()
	faultSQL(t, e, `CREATE TRIGGER reject_child_edge BEFORE INSERT ON session_relations
		BEGIN SELECT RAISE(ABORT,'fixture child edge refused'); END`)
	c := &subagentController{supervisor: s, parentID: parent}
	if _, err := c.Spawn(ctx, "child with an uncommittable edge", "", ""); err == nil || !strings.Contains(err.Error(), "fixture child edge refused") {
		t.Fatalf("did not reach the relation failure: %v", err)
	}
	rows, err := e.ListSessions(ctx, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != parent || p.requests != 0 {
		t.Fatalf("failed spawn left %d sessions (want just the parent) and made %d model calls", len(rows), p.requests)
	}
	for {
		select {
		case ev := <-events:
			if ev.Type == "session.start" || ev.Type == "subagent.spawned" {
				t.Fatalf("uncommitted child was announced: %s", ev.Type)
			}
		default:
			return
		}
	}
}
