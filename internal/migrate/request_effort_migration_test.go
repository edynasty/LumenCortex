package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestRequestEffortUpgradePreservesHistoryAndGuardedDowngrade(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	old, next := embeddedUpTo(t, 18), embeddedUpTo(t, 19)
	path := filepath.Join(dir, dbFile)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','idle','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO request_envelopes(request_id,session_id,purpose,state,first_seq,last_seq,created_at,updated_at,lineage_complete,reason)
		VALUES('r','s','main','unknown',0,0,'t','t',1,'restart_without_answer')`)
	closeWS(t, ws)
	original := dumpAll(t, inspect(t, path))
	ws = open(t, dir, next)
	if n := qInt(t, ws.DB, `SELECT count(*) FROM request_envelopes WHERE request_id='r' AND state='unknown' AND effort_json IS NULL`); n != 1 {
		t.Fatal("upgrade invented or discarded a historical effort")
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 18); err != nil || dumpAll(t, inspect(t, path)) != original {
		t.Fatalf("empty effort history did not round trip: %v", err)
	}
	ws = open(t, dir, next)
	mustExec(t, ws.DB, `UPDATE request_envelopes SET effort_json='{"source":"override","requested":"high","effective":"high","encoding":"named:high"}' WHERE request_id='r'`)
	closeWS(t, ws)
	populated := dumpAll(t, inspect(t, path))
	if _, _, err := Downgrade(ctx, dir, next, 18); err == nil || dumpAll(t, inspect(t, path)) != populated {
		t.Fatalf("downgrade failed to preserve effort evidence: %v", err)
	}
	if ws, err := Open(ctx, dir, old); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("version 18 opened newer evidence: %v", err)
	}
}
