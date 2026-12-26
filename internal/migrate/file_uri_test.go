package migrate

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLiteralDatabasePathAndBackupScrub(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project#1%20 one")
	if runtime.GOOS != "windows" {
		dir += "?mode=ro"
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, dbFile)
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE sessions(id); CREATE TABLE session_messages(json); INSERT INTO session_messages VALUES ('{"content":"kept","reasoning_content":"discarded"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal(err)
	}
	ro, err := sql.Open("sqlite3", readOnlySource(path))
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var msg string
	if err = ro.QueryRow(`SELECT json FROM session_messages`).Scan(&msg); err != nil || !strings.Contains(msg, "kept") {
		t.Fatalf("read-only source diverged: %v", err)
	}
	if _, err = ro.Exec(`DELETE FROM session_messages`); err == nil {
		t.Fatal("read-only source writable")
	}
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = backup(t.Context(), conn, dir, 1); err != nil {
		t.Fatal(err)
	}
	files := backups(t, dir)
	if len(files) != 1 {
		t.Fatalf("backup files: %v", files)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "backups", files[0]))
	if err != nil || !strings.Contains(string(raw), "kept") || strings.Contains(string(raw), "discarded") {
		t.Fatalf("backup was not scrubbed at the literal path: %v", err)
	}
}
