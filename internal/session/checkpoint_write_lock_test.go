//go:build cgo

package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"
)

// OPUS-RC2-N02: AppendCheckpoint must wait for, not fail on, a write lock that another Store (another
// Engine on the same database) holds, and must stay one atomic seq/insert/prune transaction.

// checkpointBusyTimeout is the _busy_timeout of every Store connection (migrate.busyTimeoutMS).
const checkpointBusyTimeout = 5 * time.Second

// checkpointBlockedWindow is how long an append that has begun its write transaction must remain
// pending while another Store holds the write lock. The deferred transaction this guards against
// failed within microseconds of that point; a correct append stays blocked until the lock is released.
const checkpointBlockedWindow = 250 * time.Millisecond

type checkpointRow struct {
	Seq    int64
	At     string
	Reason string
	JSON   string
}

type appendResult struct {
	cp  Checkpoint
	err error
}

// openCheckpointPair opens two independent Stores on one database, as two Engines do, and creates
// the session both append to.
func openCheckpointPair(t *testing.T, sessionID string) (a, b *Store) {
	t.Helper()
	dir := t.TempDir()
	var err error
	if a, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if b, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if err := a.Create(context.Background(), Session{ID: sessionID, Goal: "checkpoint write lock", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	return a, b
}

type writeLockHolder struct {
	conn     *sql.Conn
	finished bool
}

// holdWriteLock takes the database write lock with BEGIN IMMEDIATE on the connection of s and runs
// stmts inside that transaction, as a writer of another Engine does. A Store has one connection, so s
// cannot be used until commit returns it.
func holdWriteLock(t *testing.T, s *Store, stmts ...string) *writeLockHolder {
	t.Helper()
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h := &writeLockHolder{conn: conn}
	t.Cleanup(func() {
		if !h.finished {
			_, _ = conn.ExecContext(ctx, `ROLLBACK`)
			_ = conn.Close()
		}
	})
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// commit releases the write lock, returns the connection to its Store and reports the wall time
// taken just before COMMIT.
func (h *writeLockHolder) commit(t *testing.T) time.Time {
	t.Helper()
	released := time.Now()
	if _, err := h.conn.ExecContext(context.Background(), `COMMIT`); err != nil {
		t.Fatal(err)
	}
	h.finished = true
	if err := h.conn.Close(); err != nil {
		t.Fatal(err)
	}
	return released
}

// watchWriteStart closes the returned channel when the connection of s prepares the first statement
// of a write transaction: BEGIN, or an INSERT into session_checkpoints. A Store has exactly one
// connection (migrate opens it with SetMaxOpenConns(1)); if that changed, the hook would sit on a
// connection the append does not use and the test would fail at "never began", not pass.
func watchWriteStart(t *testing.T, s *Store) <-chan struct{} {
	t.Helper()
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	started := make(chan struct{})
	var once sync.Once
	if err := conn.Raw(func(raw any) error {
		raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(func(op int, arg1, _, _ string) int {
			if (op == sqlite3.SQLITE_TRANSACTION && arg1 == "BEGIN") || (op == sqlite3.SQLITE_INSERT && arg1 == "session_checkpoints") {
				once.Do(func() { close(started) })
			}
			return sqlite3.SQLITE_OK
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return started
}

func appendAsync(ctx context.Context, s *Store, sessionID, reason string, payload any) <-chan appendResult {
	result := make(chan appendResult, 1)
	go func() {
		cp, err := s.AppendCheckpoint(ctx, sessionID, reason, payload)
		result <- appendResult{cp: cp, err: err}
	}()
	return result
}

// requireBlockedWhileLocked requires that the append has begun its write transaction and is still
// pending checkpointBlockedWindow later, while another Store holds the write lock.
func requireBlockedWhileLocked(t *testing.T, started <-chan struct{}, result <-chan appendResult) {
	t.Helper()
	select {
	case <-started:
	case r := <-result:
		t.Fatalf("AppendCheckpoint returned while another Store held the write lock: cp=%+v err=%v", r.cp, r.err)
	case <-time.After(10 * time.Second):
		t.Fatal("AppendCheckpoint never began its write transaction")
	}
	select {
	case r := <-result:
		t.Fatalf("AppendCheckpoint returned while another Store held the write lock instead of waiting: cp=%+v err=%v", r.cp, r.err)
	case <-time.After(checkpointBlockedWindow):
	}
}

func awaitAppend(t *testing.T, result <-chan appendResult) appendResult {
	t.Helper()
	select {
	case r := <-result:
		return r
	case <-time.After(checkpointBusyTimeout + 5*time.Second):
		t.Fatal("AppendCheckpoint did not return")
		return appendResult{}
	}
}

func checkpointRows(t *testing.T, s *Store, sessionID string) []checkpointRow {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT seq, at, reason, json FROM session_checkpoints WHERE session_id = ? ORDER BY seq`, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []checkpointRow
	for rows.Next() {
		var r checkpointRow
		if err := rows.Scan(&r.Seq, &r.At, &r.Reason, &r.JSON); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func requireRows(t *testing.T, what string, got, want []checkpointRow) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("%s: %d rows, want %d; first difference at %d: %+v, want %+v", what, len(got), len(want), i, got[i], want[i])
		}
	}
	t.Fatalf("%s: %d rows, want %d", what, len(got), len(want))
}

func requireNoCheckpoint(t *testing.T, cp Checkpoint) {
	t.Helper()
	if cp.SessionID != "" || cp.Seq != 0 || !cp.At.IsZero() || cp.Reason != "" || cp.JSON != nil {
		t.Fatalf("failed append returned a checkpoint: %+v", cp)
	}
}

func TestAppendCheckpointWaitsForAnotherStoresWriteLock(t *testing.T) {
	ctx := context.Background()
	const id = "contended"
	a, b := openCheckpointPair(t, id)
	// seq 0 agent.start and seq 1 agent.admission are protected; seq 2..201 fill the ordinary window.
	for i, reason := range []string{"agent.start", "agent.admission"} {
		if _, err := a.AppendCheckpoint(ctx, id, reason, map[string]int{"protected": i}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 200 {
		if _, err := a.AppendCheckpoint(ctx, id, "ordinary", map[string]int{"i": i}); err != nil {
			t.Fatal(err)
		}
	}
	before := checkpointRows(t, a, id)
	if len(before) != 202 || before[0].Reason != "agent.start" || before[1].Reason != "agent.admission" || before[201].Seq != 201 {
		t.Fatalf("fixture: %d rows", len(before))
	}

	started := watchWriteStart(t, b)
	// Store A holds the write lock and records its own checkpoint at seq 202 inside it.
	holder := holdWriteLock(t, a, `INSERT INTO session_checkpoints(session_id, seq, at, reason, json)
VALUES('contended', 202, '2026-11-30T00:00:00Z', 'holder', '{"holder":true}')`)
	result := appendAsync(ctx, b, id, "waited", map[string]string{"by": "store-b"})
	requireBlockedWhileLocked(t, started, result)
	released := holder.commit(t)

	r := awaitAppend(t, result)
	if r.err != nil {
		t.Fatalf("AppendCheckpoint after the lock was released within the busy timeout: %v", r.err)
	}
	if r.cp.SessionID != id || r.cp.Seq != 203 || r.cp.Reason != "waited" || string(r.cp.JSON) != `{"by":"store-b"}` {
		t.Fatalf("returned checkpoint: %+v", r.cp)
	}
	if r.cp.At.Before(released) {
		t.Fatalf("checkpoint time %v precedes the release of the write lock at %v", r.cp.At, released)
	}
	// The new seq follows A's committed row; pruning drops ordinary seq 2 and 3 and keeps both
	// protected rows, every other prior row and A's row unchanged.
	want := slices.Concat(before[:2], before[4:], []checkpointRow{
		{Seq: 202, At: "2026-11-30T00:00:00Z", Reason: "holder", JSON: `{"holder":true}`},
		{Seq: 203, At: r.cp.At.Format(time.RFC3339Nano), Reason: "waited", JSON: `{"by":"store-b"}`},
	})
	requireRows(t, "after the contended append", checkpointRows(t, a, id), want)
}

func TestAppendCheckpointFailsAfterTheRealBusyTimeout(t *testing.T) {
	ctx := context.Background()
	const id = "starved"
	a, b := openCheckpointPair(t, id)
	if _, err := b.AppendCheckpoint(ctx, id, "first", nil); err != nil {
		t.Fatal(err)
	}
	before := checkpointRows(t, a, id)

	holder := holdWriteLock(t, a)
	start := time.Now()
	cp, err := b.AppendCheckpoint(ctx, id, "starved", nil)
	elapsed := time.Since(start)
	var sqliteErr sqlite3.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code != sqlite3.ErrBusy {
		t.Fatalf("want SQLITE_BUSY once the busy timeout expires, got %v after %v", err, elapsed)
	}
	if elapsed < checkpointBusyTimeout-time.Second {
		t.Fatalf("AppendCheckpoint failed after %v, before the %v busy timeout", elapsed, checkpointBusyTimeout)
	}
	requireNoCheckpoint(t, cp)
	holder.commit(t)
	requireRows(t, "after the timed-out append", checkpointRows(t, a, id), before)

	next, err := b.AppendCheckpoint(ctx, id, "after-timeout", nil)
	if err != nil || next.Seq != 1 {
		t.Fatalf("append after the timeout: %+v, %v", next, err)
	}
}

func TestAppendCheckpointCancelledWhileWaitingWritesNothing(t *testing.T) {
	ctx := context.Background()
	const id = "cancelled"
	a, b := openCheckpointPair(t, id)
	if _, err := b.AppendCheckpoint(ctx, id, "first", nil); err != nil {
		t.Fatal(err)
	}
	before := checkpointRows(t, a, id)

	done, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if cp, err := b.AppendCheckpoint(done, id, "never", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("append with a cancelled context: %+v, %v", cp, err)
	}

	started := watchWriteStart(t, b)
	holder := holdWriteLock(t, a)
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := appendAsync(waitCtx, b, id, "abandoned", nil)
	requireBlockedWhileLocked(t, started, result)
	cancel()
	r := awaitAppend(t, result)
	if r.err == nil {
		t.Fatalf("append cancelled while waiting for the lock reported success: %+v", r.cp)
	}
	requireNoCheckpoint(t, r.cp)
	holder.commit(t)
	requireRows(t, "after the cancelled append", checkpointRows(t, a, id), before)

	next, err := b.AppendCheckpoint(ctx, id, "after-cancel", nil)
	if err != nil || next.Seq != 1 {
		t.Fatalf("append after the cancellation: %+v, %v", next, err)
	}
}

func TestConcurrentAppendCheckpointAcrossStoresKeepsEverySeq(t *testing.T) {
	ctx := context.Background()
	const id = "concurrent"
	a, b := openCheckpointPair(t, id)
	const writers, each = 4, 15
	stores := []*Store{a, b}
	total := len(stores) * writers * each // below the 200-row window, so nothing is pruned

	type key struct{ store, writer, i int }
	var mu sync.Mutex
	got := make(map[key]Checkpoint, total)
	var errs []error
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for si, s := range stores {
		for w := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				for i := range each {
					cp, err := s.AppendCheckpoint(ctx, id, "concurrent", map[string]int{"store": si, "writer": w, "i": i})
					mu.Lock()
					if err != nil {
						errs = append(errs, fmt.Errorf("store %d writer %d append %d: %w", si, w, i, err))
					} else {
						got[key{si, w, i}] = cp
					}
					mu.Unlock()
				}
			}()
		}
	}
	close(gate)
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("%d of %d concurrent appends failed; first: %v", len(errs), total, errs[0])
	}

	rows := checkpointRows(t, a, id)
	if len(rows) != total {
		t.Fatalf("%d rows after %d appends", len(rows), total)
	}
	for i, row := range rows {
		if row.Seq != int64(i) {
			t.Fatalf("seq %d at position %d: seqs are not contiguous", row.Seq, i)
		}
	}
	seen := make(map[int64]key, total)
	for k, cp := range got {
		if prev, dup := seen[cp.Seq]; dup {
			t.Fatalf("seq %d returned to both %+v and %+v", cp.Seq, prev, k)
		}
		seen[cp.Seq] = k
		row := rows[cp.Seq]
		payload := fmt.Sprintf(`{"i":%d,"store":%d,"writer":%d}`, k.i, k.store, k.writer)
		if row.JSON != payload || string(cp.JSON) != payload || row.At != cp.At.Format(time.RFC3339Nano) {
			t.Fatalf("seq %d: row %+v does not match the returned checkpoint %+v of %+v", cp.Seq, row, cp, k)
		}
	}
}

func TestAppendCheckpointRollsBackWhenInsertOrPruneFails(t *testing.T) {
	ctx := context.Background()
	const id = "rollback"
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Create(ctx, Session{ID: id, Goal: "rollback", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	// seq 0 is the oldest ordinary checkpoint; the 201st append must prune it.
	if _, err := store.AppendCheckpoint(ctx, id, "prune-victim", nil); err != nil {
		t.Fatal(err)
	}
	for i := range 199 {
		if _, err := store.AppendCheckpoint(ctx, id, "ordinary", map[string]int{"i": i}); err != nil {
			t.Fatal(err)
		}
	}
	before := checkpointRows(t, store, id)
	if len(before) != 200 {
		t.Fatalf("fixture: %d rows", len(before))
	}
	for _, trigger := range []string{
		`CREATE TRIGGER refuse_checkpoint_insert BEFORE INSERT ON session_checkpoints
WHEN NEW.reason = 'refused-insert' BEGIN SELECT RAISE(ABORT, 'checkpoint insert refused'); END`,
		`CREATE TRIGGER refuse_checkpoint_prune BEFORE DELETE ON session_checkpoints
WHEN OLD.reason = 'prune-victim' BEGIN SELECT RAISE(ABORT, 'checkpoint prune refused'); END`,
	} {
		if _, err := store.db.ExecContext(ctx, trigger); err != nil {
			t.Fatal(err)
		}
	}

	cp, err := store.AppendCheckpoint(ctx, id, "refused-insert", nil)
	if err == nil || !strings.Contains(err.Error(), "checkpoint insert refused") {
		t.Fatalf("refused insert: %+v, %v", cp, err)
	}
	requireNoCheckpoint(t, cp)
	requireRows(t, "after the refused insert", checkpointRows(t, store, id), before)

	// The insert of seq 200 succeeds inside the transaction; the prune that follows is refused, so
	// that insert must be rolled back with it.
	cp, err = store.AppendCheckpoint(ctx, id, "needs-prune", nil)
	if err == nil || !strings.Contains(err.Error(), "checkpoint prune refused") {
		t.Fatalf("refused prune: %+v, %v", cp, err)
	}
	requireNoCheckpoint(t, cp)
	requireRows(t, "after the refused prune", checkpointRows(t, store, id), before)

	if _, err := store.db.ExecContext(ctx, `DROP TRIGGER refuse_checkpoint_prune`); err != nil {
		t.Fatal(err)
	}
	cp, err = store.AppendCheckpoint(ctx, id, "needs-prune", nil)
	if err != nil || cp.Seq != 200 {
		t.Fatalf("append once pruning is allowed: %+v, %v", cp, err)
	}
	after := checkpointRows(t, store, id)
	if len(after) != 200 || after[0].Seq != 1 || after[199].Seq != 200 {
		t.Fatalf("window after the allowed prune: %d rows, %+v ... %+v", len(after), after[0], after[len(after)-1])
	}
}
