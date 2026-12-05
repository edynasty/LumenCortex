package migrate

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func requireMarker(t *testing.T, dir string, want markerKind) {
	t.Helper()
	if got, err := readMarker(dir); err != nil || got != want {
		t.Fatalf("marker = %q, %v; want %q", got, err, want)
	}
}

func TestPrivacyCheckpointPreservesSchemaRebuild(t *testing.T) {
	ctx := context.Background()
	dir := newFixture(t, fixtureGo)
	set := v1Set(t)
	ws := open(t, dir, set)
	t.Cleanup(func() { _ = ws.Close() })
	// Simulate an earlier migration whose exclusive rebuild is still pending. Neither privacy
	// publication nor the shared Open or settlement paths are allowed to weaken it.
	if err := createMarker(dir, markerVacuum); err != nil {
		t.Fatal(err)
	}
	lock, err := LockCheckpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := lock.OweCheckpoint(); err != nil {
		t.Fatal(err)
	}
	conn, err := ws.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if complete, err := lock.SettleCheckpoint(ctx, conn); err != nil || complete {
		t.Fatalf("privacy settlement discharged a schema rebuild: %v, %v", complete, err)
	}
	requireMarker(t, dir, markerVacuum)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	closeWS(t, open(t, dir, set))
	requireMarker(t, dir, markerVacuum)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	closeWS(t, ws)
	closeWS(t, open(t, dir, set))
	requireMarker(t, dir, markerNone)
}

// This test also runs against the pre-fix schema code: a downgrade which leaves unused pages
// must perform the already-owed rebuild, not just checkpoint or clear the old marker.
func TestPrivacyCheckpointDowngradeCompletesExistingRebuild(t *testing.T) {
	ctx := context.Background()
	dir := newFixture(t, fixtureGo)
	set := syntheticSet(t, upSet2, downSet2)
	ws := open(t, dir, set)
	if _, err := ws.DB.ExecContext(ctx, `WITH RECURSIVE nums(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM nums WHERE i<100) INSERT INTO t2 SELECT i FROM nums`); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.DB.ExecContext(ctx, `CREATE TABLE disposable(content BLOB); INSERT INTO disposable VALUES (zeroblob(524288)); DROP TABLE disposable;`); err != nil {
		t.Fatal(err)
	}
	if n := checkpointFreelist(t, ws.DB); n < 10 {
		t.Fatalf("fixture: expected unused pages, got %d", n)
	}
	closeWS(t, ws)
	if err := createMarker(dir, markerVacuum); err != nil {
		t.Fatal(err)
	}
	if from, to, err := Downgrade(ctx, dir, set, 1); err != nil || from != 2 || to != 1 {
		t.Fatalf("downgrade = %d -> %d, %v", from, to, err)
	}
	ws = open(t, dir, v1Set(t))
	defer closeWS(t, ws)
	if n := checkpointFreelist(t, ws.DB); n != 0 {
		t.Fatalf("downgrade erased the rebuild obligation but left %d free pages", n)
	}
	requireMarker(t, dir, markerNone)
}

func checkpointFreelist(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`PRAGMA freelist_count`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const privacyCheckpointHelperDir = "LCX_TEST_CHECKPOINT_HELPER_DIR"

func TestHelperPrivacyCheckpointWriter(t *testing.T) {
	dir := os.Getenv(privacyCheckpointHelperDir)
	if dir == "" {
		t.Skip("helper process only")
	}
	ctx := context.Background()
	ws := open(t, dir, v1Set(t))
	lock, err := LockCheckpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.OweCheckpoint(); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.DB.ExecContext(ctx, `DELETE FROM checkpoint_fixture WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	fmt.Println("published-and-committed")
	// No graceful cleanup: the parent kills the writer while it still owns the lock and WAL.
	time.Sleep(time.Minute)
	t.Fatal("parent failed to terminate the fixture")
}

func TestPrivacyCheckpointCrossProcessPublicationAndRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dir := newFixture(t, fixtureGo)
	ws := open(t, dir, v1Set(t))
	defer closeWS(t, ws)
	if _, err := ws.DB.ExecContext(ctx, `CREATE TABLE checkpoint_fixture(id INTEGER); INSERT INTO checkpoint_fixture VALUES (1), (2)`); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperPrivacyCheckpointWriter$", "-test.count=1")
	cmd.Env = append(os.Environ(), privacyCheckpointHelperDir+"="+dir)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(out).ReadString('\n'); ready <- line }()
	select {
	case line := <-ready:
		if line != "published-and-committed\n" {
			t.Fatalf("writer did not reach the crash barrier: %q", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	requireMarker(t, dir, markerCheckpoint)
	// Do not guess when the writer holds the lock: the child reported after commit, and cannot
	// release it except by dying. A competing publisher must wait and honor its deadline.
	contended, stop := context.WithTimeout(ctx, 125*time.Millisecond)
	other, err := LockCheckpoint(contended, dir)
	stop()
	if other != nil {
		_ = other.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("competing publisher bypassed the live child: %v", err)
	}
	contended, stop = context.WithTimeout(ctx, 125*time.Millisecond)
	err = completePending(contended, ws.DB, dir)
	stop()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("recovery settlement bypassed the live child: %v", err)
	}
	requireMarker(t, dir, markerCheckpoint)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	waited = true
	var death *exec.ExitError
	if !errors.As(err, &death) || death.ExitCode() == 0 || ctx.Err() != nil {
		t.Fatalf("writer did not die at the barrier: %v (context %v)", err, ctx.Err())
	}

	recovered := open(t, dir, v1Set(t))
	defer closeWS(t, recovered)
	requireMarker(t, dir, markerNone)
	if info, err := os.Stat(filepath.Join(dir, dbFile+"-wal")); err == nil && info.Size() != 0 {
		t.Fatalf("recovery did not truncate WAL: %d bytes", info.Size())
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var id int
	if err := recovered.DB.QueryRowContext(ctx, `SELECT id FROM checkpoint_fixture`).Scan(&id); err != nil || id != 2 {
		t.Fatalf("durable writer commit not recovered: survivor %d, %v", id, err)
	}
	// A later publisher can acquire and publish again, independent of the retired obligation.
	next, err := LockCheckpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err := next.OweCheckpoint(); err != nil {
		t.Fatal(err)
	}
	requireMarker(t, dir, markerCheckpoint)
}
