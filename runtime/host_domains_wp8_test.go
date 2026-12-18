package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

// The false flag is the public Hub adapter's exact Store invocation. Read raw
// delivery columns and persisted events before and after paging to catch a
// receiver-side write that the public redacted projection could conceal.
func TestWP8HubMessagesReadDoesNotReceive(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	root, child := workerAndRoot(t, e, &pushMessageProvider{})
	if err := e.WP8RootAccess(ctx, root); err != nil {
		t.Fatal(err)
	}
	if err := e.WP8RootAccess(ctx, child); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("non-root access error: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := e.SendWorkerMessage(ctx, root, child, root, fmt.Sprintf("wp8-test-%d", i), "message"); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	columns := func() []string {
		rows, err := db.QueryContext(ctx, `SELECT quote(received_at)||'|'||quote(delivery_state)||'|'||quote(delivered_seq)||'|'||
  quote(delivered_run)||'|'||quote(delivered_at)||'|'||quote(acked_at)||'|'||quote(attempts)
  FROM worker_messages WHERE session_id=? ORDER BY seq`, root)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	recvCount := func() int {
		page, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: root, Type: "worker.message.received", Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Events)
	}
	before, count := columns(), recvCount()
	page, err := e.WorkerMessages(ctx, root, root, 0, 1, false)
	if err != nil || len(page.Messages) != 1 || !page.HasMore || page.Cursor != page.Messages[0].Seq {
		t.Fatalf("first page: %+v %v", page, err)
	}
	repeat, err := e.WorkerMessages(ctx, root, root, 0, 1, false)
	if err != nil || !reflect.DeepEqual(page, repeat) {
		t.Fatalf("replay: %+v %v", repeat, err)
	}
	second, err := e.WorkerMessages(ctx, root, root, page.Cursor, 1, false)
	if err != nil || len(second.Messages) != 1 || second.HasMore || second.Messages[0].Seq <= page.Cursor {
		t.Fatalf("second page: %+v %v", second, err)
	}
	if !reflect.DeepEqual(before, columns()) || recvCount() != count {
		t.Fatal("read changed original delivery columns or emitted a receive event")
	}
	if _, err := e.store.RevokeSession(ctx, child, "fixture_withdrawal"); err != nil {
		t.Fatal(err)
	}
	withheld, err := e.WorkerMessages(ctx, root, root, 0, 1, false)
	if err != nil || len(withheld.Messages) != 1 || !withheld.Messages[0].Withdrawn || withheld.Messages[0].Body != "" {
		t.Fatalf("fenced sender view: %+v %v", withheld, err)
	}
}

func TestWP8SubagentTreeImportedNestedAndFenced(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	p := &pushMessageProvider{}
	root, child := workerAndRoot(t, e, p)
	grandchild := newParentSession(t, e, p)
	if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: child, ChildSessionID: grandchild, Kind: RelationSubagent, Metadata: json.RawMessage(`{"mode":"imported"}`)}); err != nil {
		t.Fatal(err)
	}
	tree, incomplete, err := sup.WP8SubagentTree(ctx, root)
	if err != nil || incomplete || len(tree) != 1 || len(tree[0].Children) != 1 || tree[0].Children[0].Mode != "imported" || tree[0].Children[0].SessionID != grandchild {
		t.Fatalf("visible imported nested child: %+v incomplete=%t err=%v", tree, incomplete, err)
	}
	if _, err := e.store.RevokeSession(ctx, child, "fixture_withdrawal"); err != nil {
		t.Fatal(err)
	}
	tree, incomplete, err = sup.WP8SubagentTree(ctx, root)
	if err != nil || !incomplete || len(tree) != 1 || !tree[0].Withdrawn || tree[0].Goal != "" || len(tree[0].Children) != 0 {
		t.Fatalf("withdrawn child must not contribute content or a subtree: %+v incomplete=%t err=%v", tree, incomplete, err)
	}
}
