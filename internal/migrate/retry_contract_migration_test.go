package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Migration 20 adds the session recovery contract and the envelope charge flag. The upgrade keeps history with both
// empty, the downgrade round-trips it, and an older binary is refused while either a contract or a charge exists.
func TestRetryContractUpgradePreservesHistoryAndGuardedDowngrade(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	old, next := embeddedUpTo(t, 19), embeddedUpTo(t, 20)
	path := filepath.Join(dir, dbFile)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','idle','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO request_envelopes(request_id,session_id,purpose,state,first_seq,last_seq,created_at,updated_at,lineage_complete,reason)
		VALUES('r','s','main','unknown',0,0,'t','t',1,'restart_without_answer')`)
	closeWS(t, ws)
	original := dumpAll(t, inspect(t, path))
	ws = open(t, dir, next)
	if n := qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE id='s' AND retry_contract_json IS NULL`) +
		qInt(t, ws.DB, `SELECT count(*) FROM request_envelopes WHERE request_id='r' AND state='unknown' AND recovery_charged=0`); n != 2 {
		t.Fatal("upgrade invented a recovery contract or a charge for history")
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 19); err != nil || dumpAll(t, inspect(t, path)) != original {
		t.Fatalf("empty recovery history did not round trip: %v", err)
	}

	ws = open(t, dir, next)
	mustExec(t, ws.DB, `UPDATE sessions SET retry_contract_json='{"limit":2,"used":0}' WHERE id='s'`)
	closeWS(t, ws)
	withContract := dumpAll(t, inspect(t, path))
	if _, _, err := Downgrade(ctx, dir, next, 19); err == nil || dumpAll(t, inspect(t, path)) != withContract {
		t.Fatalf("downgrade dropped an active recovery contract: %v", err)
	}

	ws = open(t, dir, next)
	mustExec(t, ws.DB, `UPDATE sessions SET retry_contract_json=NULL WHERE id='s'`)
	mustExec(t, ws.DB, `UPDATE request_envelopes SET recovery_charged=1 WHERE request_id='r'`)
	closeWS(t, ws)
	charged := dumpAll(t, inspect(t, path))
	if _, _, err := Downgrade(ctx, dir, next, 19); err == nil || dumpAll(t, inspect(t, path)) != charged {
		t.Fatalf("downgrade dropped a charged recovery with an empty contract: %v", err)
	}
	if ws, err := Open(ctx, dir, old); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("version 19 opened newer recovery evidence: %v", err)
	}
}
