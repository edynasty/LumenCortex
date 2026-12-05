package runtime

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// Delete B may settle A's first committed batch, but that cannot discharge the duty for A's
// subsequent writes. No checkout is attached; this exercises the real privacy fence and purge
// path whether or not a build permits automatic worktree cleanup.
func TestPrivacyCheckpointConcurrentDeletes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	workspace := t.TempDir()
	a, b := openEngineAt(t, workspace), openEngineAt(t, workspace)
	first, second := newTestSession(t, a, "delete A"), newTestSession(t, b, "delete B")
	keep := newTestSession(t, b, "unrelated session")
	seedSQL(t, a, []any{`WITH RECURSIVE nums(i) AS (SELECT 2 UNION ALL SELECT i+1 FROM nums WHERE i < ?)
		INSERT INTO session_messages(session_id,seq,role,json) SELECT ?,i,'user',json_object('role','user','content',?) FROM nums`,
		3 * session.PurgeBatchRows, first.ID, privacySentinel})

	steps := make(chan int, 1)
	continueA := make(chan struct{})
	var step atomic.Int32
	var pauseA atomic.Bool
	var wg sync.WaitGroup
	pauseA.Store(true)
	testHookPurgeStep = func() {
		if !pauseA.Load() {
			return
		}
		n := int(step.Add(1))
		if n > 2 {
			return
		}
		select {
		case steps <- n:
		case <-ctx.Done():
		}
		select {
		case <-continueA:
		case <-ctx.Done():
		}
	}
	defer func() {
		cancel()
		wg.Wait()
		testHookPurgeStep = nil
	}()
	aDone := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := a.DeleteSession(ctx, first.ID, WorktreeCleanup{})
		aDone <- err
	}()
	awaitBatch := func(want int) {
		t.Helper()
		select {
		case got := <-steps:
			if got != want {
				t.Fatalf("purge step %d, want %d", got, want)
			}
		case err := <-aDone:
			t.Fatalf("delete A returned before batch %d: %v", want, err)
		case <-ctx.Done():
			t.Fatalf("batch %d: %v", want, ctx.Err())
		}
	}
	resumeA := func() {
		t.Helper()
		select {
		case continueA <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	awaitBatch(1)
	path := a.store.Path()
	if !markerExists(t, path) {
		t.Fatal("A committed its first erasing batch without a checkpoint marker")
	}
	pauseA.Store(false)
	if res, err := b.DeleteSession(ctx, second.ID, WorktreeCleanup{}); err != nil || res.SessionID != second.ID {
		t.Fatalf("concurrent delete B: %+v, %v", res, err)
	}
	if markerExists(t, path) {
		t.Fatal("B did not settle the marker covering writes through A's first batch")
	}
	if state := privacyStates(t, b, first.ID, second.ID); !slices.Equal(state, []string{"cleanup_pending", "cleaned"}) {
		t.Fatalf("concurrent deletion states: %v", state)
	}
	pauseA.Store(true)
	resumeA()
	awaitBatch(2)
	if !markerExists(t, path) {
		t.Fatal("A committed another erasing batch after B settled; new checkpoint obligation was not published")
	}
	resumeA()
	select {
	case err := <-aDone:
		if err != nil {
			t.Fatalf("delete A: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if state := privacyStates(t, b, first.ID, second.ID); !slices.Equal(state, []string{"cleaned", "cleaned"}) {
		t.Fatalf("final deletion states: %v", state)
	}
	if found := sentinelAtRest(t, path); len(found) != 0 {
		t.Fatalf("erased content remains in %v", found)
	}
	if _, err := b.store.Get(ctx, keep.ID); err != nil {
		t.Fatalf("unrelated session was affected: %v", err)
	}
}

// A publication I/O failure after the fence must leave the original deletion retryable, not
// cleaned or treated as a new deletion. An invalid marker object is used only in temp state.
func TestPrivacyCheckpointPublicationFailureLeavesFencePending(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	e := openEngineAt(t, workspace)
	h := newTestSession(t, e, privacySentinel)
	path := e.store.Path()
	marker := filepath.Join(filepath.Dir(path), "checkpoint.pending")
	if err := os.Mkdir(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	var pathErr *os.PathError
	if _, err := e.DeleteSession(ctx, h.ID, WorktreeCleanup{}); !errors.As(err, &pathErr) || pathErr.Path != marker {
		t.Fatalf("delete with unreadable checkpoint marker: %v (want marker I/O error)", err)
	}
	pending, err := e.store.PendingPrivacyDeletion(ctx, h.ID)
	if err != nil || pending == nil {
		t.Fatalf("fence was lost after publication failed: %+v, %v", pending, err)
	}
	if state := privacyStates(t, e, h.ID); !slices.Equal(state, []string{"cleanup_pending"}) {
		t.Fatalf("fence after publication failure: %v", state)
	}
	if n := countRows(t, e, `SELECT count(*) FROM sessions WHERE id = ?`, h.ID); n != 1 {
		t.Fatalf("erasing write ran without a durable marker: %d rows", n)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DeleteSession(ctx, h.ID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var epoch int64
	err = db.QueryRowContext(ctx, `SELECT epoch FROM source_fences WHERE scope_kind = 'privacy' AND scope_ref = ?`, h.ID).Scan(&epoch)
	if err != nil || epoch != pending.Epoch {
		t.Fatalf("retry did not complete original privacy fence: epoch=%d want=%d, %v", epoch, pending.Epoch, err)
	}
	if state := privacyStates(t, e, h.ID); !slices.Equal(state, []string{"cleaned"}) {
		t.Fatalf("fence after retry: %v", state)
	}
}
