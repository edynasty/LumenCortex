package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestChildRecoveryFormatUpgradeRollbackAndRefusal(t *testing.T) {
	ctx := context.Background()
	v26, v27 := embeddedUpTo(t, 26), embeddedUpTo(t, 27)
	dir := t.TempDir()
	ws := open(t, dir, v26)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json,current_run_id,run_epoch,retry_contract_json) VALUES('p','t','t','interrupted','goal','{}','r1',1,'{"limit":6,"used":4}')`)
	closeWS(t, ws)
	before := dumpAll(t, inspect(t, filepath.Join(dir, dbFile)))
	ws = open(t, dir, v27)
	if n := qInt(t, ws.DB, `SELECT used FROM retry_allowances WHERE root_id='p'`); n != 4 {
		t.Fatalf("legacy debit lost: %d", n)
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, v27, 26); err != nil || dumpAll(t, inspect(t, filepath.Join(dir, dbFile))) != before {
		t.Fatalf("lossless downgrade %v", err)
	}
	ws = open(t, dir, v27)
	mustExec(t, ws.DB, `INSERT INTO child_recovery_commands VALUES('cmd','p','parent','r1',1,'abandon','p','r1',0)`)
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, v27, 26); err == nil {
		t.Fatal("dropped recovery obligation")
	}
	if _, err := Open(ctx, dir, v26); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("older binary: %v", err)
	}
	broken := t.TempDir()
	ws = open(t, broken, v26)
	mustExec(t, ws.DB, `CREATE TABLE child_run_spend(existing INTEGER)`)
	closeWS(t, ws)
	if ws, err := Open(ctx, broken, v27); err == nil {
		closeWS(t, ws)
		t.Fatal("accepted conflicting schema")
	}
	db := inspect(t, filepath.Join(broken, dbFile))
	if qInt(t, db, `PRAGMA user_version`) != 26 || qInt(t, db, `SELECT count(*) FROM sqlite_master WHERE name='retry_members'`) != 0 {
		t.Fatal("partial migration")
	}
}
