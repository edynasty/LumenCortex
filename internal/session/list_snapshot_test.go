//go:build cgo

package session

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"
)

func TestLegacySessionListConcurrentDelete(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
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
		at := time.Unix(int64(100+i), 0).UTC()
		if err := writer.Create(ctx, Session{ID: id, Goal: id, Status: "completed", UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}

	// Observe preparation of the first statement reading session payloads.
	// The old offset List releases its selected keys before this statement.
	// The new single statement must return either valid two-row snapshot.
	conn, err := reader.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hydrating, deleted := make(chan struct{}), make(chan struct{})
	var once sync.Once
	err = conn.Raw(func(raw any) error {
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
	})
	closeErr := conn.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("observe payload statement: %v / %v", err, closeErr)
	}
	delErr := make(chan error, 1)
	go func() {
		defer close(deleted)
		select {
		case <-hydrating:
			result, err := writer.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = 'lookahead'`)
			if err == nil {
				n, countErr := result.RowsAffected()
				if countErr != nil || n != 1 {
					err = fmt.Errorf("deleted %d fixture rows, error=%v", n, countErr)
				}
			}
			delErr <- err
		case <-ctx.Done():
			delErr <- ctx.Err()
		}
	}()
	rows, err := reader.List(ctx, 2, 0)
	if deleteErr := <-delErr; deleteErr != nil {
		t.Fatalf("delete barrier: %v", deleteErr)
	}
	if err != nil {
		t.Fatalf("list failed while legitimate concurrent delete left a full page: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != "newest" ||
		(rows[1].ID != "lookahead" && rows[1].ID != "older") ||
		rows[0].Goal != rows[0].ID || rows[1].Goal != rows[1].ID {
		t.Fatalf("expected a coherent page: %+v", rows)
	}
}

func TestLegacySessionListMatchesGetAndOffsetOrder(t *testing.T) {
	store := openFixtureStore(t)
	ctx := t.Context()
	at := time.Unix(500, 0).UTC()
	final := "result"
	expected := map[string]Session{}
	for _, row := range []Session{
		{ID: "early", Goal: "first", CreatedAt: at, UpdatedAt: at, Status: "completed",
			Metadata: json.RawMessage(`{"kind":"early"}`)},
		{ID: "tie-a", Goal: "second", CreatedAt: at, UpdatedAt: at.Add(time.Second),
			Provider: "local", Model: "model", ModelRef: "local/model", AgentID: "agent", Final: &final,
			Usage: json.RawMessage(`{"tokens":3}`), Error: json.RawMessage(`{"detail":"fixture"}`)},
		{ID: "tie-z", Goal: "third", CreatedAt: at, UpdatedAt: at.Add(time.Second), Status: "running"},
	} {
		if err := store.Create(ctx, row); err != nil {
			t.Fatal(err)
		}
		// Independently encode the known fixture defaults: a common scanner
		// regression must not pass merely because List and Get agree.
		if row.Status == "" {
			row.Status = "running"
		}
		if len(row.Metadata) == 0 {
			row.Metadata = json.RawMessage(`{}`)
		}
		row.Executor.Harness = "lcx"
		expected[row.ID] = row
	}
	check := func(limit, offset int, ids ...string) {
		t.Helper()
		got, err := store.List(ctx, limit, offset)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || len(got) != len(ids) {
			t.Fatalf("limit=%d offset=%d: %+v, want %v", limit, offset, got, ids)
		}
		for i, id := range ids {
			want, err := store.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, expected[id]) {
				t.Fatalf("Get(%s): %+v, witness %+v", id, want, expected[id])
			}
			if !reflect.DeepEqual(got[i], expected[id]) {
				t.Fatalf("item %d, limit=%d offset=%d: %+v, want %+v", i, limit, offset, got[i], expected[id])
			}
		}
	}
	check(2, 0, "tie-z", "tie-a")
	check(2, 1, "tie-a", "early")
	check(0, -1, "tie-z", "tie-a", "early")
	check(501, 0, "tie-z", "tie-a", "early")
	check(2, 3)
}

func BenchmarkLegacySessionList(b *testing.B) {
	ctx := b.Context()
	store, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	const count = 200
	for i := range count {
		at := time.Unix(int64(100+i), 0).UTC()
		id := fmt.Sprintf("session-%04d", i)
		if err := store.Create(ctx, Session{ID: id, Goal: "ordinary workflow fixture", UpdatedAt: at, Status: "completed",
			Metadata: json.RawMessage(`{"label":"fixture","value":123}`)}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		got, err := store.List(ctx, count, 0)
		if err != nil || len(got) != count || got[0].ID != "session-0199" {
			b.Fatalf("rows=%d err=%v", len(got), err)
		}
	}
}
