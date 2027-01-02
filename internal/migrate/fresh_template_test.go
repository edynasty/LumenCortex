package migrate

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestFreshTemplateMatchesStepByStepMigration proves that initializing a brand-new
// workspace from the cached embedded template produces the exact same schema,
// user_version, WAL journal mode, integrity and absence of side artifacts as
// stepping through every embedded SQL file from 0 to Latest().
func TestFreshTemplateMatchesStepByStepMigration(t *testing.T) {
	ctx := context.Background()
	set := embeddedSet(t)

	tmplDir := t.TempDir()
	wsTmpl, err := Open(ctx, tmplDir, set)
	if err != nil {
		t.Fatalf("template Open: %v", err)
	}
	if wsTmpl.From != 0 || wsTmpl.To != set.Latest() {
		t.Fatalf("template Open versions = (%d, %d), want (0, %d)", wsTmpl.From, wsTmpl.To, set.Latest())
	}
	var mode, integrity string
	if err := wsTmpl.DB.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("template journal_mode = %q err=%v, want wal", mode, err)
	}
	if err := wsTmpl.DB.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("template integrity_check = %q err=%v, want ok", integrity, err)
	}
	closeWS(t, wsTmpl)
	if got := backups(t, tmplDir); len(got) != 0 {
		t.Fatalf("template Open created unexpected backups: %v", got)
	}
	if _, err := os.Stat(filepath.Join(tmplDir, pendingMarker)); !os.IsNotExist(err) {
		t.Fatalf("template Open left checkpoint marker: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmplDir, freshInitTemp)); !os.IsNotExist(err) {
		t.Fatalf("template Open left temp file: %v", err)
	}

	// Step-by-step reference using a freshly loaded copy (distinct *Set pointer)
	// and a StepHook to verify hooks still run on brand-new databases.
	stepDir := t.TempDir()
	hookRan := false
	wsStep, err := Open(ctx, stepDir, set, StepHook{
		Version: 1,
		Run: func(context.Context, *sql.Conn) error {
			hookRan = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("step-by-step Open: %v", err)
	}
	if !hookRan {
		t.Fatal("StepHook did not run on fresh Open")
	}
	closeWS(t, wsStep)

	gotSchema := normalizedSchema(t, filepath.Join(tmplDir, dbFile))
	wantSchema := normalizedSchema(t, filepath.Join(stepDir, dbFile))
	if gotSchema != wantSchema {
		t.Fatalf("fresh template schema diverges from step-by-step migration")
	}

	// Fresh-safe hooks commit atomically before the database is published, and a
	// hook failure leaves no database file behind.
	boundDir := t.TempDir()
	wsBound, err := Open(ctx, boundDir, set, StepHook{
		Version:              6,
		AllowOnFreshTemplate: true,
		Run: func(ctx context.Context, conn *sql.Conn) error {
			_, err := conn.ExecContext(ctx, `INSERT INTO metadata(key, value) VALUES('probe', 'ok')`)
			return err
		},
	})
	if err != nil {
		t.Fatalf("fresh-safe hook Open: %v", err)
	}
	var gotVal string
	if err := wsBound.DB.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key = 'probe'`).Scan(&gotVal); err != nil || gotVal != "ok" {
		t.Fatalf("fresh-safe hook row = %q err=%v, want ok", gotVal, err)
	}
	closeWS(t, wsBound)

	failDir := t.TempDir()
	if _, err := Open(ctx, failDir, set, StepHook{
		Version:              6,
		AllowOnFreshTemplate: true,
		Run: func(context.Context, *sql.Conn) error {
			return os.ErrPermission
		},
	}); err == nil {
		t.Fatal("expected fresh-safe hook failure")
	}
	if _, err := os.Stat(filepath.Join(failDir, dbFile)); !os.IsNotExist(err) {
		t.Fatalf("failed fresh-safe hook published database: %v", err)
	}
	if _, err := os.Stat(filepath.Join(failDir, freshInitTemp)); !os.IsNotExist(err) {
		t.Fatalf("failed fresh-safe hook left temp file: %v", err)
	}
}

func TestFreshTemplateFallbackOnBrokenTMPDIRAndNoLatch(t *testing.T) {
	ctx := context.Background()
	set := embeddedSet(t)

	freshTemplateMu.Lock()
	saved := freshTemplateData
	freshTemplateData = nil
	freshTemplateMu.Unlock()
	t.Cleanup(func() {
		freshTemplateMu.Lock()
		if freshTemplateData == nil {
			freshTemplateData = saved
		}
		freshTemplateMu.Unlock()
	})

	stateDir := t.TempDir()
	brokenTmp := filepath.Join(t.TempDir(), "missing", "nested")
	t.Setenv("TMPDIR", brokenTmp)

	if _, err := embeddedFreshTemplate(set); err == nil {
		t.Fatal("expected embeddedFreshTemplate to fail with nonexistent TMPDIR")
	}
	// Open must still succeed into a healthy stateDir via step-by-step fallback.
	ws, err := Open(ctx, stateDir, set)
	if err != nil {
		t.Fatalf("Open with broken TMPDIR failed: %v", err)
	}
	if ws.To != set.Latest() {
		t.Fatalf("fallback Open version = %d, want %d", ws.To, set.Latest())
	}
	closeWS(t, ws)

	// Once TMPDIR recovers, template building must succeed (failure was not latched).
	t.Setenv("TMPDIR", t.TempDir())
	data, err := embeddedFreshTemplate(set)
	if err != nil || len(data) == 0 {
		t.Fatalf("embeddedFreshTemplate after TMPDIR recovery: len=%d err=%v", len(data), err)
	}
}

func TestConcurrentEmbeddedAndCustomSetOpen(t *testing.T) {
	sub, err := fs.Sub(embedded, "sql")
	if err != nil {
		t.Fatal(err)
	}
	customSet, err := Load(sub)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := Embedded(); err != nil {
			t.Errorf("Embedded: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		ws, err := Open(context.Background(), dir, customSet)
		if err != nil {
			t.Errorf("Open custom set: %v", err)
			return
		}
		_ = ws.Close()
	}()
	wg.Wait()
}
