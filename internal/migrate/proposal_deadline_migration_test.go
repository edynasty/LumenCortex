package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Format 22 keeps proposal history as recorded and fences older binaries: a live proposal without the deadline policy
// or with an explicit one blocks the downgrade, and history of a finished proposal does not.
func TestProposalDeadlineFormatFencesLegacyReaders(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	v21, v22 := embeddedUpTo(t, 21), embeddedUpTo(t, 22)
	path := filepath.Join(dir, dbFile)
	ws := open(t, dir, v21)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','idle','goal','{}')`)
	legacy := `{"tasks":[{"id":"t1","objective":"check","agent":"worker","state":"proposed","bounds":{"maxSteps":4},"proposedAt":"2026-11-29T00:00:00Z"}]}`
	mustExec(t, ws.DB, `INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES('s',1,'t','fixture',?)`, legacy)
	closeWS(t, ws)
	history := func() string {
		db := inspect(t, path)
		defer db.Close()
		rows, err := db.QueryContext(ctx, `SELECT version, json FROM task_states ORDER BY version`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out string
		for rows.Next() {
			var v int64
			var j string
			if err := rows.Scan(&v, &j); err != nil {
				t.Fatal(err)
			}
			out += string(rune('0'+v)) + j + "\n"
		}
		return out
	}
	before := history()

	ws = open(t, dir, v22)
	closeWS(t, ws)
	if history() != before {
		t.Fatal("reopening at format 22 changed the recorded proposal")
	}
	if ws, err := Open(ctx, dir, v21); !errors.Is(err, ErrSchemaTooNew) {
		if ws != nil {
			closeWS(t, ws)
		}
		t.Fatalf("format 21 opened a format 22 state: %v", err)
	}
	if _, _, err := Downgrade(ctx, dir, v22, 21); err == nil || history() != before {
		t.Fatalf("downgrade with a live legacy proposal: %v", err)
	}

	ws = open(t, dir, v22)
	mustExec(t, ws.DB, `INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES('s',2,'t','fixture',?)`,
		`{"tasks":[{"id":"t1","objective":"check","agent":"worker","state":"proposed","bounds":{"maxSteps":4,"deadlineKnown":true,"deadline":"2099-01-01T00:00:00Z","budget":{}},"proposedAt":"2026-11-29T00:00:00Z"}]}`)
	closeWS(t, ws)
	withExplicit := history()
	if _, _, err := Downgrade(ctx, dir, v22, 21); err == nil || history() != withExplicit {
		t.Fatalf("downgrade with a live explicit proposal: %v", err)
	}

	ws = open(t, dir, v22)
	mustExec(t, ws.DB, `INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES('s',3,'t','fixture',?)`,
		`{"tasks":[{"id":"t1","objective":"check","agent":"worker","state":"started","sessionId":"child","bounds":{"maxSteps":4,"deadlineKnown":true,"deadline":"2099-01-01T00:00:00Z","budget":{}},"proposedAt":"2026-11-29T00:00:00Z"}]}`)
	closeWS(t, ws)
	finished := history()
	if _, _, err := Downgrade(ctx, dir, v22, 21); err != nil {
		t.Fatalf("downgrade after the proposal started: %v", err)
	}
	if history() != finished {
		t.Fatal("the downgrade changed the preserved proposal history")
	}
}
