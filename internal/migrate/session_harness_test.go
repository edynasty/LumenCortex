package migrate

import (
	"errors"
	"slices"
	"strings"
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

func TestHarnessSettingsMigration(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	v36, v37 := embeddedUpTo(t, 36), embeddedUpTo(t, 37)
	ws := open(t, dir, v36)
	const spoof = `{"harness":{"harness":"opencode","settings":[{"id":"mode","value":"default"}]}}`
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json,harness,harness_remote_id,harness_paths_json) VALUES
		('native','t','t','created','native',?,'lcx',NULL,NULL),
		('peer','t','t','completed','external','{}','omp','remote','["a.go"]'),
		('draft','t','t','created','external','{}','agy',NULL,NULL)`, spoof)
	mustExec(t, ws.DB, `INSERT INTO session_messages(session_id,seq,role,json,reasoning_text)
		VALUES('peer',0,'assistant','{"content":"answer"}','display only')`)
	closeWS(t, ws)

	const insert = `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json,harness)
		VALUES('custom','t','t','created','external','{}',?)`
	checkOriginal := func() {
		t.Helper()
		if qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE
			(id='native' AND harness='lcx' AND metadata_json=? AND harness_remote_id IS NULL AND harness_paths_json IS NULL) OR
			(id='peer' AND harness='omp' AND harness_remote_id='remote' AND harness_paths_json='["a.go"]') OR
			(id='draft' AND harness='agy' AND harness_remote_id IS NULL AND harness_paths_json IS NULL)`, spoof) != 3 ||
			qInt(t, ws.DB, `SELECT count(*) FROM session_messages WHERE session_id='peer' AND seq=0 AND json='{"content":"answer"}' AND reasoning_text='display only'`) != 1 ||
			qInt(t, ws.DB, `SELECT count(*) FROM pragma_foreign_key_check`) != 0 {
			t.Fatal("migration changed existing bindings, metadata or dependent messages")
		}
		for _, change := range []string{`harness='agy'`, `harness_paths_json=NULL`, `harness_remote_id='other'`, `harness_remote_id=NULL`} {
			if _, err := ws.DB.Exec(`UPDATE sessions SET ` + change + ` WHERE id='peer'`); err == nil {
				t.Fatalf("allowed session rebinding: %s", change)
			}
		}
	}
	ws = open(t, dir, v37)
	checkOriginal()
	if qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE harness_settings_json IS NOT NULL`) != 0 {
		t.Fatal("populated unconfirmed settings")
	}
	for _, name := range []string{"", "1agent", "-agent", "ABC", "a_b", "a/cli", "a.1", "a b", "a\n", "é", "a\x00", "a\x00!", strings.Repeat("a", 65)} {
		if _, err := ws.DB.Exec(insert, name); err == nil {
			t.Fatalf("accepted malformed executor %q", name)
		}
	}
	for _, query := range []string{
		`UPDATE sessions SET harness_remote_id='remote' WHERE id='native'`,
		`UPDATE sessions SET harness_settings_json='[{"id":"mode","value":"plan"}]' WHERE id='draft'`,
		`UPDATE sessions SET harness_settings_json='{}' WHERE id='peer'`,
		`UPDATE sessions SET harness_settings_json='broken' WHERE id='peer'`,
	} {
		if _, err := ws.DB.Exec(query); err == nil {
			t.Fatalf("accepted invalid binding: %s", query)
		}
	}
	for _, name := range []string{"a", strings.Repeat("a", 64), "opencode"} {
		mustExec(t, ws.DB, insert, name)
		mustExec(t, ws.DB, `DELETE FROM sessions WHERE id='custom'`)
	}
	refuseLoss := func() {
		t.Helper()
		closeWS(t, ws)
		if from, to, err := Downgrade(ctx, dir, v37, 36); err == nil || from != 37 || to != 37 {
			t.Fatalf("unsafe downgrade: %d -> %d: %v", from, to, err)
		}
		ws = open(t, dir, v37)
		checkOriginal()
	}
	mustExec(t, ws.DB, insert, "agent-42")
	refuseLoss()
	if qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE id='custom' AND harness='agent-42'`) != 1 {
		t.Fatal("refused downgrade lost custom executor")
	}
	mustExec(t, ws.DB, `DELETE FROM sessions WHERE id='custom'`)
	const settings = `[{"id":"mode","value":"plan"}]`
	mustExec(t, ws.DB, `UPDATE sessions SET harness_settings_json=? WHERE id='peer'`, settings)
	refuseLoss()
	if qInt(t, ws.DB, `SELECT count(*) FROM sessions WHERE id='peer' AND harness_settings_json=?`, settings) != 1 {
		t.Fatal("refused downgrade lost confirmed settings")
	}
	mustExec(t, ws.DB, `UPDATE sessions SET harness_settings_json=NULL WHERE id='peer'`)
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, v37, 36); err != nil || from != 37 || to != 36 {
		t.Fatalf("lossless downgrade: %d -> %d: %v", from, to, err)
	}
	ws = open(t, dir, v36)
	checkOriginal()
	if _, err := ws.DB.Exec(insert, "opencode"); err == nil {
		t.Fatal("downgrade failed to restore version 36 executor check")
	}
	closeWS(t, ws)
	ws = open(t, dir, v37)
	checkOriginal()
	closeWS(t, ws)
	broken := hotWALCopy(t, dir, `ALTER TABLE sessions DROP COLUMN harness_settings_json`)
	if bad, err := Open(ctx, broken, v37); !errors.Is(err, ErrSchemaMismatch) {
		if bad != nil {
			closeWS(t, bad)
		}
		t.Fatalf("incomplete format 37: %v", err)
	}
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
