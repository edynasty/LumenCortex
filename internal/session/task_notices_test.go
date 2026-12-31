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

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// A long-lived session with acknowledged jobs but nothing to deliver or repair.
func BenchmarkTaskNoticeHistory(b *testing.B) {
	ctx := b.Context()
	s, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	_, err = s.db.Exec(`INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','created','','{}');
		WITH RECURSIVE data(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM data WHERE n<2048)
		INSERT INTO task_state_inbox(session_id,created_at,notification_id,json)
		SELECT 's','t',printf('%032x',n),json_object('source','job','sourceRunId','old','ackRequestId','req-'||n) FROM data;
		INSERT INTO request_envelopes(session_id,request_id,purpose,state,lineage_complete,created_at,updated_at)
		SELECT 's',json_extract(json,'$.ackRequestId'),'main','answered',1,'t','t' FROM task_state_inbox;
		INSERT INTO request_envelopes(session_id,request_id,purpose,state,lineage_complete,created_at,updated_at,reason)
		VALUES('s','req-failed','main','failed',1,'t','t','prefail')`)
	if err != nil {
		b.Fatal(err)
	}
	owner := RunOwner{SessionID: "s", RunID: "new"}
	b.Run("Append", func(b *testing.B) {
		for b.Loop() {
			if _, _, err := s.AppendTaskNotices(ctx, owner); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Job", func(b *testing.B) {
		for b.Loop() {
			if _, err := s.PendingRunJobNotice(ctx, owner); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Edits", func(b *testing.B) {
		for b.Loop() {
			if _, err := s.InboxEdits(ctx, owner.SessionID); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ClearAck", func(b *testing.B) {
		for b.Loop() {
			if err := clearNoticeAckForRequest(ctx, s.db, owner.SessionID, "req-failed"); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestTaskNoticeSettlementAndDeliveryIndexes(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gapSession(t, s, "p", "created", "")
	const delivery = `SELECT notification_id,json` + pendingMarks + ` ORDER BY seq LIMIT 8`
	plan := func(name, statement string, args []any, indexes ...string) {
		t.Helper()
		rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+statement, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var probes []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(detail, "task_state_inbox") {
				t.Logf("%s: %s", name, detail)
				if !strings.HasPrefix(detail, "SEARCH ") || strings.Contains(detail, "idx_task_state_inbox_session") {
					t.Fatalf("unbounded inbox probe: %s", detail)
				}
				probes = append(probes, detail)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		for _, idx := range indexes {
			if !strings.Contains(strings.Join(probes, "\n"), idx+" (session_id=?)") {
				t.Fatalf("%s: missing %s search in %v", name, idx, probes)
			}
		}
	}
	plan("outcomeSettled", outcomePendingSQL, []any{"p", "r", -1, PurposeTitle}, "idx_task_state_inbox_edits", "idx_task_notification_pending")
	plan("pendingMarks", delivery, []any{"p", "r"}, "idx_task_notification_pending")

	// The fourth attempt blocks a clean receipt but must not produce a fifth delivery.
	if _, err := s.db.Exec(`INSERT INTO task_state_inbox(session_id,created_at,notification_id,json)
		VALUES('p','t',printf('%032x',1),'{"attempts":4}')`); err != nil {
		t.Fatal(err)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if marks, err := taskMarks(ctx, conn, delivery, "p", "r"); err != nil || len(marks) != 0 {
		t.Fatalf("exhausted deliveries: %+v, %v", marks, err)
	}
	check := func(want bool) {
		t.Helper()
		if got, err := outcomeSettled(ctx, conn, RunOwner{SessionID: "p", RunID: "r"}, -1); err != nil || got != want {
			t.Fatalf("settled = %t, want %t: %v", got, want, err)
		}
	}
	check(false)
	if _, err := conn.ExecContext(ctx, `UPDATE task_state_inbox SET json='{"disposition":"read"}' WHERE session_id='p'`); err != nil {
		t.Fatal(err)
	}
	check(true)
	if _, err := conn.ExecContext(ctx, `INSERT INTO task_state_inbox(session_id,created_at,json) VALUES('p','t','{}')`); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestTaskNoticeTipWithoutLegacyIndex(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gapSession(t, s, "p", "created", "")
	if _, err := s.db.Exec(`DROP INDEX idx_task_state_inbox_session;
		INSERT INTO task_state_inbox(session_id,created_at,notification_id,json) VALUES
		('p','t',printf('%032x',1),'{"disposition":"read"}'),
		('p','t',printf('%032x',2),'{"disposition":"read"}'),
		('p','t',NULL,'{"brief":"later edit"}')`); err != nil {
		t.Fatal(err)
	}
	rows, basis, err := s.AppendTaskNotices(t.Context(), RunOwner{SessionID: "p", RunID: "r"})
	if err != nil || len(rows) != 0 || basis.TerminalID != fmt.Sprintf("%032x", 2) {
		t.Fatalf("settled terminal tip: %q, deliveries=%d, err=%v", basis.TerminalID, len(rows), err)
	}
}

func TestTaskNoticeAckScopeAndTypes(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gapSession(t, s, "a", "created", "")
	gapSession(t, s, "b", "created", "")
	_, err = s.db.Exec(`INSERT INTO request_envelopes(session_id,request_id,purpose,state,lineage_complete,created_at,updated_at,reason)
		VALUES('a','7','main','failed',1,'t','t','prefail'),('b','8','main','failed',1,'t','t','prefail');
		INSERT INTO task_state_inbox(session_id,created_at,notification_id,json) VALUES
		('a','t',printf('%032x',1),'{"ackRequestId":"7"}'),
		('a','t',printf('%032x',2),'{"ackRequestId":"7"}'),
		('a','t',printf('%032x',3),'{"ackRequestId":7}'),
		('a','t',printf('%032x',4),'{"ackRequestId":null}'),
		('a','t',printf('%032x',5),'{"ackRequestId":"8"}'),
		('a','t',NULL,'{"ackRequestId":"7"}'),
		('b','t',printf('%032x',6),'{"ackRequestId":"7"}')`)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		var got string
		if err := s.db.QueryRow(`SELECT group_concat(coalesce(json_type(json,'$.ackRequestId'),'missing') ORDER BY seq) FROM task_state_inbox`).Scan(&got); err != nil || got != want {
			t.Fatalf("ACK types in inbox order: %q, want %q: %v", got, want, err)
		}
	}
	if err := clearNoticeAckForRequest(ctx, s.db, "a", "7"); err != nil {
		t.Fatal(err)
	}
	check("missing,missing,integer,null,text,text,text")
	// Only the envelope comparison applies TEXT affinity to the legacy numeric ID.
	if err := clearResidualFailedNoticeAcks(ctx, s.db, "a"); err != nil {
		t.Fatal(err)
	}
	check("missing,missing,missing,null,text,text,text")
}

func TestTaskNoticeAdmissionAdvance(t *testing.T) {
	for _, mode := range []string{"first", "append", "deleted", "replaced", "changed_with_append"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, err := Open(filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			gapSession(t, s, "parent", "created", "")
			finish := func(child string) (string, int64) {
				t.Helper()
				gapSession(t, s, child, "created", "")
				if err := s.AddRelation(ctx, Relation{ParentSessionID: "parent", ChildSessionID: child, Kind: "subagent"}); err != nil {
					t.Fatal(err)
				}
				done := "completed"
				if err := s.Update(ctx, child, Patch{Status: &done}); err != nil {
					t.Fatal(err)
				}
				var id string
				var seq int64
				if err := s.db.QueryRow(`SELECT notification_id,seq FROM task_state_inbox WHERE session_id='parent' AND json->>'$.sourceId'=?`, child).Scan(&id, &seq); err != nil || id == "" || seq <= 0 {
					t.Fatalf("terminal mark for %s: %q@%d %v", child, id, seq, err)
				}
				return id, seq
			}
			var prevID string
			var prevSeq int64
			if mode != "first" {
				prevID, prevSeq = finish("old")
			}
			v, _, err := s.BeginRun(ctx, "parent", RunStart{RunID: "run", Input: &protocol.Message{Role: "user", Content: "read notices"}})
			if err != nil {
				t.Fatal(err)
			}
			rows, basis, err := s.AppendTaskNotices(ctx, RunOwner{SessionID: "parent", RunID: "run", Epoch: v.RunEpoch})
			if err != nil || basis.TerminalID != prevID {
				t.Fatalf("basis=%+v err=%v", basis, err)
			}
			seq := int64(0)
			adm := RequestAdmission{SessionID: "parent", RunID: "run", Purpose: PurposeMain, RequestID: "stale", FirstSeq: &seq, LastSeq: &seq}
			if prevID != "" {
				if len(rows) != 1 {
					t.Fatalf("projected rows=%d", len(rows))
				}
				seq = rows[0].Seq
				adm.Refs = []string{"origin:runtime_notice", "notice:id:" + prevID}
				basis.Visible = []ProjectedNotice{{Seq: seq, Content: rows[0].Message.Content, ID: prevID}}
			}
			adm.Notices = basis
			var currID string
			var currSeq int64
			if mode != "deleted" {
				currID, currSeq = finish("new")
			}
			switch mode {
			case "deleted", "replaced":
				if _, err := s.db.Exec(`DELETE FROM task_state_inbox WHERE notification_id=?`, prevID); err != nil {
					t.Fatal(err)
				}
			case "changed_with_append":
				if _, err := s.db.Exec(`UPDATE session_messages SET json=json_set(json,'$.content','changed') WHERE session_id='parent' AND seq=?`, seq); err != nil {
					t.Fatal(err)
				}
			}
			_, err = s.AdmitRequest(ctx, adm)
			var adv *TerminalNoticeAdvanceError
			wantAdvance := mode == "first" || mode == "append"
			if !errors.Is(err, ErrTaskStateConflict) || errors.As(err, &adv) != wantAdvance {
				t.Fatalf("wrong conflict: %T %v", err, err)
			}
			if wantAdvance && *adv != (TerminalNoticeAdvanceError{PrevTerminalID: prevID, PrevSeq: prevSeq, CurrTerminalID: currID, CurrSeq: currSeq}) {
				t.Fatalf("advance=%+v, want %s@%d -> %s@%d", adv, prevID, prevSeq, currID, currSeq)
			}
			if mode == "changed_with_append" && !strings.Contains(err.Error(), fmt.Sprintf("runtime notice at seq %d changed", seq)) {
				t.Fatalf("content conflict did not take precedence: %v", err)
			}
			if _, err := s.Request(ctx, adm.RequestID); !errors.Is(err, ErrRequestNotFound) {
				t.Fatalf("rejected envelope persisted: %v", err)
			}
			marks, err := s.TaskNotifications(ctx, "parent")
			want := map[string]int{"first": 1, "append": 2, "deleted": 0, "replaced": 1, "changed_with_append": 2}[mode]
			if err != nil || len(marks) != want {
				t.Fatalf("marks=%+v err=%v", marks, err)
			}
			for _, m := range marks {
				if m.AckRequestID != "" {
					t.Fatalf("rejected ACK: %+v", m)
				}
			}
		})
	}
}

func TestPendingRunJobNoticeFollowsDeliveryAcrossReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gapSession(t, s, "session_jobs", "created", "")
	start, _, err := s.BeginRun(ctx, "session_jobs", RunStart{RunID: "run_1"})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: start.ID, RunID: start.CurrentRunID, Epoch: start.RunEpoch}
	settle := func(id, run string) {
		t.Helper()
		j := jobRow(id, JobRunning, time.Now())
		j.RunID = run
		if err := s.InsertJob(ctx, j, 0, 0); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.UpdateJob(ctx, id, JobRunning, JobChange{State: JobFailed}); err != nil || !ok {
			t.Fatalf("settle %s: %t %v", id, ok, err)
		}
	}
	// A full earlier batch is still deliverable, but cannot by itself force a new answer.
	for i := range 8 {
		settle(fmt.Sprintf("earlier-%d", i), "run_0")
	}
	settle("read", owner.RunID)
	if err := s.ReadJobDisposition(ctx, owner.SessionID, "read", JobFailed); err != nil {
		t.Fatal(err)
	}
	if id, err := s.PendingRunJobNotice(ctx, owner); err != nil || id != "" {
		t.Fatalf("prior run or consumed result blocked completion: %q %v", id, err)
	}
	settle("late", owner.RunID)
	peer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for i, want := range []string{"late", "late", ""} {
		if id, err := peer.PendingRunJobNotice(ctx, owner); err != nil || id != want {
			t.Fatalf("batch %d: pending=%q want %q err=%v", i, id, want, err)
		}
		rows, _, err := s.AppendTaskNotices(ctx, owner)
		if err != nil || len(rows) != []int{8, 1, 0}[i] || i == 1 && !strings.Contains(rows[0].Message.Content, `"sourceId":"late"`) {
			t.Fatalf("batch %d: %+v %v", i, rows, err)
		}
	}
}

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

// CARBON-FINAL-002: settling an admitted request to RequestFailed unbinds only its own
// session/request ACK in the same SQLite write transaction, preserves notification identity,
// disposition, other ACKs, conservative RequestUnknown semantics, and the delivery cap (<4),
// and rolls back atomically on SQLite write failure.
func TestTaskNoticeRequestFailedUnbindsAckAtomically(t *testing.T) {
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
	defer func() { _ = peer.Close() }()
	defer func() { _ = s.Close() }()

	for _, id := range []string{"parent", "c_fail", "c_other", "c_unknown", "c_disposed"} {
		gapSession(t, s, id, "created", "")
	}
	for _, child := range []string{"c_fail", "c_other", "c_unknown", "c_disposed"} {
		if err := s.AddRelation(ctx, Relation{ParentSessionID: "parent", ChildSessionID: child, Kind: "subagent"}); err != nil {
			t.Fatal(err)
		}
		done, final := "completed", "final-"+child
		if err := s.Update(ctx, child, Patch{Status: &done, Final: &final}); err != nil {
			t.Fatal(err)
		}
	}

	marks, err := s.TaskNotifications(ctx, "parent")
	if err != nil || len(marks) != 4 {
		t.Fatalf("seed marks: %+v %v", marks, err)
	}
	bySource := func(list []taskstate.TaskMark) map[string]taskstate.TaskMark {
		out := make(map[string]taskstate.TaskMark, len(list))
		for _, m := range list {
			out[m.SourceID] = m
		}
		return out
	}
	seedBySource := bySource(marks)

	// Run 1: deliver all 4 marks and admit distinct requests acknowledging each mark.
	r1, _, err := s.BeginRun(ctx, "parent", RunStart{RunID: "run-1"})
	if err != nil {
		t.Fatal(err)
	}
	owner1 := RunOwner{SessionID: "parent", RunID: "run-1", Epoch: r1.RunEpoch}
	out1, basis1, err := s.AppendTaskNotices(ctx, owner1)
	if err != nil || len(out1) != 4 {
		t.Fatalf("run-1 AppendTaskNotices: len=%d err=%v", len(out1), err)
	}
	rowForNotice := func(rows []RuntimeRow, notifID string) RuntimeRow {
		for _, r := range rows {
			if strings.Contains(r.Message.Content, notifID) {
				return r
			}
		}
		t.Fatalf("missing runtime notice row for %s", notifID)
		return RuntimeRow{}
	}
	admitOne := func(runID, reqID, notifID string, basis NoticeBasis, rr RuntimeRow) {
		seq := rr.Seq
		b := basis
		b.Visible = []ProjectedNotice{{Seq: seq, Content: rr.Message.Content, ID: notifID}}
		adm := RequestAdmission{
			RequestID: reqID, Purpose: PurposeMain, RunID: runID, SessionID: "parent",
			FirstSeq: &seq, LastSeq: &seq,
			Refs:    []string{"origin:runtime_notice", "notice:id:" + notifID},
			Notices: b,
		}
		if _, err := s.AdmitRequest(ctx, adm); err != nil {
			t.Fatalf("AdmitRequest(%s): %v", reqID, err)
		}
	}
	admitOne("run-1", "req-fail", seedBySource["c_fail"].NotificationID, basis1, rowForNotice(out1, seedBySource["c_fail"].NotificationID))
	admitOne("run-1", "req-other", seedBySource["c_other"].NotificationID, basis1, rowForNotice(out1, seedBySource["c_other"].NotificationID))
	admitOne("run-1", "req-unknown", seedBySource["c_unknown"].NotificationID, basis1, rowForNotice(out1, seedBySource["c_unknown"].NotificationID))
	admitOne("run-1", "req-disposed", seedBySource["c_disposed"].NotificationID, basis1, rowForNotice(out1, seedBySource["c_disposed"].NotificationID))

	// Mark c_disposed as read before settling req-disposed as RequestFailed.
	if _, err := s.InspectTaskResult(ctx, "parent", seedBySource["c_disposed"].NotificationID); err != nil {
		t.Fatal(err)
	}

	// Atomicity: a SQLite write failure on task_state_inbox must roll back request_envelopes too.
	if _, err := s.db.Exec(`CREATE TRIGGER fi_clear_ack_fail BEFORE UPDATE ON task_state_inbox WHEN OLD.json->>'$.ackRequestId' = 'req-fail' BEGIN SELECT RAISE(ABORT, 'ack-unbind-fi'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "req-fail", Settlement{To: RequestFailed, Reason: "cancelled"}); err == nil || !strings.Contains(err.Error(), "ack-unbind-fi") {
		t.Fatalf("expected rollback fault, got %v", err)
	}
	if env, err := peer.Request(ctx, "req-fail"); err != nil || env.State != RequestAdmitted {
		t.Fatalf("request_envelopes did not roll back on ACK unbind failure: %+v %v", env, err)
	}
	if m := bySource(mustTaskNotifications(t, peer, "parent"))["c_fail"]; m.AckRequestID != "req-fail" {
		t.Fatalf("task_state_inbox did not roll back: %+v", m)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fi_clear_ack_fail`); err != nil {
		t.Fatal(err)
	}

	// Now settle: req-fail -> RequestFailed, req-disposed -> RequestFailed, req-unknown -> RequestUnknown; leave req-other admitted.
	if err := s.SettleRequest(ctx, "req-fail", Settlement{To: RequestFailed, Reason: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "req-disposed", Settlement{To: RequestFailed, Reason: "recovery_not_dispatched"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "req-unknown", Settlement{To: RequestUnknown, Reason: "provider_error"}); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "parent", "interrupted")

	// Close and reopen DB to verify durability across restart and peer connection visibility.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	after1 := bySource(mustTaskNotifications(t, peer, "parent"))
	mFail := after1["c_fail"]
	origFail := seedBySource["c_fail"]
	if mFail.AckRequestID != "" || mFail.NotificationID != origFail.NotificationID || mFail.Source != origFail.Source ||
		mFail.SourceID != origFail.SourceID || mFail.Status != origFail.Status || mFail.Generation != origFail.Generation ||
		mFail.Attempts != 1 || mFail.LastRunID != "run-1" || mFail.Disposition != "" {
		t.Fatalf("c_fail after RequestFailed: got=%+v orig=%+v", mFail, origFail)
	}
	if mOther := after1["c_other"]; mOther.AckRequestID != "req-other" {
		t.Fatalf("other request ACK modified: %+v", mOther)
	}
	if mUnk := after1["c_unknown"]; mUnk.AckRequestID != "req-unknown" {
		t.Fatalf("RequestUnknown conservative ACK cleared: %+v", mUnk)
	}
	if mDisp := after1["c_disposed"]; mDisp.AckRequestID != "" || mDisp.Disposition != "read" {
		t.Fatalf("disposed mark after RequestFailed: %+v", mDisp)
	}

	// Runs 2..5: only c_fail redelivers, up to attempts == 4 cap; Run 5 delivers nothing.
	for runNum := 2; runNum <= 5; runNum++ {
		rid := fmt.Sprintf("run-%d", runNum)
		r, _, err := s.BeginRun(ctx, "parent", RunStart{RunID: rid})
		if err != nil {
			t.Fatal(err)
		}
		owner := RunOwner{SessionID: "parent", RunID: rid, Epoch: r.RunEpoch}
		out, basis, err := s.AppendTaskNotices(ctx, owner)
		wantCount := 1
		if runNum == 5 {
			wantCount = 0
		}
		if err != nil || len(out) != wantCount {
			t.Fatalf("run %d AppendTaskNotices: len=%d want=%d err=%v", runNum, len(out), wantCount, err)
		}
		if runNum <= 4 {
			if !strings.Contains(out[0].Message.Content, origFail.NotificationID) {
				t.Fatalf("run %d redelivered wrong notice: %q", runNum, out[0].Message.Content)
			}
			reqID := fmt.Sprintf("req-fail-%d", runNum)
			admitOne(rid, reqID, origFail.NotificationID, basis, out[0])
			if err := s.SettleRequest(ctx, reqID, Settlement{To: RequestFailed, Reason: "cancelled"}); err != nil {
				t.Fatal(err)
			}
		}
		finish(t, s, "parent", "interrupted")
	}
	finalMarks := bySource(mustTaskNotifications(t, s, "parent"))
	if finalMarks["c_fail"].Attempts != 4 || finalMarks["c_fail"].AckRequestID != "" {
		t.Fatalf("delivery cap violated or stale ACK left: %+v", finalMarks["c_fail"])
	}
	if finalMarks["c_unknown"].Attempts != 1 || finalMarks["c_unknown"].AckRequestID != "req-unknown" {
		t.Fatalf("RequestUnknown mark changed during redeliveries: %+v", finalMarks["c_unknown"])
	}
	if finalMarks["c_disposed"].Attempts != 1 || finalMarks["c_disposed"].Disposition != "read" {
		t.Fatalf("disposed mark was redelivered or lost disposition: %+v", finalMarks["c_disposed"])
	}
	// Verify the bounded observable final result of c_fail remained intact after RequestFailed unbind & redeliveries.
	view, err := s.InspectTaskResult(ctx, "parent", origFail.NotificationID)
	if err != nil || view["final"] != "final-c_fail" || view["generation"] != origFail.Generation || view["status"] != "completed" {
		t.Fatalf("c_fail observable result corrupted: %+v %v", view, err)
	}
}

// CARBON-FINAL-002: pre-fix RC1 databases containing stale ackRequestId pointers to
// already-failed request_envelopes are repaired minimally, accurately, and idempotently
// via both Reconcile and AppendTaskNotices without rewriting historical transcripts.
func TestTaskNoticeResidualFailedAckRepair(t *testing.T) {
	for _, repairVia := range []string{"reconcile", "append_task_notices"} {
		t.Run(repairVia, func(t *testing.T) {
			ctx := context.Background()
			s, err := Open(filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()

			for _, id := range []string{"parent", "c_stale", "c_unk", "c_ans"} {
				gapSession(t, s, id, "created", "")
			}
			for _, child := range []string{"c_stale", "c_unk", "c_ans"} {
				if err := s.AddRelation(ctx, Relation{ParentSessionID: "parent", ChildSessionID: child, Kind: "subagent"}); err != nil {
					t.Fatal(err)
				}
				done, final := "completed", "res-"+child
				if err := s.Update(ctx, child, Patch{Status: &done, Final: &final}); err != nil {
					t.Fatal(err)
				}
			}
			r1, _, err := s.BeginRun(ctx, "parent", RunStart{RunID: "run-rc1"})
			if err != nil {
				t.Fatal(err)
			}
			out1, basis1, err := s.AppendTaskNotices(ctx, RunOwner{SessionID: "parent", RunID: "run-rc1", Epoch: r1.RunEpoch})
			if err != nil || len(out1) != 3 {
				t.Fatalf("seed AppendTaskNotices: len=%d err=%v", len(out1), err)
			}
			marks := mustTaskNotifications(t, s, "parent")
			bySrc := map[string]taskstate.TaskMark{}
			for _, m := range marks {
				bySrc[m.SourceID] = m
			}
			admit := func(reqID, notifID string) {
				for _, rr := range out1 {
					if strings.Contains(rr.Message.Content, notifID) {
						seq := rr.Seq
						b := basis1
						b.Visible = []ProjectedNotice{{Seq: seq, Content: rr.Message.Content, ID: notifID}}
						if _, err := s.AdmitRequest(ctx, RequestAdmission{
							RequestID: reqID, Purpose: PurposeMain, RunID: "run-rc1", SessionID: "parent",
							FirstSeq: &seq, LastSeq: &seq, Refs: []string{"origin:runtime_notice", "notice:id:" + notifID}, Notices: b,
						}); err != nil {
							t.Fatal(err)
						}
						return
					}
				}
				t.Fatalf("missing row for %s", notifID)
			}
			admit("req-rc1-failed", bySrc["c_stale"].NotificationID)
			admit("req-rc1-unknown", bySrc["c_unk"].NotificationID)
			admit("req-rc1-answered", bySrc["c_ans"].NotificationID)
			if err := s.SettleRequest(ctx, "req-rc1-unknown", Settlement{To: RequestUnknown, Reason: "provider_error"}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AppendAnswered(ctx, "parent", "req-rc1-answered", protocol.Message{Role: "assistant", Content: "ok"}); err != nil {
				t.Fatal(err)
			}
			// Simulate pre-fix RC1 state: request_envelopes is already 'failed' while task_state_inbox still holds ackRequestId.
			if _, err := s.db.Exec(`UPDATE request_envelopes SET state = 'failed', reason = 'recovery_not_dispatched' WHERE request_id = 'req-rc1-failed'`); err != nil {
				t.Fatal(err)
			}
			finish(t, s, "parent", "interrupted")

			snapshotTranscript := func() []string {
				var rows []string
				if err := s.EachMessageFrom(ctx, "parent", 0, func(m Message) error {
					rows = append(rows, fmt.Sprintf("%d:%s:%s", m.Seq, m.Role, string(m.JSON)))
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				return rows
			}
			beforeTranscript := snapshotTranscript()

			if repairVia == "reconcile" {
				if inserted, err := s.Reconcile(ctx, "parent"); err != nil || inserted != 0 {
					t.Fatalf("Reconcile: inserted=%d err=%v", inserted, err)
				}
				// Second Reconcile must be a no-op and never rewrite transcript.
				if inserted, err := s.Reconcile(ctx, "parent"); err != nil || inserted != 0 {
					t.Fatalf("repeat Reconcile: inserted=%d err=%v", inserted, err)
				}
				afterTranscript := snapshotTranscript()
				if len(afterTranscript) != len(beforeTranscript) {
					t.Fatalf("Reconcile rewrote transcript: before=%d after=%d", len(beforeTranscript), len(afterTranscript))
				}
				for i := range beforeTranscript {
					if beforeTranscript[i] != afterTranscript[i] {
						t.Fatalf("transcript row %d modified by Reconcile", i)
					}
				}
				repaired := map[string]taskstate.TaskMark{}
				for _, m := range mustTaskNotifications(t, s, "parent") {
					repaired[m.SourceID] = m
				}
				if repaired["c_stale"].AckRequestID != "" || repaired["c_unk"].AckRequestID != "req-rc1-unknown" || repaired["c_ans"].AckRequestID != "req-rc1-answered" {
					t.Fatalf("unexpected marks after Reconcile repair: %+v", repaired)
				}
			}

			// Next run redelivers ONLY c_stale (whether healed via Reconcile or directly by AppendTaskNotices).
			r2, _, err := s.BeginRun(ctx, "parent", RunStart{RunID: "run-2"})
			if err != nil {
				t.Fatal(err)
			}
			out2, _, err := s.AppendTaskNotices(ctx, RunOwner{SessionID: "parent", RunID: "run-2", Epoch: r2.RunEpoch})
			if err != nil || len(out2) != 1 || !strings.Contains(out2[0].Message.Content, bySrc["c_stale"].NotificationID) {
				t.Fatalf("run-2 redelivery after %s repair: len=%d err=%v", repairVia, len(out2), err)
			}
			afterTranscript := snapshotTranscript()
			for i := range beforeTranscript {
				if beforeTranscript[i] != afterTranscript[i] {
					t.Fatalf("historical transcript row %d altered during %s repair", i, repairVia)
				}
			}
			finalMap := map[string]taskstate.TaskMark{}
			for _, m := range mustTaskNotifications(t, s, "parent") {
				finalMap[m.SourceID] = m
			}
			if finalMap["c_stale"].Attempts != 2 || finalMap["c_stale"].AckRequestID != "" ||
				finalMap["c_unk"].Attempts != 1 || finalMap["c_unk"].AckRequestID != "req-rc1-unknown" ||
				finalMap["c_ans"].Attempts != 1 || finalMap["c_ans"].AckRequestID != "req-rc1-answered" {
				t.Fatalf("final marks after %s repair: %+v", repairVia, finalMap)
			}
		})
	}
}

func mustTaskNotifications(t *testing.T, s *Store, sessionID string) []taskstate.TaskMark {
	t.Helper()
	marks, err := s.TaskNotifications(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return marks
}
