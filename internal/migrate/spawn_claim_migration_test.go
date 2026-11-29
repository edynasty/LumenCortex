package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Migration 21 marks every admitted spawn or start_task execution v0, leaves other executions untouched, and
// round-trips on a safe downgrade. A v1 receipt, or a newer schema for an older binary, is refused.
func TestSpawnClaimUpgradeAndGuardedDowngrade(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	old, next := embeddedUpTo(t, 20), embeddedUpTo(t, 21)
	path := filepath.Join(dir, dbFile)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','running','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO request_envelopes(request_id,session_id,purpose,state,first_seq,last_seq,created_at,updated_at,lineage_complete,reason)
		VALUES('r','s','main','answered',0,0,'t','t',1,NULL)`)
	for _, row := range []struct{ exec, tool string }{{"ex-spawn", "spawn_subagent"}, {"ex-bash", "bash"}} {
		mustExec(t, ws.DB, `INSERT INTO derived_origins(session_id,run_id,kind,target_ref,source_kind,source_ref,origin_class,derived_from,lineage_complete,
			execution_id,tool_name,args_digest,pre_ref,pre_unavailable,outcome,created_at,updated_at)
			VALUES('s',NULL,'execution',?,'request','r','tool_execution',NULL,1,?,?,'sha256:1111111111111111111111111111111111111111111111111111111111111111',NULL,1,'admitted','t','t')`, row.exec, row.exec, row.tool)
	}
	closeWS(t, ws)
	original := dumpAll(t, inspect(t, path))

	ws = open(t, dir, next)
	if n := qInt(t, ws.DB, `SELECT count(*) FROM derived_origins WHERE execution_id='ex-spawn' AND spawn_claim_json='{"version":0}'`); n != 1 {
		t.Fatal("the spawn execution was not marked v0")
	}
	if n := qInt(t, ws.DB, `SELECT count(*) FROM derived_origins WHERE execution_id='ex-bash' AND spawn_claim_json IS NULL`); n != 1 {
		t.Fatal("an unrelated execution gained a claim")
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 20); err != nil || dumpAll(t, inspect(t, path)) != original {
		t.Fatalf("v0 history did not round trip: %v", err)
	}

	ws = open(t, dir, next)
	mustExec(t, ws.DB, `UPDATE derived_origins SET spawn_claim_json='{"version":1,"childId":"c-1","digest":"sha256:7777777777777777777777777777777777777777777777777777777777777777"}' WHERE execution_id='ex-spawn'`)
	closeWS(t, ws)
	receipt := dumpAll(t, inspect(t, path))
	if _, _, err := Downgrade(ctx, dir, next, 20); err == nil || dumpAll(t, inspect(t, path)) != receipt {
		t.Fatalf("downgrade dropped a v1 spawn receipt: %v", err)
	}
	if ws, err := Open(ctx, dir, old); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("version 20 opened a newer spawn claim: %v", err)
	}
}
