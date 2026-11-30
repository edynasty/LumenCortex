package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestChildRecoveryGrantMigration(t *testing.T) {
	const before = 28
	const after = before + 1
	ctx := context.Background()
	prev, cur := embeddedUpTo(t, before), embeddedUpTo(t, after)
	dir := t.TempDir()
	ws := open(t, dir, prev)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('p','t','t','completed','goal','{}'),('c','t','t','interrupted','child','{}')`)
	closeWS(t, ws)
	snap := dumpAll(t, inspect(t, filepath.Join(dir, dbFile)))
	ws = open(t, dir, cur)
	if qInt(t, ws.DB, `SELECT count(*) FROM child_recovery_grants`) != 0 {
		t.Fatal("migration synthesized an approval")
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, cur, before); err != nil || dumpAll(t, inspect(t, filepath.Join(dir, dbFile))) != snap {
		t.Fatalf("empty grant table did not round trip: %v", err)
	}
	ws = open(t, dir, cur)
	mustExec(t, ws.DB, `INSERT INTO child_recovery_grants VALUES('cmd','c','p','old',6,'sha256:'||lower(hex(zeroblob(32))))`)
	closeWS(t, ws)
	for _, spent := range []bool{false, true} {
		if spent {
			ws = open(t, dir, cur)
			mustExec(t, ws.DB, `INSERT INTO child_recovery_commands VALUES('cmd','c','p','old',6,'resume','c','new',1)`)
			closeWS(t, ws)
		}
		if _, _, err := Downgrade(ctx, dir, cur, before); err == nil {
			t.Fatalf("discarded Host authorization; spent=%v", spent)
		}
	}
	if _, err := Open(ctx, dir, prev); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("older binary: %v", err)
	}
	broken := t.TempDir()
	ws = open(t, broken, prev)
	mustExec(t, ws.DB, `CREATE TRIGGER bind_child_recovery_grant BEFORE INSERT ON child_recovery_commands BEGIN SELECT 1; END`)
	closeWS(t, ws)
	if ws, err := Open(ctx, broken, cur); err == nil {
		closeWS(t, ws)
		t.Fatal("conflicting trigger accepted")
	}
	db := inspect(t, filepath.Join(broken, dbFile))
	if qInt(t, db, `PRAGMA user_version`) != before || qInt(t, db, `SELECT count(*) FROM sqlite_master WHERE name='child_recovery_grants'`) != 0 {
		t.Fatal("partial upgrade")
	}
}
