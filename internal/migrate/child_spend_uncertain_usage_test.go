package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// Format 33 adds child_run_spend.uncertain_usage (INTEGER NOT NULL DEFAULT 0 CHECK(>=0)).
// Legacy format-32 rows upgrade with uncertain_usage=0; format-32 binaries refuse format-33
// workspaces with ErrSchemaTooNew; downgrade 33->32 succeeds only when no row carries
// uncertain_usage > 0; and an incomplete v33 schema fails checkVersion with ErrSchemaMismatch.
func TestChildSpendUncertainUsageMigrationAndDowngrade(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	v32, v33 := embeddedUpTo(t, 32), embeddedUpTo(t, 33)
	path := filepath.Join(dir, dbFile)

	ws := open(t, dir, v32)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('child-legacy','2026-12-13T00:00:00Z','2026-12-13T00:00:00Z','interrupted','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO child_run_spend(session_id,run_id,requests,tools,tokens,cost,unpriced) VALUES('child-legacy','run-1',2,1,500,0.02,0)`)
	closeWS(t, ws)

	beforeSchema := normalizedSchema(t, path)
	beforeData := dumpAll(t, inspect(t, path))

	// Failed 0033 migration must roll back cleanly without mutating v32 state.
	body, err := embedded.ReadFile("sql/0033_child_spend_uncertain_usage.sql")
	if err != nil {
		t.Fatal(err)
	}
	fsys := embeddedFSUpTo(t, 32)
	fsys["0033_child_spend_uncertain_usage.sql"] = &fstest.MapFile{Data: append(body, []byte("\nINSERT INTO no_such_table VALUES(1);")...)}
	broken, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, dir, broken); err == nil {
		t.Fatal("broken 0033 migration was accepted")
	}
	if uv := qInt(t, inspect(t, path), `PRAGMA user_version`); uv != 32 {
		t.Fatalf("user_version after failed 0033 = %d, want 32", uv)
	}
	if normalizedSchema(t, path) != beforeSchema || dumpAll(t, inspect(t, path)) != beforeData {
		t.Fatal("failed 0033 migration modified existing v32 state")
	}

	// Upgrade v32 -> v33 preserves legacy child_run_spend rows with uncertain_usage = 0.
	ws33 := open(t, dir, v33)
	if ws33.From != 32 || ws33.To != 33 {
		closeWS(t, ws33)
		t.Fatalf("upgrade From=%d To=%d, want 32->33", ws33.From, ws33.To)
	}
	if got := qInt(t, ws33.DB, `SELECT uncertain_usage FROM child_run_spend WHERE session_id='child-legacy' AND run_id='run-1'`); got != 0 {
		closeWS(t, ws33)
		t.Fatalf("legacy row uncertain_usage = %d, want 0", got)
	}
	// CHECK(uncertain_usage >= 0) must reject negative values.
	if _, err := ws33.DB.Exec(`INSERT INTO child_run_spend(session_id,run_id,requests,tools,tokens,cost,unpriced,uncertain_usage) VALUES('child-legacy','run-neg',1,0,0,0,0,-1)`); err == nil {
		closeWS(t, ws33)
		t.Fatal("CHECK constraint accepted negative uncertain_usage")
	}
	closeWS(t, ws33)

	// Format-32 binary must refuse to open a format-33 workspace.
	if older, err := Open(ctx, dir, v32); !errors.Is(err, ErrSchemaTooNew) {
		if older != nil {
			closeWS(t, older)
		}
		t.Fatalf("format-32 binary opened format-33 workspace: %v", err)
	}

	// Clean round-trip: downgrade 33 -> 32 succeeds when all rows have uncertain_usage = 0.
	from, now, err := Downgrade(ctx, dir, v33, 32)
	if err != nil || from != 33 || now != 32 {
		t.Fatalf("clean downgrade 33->32 = (%d, %d, %v), want (33, 32, nil)", from, now, err)
	}
	if normalizedSchema(t, path) != beforeSchema || dumpAll(t, inspect(t, path)) != beforeData {
		t.Fatal("clean downgrade 33->32 mutated schema or legacy rows")
	}
	closeWS(t, open(t, dir, v32))
	closeWS(t, open(t, dir, v33))

	// Refused downgrade when any row carries uncertain_usage > 0; DB stays at 33 untouched.
	ws33 = open(t, dir, v33)
	mustExec(t, ws33.DB, `INSERT INTO child_run_spend(session_id,run_id,requests,tools,tokens,cost,unpriced,uncertain_usage) VALUES('child-legacy','run-uncertain',1,0,120,0.01,0,1)`)
	closeWS(t, ws33)

	snapshot := dumpAll(t, inspect(t, path))
	from, now, err = Downgrade(ctx, dir, v33, 32)
	if err == nil || from != 33 || now != 33 {
		t.Fatalf("downgrade with uncertain_usage > 0 = (%d, %d, %v), want refusal at 33", from, now, err)
	}
	if uv := qInt(t, inspect(t, path), `PRAGMA user_version`); uv != 33 {
		t.Fatalf("user_version after refused downgrade = %d, want 33", uv)
	}
	if dumpAll(t, inspect(t, path)) != snapshot {
		t.Fatal("refused downgrade mutated database")
	}

	// Incomplete v33 schema (missing uncertain_usage) must be rejected with ErrSchemaMismatch.
	mismatchDir := t.TempDir()
	closeWS(t, open(t, mismatchDir, v33))
	mismatchDir = hotWALCopy(t, mismatchDir, `ALTER TABLE child_run_spend DROP COLUMN uncertain_usage`)
	if wsBad, err := Open(ctx, mismatchDir, v33); !errors.Is(err, ErrSchemaMismatch) {
		if wsBad != nil {
			closeWS(t, wsBad)
		}
		t.Fatalf("incomplete v33 schema error = %v, want ErrSchemaMismatch", err)
	}
}
