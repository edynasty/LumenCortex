package session

import (
	"context"
	"testing"
)

// TestWP8R312ReadFailureZeroPageAndPoolUsable proves a scan failure inside the
// read-only path returns a zero-value page and leaves the connection pool usable
// for an immediate follow-up read and write.
func TestWP8R312ReadFailureZeroPageAndPoolUsable(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"root", "worker"} {
		if err := s.Create(ctx, Session{ID: id, Goal: "wp8-r312"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddRelation(ctx, Relation{ParentSessionID: "root", ChildSessionID: "worker", Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"m1", "m2"} {
		if _, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "worker", RecipientID: "root", ID: id, Body: "body " + id}); err != nil {
			t.Fatal(err)
		}
	}
	// Fault injection without touching the stored schema: a TEMP view shadows the table on
	// this store's sole connection and hands back text where the scan expects an integer.
	// The store pool serves one shared connection: create the view, then return the connection
	// so the store's own reads reuse it. TEMP objects live as long as that underlying connection.
	func() {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, `CREATE TEMP VIEW worker_messages AS SELECT seq,session_id,sender_id,recipient_id,message_id,body,created_at,received_at,delivery_state,delivered_seq,delivered_run,delivered_at,acked_at,CASE WHEN message_id='m2' THEN 'bad' ELSE attempts END AS attempts FROM main.worker_messages`); err != nil {
			t.Fatal(err)
		}
	}()

	page, err := s.ReadWorkerMessages(ctx, "root", "root", 0, 10, false)
	if err == nil {
		t.Fatal("corrupt row scan did not fail")
	}
	if len(page.Messages) != 0 || page.HasMore || page.Cursor != 0 {
		t.Fatalf("failing read did not return the zero-value page: %+v", page)
	}

	// The pool must be immediately usable: the read-only transaction rollback must not
	// have poisoned the single shared connection.
	if err := s.db.PingContext(ctx); err != nil {
		t.Fatalf("pool unusable after failed read: %v", err)
	}
	if _, err := s.ReadWorkerMessages(ctx, "root", "root", 0, 10, false); err == nil {
		t.Fatal("follow-up read should still fail while the corrupt view exists")
	}
	// Drop only this fixture's temp view and prove reads and writes both work.
	func() {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, `DROP VIEW temp.worker_messages`); err != nil {
			t.Fatal(err)
		}
	}()
	page, err = s.ReadWorkerMessages(ctx, "root", "root", 0, 10, false)
	if err != nil {
		t.Fatalf("read after repair: %v", err)
	}
	if len(page.Messages) != 2 {
		t.Fatalf("read after repair returned %d messages, want 2", len(page.Messages))
	}
	if _, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "root", RecipientID: "worker", ID: "m3", Body: "after"}); err != nil {
		t.Fatalf("write after failed read: %v", err)
	}
}

// TestWP8R312CanceledReadPoolUsable cancels mid-read and confirms the pool serves
// subsequent transactional work without a stuck BEGIN/ROLLBACK pair.
func TestWP8R312CanceledReadPoolUsable(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"root", "worker"} {
		if err := s.Create(ctx, Session{ID: id, Goal: "wp8-r312-cancel"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddRelation(ctx, Relation{ParentSessionID: "root", ChildSessionID: "worker", Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "worker", RecipientID: "root", ID: "m1", Body: "hello"}); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	page, err := s.ReadWorkerMessages(canceled, "root", "root", 0, 10, false)
	if err == nil {
		t.Fatal("canceled read did not fail")
	}
	if len(page.Messages) != 0 {
		t.Fatalf("canceled read did not return the zero-value page: %+v", page)
	}
	got, err := s.ReadWorkerMessages(ctx, "root", "root", 0, 10, false)
	if err != nil || len(got.Messages) != 1 {
		t.Fatalf("read after cancel: %+v err=%v", got, err)
	}
	if _, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "worker", RecipientID: "root", ID: "m2", Body: "after cancel"}); err != nil {
		t.Fatalf("write after cancel: %v", err)
	}
}
