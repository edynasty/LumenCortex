package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestPrefixEvidenceFormatPreservesHistory(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	old, next := embeddedUpTo(t, 25), embeddedUpTo(t, 26)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','idle','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO request_envelopes(request_id,session_id,purpose,state,first_seq,last_seq,created_at,updated_at,lineage_complete,reason)
		VALUES('old','s','main','unknown',0,0,'t','t',1,'restart_without_answer')`)
	closeWS(t, ws)
	path := filepath.Join(dir, dbFile)
	original := dumpAll(t, inspect(t, path))
	ws = open(t, dir, next)
	if qInt(t, ws.DB, `SELECT count(*) FROM request_envelopes WHERE request_id='old' AND state='unknown' AND prefix_evidence_json IS NULL`) != 1 {
		t.Fatal("migration reclassified older history or invented a prefix measurement")
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 25); err != nil || dumpAll(t, inspect(t, path)) != original {
		t.Fatalf("legacy history did not round trip: %v", err)
	}
	ws = open(t, dir, next)
	mustExec(t, ws.DB, `UPDATE request_envelopes SET prefix_evidence_json='{}' WHERE request_id='old'`)
	closeWS(t, ws)
	before := dumpAll(t, inspect(t, path))
	if _, _, err := Downgrade(ctx, dir, next, 25); err == nil || dumpAll(t, inspect(t, path)) != before {
		t.Fatalf("downgrade discarded recorded evidence: %v", err)
	}
	if ws, err := Open(ctx, dir, old); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("old binary opened new history: %v", err)
	}
}

func TestPrefixEvidenceMigrationFailureIsAtomic(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	old, next := embeddedUpTo(t, 25), embeddedUpTo(t, 26)
	ws := open(t, dir, old)
	// Fail the second statement after ALTER TABLE succeeded.
	mustExec(t, ws.DB, `CREATE INDEX idx_main_prefix_order ON request_envelopes(purpose)`)
	closeWS(t, ws)
	if ws, err := Open(ctx, dir, next); err == nil {
		closeWS(t, ws)
		t.Fatal("migration ignored the conflicting index")
	}
	ws = open(t, dir, old)
	defer closeWS(t, ws)
	if qInt(t, ws.DB, `PRAGMA user_version`) != 25 || qInt(t, ws.DB, `SELECT count(*) FROM pragma_table_info('request_envelopes') WHERE name='prefix_evidence_json'`) != 0 {
		t.Fatal("failed migration left a partial schema or version bump")
	}
}
