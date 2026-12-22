package daemon

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// SCHEMA-01: exercise the production runtime opener, not an OpenEngine override.
// The compatible backups predate a durable command; automatic restore would lose it.
func TestP5WorkspaceManagerBlocksFutureSchema(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	workspace, err := runtime.CanonicalWorkspacePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wsID := runtime.WorkspaceIDForCanonical(workspace)
	binding := session.Binding{CanonicalPath: workspace, CoreVersion: runtime.GoRuntimePreviewVersion}
	source, err := session.OpenBound(ctx, t.TempDir(), binding)
	if err != nil {
		t.Fatal(err)
	}
	incarnation := source.DBIncarnation()
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(source.Path())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(workspace, ".lumencortex")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "lumencortex.db")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := migrate.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if from, to, err := migrate.Downgrade(ctx, dir, set, 31); err != nil || from != set.Latest() || to != 31 {
		t.Fatalf("prepare supported backup: %d->%d: %v", from, to, err)
	}
	store, err := session.OpenBound(ctx, dir, binding)
	if err != nil {
		t.Fatal(err)
	}
	if store.DBIncarnation() != incarnation || incarnation == "" {
		t.Fatal("private copy lost the source database identity")
	}
	ns, err := store.EnsureActiveHostNamespace(ctx, "owner", wsID)
	if err != nil {
		t.Fatal(err)
	}
	receipt := session.HostCommandReceipt{
		Namespace: ns.Namespace, PrincipalID: ns.PrincipalID, WorkspaceID: wsID,
		CommandID: "after-backup", Method: hostapi.MethodCreateSession, IntentDigest: "sha256:p5",
		Phase: session.HostReceiptSettled, Outcome: string(hostapi.OutcomeUnknown), Disposition: session.HostDispositionOutcomeUnknown,
	}
	if err := store.CommitHostReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(path)+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	future := set.Latest() + 1
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", future)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "checkpoint.pending"), []byte("checkpoint\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Snapshot the closed database plus any WAL, recovery obligation and all
	// versioned backups. Lock diagnostics and the transient WAL index are not rows.
	snapshot := func() map[string][32]byte {
		images, err := os.ReadDir(filepath.Join(dir, "backups"))
		if err != nil || len(images) != 2 {
			t.Fatalf("backup images=%v err=%v", images, err)
		}
		paths := []string{path, filepath.Join(dir, "checkpoint.pending")}
		for _, image := range images {
			paths = append(paths, filepath.Join(dir, "backups", image.Name()))
		}
		if _, err := os.Stat(path + "-wal"); !os.IsNotExist(err) {
			t.Fatalf("expected a closed database without WAL: %v", err)
		}
		out := make(map[string][32]byte, len(paths))
		for _, name := range paths {
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			out[name] = sha256.Sum256(raw)
		}
		return out
	}
	before := snapshot()
	mgr := NewWorkspaceManager(WorkspaceManagerConfig{IdleTimeout: -1})
	defer mgr.StopAll(ctx)
	client := &AuthenticatedClient{ClientID: "owner", WorkspaceScopes: []string{wsID}}
	for attempt := 1; attempt <= 2; attempt++ {
		view, err := mgr.Open(ctx, client, workspace, false)
		var he *hostapi.Error
		if !errors.As(err, &he) || he.Code != hostapi.CodeSchemaTooNew || view.AttachmentID != "" {
			t.Fatalf("open %d: view=%+v err=%v, want SCHEMA_TOO_NEW without attachment", attempt, view, err)
		}
		listed := mgr.List(ctx, client)
		if len(listed) != 1 || listed[0].Workspace.WorkspaceID != wsID || listed[0].State != hostapi.WorkspaceStateBlockedSchema ||
			listed[0].FaultCode != hostapi.CodeSchemaTooNew || listed[0].Attachments != 0 || len(mgr.Engines()) != 0 {
			t.Fatalf("blocked workspace became usable: %+v", listed)
		}
		if facade, _, err := mgr.ResolveWorkspace(wsID); facade != nil || !errors.As(err, &he) || he.Code != hostapi.CodeSchemaTooNew {
			t.Fatalf("resolver exposed blocked workspace: facade=%v err=%v", facade, err)
		}
		if !maps.Equal(before, snapshot()) {
			t.Fatal("refused open changed the database, consumed a checkpoint or restored a backup")
		}
		lock, err := runlock.TryAcquire(dir, "db")
		if err != nil {
			t.Fatalf("schema refusal retained db.lock: %v", err)
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
		t.Logf("SCHEMA-01 attempt=%d code=%s state=%s attachments=%d unchanged sha256=%x", attempt, he.Code, listed[0].State, listed[0].Attachments, before[path])
	}
	db, err = sql.Open("sqlite3", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != future {
		t.Fatalf("unexpected version after refusal: %d, %v", version, err)
	}
	var outcome, disposition string
	err = db.QueryRowContext(ctx, `SELECT outcome,disposition FROM host_command_receipts
		WHERE namespace=? AND command_id=? AND principal_id=? AND workspace_id=? AND phase='settled'`,
		receipt.Namespace, receipt.CommandID, receipt.PrincipalID, receipt.WorkspaceID).Scan(&outcome, &disposition)
	if err != nil || outcome != receipt.Outcome || disposition != receipt.Disposition {
		t.Fatalf("lost post-backup receipt: outcome=%q disposition=%q err=%v", outcome, disposition, err)
	}
	t.Logf("future user_version=%d survived; post-backup receipt=%s, disposition=%s", version, outcome, disposition)
}
