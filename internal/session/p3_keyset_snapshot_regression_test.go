//go:build cgo

package session

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"
)

func TestSolP3KeysetDeliversContinuationWhenSelectedRowDisappears(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	reader, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	writer, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	for i, id := range []string{"older", "lookahead", "newest"} {
		if err := writer.Create(ctx, Session{ID: id, Goal: id, Status: "completed", UpdatedAt: time.Unix(int64(100+i), 0)}); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := reader.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hydrating, deleted := make(chan struct{}), make(chan struct{})
	var once sync.Once
	if err := conn.Raw(func(raw any) error {
		raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(func(op int, table, col, _ string) int {
			if op == sqlite3.SQLITE_READ && table == "sessions" && col == "goal" {
				once.Do(func() {
					close(hydrating)
					select {
					case <-deleted:
					case <-ctx.Done():
					}
				})
			}
			return sqlite3.SQLITE_OK
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	delErr := make(chan error, 1)
	go func() {
		defer close(deleted)
		select {
		case <-hydrating:
			delErr <- writer.Delete(ctx, "lookahead")
		case <-ctx.Done():
			delErr <- ctx.Err()
		}
	}()
	// Limit 2 is a Host page of 1 plus lookahead. The ordered key window is
	// [newest, lookahead]; delete the lookahead before separate hydration.
	rows, err := reader.ListKeyset(ctx, "", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-delErr; err != nil {
		t.Fatalf("delete barrier: %v", err)
	}
	if len(rows) < 2 {
		t.Fatalf("limit+1 continuation evidence was lost: returned %d row(s), while older still exists", len(rows))
	}
}
