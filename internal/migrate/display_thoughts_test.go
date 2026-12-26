package migrate

import (
	"errors"
	"testing"
)

func TestDisplayThoughtsMigration(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	v33, v34 := embeddedUpTo(t, 33), embeddedUpTo(t, 34)
	ws := open(t, dir, v33)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json)
		VALUES('s','2026-12-01','2026-12-01','completed','legacy','{}')`)
	mustExec(t, ws.DB, `INSERT INTO session_messages(session_id,seq,role,json) VALUES
		('s',0,'user','{"role":"user","content":"question"}'),
		('s',1,'assistant','{"role":"assistant","content":"answer"}')`)
	closeWS(t, ws)
	ws = open(t, dir, v34)
	if n := qInt(t, ws.DB, `SELECT count(*) FROM session_messages WHERE reasoning_text = '' AND json_extract(json,'$.content') IN ('question','answer')`); n != 2 {
		t.Fatalf("legacy content or default changed: %d rows", n)
	}
	if _, err := ws.DB.Exec(`UPDATE session_messages SET reasoning_text='wrong role' WHERE seq=0`); err == nil {
		t.Fatal("user row accepted a display thought")
	}
	if _, err := ws.DB.Exec(`UPDATE session_messages SET reasoning_text=printf('%.*c',65537,'x') WHERE seq=1`); err == nil {
		t.Fatal("accepted an oversized display thought")
	}
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, v34, 33); err != nil || from != 34 || to != 33 {
		t.Fatalf("clean downgrade: %d -> %d, %v", from, to, err)
	}
	ws = open(t, dir, v34)
	mustExec(t, ws.DB, `UPDATE session_messages SET reasoning_text='visible summary' WHERE seq=1`)
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, v34, 33); err == nil || from != 34 || to != 34 {
		t.Fatalf("lossy downgrade: %d -> %d, %v", from, to, err)
	}
	ws = open(t, dir, v34)
	if qInt(t, ws.DB, `SELECT count(*) FROM session_messages WHERE seq=1 AND reasoning_text='visible summary'`) != 1 {
		t.Fatal("refused downgrade lost the saved summary")
	}
	closeWS(t, ws)
	broken := hotWALCopy(t, dir, `ALTER TABLE session_messages DROP COLUMN reasoning_text`)
	if bad, err := Open(ctx, broken, v34); !errors.Is(err, ErrSchemaMismatch) {
		if bad != nil {
			closeWS(t, bad)
		}
		t.Fatalf("incomplete format 34: %v", err)
	}
}
