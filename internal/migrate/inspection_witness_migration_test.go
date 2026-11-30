package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Format 24 adds an immutable inspection witness column: an upgraded clean root downgrades, a witness held in a
// migrated database blocks downgrade, and an older binary refuses to open the newer state.
func TestSR03InspectorFormatFencesLegacyReaders(t *testing.T) {
	ctx := context.Background()
	v23, v24 := embeddedUpTo(t, 23), embeddedUpTo(t, 24)
	digest := `'sha256:` + "0000000000000000000000000000000000000000000000000000000000000000" + `'`

	clean := t.TempDir()
	ws := open(t, clean, v24)
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, clean, v24, 23); err != nil {
		t.Fatalf("downgrade of a clean format 24 root: %v", err)
	}
	ws = open(t, clean, v23)
	closeWS(t, ws)

	witnessed := t.TempDir()
	ws = open(t, witnessed, v24)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','idle','goal','{}')`)
	mustExec(t, ws.DB, `INSERT INTO derived_origins(session_id, kind, target_ref, source_kind, source_ref, origin_class, lineage_complete,
		execution_id, tool_name, args_digest, outcome, created_at, updated_at, inspection_pre_json)
		VALUES('s','execution','e','request','r','c',0,'e','write_file',`+digest+`,'admitted','t','t','{"version":1}')`)
	if _, err := ws.DB.Exec(`UPDATE derived_origins SET inspection_pre_json = '{"version":2}' WHERE execution_id = 'e'`); err == nil {
		t.Fatal("a witness was rewritten after its admission")
	}
	closeWS(t, ws)
	before := dumpAll(t, inspect(t, filepath.Join(witnessed, dbFile)))
	if _, _, err := Downgrade(ctx, witnessed, v24, 23); err == nil {
		t.Fatal("downgrade discarded an inspection witness")
	}
	if dumpAll(t, inspect(t, filepath.Join(witnessed, dbFile))) != before {
		t.Fatal("the refused downgrade changed the witnessed state")
	}
	if ws, err := Open(ctx, witnessed, v23); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("format 23 opened a format 24 state: %v", err)
	}
}
