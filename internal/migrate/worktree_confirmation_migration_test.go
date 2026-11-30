package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeConfirmationMigration(t *testing.T) {
	ctx := context.Background()
	old, current := embeddedUpTo(t, 29), embeddedUpTo(t, 30)
	for _, kind := range []string{"legacy", "confirmation", "witness"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			ws := open(t, dir, old)
			mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','interrupted','goal','{}')`)
			mustExec(t, ws.DB, `INSERT INTO child_recovery_commands VALUES('cmd','s','p','r',1,'resume','s','r2',0)`)
			closeWS(t, ws)
			before := dumpAll(t, inspect(t, filepath.Join(dir, dbFile)))
			ws = open(t, dir, current)
			if n := qInt(t, ws.DB, `SELECT count(*) FROM child_recovery_commands WHERE confirm_worktree_digest IS NULL`); n != 1 {
				t.Fatal("legacy command got confirmation")
			}
			switch kind {
			case "confirmation":
				mustExec(t, ws.DB, `UPDATE child_recovery_commands SET confirm_worktree_digest=?`, "sha256:"+strings.Repeat("a", 64))
			case "witness":
				mustExec(t, ws.DB, `UPDATE sessions SET metadata_json='{"subagent":{"worktreeWitness":{"epoch":1,"runId":"r2","digest":"digest"}}}'`)
			}
			closeWS(t, ws)
			upgraded := dumpAll(t, inspect(t, filepath.Join(dir, dbFile)))
			_, _, err := Downgrade(ctx, dir, current, 29)
			if kind == "legacy" {
				if err != nil || before != dumpAll(t, inspect(t, filepath.Join(dir, dbFile))) {
					t.Fatalf("legacy downgrade changed data: %v", err)
				}
				return
			}
			if err == nil || upgraded != dumpAll(t, inspect(t, filepath.Join(dir, dbFile))) {
				t.Fatalf("lost worktree evidence: %v", err)
			}
			if ws, err := Open(ctx, dir, old); !errors.Is(err, ErrSchemaTooNew) {
				if ws != nil {
					closeWS(t, ws)
				}
				t.Fatalf("older binary: %v", err)
			}
		})
	}
}
