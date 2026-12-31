package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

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
	stub := SubagentNode{SessionID: child, ParentSessionID: root, Kind: RelationExecution, Withdrawn: true}
	if err != nil || !incomplete || len(tree) != 1 || !reflect.DeepEqual(tree[0], stub) {
		t.Fatalf("withdrawn child must not contribute content or a subtree: %+v incomplete=%t err=%v", tree, incomplete, err)
	}
	regular, err := sup.SubagentTree(ctx, root)
	if err != nil || len(regular) != 1 || !regular[0].Withdrawn || regular[0].Goal != "" || regular[0].Status == "" ||
		len(regular[0].Children) != 1 || regular[0].Children[0].SessionID != grandchild {
		t.Fatalf("ordinary read must withhold the parent but retain its branch: %+v %v", regular, err)
	}
	if _, _, err := sup.WP8SubagentTree(ctx, child); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("withdrawn root: %v", err)
	}
}

func TestSubagentTreePreorderCutoffs(t *testing.T) {
	ctx := t.Context()
	e := openTestEngine(t)
	s := newRunSupervisor(e)
	// Same timestamp, reverse lexical order: preserve the relation index's tie order.
	at := time.Unix(100, 0)
	add := func(parent, id, kind string) {
		t.Helper()
		if err := e.store.Create(ctx, session.Session{ID: id, Status: "completed", Goal: id}); err != nil {
			t.Fatal(err)
		}
		if parent != "" {
			if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: parent, ChildSessionID: id, CreatedAt: at, Kind: kind}); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("", "root", "")
	add("root", "ignored", "other")
	add("ignored", "hidden", RelationSubagent)
	add("root", "z", RelationExecution)
	add("root", "a", RelationSubagent)
	add("z", "b", RelationSubagent)
	add("b", "c", RelationExecution)
	add("c", "d", RelationSubagent)
	check := func(wantIncomplete bool, n int, last string) {
		t.Helper()
		tree, incomplete, err := s.WP8SubagentTree(ctx, "root")
		if err != nil || incomplete != wantIncomplete || len(tree) != n || tree[0].SessionID != "z" || tree[0].Kind != RelationExecution || tree[1].SessionID != "a" || tree[n-1].SessionID != last {
			t.Fatalf("roots=%d incomplete=%v: %v", len(tree), incomplete, err)
		}
		regular, err := s.SubagentTree(ctx, "root")
		if err != nil {
			t.Fatal(err)
		}
		for _, view := range [][]SubagentNode{tree, regular} {
			if len(view) != n || view[n-1].SessionID != last {
				t.Fatalf("wrong sibling cutoff (%d)", len(view))
			}
			children := view[0].Children
			for _, id := range []string{"b", "c", "d"} {
				if len(children) != 1 || children[0].SessionID != id {
					t.Fatalf("expected descendant %s: %+v", id, children)
				}
				children = children[0].Children
			}
			if len(children) != 0 {
				t.Fatal("expanded beyond depth four")
			}
		}
	}
	check(false, 2, "a")
	for i := range 95 {
		add("root", fmt.Sprintf("s%d", i), RelationSubagent)
	}
	check(false, 97, "s94") // exactly 100, no partial page or unvisited node
	add("root", "overflow", RelationExecution)
	check(true, 97, "s94")
	// The same branch alone must signal a depth cutoff only when it has a child.
	add("", "new-root", "")
	if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: "new-root", ChildSessionID: "z", Kind: RelationExecution}); err != nil {
		t.Fatal(err)
	}
	add("d", "too-deep", RelationExecution)
	if tree, incomplete, err := s.WP8SubagentTree(ctx, "new-root"); err != nil || !incomplete || len(tree) != 1 || len(tree[0].Children[0].Children[0].Children[0].Children) != 0 {
		t.Fatalf("depth cutoff: %+v incomplete=%v: %v", tree, incomplete, err)
	}
}

func TestSubagentTreeCommittedEvidenceAndLimits(t *testing.T) {
	ctx := t.Context()
	e := openTestEngine(t)
	s := newRunSupervisor(e)
	root, child := workerAndRoot(t, e, &pushMessageProvider{})
	first, err := e.store.PutTaskState(ctx, child, session.TaskStateWrite{Reason: "first", JSON: []byte(`{"verification":{"status":"failed"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	state := `{"deliveryResult":{"status":"verified","runId":"delivered"},"verification":{"status":"passed","review":{"passed":true,"source":"reviewer"}}}`
	if _, err := e.store.PutTaskState(ctx, child, session.TaskStateWrite{Reason: "next", Base: first, JSON: []byte(state)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.QueueEdit(ctx, child, []byte(`{"brief":"pending"}`)); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{0, len(state)} {
		nodes, incomplete, err := s.subagentTree(ctx, root, limit)
		if err != nil || incomplete || len(nodes) != 1 {
			t.Fatalf("limit %d: %v, incomplete=%v", limit, err, incomplete)
		}
		n := nodes[0]
		if n.Delivery == nil || n.Delivery.RunID != "delivered" || n.Verification != "passed" || n.Review == nil || n.Review.Source != "reviewer" || !n.Review.Passed {
			t.Fatalf("wrong evidence: %+v", n)
		}
	}
	if _, _, err := s.subagentTree(ctx, root, len(state)-1); !errors.Is(err, ErrContextProjectionTooLarge) {
		t.Fatalf("state limit: %v", err)
	}
	if edits, err := e.store.InboxEdits(ctx, child); err != nil || len(edits) != 1 {
		t.Fatalf("read consumed edits: %v %v", edits, err)
	}
	if err := e.store.SetHostMetadataKey(ctx, child, "extra", []byte(`"`+strings.Repeat("x", 256)+`"`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.subagentTree(ctx, root, 200); !errors.Is(err, ErrContextProjectionTooLarge) {
		t.Fatalf("metadata limit: %v", err)
	}
	if _, err := e.store.RevokeSession(ctx, child, "withdrawal"); err != nil {
		t.Fatal(err)
	}
	if nodes, incomplete, err := s.subagentTree(ctx, root, 1); err != nil || !incomplete || len(nodes) != 1 || !nodes[0].Withdrawn || nodes[0].Review != nil || nodes[0].Delivery != nil {
		t.Fatalf("fenced body reached projection: %+v %v", nodes, err)
	}
}
