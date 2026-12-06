package corpus

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A committed transaction can sit in the write-ahead log of an evidence database that no reader
// has checkpointed. immutable=1 does not read the WAL, so LoadDB must refuse the file instead of
// returning the sessions of the main file alone (found 2026-12-02: 7 of 260 trial databases).
func TestLoadDBRefusesAPendingWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lumencortex.db")
	exec := func(db *sql.DB, q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	exec(db, `CREATE TABLE sessions (id TEXT PRIMARY KEY, created_at TEXT, updated_at TEXT, status TEXT, goal TEXT, final TEXT, metadata_json TEXT)`)
	exec(db, `CREATE TABLE task_states (session_id TEXT, version INTEGER, json TEXT)`)
	exec(db, `CREATE TABLE session_messages (session_id TEXT, seq INTEGER, role TEXT, json TEXT)`)
	exec(db, `CREATE TABLE journal (at TEXT, event TEXT, payload_json TEXT)`)
	exec(db, `INSERT INTO sessions VALUES ('s1', '2026-11-01T00:00:00Z', '2026-11-01T00:00:00Z', 'completed', 'first', '', '{}')`)
	exec(db, `PRAGMA journal_mode=WAL`)
	exec(db, `PRAGMA wal_autocheckpoint=0`)
	exec(db, `INSERT INTO sessions VALUES ('s2', '2026-11-02T00:00:00Z', '2026-11-02T00:00:00Z', 'completed', 'second', '', '{}')`)
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("fixture: no pending WAL (%v)", err)
	}
	if ss, err := LoadDB(path); err == nil {
		t.Fatalf("pending WAL: loaded %d sessions without error; the WAL's commits were not read", len(ss))
	}
	if err := db.Close(); err != nil { // the last connection checkpoints and removes the WAL
		t.Fatal(err)
	}
	ss, err := LoadDB(path)
	if err != nil || len(ss) != 2 {
		t.Fatalf("checkpointed: %d sessions, err %v; want both commits", len(ss), err)
	}
}

// The agent writes its own agent/result.json between the database and the trial's result.json; the
// trial's task and verifier reward must still be found (EXP-003 R1).
func TestTrialResultSkipsTheAgentsOwnResult(t *testing.T) {
	root := t.TempDir()
	trial := filepath.Join(root, "job", "task__abc")
	db := filepath.Join(trial, "agent", "state", "lumencortex", "workspaces", "w", "lumencortex.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(trial, "agent", "result.json"), `{"status":"completed","final":"done"}`)
	write(filepath.Join(trial, "result.json"), `{"task_name":"fix-git","verifier_result":{"rewards":{"reward":0}}}`)
	task, reward := trialResult(db, root)
	if task != "fix-git" || reward == nil || *reward != 0 {
		t.Fatalf("task %q reward %v", task, reward)
	}
	write(filepath.Join(trial, "result.json"), `{"task_name":"fix-git","verifier_result":null}`)
	if task, reward = trialResult(db, root); task != "fix-git" || reward != nil {
		t.Fatalf("no verifier: task %q reward %v", task, reward)
	}
}
