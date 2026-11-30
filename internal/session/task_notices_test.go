package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTaskNoticeTerminalRollbackReopenAndLostACK(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	open := func() *Store {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	peer := open()
	defer peer.Close()
	defer func() { s.Close() }()
	for _, id := range []string{"parent", "a", "b", "other"} {
		gapSession(t, s, id, "created", "")
	}
	for child, kind := range map[string]string{"a": "execution", "b": "subagent"} {
		if err := s.AddRelation(ctx, Relation{ParentSessionID: "parent", ChildSessionID: child, Kind: kind}); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string) {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER fi BEFORE INSERT ON task_state_inbox WHEN NEW.notification_id IS NOT NULL BEGIN SELECT RAISE(ABORT,'notice-fi'); END`)
	done := "completed"
	answer := "visible final"
	if err := s.Update(ctx, "a", Patch{Status: &done, Final: &answer}); err == nil || !strings.Contains(err.Error(), "notice-fi") {
		t.Fatalf("rollback injection %v", err)
	}
	if row, _ := peer.Get(ctx, "a"); row.Status != "created" || row.Final != nil {
		t.Fatalf("partial terminal: %+v", row)
	}
	exec(`DROP TRIGGER fi`)
	for _, id := range []string{"a", "b"} {
		if err := s.Update(ctx, id, Patch{Status: &done, Final: &answer}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Update(ctx, "a", Patch{Status: &done}); err != nil {
		t.Fatal(err)
	}
	j := jobRow("job", "running", time.Now())
	j.SessionID = "parent"
	if err := s.InsertJob(ctx, j, 0, 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.UpdateJob(ctx, "job", "running", JobChange{State: JobCompleted}); err != nil || !ok {
		t.Fatalf("terminal job %v %v", ok, err)
	}
	marks, err := s.TaskNotifications(ctx, "parent")
	if err != nil || len(marks) != 3 {
		t.Fatalf("marks %+v %v", marks, err)
	}
	if row, _ := s.Get(ctx, "parent"); row.Status != "created" || row.RunEpoch != 0 {
		t.Fatalf("woke parent %+v", row)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	if _, err := s.InspectTaskResult(ctx, "other", marks[0].NotificationID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign read %v", err)
	}
	for i := 1; i <= 5; i++ {
		rid := fmt.Sprintf("run-%d", i)
		r, _, err := s.BeginRun(ctx, "parent", RunStart{RunID: rid})
		if err != nil {
			t.Fatal(err)
		}
		owner := RunOwner{SessionID: "parent", RunID: rid, Epoch: r.RunEpoch}
		out, basis, err := peer.AppendTaskNotices(ctx, owner)
		want := 1
		if i == 1 {
			want = 3
		} else if i == 5 {
			want = 0
		}
		if err != nil || len(out) != want {
			t.Fatalf("run %d: %+v %v (want %d)", i, out, err, want)
		}
		if repeat, _, err := s.AppendTaskNotices(ctx, owner); err != nil || len(repeat) != 0 {
			t.Fatalf("duplicate %+v %v", repeat, err)
		}
		if i == 1 {
			seq := out[0].Seq
			adm := RequestAdmission{RequestID: "req", Purpose: PurposeMain, RunID: rid, SessionID: "parent", FirstSeq: &seq, LastSeq: &seq, Refs: []string{"origin:runtime_notice", "notice:id:" + marks[0].NotificationID}}
			basis.Visible = []ProjectedNotice{{Seq: seq, Content: out[0].Message.Content, ID: marks[0].NotificationID}}
			adm.Notices = basis
			exec(`CREATE TRIGGER fi BEFORE UPDATE ON task_state_inbox WHEN NEW.json->>'$.ackRequestId' IS NOT NULL BEGIN SELECT RAISE(ABORT,'ack-fi'); END`)
			if _, err := s.AdmitRequest(ctx, adm); err == nil || !strings.Contains(err.Error(), "ack-fi") {
				t.Fatalf("ack injection %v", err)
			}
			if _, err := peer.Request(ctx, "req"); !errors.Is(err, ErrRequestNotFound) {
				t.Fatalf("partial admission %v", err)
			}
			exec("DROP TRIGGER fi")
			if _, err := s.AdmitRequest(ctx, adm); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AdmitRequest(ctx, adm); !errors.Is(err, ErrExists) {
				t.Fatalf("duplicate admission %v", err)
			}
			if err := s.ReadJobDisposition(ctx, "parent", "job", JobCompleted); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			for _, db := range []*Store{s, peer} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					view, err := db.InspectTaskResult(ctx, "parent", marks[0].NotificationID)
					if err != nil || view["final"] != answer {
						t.Errorf("read %+v %v", view, err)
					}
				}()
			}
			wg.Wait()
		}
		finish(t, s, "parent", "interrupted")
	}
	after, err := s.TaskNotifications(ctx, "parent")
	if err != nil || after[0].AckRequestID != "req" || after[0].Disposition != "read" || after[1].Disposition != "" || after[1].Attempts != 4 || after[1].AckRequestID != "" || after[2].Disposition != "read" || after[2].AckRequestID != "" {
		t.Fatalf("delivery/disposition %+v %v", after, err)
	}
	// A host's unrelated state edit cannot delete or recreate a terminal obligation.
	if _, err := s.QueueEdit(ctx, "parent", json.RawMessage(`{"brief":"x"}`)); err != nil {
		t.Fatal(err)
	}
	edits, err := s.InboxEdits(ctx, "parent")
	if err != nil || len(edits) != 1 {
		t.Fatalf("host inbox %+v %v", edits, err)
	}
	row, err := s.LatestTaskState(ctx, "parent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutTaskState(ctx, "parent", TaskStateWrite{Base: row.Version, Reason: "user", JSON: json.RawMessage(`{}`), InboxThrough: edits[0].Seq}); err != nil {
		t.Fatal(err)
	}
	after, err = s.TaskNotifications(ctx, "parent")
	if err != nil || len(after) != 3 || after[1].NotificationID != marks[1].NotificationID {
		t.Fatalf("host edit lost/invented mark %+v %v", after, err)
	}
}
