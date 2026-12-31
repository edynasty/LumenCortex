package migrate

import (
	"context"
	"errors"
	"testing"
)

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
