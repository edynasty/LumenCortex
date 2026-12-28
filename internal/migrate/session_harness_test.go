package migrate

import (
	"errors"
	"slices"
	"testing"
)

func TestSessionHarnessMigration(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	v35, v36 := embeddedUpTo(t, 35), embeddedUpTo(t, 36)
	ws := open(t, dir, v35)
	legacy := []string{`{"harness":"custom"}`, `{"harness":{"harness":"omp"}}`}
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json)
		VALUES('a','t','t','created','one',?),('b','t','t','created','two',?)`, legacy[0], legacy[1])
	closeWS(t, ws)

	ws = open(t, dir, v36)
	if got := qStrings(t, ws.DB, `SELECT metadata_json FROM sessions WHERE harness='lcx'
		AND harness_remote_id IS NULL AND harness_paths_json IS NULL ORDER BY id`); !slices.Equal(got, legacy) {
		t.Fatalf("legacy sessions were reclassified or host data changed: %q", got)
	}
	const insert = `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json,harness,harness_paths_json)
		VALUES('peer','t','t','created','external','{}',?,?)`
	for _, tc := range []struct{ name, paths string }{
		{"unknown", `[]`}, {"lcx", `["file"]`}, {"agy", `{}`}, {"omp", `bad json`},
	} {
		if _, err := ws.DB.Exec(insert, tc.name, tc.paths); err == nil {
			t.Fatalf("accepted invalid executor: %+v", tc)
		}
	}
	mustExec(t, ws.DB, insert, "omp", `["a.go"]`)
	for _, change := range []string{`harness='agy'`, `harness_paths_json=NULL`} {
		if _, err := ws.DB.Exec(`UPDATE sessions SET ` + change + ` WHERE id='peer'`); err == nil {
			t.Fatalf("allowed session rebinding: %s", change)
		}
	}
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, v36, 35); err == nil || from != 36 || to != 36 {
		t.Fatalf("downgrade would turn a draft external session native: %d -> %d: %v", from, to, err)
	}
	ws = open(t, dir, v36)
	if qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE id='peer' AND harness='omp'
		AND harness_remote_id IS NULL AND harness_paths_json='["a.go"]'`) != 1 {
		t.Fatal("refused downgrade damaged the draft")
	}
	mustExec(t, ws.DB, `DELETE FROM sessions WHERE id='peer'`)
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, v36, 35); err != nil || from != 36 || to != 35 {
		t.Fatalf("native-only downgrade: %d -> %d: %v", from, to, err)
	}
	ws = open(t, dir, v35)
	if got := qStrings(t, ws.DB, `SELECT metadata_json FROM sessions ORDER BY id`); !slices.Equal(got, legacy) {
		t.Fatalf("downgrade changed host metadata: %q", got)
	}
	closeWS(t, ws)
	closeWS(t, open(t, dir, v36))
}

func TestSessionHarnessFormatMismatch(t *testing.T) {
	v36 := embeddedUpTo(t, 36)
	for _, mutation := range []string{
		`ALTER TABLE sessions RENAME COLUMN harness TO other`,
		`ALTER TABLE sessions RENAME COLUMN harness_paths_json TO other`,
		`ALTER TABLE sessions RENAME COLUMN harness_remote_id TO other`,
		`DROP TRIGGER session_harness_immutable`,
	} {
		dir := t.TempDir()
		closeWS(t, open(t, dir, v36))
		broken := hotWALCopy(t, dir, mutation)
		if ws, err := Open(t.Context(), broken, v36); !errors.Is(err, ErrSchemaMismatch) {
			if ws != nil {
				closeWS(t, ws)
			}
			t.Fatalf("incomplete format 36 (%s): %v", mutation, err)
		}
	}
}
