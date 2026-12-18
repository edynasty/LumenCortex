package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

func TestWP8TaskContextUsesPendingEditsWithoutConsumingThem(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	id := newParentSession(t, e, &debuggerProvider{})
	q := HostTaskViewQuery{}
	old, err := e.HostTaskContextWP8(ctx, id, q)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []taskstate.ReferenceEdit{
		{Kind: taskstate.RefPath, Target: "task-note.md", State: taskstate.RefIncluded},
		{Kind: taskstate.RefThread, Target: "missing-test-thread", State: taskstate.RefIncluded},
	} {
		raw, err := json.Marshal(TaskStateEdit{Reference: &ref})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.QueueEdit(ctx, id, raw); err != nil {
			t.Fatal(err)
		}
	}
	before, n, err := e.store.HostInboxEdits(ctx, id, MaxHostTaskStateBytes)
	if err != nil || n != 2 {
		t.Fatalf("inbox before: count=%d err=%v", n, err)
	}
	next, err := e.HostTaskContextWP8(ctx, id, q)
	if err != nil {
		t.Fatal(err)
	}
	if next.Version != old.Version || next.StateCut == old.StateCut || next.WindowStart == nil || next.PendingEdits != 2 {
		t.Fatalf("expected an edited observation on the same version, old=%+v new=%+v", old, next)
	}
	if len(next.References) != 2 || next.References[0].Target != "task-note.md" || !next.References[1].TargetWithheld || next.References[1].Target != "" {
		t.Fatalf("references %+v", next.References)
	}
	after, n, err := e.store.HostInboxEdits(ctx, id, MaxHostTaskStateBytes)
	if err != nil || n != 2 || !reflect.DeepEqual(before, after) {
		t.Fatalf("context read changed inbox: before=%+v after=%+v err=%v", before, after, err)
	}
}

func TestWP8TaskContextMalformedSQLiteJSONPayloads(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = ON`); err != nil {
		t.Fatal(err)
	}

	noticeBad := []string{`{"source":999,"status":["bad"]}`, `[]`, `null`, `123`}
	for i, bad := range []string{`{bad`, `[]`, `null`, `123`} {
		id := newParentSession(t, e, &debuggerProvider{})
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := conn.ExecContext(ctx, `INSERT INTO task_states(session_id, version, created_at, reason, json) VALUES(?, 1, ?, 'user', ?)`, id, now, bad); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO task_state_inbox(session_id, notification_id, created_at, json) VALUES(?, ?, ?, ?)`,
			id, fmt.Sprintf("%032x", i+1), now, noticeBad[i]); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO task_state_inbox(session_id, notification_id, created_at, json) VALUES(?, NULL, ?, ?)`,
			id, now, bad); err != nil {
			t.Fatal(err)
		}
		got, err := e.HostTaskContextWP8(ctx, id, HostTaskViewQuery{})
		if err != nil {
			t.Fatalf("malformed payload %q caused error: %v", bad, err)
		}
		if !got.StateUnavailable || got.Version != 1 || got.PendingEdits != 1 || got.WindowStart != nil || got.References != nil || len(got.Notifications) != 1 {
			t.Fatalf("malformed payload %q produced wrong view: %+v", bad, got)
		}
	}
	_, _ = conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = OFF`)
}
