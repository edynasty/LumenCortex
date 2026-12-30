//go:build darwin || linux

package importsqlite

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

func TestIndexReaderCannotWriteOrFollowSidecars(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := safefs.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "fixture.db"
	path := filepath.Join(dir, name)
	unreachable := func(*sql.Tx) error {
		t.Fatal("reader ran for an inadmissible database")
		return nil
	}
	if err := Read(t.Context(), root, dir, name, unreachable); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing index: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created source database: %v", err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE session(title TEXT); INSERT INTO session VALUES('initial')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	err = Read(t.Context(), root, dir, name, func(tx *sql.Tx) error {
		var title string
		if err := tx.QueryRow(`SELECT title FROM session`).Scan(&title); err != nil || title != "initial" {
			t.Fatalf("read %q: %v", title, err)
		}
		if _, err := tx.Exec(`UPDATE session SET title='unexpected'`); err == nil {
			t.Fatal("accepted a write on the read-only connection")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("reader created WAL sidecars: %+v: %v", files, err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), path+"-wal"); err != nil {
		t.Fatal(err)
	}
	if err := Read(t.Context(), root, dir, name, unreachable); err == nil {
		t.Fatal("accepted a linked WAL sidecar")
	}
}
