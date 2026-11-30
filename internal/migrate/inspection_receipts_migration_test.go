package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Format 25 adds immutable inspection receipts: a clean root round-trips, a receipt blocks downgrade, and an older binary
// refuses to open a state that holds one.
func TestSR03InspectorReceiptFormatRoundTrip(t *testing.T) {
	ctx := context.Background()
	v24, v25 := embeddedUpTo(t, 24), embeddedUpTo(t, 25)
	clean := t.TempDir()
	ws := open(t, clean, v25)
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, clean, v25, 24); err != nil {
		t.Fatalf("downgrade of a clean format 25 root: %v", err)
	}
	ws = open(t, clean, v24)
	closeWS(t, ws)

	receipted := t.TempDir()
	ws = open(t, receipted, v25)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','idle','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO hub_commands(command_id, session_id, run_id, verb, result, created_at) VALUES('cmd','s','run1','effect.inspect','{}','t')`)
	closeWS(t, ws)
	before := dumpAll(t, inspect(t, filepath.Join(receipted, dbFile)))
	if _, _, err := Downgrade(ctx, receipted, v25, 24); err == nil {
		t.Fatal("downgrade discarded an inspection receipt")
	}
	if dumpAll(t, inspect(t, filepath.Join(receipted, dbFile))) != before {
		t.Fatal("the refused downgrade changed the receipted state")
	}
	if ws, err := Open(ctx, receipted, v24); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("format 24 opened a format 25 state: %v", err)
	}
}
