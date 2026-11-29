package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Format 23 round-trips a clean root, refuses to downgrade an unstarted native child or a recorded contract, and an older
// binary refuses to open the newer state.
func TestChildLaunchContractFormatRoundTrip(t *testing.T) {
	ctx := context.Background()
	v22, v23 := embeddedUpTo(t, 22), embeddedUpTo(t, 23)
	path := func(dir string) string { return filepath.Join(dir, dbFile) }

	legacy := t.TempDir()
	ws := open(t, legacy, v22)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('root','t','t','idle','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('native','t','t','created','child',
		'{"subagent":{"parentSessionId":"root","mode":"execution"}}')`)
	closeWS(t, ws)
	ws = open(t, legacy, v23)
	closeWS(t, ws)
	before := dumpAll(t, inspect(t, path(legacy)))
	if _, _, err := Downgrade(ctx, legacy, v23, 22); err == nil {
		t.Fatalf("downgrade of an unstarted native child without a contract was not refused: %v", err)
	}
	if dumpAll(t, inspect(t, path(legacy))) != before {
		t.Fatal("the refused downgrade changed the unstarted native child")
	}

	clean := t.TempDir()
	ws = open(t, clean, v22)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('root','t','t','created','kept','{}')`)
	closeWS(t, ws)
	ws = open(t, clean, v23)
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, clean, v23, 22); err != nil {
		t.Fatal(err)
	}
	ws = open(t, clean, v23)
	if got := qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE id='root' AND goal='kept' AND contract_version=0`); got != 1 {
		t.Fatal("round trip lost the root or granted it a child contract")
	}
	closeWS(t, ws)

	recorded := t.TempDir()
	ws = open(t, recorded, v23)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('root','t','t','idle','goal','{}')`)
	mustExec(t, ws.DB, `UPDATE sessions SET contract_version=1, contract_digest='sha256:9999999999999999999999999999999999999999999999999999999999999999', contract_json='{"version":1}' WHERE id='root'`)
	closeWS(t, ws)
	before = dumpAll(t, inspect(t, path(recorded)))
	if _, _, err := Downgrade(ctx, recorded, v23, 22); err == nil || dumpAll(t, inspect(t, path(recorded))) != before {
		t.Fatalf("downgrade with a recorded contract: %v", err)
	}
	if ws, err := Open(ctx, recorded, v22); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("format 22 opened a format 23 state: %v", err)
	}
}
