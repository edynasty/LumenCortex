package migrate

import (
	"errors"
	"strings"
	"testing"
)

func TestSessionContextMarksMigration(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	v34, v35 := embeddedUpTo(t, 34), embeddedUpTo(t, 35)
	ws := open(t, dir, v34)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json)
		VALUES('s','t','t','completed','legacy','{}')`)
	mustExec(t, ws.DB, `INSERT INTO session_messages(session_id,seq,role,json,reasoning_text)
		VALUES('s',0,'assistant','{"role":"assistant","content":"answer"}','display only')`)
	closeWS(t, ws)
	ws = open(t, dir, v35)
	if qInt(t, ws.DB, `SELECT count(*) FROM session_context_marks`) != 0 ||
		qInt(t, ws.DB, `SELECT count(*) FROM session_messages WHERE reasoning_text='display only'`) != 1 {
		t.Fatal("upgrade inferred marks or modified historical display text")
	}
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, v35, 34); err != nil || from != 35 || to != 34 {
		t.Fatalf("empty downgrade: %d -> %d: %v", from, to, err)
	}
	ws = open(t, dir, v35)
	const insert = `INSERT INTO session_context_marks(session_id,revision,cause,kind,outcome,anchor,anchor_digest,witness_json,created_at)
		VALUES('s',1,'exec','fold','refuted',?,'sha256:'||printf('%064d',0),?,'t')`
	for _, tc := range []struct{ anchor, witness string }{
		{strings.Repeat("界", 342), "{}"}, {"valid", "not json"}, {"valid", `{"w":"` + strings.Repeat("界", 1365) + `"}`},
	} {
		if _, err := ws.DB.Exec(insert, tc.anchor, tc.witness); err == nil {
			t.Fatal("accepted oversized anchor or malformed/oversized witness")
		}
	}
	if _, err := ws.DB.Exec(insert, strings.Repeat("x", 1024), `{}`); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{`UPDATE session_context_marks SET anchor='edited'`, `DELETE FROM session_context_marks`,
		`INSERT INTO session_context_marks(session_id,revision,cause,kind,created_at) VALUES('s',2,'exec','reset','t')`,
		`INSERT OR REPLACE INTO session_context_marks(session_id,revision,cause,kind,created_at) VALUES('s',1,'new','reset','t')`,
		`INSERT OR REPLACE INTO session_context_marks(session_id,revision,cause,kind,created_at) VALUES('s',2,'exec','reset','t')`} {
		if _, err := ws.DB.Exec(statement); err == nil {
			t.Fatalf("accepted mutation or duplicated cause: %s", statement)
		}
	}
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, v35, 34); err == nil || from != 35 || to != 35 {
		t.Fatalf("lossy downgrade: %d -> %d: %v", from, to, err)
	}
	ws = open(t, dir, v35)
	if qInt(t, ws.DB, `SELECT length(anchor) FROM session_context_marks`) != 1024 {
		t.Fatal("refused downgrade damaged the original mark")
	}
	mustExec(t, ws.DB, `DELETE FROM sessions WHERE id='s'`)
	if qInt(t, ws.DB, `SELECT count(*) FROM session_context_marks`) != 0 {
		t.Fatal("owner deletion left content behind")
	}
	closeWS(t, ws)
	for _, mutation := range []string{`DROP TABLE session_context_marks`, `DROP INDEX idx_context_mark_target`, `DROP TRIGGER context_mark_immutable`} {
		fixture := t.TempDir()
		closeWS(t, open(t, fixture, v35))
		broken := hotWALCopy(t, fixture, mutation)
		if bad, err := Open(ctx, broken, v35); !errors.Is(err, ErrSchemaMismatch) {
			if bad != nil {
				closeWS(t, bad)
			}
			t.Fatalf("incomplete format 35 (%s): %v", mutation, err)
		}
	}
}
