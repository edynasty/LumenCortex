package migrate

import (
	"context"
	"errors"
	"testing"
)

func TestContextBaseSeqMigrationRoundTrip(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old, next := embeddedUpTo(t, 55), embeddedUpTo(t, 56)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json,context_base_version) VALUES
		('empty','t','t','completed','','{}',0), ('pinned','t','t','completed','','{}',1);
		INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES
		('pinned',1,'t','edit','{"brief":"base"}'), ('pinned',2,'t','edit','{"brief":"latest"}');
		INSERT INTO session_messages(session_id,seq,role,json,reasoning_text) VALUES
		('pinned',7,'assistant','{"role":"assistant","content":"answer"}','display only')`)
	closeWS(t, ws)
	checkLegacy := func(ws *Workspace) {
		t.Helper()
		if qInt(t, ws.DB, `SELECT count(*) FROM sessions s JOIN task_states t ON t.session_id=s.id
			WHERE s.id='pinned' AND s.context_base_version=1 AND ((t.version=1 AND t.json='{"brief":"base"}')
			OR (t.version=2 AND t.json='{"brief":"latest"}'))`) != 2 ||
			qInt(t, ws.DB, `SELECT count(*) FROM session_messages WHERE session_id='pinned' AND seq=7
			AND json='{"role":"assistant","content":"answer"}' AND reasoning_text='display only'`) != 1 {
			t.Fatal("migration changed legacy pin, Task State or display-only history")
		}
	}
	ws = open(t, dir, next)
	checkLegacy(ws)
	if qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE context_base_seq IS NULL`) != 2 {
		t.Fatal("upgrade inferred a context epoch from legacy records")
	}
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, next, 55); err != nil || from != 56 || to != 55 {
		t.Fatalf("clean downgrade %d -> %d: %v", from, to, err)
	}
	ws = open(t, dir, old)
	checkLegacy(ws)
	closeWS(t, ws)
	ws = open(t, dir, next)
	checkLegacy(ws)
	if _, err := ws.DB.Exec(`UPDATE sessions SET context_base_seq=-1`); err == nil {
		t.Fatal("accepted a negative context floor")
	}
	for _, tc := range []struct {
		id           string
		version, seq int
	}{{"empty", 0, 0}, {"pinned", 1, 7}} {
		mustExec(t, ws.DB, `UPDATE sessions SET context_base_seq=? WHERE id=?`, tc.seq, tc.id)
		closeWS(t, ws)
		if from, to, err := Downgrade(ctx, dir, next, 55); err == nil || from != 56 || to != 56 {
			t.Fatalf("lossy downgrade with %s head %d -> %d: %v", tc.id, from, to, err)
		}
		if bad, err := Open(ctx, dir, old); !errors.Is(err, ErrSchemaTooNew) {
			if bad != nil {
				closeWS(t, bad)
			}
			t.Fatalf("old reader after refused downgrade: %v", err)
		}
		ws = open(t, dir, next)
		checkLegacy(ws)
		if qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE id=? AND context_base_version=? AND context_base_seq=?`, tc.id, tc.version, tc.seq) != 1 {
			t.Fatalf("refused downgrade lost %s head", tc.id)
		}
		mustExec(t, ws.DB, `UPDATE sessions SET context_base_seq=NULL WHERE id=?`, tc.id)
	}
	closeWS(t, ws)
	broken := hotWALCopy(t, dir, `ALTER TABLE sessions DROP COLUMN context_base_seq`)
	if bad, err := Open(ctx, broken, next); !errors.Is(err, ErrSchemaMismatch) {
		if bad != nil {
			closeWS(t, bad)
		}
		t.Fatalf("incomplete format 56: %v", err)
	}
}

func TestTaskInboxIndexesRoundTrip(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old, next := embeddedUpTo(t, 48), embeddedUpTo(t, 49)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('p','t','t','created','','{}');
		INSERT INTO task_state_inbox(session_id,created_at,notification_id,json) VALUES
		('p','t',NULL,'{"brief":"edit"}'), ('p','t',printf('%032x',1),'{"attempts":3}'),
		('p','t',printf('%032x',2),'{"ackRequestId":"kept"}')`)
	closeWS(t, ws)
	ws = open(t, dir, next)
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, next, 48); err != nil || from != 49 || to != 48 {
		t.Fatalf("downgrade %d -> %d: %v", from, to, err)
	}
	// A second upgrade also requires the downgrade to have removed all three indexes.
	ws = open(t, dir, next)
	n := qInt(t, ws.DB, `SELECT count(*) FROM task_state_inbox WHERE session_id='p' AND (
		(notification_id IS NULL AND json='{"brief":"edit"}') OR
		(notification_id=printf('%032x',1) AND json='{"attempts":3}') OR
		(notification_id=printf('%032x',2) AND json='{"ackRequestId":"kept"}'))`)
	closeWS(t, ws)
	if n != 3 {
		t.Fatalf("preserved %d of 3 inbox rows", n)
	}
	// hotWALCopy mutates its input, so exercise damaged-schema refusal last.
	if damaged, err := Open(ctx, hotWALCopy(t, dir, `DROP INDEX idx_task_notification_pending`), next); !errors.Is(err, ErrSchemaMismatch) {
		if damaged != nil {
			closeWS(t, damaged)
		}
		t.Fatalf("opened without pending index: %v", err)
	}
}

func TestTaskNoticeMigrationPreservesHostEditsAndRefusesLoss(t *testing.T) {
	ctx := context.Background()
	old, next := embeddedUpTo(t, 27), embeddedUpTo(t, 28)
	dir := t.TempDir()
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('p','t','t','idle','kept','{}'),('c','t','t','running','','{}'); INSERT INTO session_relations(child_session_id,parent_session_id,kind,created_at,metadata_json) VALUES('c','p','subagent','t','{}');INSERT INTO task_state_inbox(session_id,created_at,json) VALUES('p','t','{"brief":"existing"}')`)
	closeWS(t, ws)
	ws = open(t, dir, next)
	if n := qInt(t, ws.DB, `SELECT count(*) FROM task_state_inbox WHERE notification_id IS NULL AND json->>'$.brief'='existing'`); n != 1 {
		t.Fatalf("host edit lost %d", n)
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 27); err != nil {
		t.Fatal(err)
	}
	ws = open(t, dir, next)
	mustExec(t, ws.DB, `UPDATE sessions SET status='completed' WHERE id='c'`)
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 27); err == nil {
		t.Fatal("live obligation discarded")
	}
	if w, err := Open(ctx, dir, old); !errors.Is(err, ErrSchemaTooNew) {
		if w != nil {
			closeWS(t, w)
		}
		t.Fatalf("older reader %v", err)
	}
	ws = open(t, dir, next)
	defer closeWS(t, ws)
	if n := qInt(t, ws.DB, `SELECT count(*) FROM task_state_inbox WHERE notification_id IS NOT NULL AND json->>'$.sourceId'='c'`); n != 1 {
		t.Fatalf("rollback lost mark %d", n)
	}
}
