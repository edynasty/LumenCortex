package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/internal/migrate"
)

// Only the empty schema is shared. Migrate before Open assigns a DB incarnation
// or OpenBound binds a workspace. Never use this for migration or binding tests.
var emptySchema = sync.OnceValues(func() ([]byte, error) {
	set, err := migrate.Embedded()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "lcx-session-schema-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ws, err := migrate.Open(context.Background(), dir, set)
	if err != nil {
		return nil, err
	}
	// VACUUM INTO produces a self-contained image even with WAL enabled.
	image := filepath.Join(dir, "empty.db")
	_, err = ws.DB.Exec(`VACUUM INTO ?`, image)
	if err := errors.Join(err, ws.Close()); err != nil {
		return nil, err
	}
	return os.ReadFile(image)
})

func openFixtureStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	image, err := emptySchema()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lumencortex.db"), image, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestSessionHistoryIsPagedFromSQLite(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), ".lumencortex"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.Create(ctx, Session{ID: "session_test", Goal: "long task"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if _, err := store.AppendMessage(ctx, "session_test", "tool", map[string]any{"index": i, "body": fmt.Sprintf("message-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	messages, err := store.RecentMessages(ctx, "session_test", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 6 {
		t.Fatalf("got %d recent messages, want 6", len(messages))
	}
	if messages[0].Seq != 994 || messages[5].Seq != 999 {
		t.Fatalf("unexpected recent sequence range: %d..%d", messages[0].Seq, messages[5].Seq)
	}
}
