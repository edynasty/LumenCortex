package migrate

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestV51FaultRollsBack(t *testing.T) {
	dir := t.TempDir()
	old, next := embeddedUpTo(t, 50), embeddedUpTo(t, 51)
	closeWS(t, open(t, dir, old))
	injected := errors.New("after DDL before version")
	_, _, err := upgradeLocked(t.Context(), filepath.Join(dir, dbFile), dir, next, StepHook{Version: 51, Run: func(context.Context, *sql.Conn) error { return injected }})
	if !errors.Is(err, injected) {
		t.Fatalf("fault did not surface: %v", err)
	}
	w := open(t, dir, old)
	var n int
	if err = w.DB.QueryRow(`SELECT count(*) FROM pragma_table_info('dispatch_tickets') WHERE name='seal_state'`).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	closeWS(t, w)
	closeWS(t, open(t, dir, next))
}

func TestV51IndexAndPrivacyGuard(t *testing.T) {
	for name, sql := range map[string]string{
		"worker":  `DROP INDEX idx_dispatch_worker; CREATE UNIQUE INDEX idx_dispatch_worker ON bot_dispatches(dispatch_id) WHERE owner<>''`,
		"goal":    `DROP INDEX idx_dispatch_live; CREATE UNIQUE INDEX idx_dispatch_live ON bot_dispatches(goal_id) WHERE state='queued'`,
		"privacy": `DROP TRIGGER dispatch_private_delete; CREATE TRIGGER dispatch_private_delete AFTER INSERT ON source_fences BEGIN SELECT 1; END`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			v51 := embeddedUpTo(t, 51)
			w := open(t, dir, v51)
			if _, err := w.DB.Exec(sql); err != nil {
				t.Fatal(err)
			}
			closeWS(t, w)
			reopened, err := Open(t.Context(), dir, v51)
			if reopened != nil {
				closeWS(t, reopened)
			}
			if !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("admitted damaged %s: %v", name, err)
			}
		})
	}
}
