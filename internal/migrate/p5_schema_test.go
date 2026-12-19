package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// Build the source using the shipped 0031 migrations, close its only connection, and
// drill on a separate copy. No live workspace or hand-built schema is involved.
func p5SchemaCopy(t *testing.T) string {
	t.Helper()
	source, dir := t.TempDir(), t.TempDir()
	ws := open(t, source, embeddedUpTo(t, 31))
	mustExec(t, ws.DB, `INSERT INTO metadata(key,value) VALUES('db_incarnation','inc_p5')`)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json)
		VALUES('s','2026-12-01','2026-12-01','completed','keep this session','{}')`)
	mustExec(t, ws.DB, `INSERT INTO session_messages(session_id,seq,role,json)
		VALUES('s',1,'user','{"role":"user","content":"visible history"}')`)
	mustExec(t, ws.DB, `INSERT INTO host_command_namespaces(namespace,principal_id,workspace_id,status,created_at)
		VALUES('ns','owner','ws','active','2026-12-01')`)
	mustExec(t, ws.DB, `INSERT INTO host_command_receipts(namespace,command_id,principal_id,workspace_id,
		method,intent_digest,phase,session_id,outcome,disposition,created_at,updated_at)
		VALUES('ns','before','owner','ws','session.delete','sha256:before','settled','s',
		'outcome_unknown','outcome_unknown','2026-12-01','2026-12-01')`)
	closeWS(t, ws)
	if _, err := os.Stat(filepath.Join(source, dbFile+"-wal")); !os.IsNotExist(err) {
		t.Fatalf("source WAL not drained: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(source, dbFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, dbFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("private 0031 copy sha256=%x", sha256.Sum256(raw))
	return dir
}

// Include every backup, not just its name: restoring an earlier image would lose
// the post-upgrade commit. SQLite's transient shared-memory index is not data.
func p5StateHashes(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	names := []string{dbFile, dbFile + "-wal", pendingMarker, pendingMarker + ".tmp"}
	for _, name := range backups(t, dir) {
		names = append(names, filepath.Join("backups", name))
	}
	return fileHashes(t, dir, names...)
}

func p5CheckData(t *testing.T, db *sql.DB, version int, want string) {
	t.Helper()
	if got := qInt(t, db, `PRAGMA user_version`); got != version {
		t.Fatalf("user_version=%d, want %d", got, version)
	}
	if qInt(t, db, `SELECT count(*) FROM host_command_receipts WHERE namespace='ns' AND command_id='before'
		AND principal_id='owner' AND workspace_id='ws' AND intent_digest='sha256:before'
		AND phase='settled' AND outcome='outcome_unknown' AND disposition='outcome_unknown'`) != 1 {
		t.Fatal("lost or reclassified the unresolved command receipt")
	}
	if got := dumpAll(t, db); got != want {
		t.Fatalf("v%d schema or row digest changed: got %x, want %x", version, sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want)))
	}
	if got := qStrings(t, db, `PRAGMA integrity_check`); len(got) != 1 || got[0] != "ok" || qInt(t, db, `SELECT count(*) FROM pragma_foreign_key_check`) != 0 {
		t.Fatalf("v%d failed SQLite integrity or foreign-key check: %v", version, got)
	}
}

func TestP5SchemaUpgradeDowngrade(t *testing.T) {
	ctx, dir := context.Background(), p5SchemaCopy(t)
	v31, v32 := embeddedUpTo(t, 31), embeddedUpTo(t, 32)
	ws := open(t, dir, v31)
	before := dumpAll(t, ws.DB)
	closeWS(t, ws)

	ws = open(t, dir, v32)
	if ws.From != 31 || ws.To != 32 {
		t.Fatalf("upgrade=%d->%d, want 31->32", ws.From, ws.To)
	}
	closeWS(t, ws)
	ws = open(t, dir, v32)
	if ws.From != 32 || ws.To != 32 {
		t.Fatalf("new reader re-migrated the result: %d->%d", ws.From, ws.To)
	}
	p5CheckData(t, ws.DB, 32, before)
	mustExec(t, ws.DB, `INSERT INTO host_command_receipts(namespace,command_id,principal_id,workspace_id,
		method,intent_digest,phase,session_id,outcome,result_json,created_at,updated_at)
		VALUES('ns','after','owner','ws','session.create','sha256:after','settled','s',
		'succeeded','{"sessionId":"s"}','2026-12-02','2026-12-02')`)
	after := dumpAll(t, ws.DB)
	closeWS(t, ws)

	// SCHEMA-01: the capped reader must not replace the newer state with the available
	// 0031 backup, even when the caller explicitly asks it to downgrade.
	hashes := p5StateHashes(t, dir)
	if len(backups(t, dir)) != 1 {
		t.Fatal("expected a recoverable pre-upgrade backup before the refusal drill")
	}
	older, err := Open(ctx, dir, v31)
	if older != nil {
		closeWS(t, older)
	}
	if older != nil || !errors.Is(err, ErrSchemaTooNew) || !maps.Equal(hashes, p5StateHashes(t, dir)) {
		t.Fatalf("capped Open: workspace=%v err=%v; want no handle, ErrSchemaTooNew and unchanged database/WAL/backup", older, err)
	}
	from, to, err := Downgrade(ctx, dir, v31, 31)
	if !errors.Is(err, ErrSchemaTooNew) || from != 32 || to != 32 || !maps.Equal(hashes, p5StateHashes(t, dir)) {
		t.Fatalf("capped Downgrade=%d->%d, %v; want untouched 32 and ErrSchemaTooNew", from, to, err)
	}
	ws = open(t, dir, v32)
	p5CheckData(t, ws.DB, 32, after)
	closeWS(t, ws)
	t.Logf("SCHEMA-01: 0031 reader refused 0032 (%v); database, WAL and backup unchanged, later receipt retained", err)

	// SCHEMA-02: use the real supported down step, not the pre-upgrade backup.
	from, to, err = Downgrade(ctx, dir, v32, 31)
	if err != nil || from != 32 || to != 31 {
		t.Fatalf("supported Downgrade=%d->%d, %v", from, to, err)
	}
	ws = open(t, dir, v31)
	defer closeWS(t, ws)
	if ws.From != 31 || ws.To != 31 {
		t.Fatalf("older reader re-migrated the result: %d->%d", ws.From, ws.To)
	}
	p5CheckData(t, ws.DB, 31, after)
	if qInt(t, ws.DB, `SELECT count(*) FROM host_command_receipts WHERE command_id='after'
		AND phase='settled' AND result_json='{"sessionId":"s"}'`) != 1 {
		t.Fatal("supported rollback lost the post-upgrade receipt")
	}
	images := backups(t, dir)
	if len(images) != 2 {
		t.Fatalf("expected backups of both compatible revisions, got %v", images)
	}
	for i, want := range []string{before, after} {
		backup := inspect(t, filepath.Join(dir, "backups", images[i]))
		p5CheckData(t, backup, 31+i, want)
	}
	t.Logf("SCHEMA-02: 0031->0032->0031, backups=%v; reopened both revisions, preserved session, identity, unknown and later settled receipts; final logical sha256=%x", images, sha256.Sum256([]byte(after)))
}
