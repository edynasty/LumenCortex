package migrate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/runlock"
)

// Model the pre-checkpoint.lock protocol in another process, not via today's
// migrate.Open or CheckpointLock. The parent controls each boundary over pipes.
func p5LegacyWriter(t *testing.T, dir string) {
	lock, err := runlock.TryAcquireShared(dir, "db")
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDB(filepath.Join(dir, dbFile))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO metadata(key,value) VALUES('p5-writer','running'),('schema_version','31')`)
	barrier := func(stage string) {
		fmt.Println(stage)
		var ack string
		if _, err := fmt.Fscan(os.Stdin, &ack); err != nil || ack != stage {
			t.Fatalf("%s: parent acknowledgement=%q err=%v", stage, ack, err)
		}
	}
	barrier("held-db")
	tmp := filepath.Join(dir, "checkpoint.pending.tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("check"); err != nil {
		t.Fatal(err)
	}
	barrier("publishing")
	if _, err := f.WriteString("point\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, pendingMarker)); err != nil {
		t.Fatal(err)
	}
	if err := syncDir(dir); err != nil {
		t.Fatal(err)
	}
	barrier("published")
	mustExec(t, db, `UPDATE metadata SET value='committed' WHERE key='p5-writer'`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
}

func p5IncompletePublication(err error) bool {
	return err != nil && strings.Contains(err.Error(), "checkpoint.pending.tmp")
}

func TestP5OldWriterDrain(t *testing.T) {
	if n := len(os.Args); n >= 4 && os.Args[n-3] == "--" && os.Args[n-2] == "p5-legacy-writer" {
		p5LegacyWriter(t, os.Args[n-1])
		return
	}
	shorten(t, 150*time.Millisecond, 0)
	dir := p5SchemaCopy(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestP5OldWriterDrain$", "-test.count=1", "--", "p5-legacy-writer", dir)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	reader := bufio.NewReader(out)
	await := func(stage string) {
		if line, err := reader.ReadString('\n'); err != nil || line != stage+"\n" {
			t.Fatalf("waiting for %s: child=%q err=%v", stage, line, err)
		}
	}
	resume := func(stage string) {
		if _, err := fmt.Fprintln(in, stage); err != nil {
			t.Fatal(err)
		}
	}
	v31, v32 := embeddedUpTo(t, 31), embeddedUpTo(t, 32)
	await("held-db")
	if ex, err := runlock.TryAcquire(dir, dbLockID); !errors.Is(err, runlock.ErrHeld) {
		_ = ex.Release()
		t.Fatalf("old writer not holding db.lock: %v", err)
	}
	checkpoint, err := runlock.TryAcquire(dir, checkpointLockID)
	if err != nil {
		t.Fatalf("legacy writer must not own checkpoint.lock: %v", err)
	}
	if err := checkpoint.Release(); err != nil {
		t.Fatal(err)
	}
	locks := map[string]os.FileInfo{}
	for _, id := range []string{dbLockID, checkpointLockID} {
		info, err := os.Stat(filepath.Join(dir, id+".lock"))
		if err != nil {
			t.Fatal(err)
		}
		locks[id] = info
	}
	refuseUpgrade := func() {
		t.Helper()
		before := p5StateHashes(t, dir)
		ws, err := Open(ctx, dir, v32)
		if ws != nil {
			closeWS(t, ws)
		}
		if ws != nil || !errors.Is(err, ErrDatabaseInUse) || !maps.Equal(before, p5StateHashes(t, dir)) {
			t.Fatalf("upgraded writer bypassed live legacy db.lock or altered state: %v", err)
		}
		t.Logf("legacy pid=%d db.lock shared, checkpoint.lock free; 0032 upgrade rejected: %v", cmd.Process.Pid, err)
	}
	refuseUpgrade()
	resume("held-db")
	await("publishing")
	tmp := filepath.Join(dir, "checkpoint.pending.tmp")
	if raw, err := os.ReadFile(tmp); err != nil || string(raw) != "check" {
		t.Fatalf("missing partial publication: %q, %v", raw, err)
	}
	// No schema bump: without the publication guard this path could delete
	// metadata.schema_version, even with the child still holding db.lock.
	before := p5StateHashes(t, dir)
	ws, err := Open(ctx, dir, v31)
	if ws != nil {
		closeWS(t, ws)
	}
	if ws != nil || !p5IncompletePublication(err) || !maps.Equal(before, p5StateHashes(t, dir)) {
		t.Fatalf("same-format open competed with an unfinished legacy publication: %v", err)
	}
	t.Logf("legacy partial publication retained, same-version Open refused: %v", err)
	resume("publishing")
	// The name is now published but the old writer has yet to commit. The
	// upgrade must not discharge that marker or start migrating prematurely.
	await("published")
	requireMarker(t, dir, markerCheckpoint)
	refuseUpgrade()
	resume("published")
	if err := cmd.Wait(); err != nil {
		t.Fatalf("old writer did not shut down cleanly: %v", err)
	}
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Fatalf("publisher did not finish the atomic rename: %v", err)
	}
	requireMarker(t, dir, markerCheckpoint)
	for id, original := range locks {
		ex, err := runlock.TryAcquire(dir, id)
		if err != nil {
			t.Fatalf("%s.lock not drained: %v", id, err)
		}
		if err := ex.Release(); err != nil {
			t.Fatal(err)
		}
		if got, err := os.Stat(filepath.Join(dir, id+".lock")); err != nil || !os.SameFile(original, got) {
			t.Fatalf("%s.lock was unlinked or replaced: %v", id, err)
		}
	}
	ws = open(t, dir, v32)
	defer closeWS(t, ws)
	if ws.From != 31 || ws.To != 32 || qInt(t, ws.DB, `SELECT count(*) FROM metadata WHERE key='p5-writer' AND value='committed'`) != 1 {
		t.Fatalf("post-drain upgrade %d->%d lost the old writer's last commit", ws.From, ws.To)
	}
	requireMarker(t, dir, markerNone)
	t.Logf("old writer exit=%d; original db/checkpoint locks drained, 0031->0032 preserved last commit and cleared published obligation", cmd.ProcessState.ExitCode())
}

func TestP5IncompleteCheckpointPreserved(t *testing.T) {
	ctx, dir := context.Background(), p5SchemaCopy(t)
	v31, v32 := embeddedUpTo(t, 31), embeddedUpTo(t, 32)
	ws := open(t, dir, v31)
	tmp := filepath.Join(dir, "checkpoint.pending.tmp")
	if err := os.WriteFile(tmp, []byte("check"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := p5StateHashes(t, dir)
	lock, err := LockCheckpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := lock.OweCheckpoint(); !p5IncompletePublication(err) || !maps.Equal(before, p5StateHashes(t, dir)) {
		t.Fatalf("privacy publisher overwrote an unfinished checkpoint: %v", err)
	}
	// A non-participant may create the name after the publisher's initial read.
	// The exclusive create itself must refuse to overwrite it as well.
	if err := createMarker(dir, markerCheckpoint); !errors.Is(err, os.ErrExist) || !maps.Equal(before, p5StateHashes(t, dir)) {
		t.Fatalf("marker publication replaced a racing writer's temp file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, pendingMarker), []byte("checkpoint\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before = p5StateHashes(t, dir)
	conn, err := ws.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if complete, err := lock.SettleCheckpoint(ctx, conn); !p5IncompletePublication(err) || complete || !maps.Equal(before, p5StateHashes(t, dir)) {
		t.Fatalf("settled across unfinished publication: complete=%v err=%v", complete, err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	closeWS(t, ws)
	// Even without a live holder, a partial file is not proof of clean drain.
	before = p5StateHashes(t, dir)
	for _, set := range []*Set{v31, v32} {
		got, err := Open(ctx, dir, set)
		if got != nil {
			closeWS(t, got)
		}
		if got != nil || !p5IncompletePublication(err) || !maps.Equal(before, p5StateHashes(t, dir)) {
			t.Fatalf("Open to %d accepted or altered abandoned checkpoint state: %v", set.Latest(), err)
		}
	}
	// A supported downgrade must refuse before creating a backup or changing the WAL.
	dir = p5SchemaCopy(t)
	closeWS(t, open(t, dir, v32))
	if err := os.WriteFile(filepath.Join(dir, "checkpoint.pending.tmp"), []byte("check"), 0o600); err != nil {
		t.Fatal(err)
	}
	before = p5StateHashes(t, dir)
	from, to, err := Downgrade(ctx, dir, v32, 31)
	if !p5IncompletePublication(err) || from != 32 || to != 32 || !maps.Equal(before, p5StateHashes(t, dir)) {
		t.Fatalf("downgrade accepted or changed unfinished state: %d->%d, %v", from, to, err)
	}
	t.Logf("unowned partial publication preserved on shared Open, migration, publication, settlement and downgrade: %v", err)
}

func TestP5CheckpointPublisherOwnsTemporaryFile(t *testing.T) {
	ctx, dir := context.Background(), p5SchemaCopy(t)
	set := embeddedUpTo(t, 31)
	ws := open(t, dir, set)
	defer closeWS(t, ws)
	owner, err := LockCheckpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	tmp := filepath.Join(dir, pendingMarker+".tmp")
	if err := os.WriteFile(tmp, []byte("checkpoint\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	other, err := Open(wait, dir, set)
	if other != nil {
		closeWS(t, other)
	}
	if other != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Open did not wait for a participating publisher: %v", err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, pendingMarker)); err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	other = open(t, dir, set)
	defer closeWS(t, other)
	requireMarker(t, dir, markerNone)
	mustExec(t, other.DB, `INSERT INTO metadata(key,value) VALUES('p5-concurrent','visible')`)
	if qInt(t, ws.DB, `SELECT count(*) FROM metadata WHERE key='p5-concurrent' AND value='visible'`) != 1 {
		t.Fatal("two current-version writers could not share a workspace after publication")
	}
}
