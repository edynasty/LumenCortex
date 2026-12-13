package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/mattn/go-sqlite3"
	"reflect"
	"testing"
)

func TestR3ChildReservationSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	e, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e != nil {
			_ = e.Close()
		}
	}()
	first := e.store
	if err := first.Create(ctx, session.Session{ID: "r3-parent", Goal: "r3 parent", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	const reconcileDigest = "sha256:8888888888888888888888888888888888888888888888888888888888888888"
	launch := func(id string) session.ChildLaunchContract {
		return session.ChildLaunchContract{
			Version: 1, ChildID: id, ParentID: "r3-parent", Kind: "subagent",
			Agent: "explore", Model: "test/fixture", RoleDigest: reconcileDigest,
			RouteDigest: reconcileDigest, Policy: "read-only", Tools: []string{},
			Deny: []string{}, AutoCeiling: "high", NoDelegation: true, NoMCP: true,
			Workspace: session.LaunchBinding{Kind: "local", Path: dir},
		}
	}
	create := func(c session.ChildLaunchContract) error {
		return first.CreateChildWithMessage(ctx,
			session.Session{ID: c.ChildID, Goal: "fixture child", Status: "created",
				Metadata: json.RawMessage(`{"subagent":{"parentSessionId":"r3-parent","mode":"read-only"}}`)},
			protocol.Message{Role: "user", Content: "fixture goal"},
			session.Relation{ParentSessionID: c.ParentID, ChildSessionID: c.ChildID, Kind: c.Kind, Launch: &c})
	}
	committed := launch("r3-normal-child")
	if err := create(committed); err != nil {
		t.Fatal(err)
	}
	faultSQL(t, e, `CREATE TRIGGER r3_link_fixture BEFORE INSERT ON session_relations
		WHEN NEW.child_session_id='r3-declined-child' BEGIN SELECT RAISE(ABORT,'r3 fixture relation failure'); END`)
	err = create(launch("r3-declined-child"))
	var sqlErr sqlite3.Error
	if !errors.As(err, &sqlErr) || sqlErr.ExtendedCode != sqlite3.ErrConstraintTrigger {
		t.Fatalf("child reservation did not reach the injected relation failure: %v", err)
	}
	faultSQL(t, e, "DROP TRIGGER r3_link_fixture")
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = nil
	a, b := openEngineAt(t, dir), openEngineAt(t, dir)
	if a == b || a.store.Path() != b.store.Path() {
		t.Fatal("expected independent Engines with the same state")
	}
	for i, s := range []*session.Store{a.store, b.store} {
		row, err := s.Get(ctx, committed.ChildID)
		if err != nil || row.ID != committed.ChildID || row.Status != "created" {
			t.Fatalf("handle %d: committed row = %+v (%v)", i, row, err)
		}
		edges, err := s.AllChildRelations(ctx, committed.ParentID)
		if err != nil || len(edges) != 1 || edges[0].ChildSessionID != committed.ChildID ||
			edges[0].ParentSessionID != committed.ParentID || edges[0].Kind != committed.Kind {
			t.Fatalf("handle %d: child relations = %+v (%v)", i, edges, err)
		}
		got, err := s.ChildLaunch(ctx, committed.ChildID)
		if err != nil || got == nil || !reflect.DeepEqual(*got, committed) {
			t.Fatalf("handle %d: launch contract = %+v (%v), want %+v", i, got, err, committed)
		}
		if _, err := s.Get(ctx, "r3-declined-child"); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("handle %d: failed child session read returned %v", i, err)
		}
		var written int
		db, err := sql.Open("sqlite3", s.Path())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_messages WHERE session_id=?`, "r3-declined-child").Scan(&written); err != nil || written != 0 {
			t.Fatalf("handle %d: failed child left %d messages (%v)", i, written, err)
		}
	}
}
