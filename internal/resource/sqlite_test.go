//go:build cgo

package resource

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func TestObserveSQLiteLiveConnection(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "existing.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode=WAL; PRAGMA cache_size=-173;
		CREATE TABLE probe(id INTEGER PRIMARY KEY); INSERT INTO probe VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	wal, err := os.Stat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	stats := ObserveSQLite(ctx, db, path)
	if stats.Pages == nil || stats.Pages.PageSizeBytes <= 0 || stats.Pages.PageCount < 2 || stats.Pages.CacheSize != -173 {
		t.Fatalf("expected live connection pages and cache setting: %+v", stats.Pages)
	}
	if stats.DatabaseBytes == nil || *stats.DatabaseBytes == 0 || stats.WALBytes == nil || *stats.WALBytes != wal.Size() || wal.Size() == 0 {
		t.Fatalf("database/WAL sizes: %+v", stats)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := db.Stats()
	busy := ObserveSQLite(ctx, db, path)
	if busy.Pages != nil || busy.WALBytes == nil || *busy.WALBytes != wal.Size() || db.Stats().WaitCount != before.WaitCount {
		t.Fatalf("busy observer queued for the connection, lost file metadata or changed WAL: %+v", busy)
	}
}
