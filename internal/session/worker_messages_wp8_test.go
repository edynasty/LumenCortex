package session

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func TestWP8ReadWorkerMessagesNoAckDoesNotAcquireWriteLock(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"root", "worker"} {
		if err := s.Create(ctx, Session{ID: id, Goal: "wp8-readonly"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddRelation(ctx, Relation{ParentSessionID: "root", ChildSessionID: "worker", Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "worker", RecipientID: "root", ID: "m1", Body: "hello"}); err != nil {
		t.Fatal(err)
	}

	// Hold an active SQLite BEGIN IMMEDIATE write lock on a separate connection so any
	// accidental writeTx (BEGIN IMMEDIATE) entry during ack=false would block and fail.
	writerDB, err := sql.Open("sqlite3", "file:"+s.Path()+"?_busy_timeout=50")
	if err != nil {
		t.Fatal(err)
	}
	defer writerDB.Close()
	writerConn, err := writerDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writerConn.Close()
	if _, err := writerConn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	rolledBack := false
	defer func() {
		if !rolledBack {
			_, _ = writerConn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	readCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	page, err := s.ReadWorkerMessages(readCtx, "root", "root", 0, 10, false)
	if err != nil {
		t.Fatalf("ReadWorkerMessages(..., ack=false) failed while SQLite write lock was held: %v", err)
	}
	if _, err := writerConn.ExecContext(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	rolledBack = true

	if len(page.Messages) != 1 || page.Messages[0].ReceivedAt != nil || page.Messages[0].AckedAt != nil || page.Messages[0].Delivery != WorkerMessageQueued {
		t.Fatalf("unexpected read-only message state: %+v", page.Messages)
	}
}

func TestWP8HostNoticePageMalformedSQLiteJSON(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Create(ctx, Session{ID: "s1", Goal: "wp8-json-guard"}); err != nil {
		t.Fatal(err)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = ON`); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	payloads := []string{
		`[]`,
		`null`,
		`123`,
		`{"source":999,"status":["bad-type"],"final":"secret"}`,
		`{"source":"subagent","sourceId":"c1","status":"completed","final":"secret"}`,
	}
	for i, raw := range payloads {
		id := fmt.Sprintf("%032x", i+1)
		if _, err := conn.ExecContext(ctx, `INSERT INTO task_state_inbox(session_id, notification_id, created_at, json) VALUES(?, ?, ?, ?)`,
			"s1", id, time.Now().UTC().Format(time.RFC3339Nano), raw); err != nil {
			_, _ = conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = OFF`)
			conn.Close()
			t.Fatal(err)
		}
	}
	_, _ = conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = OFF`)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	refs, more, err := s.HostNoticeRows(ctx, "s1", 0, 10)
	if err != nil || more || len(refs) != len(payloads) {
		t.Fatalf("HostNoticeRows: refs=%d more=%t err=%v", len(refs), more, err)
	}
	notices, err := s.HostNoticePage(ctx, "s1", refs)
	if err != nil || len(notices) != len(payloads) {
		t.Fatalf("HostNoticePage failed on malformed JSON rows: notices=%d err=%v", len(notices), err)
	}
	for i := 0; i < 4; i++ {
		wantID := fmt.Sprintf("%032x", i+1)
		if notices[i].Mark.NotificationID != wantID || notices[i].Mark.Status != "" || notices[i].Mark.SourceID != "" {
			t.Fatalf("malformed row %d not safely degraded: %+v", i, notices[i])
		}
	}
	wantValidID := fmt.Sprintf("%032x", 5)
	if notices[4].Mark.NotificationID != wantValidID || notices[4].Mark.Status != "completed" || notices[4].Mark.SourceID != "c1" {
		t.Fatalf("valid row degraded: %+v", notices[4])
	}
}
