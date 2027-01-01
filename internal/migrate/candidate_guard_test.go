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

func TestV52PublicationRoundTrip(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old, next := embeddedUpTo(t, 51), embeddedUpTo(t, 52)
	w := open(t, dir, old)
	if _, err := w.DB.Exec(`INSERT INTO host_command_namespaces(namespace,principal_id,workspace_id,status,created_at)
		VALUES('ns','p','ws','active','at');
		INSERT INTO host_command_receipts(namespace,command_id,principal_id,workspace_id,method,intent_digest,phase,result_json,created_at,updated_at)
		VALUES('ns','legacy','p','ws','session.create','digest','settled','{"id":"legacy"}','at','at');
		INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor)
		VALUES('v21','p','prepareOrder','d','{"result":"frozen"}',21)`); err != nil {
		t.Fatal(err)
	}
	before := dumpAll(t, w.DB)
	closeWS(t, w)
	injected := errors.New("after publication DDL")
	_, at, err := upgradeLocked(ctx, filepath.Join(dir, dbFile), dir, next, StepHook{Version: 52, Run: func(context.Context, *sql.Conn) error { return injected }})
	if !errors.Is(err, injected) || at != 51 {
		t.Fatalf("injected upgrade fault at %d: %v", at, err)
	}
	w = open(t, dir, old)
	if dumpAll(t, w.DB) != before {
		t.Fatal("failed upgrade changed historical schema or data")
	}
	closeWS(t, w)
	w = open(t, dir, next)
	if qInt(t, w.DB, `SELECT count(*) FROM host_command_receipts WHERE command_id='legacy' AND result_json='{"id":"legacy"}'
		AND apply_checkout IS NULL AND apply_proof IS NULL AND apply_state IS NULL`) != 1 {
		t.Fatal("historical receipt reinterpreted as apply")
	}
	closeWS(t, w)
	if from, to, err := Downgrade(ctx, dir, next, 51); err != nil || from != 52 || to != 51 {
		t.Fatalf("downgrade %d->%d: %v", from, to, err)
	}
	w = open(t, dir, old)
	if dumpAll(t, w.DB) != before {
		t.Fatal("publication round trip changed historical schema or data")
	}
	closeWS(t, w)
	w = open(t, dir, next)
	if _, err = w.DB.Exec(`INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor)
		VALUES('v22','p','bot.dispatch.merge','digest','{}',22)`); err != nil {
		t.Fatal(err)
	}
	after := dumpAll(t, w.DB)
	closeWS(t, w)
	if _, to, err := Downgrade(ctx, dir, next, 51); err == nil || to != 52 {
		t.Fatalf("discarded publication receipt: %d, %v", to, err)
	}
	w = open(t, dir, next)
	defer closeWS(t, w)
	if dumpAll(t, w.DB) != after {
		t.Fatal("failed downgrade changed publication history")
	}
}

func TestV52ApplyDowngradeGuard(t *testing.T) {
	dir, set := t.TempDir(), embeddedUpTo(t, 52)
	w := open(t, dir, set)
	if _, err := w.DB.Exec(`INSERT INTO host_command_namespaces(namespace,principal_id,workspace_id,status,created_at)
		VALUES('ns','p','ws','retired','at');
		INSERT INTO host_command_receipts(namespace,command_id,principal_id,workspace_id,method,intent_digest,phase,disposition,created_at,updated_at,apply_checkout,apply_state,apply_proof)
		VALUES('ns','apply','p','ws','worktrees.verifyAndApply','digest','admitted','cleanup_pending','at','at','checkout','issuing','{}')`); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DELETE FROM host_command_receipts`,
		`UPDATE host_command_receipts SET apply_checkout='other'`,
		`UPDATE host_command_receipts SET apply_proof='{"changed":true}'`,
		`UPDATE host_command_receipts SET apply_state=NULL`,
	} {
		if _, err := w.DB.Exec(stmt); err == nil {
			t.Fatalf("lost issuing evidence: %s", stmt)
		}
	}
	closeWS(t, w)
	for _, target := range []int{51, 30} {
		if from, to, err := Downgrade(t.Context(), dir, set, target); !errors.Is(err, ErrActiveCommandReceipts) || from != 52 || to != 52 {
			t.Fatalf("crossing 52 to %d: %d->%d, %v", target, from, to, err)
		}
	}
	w = open(t, dir, set)
	if _, err := w.DB.Exec(`UPDATE host_command_receipts SET phase='settled', disposition='', apply_state='applied'`); err != nil {
		t.Fatal(err)
	}
	closeWS(t, w)
	if _, to, err := Downgrade(t.Context(), dir, set, 51); err == nil || errors.Is(err, ErrActiveCommandReceipts) || to != 52 {
		t.Fatalf("lost terminal apply proof: %d, %v", to, err)
	}
}

func TestV52DeliveryGuards(t *testing.T) {
	for name, damage := range map[string]string{
		"checkout": `DROP INDEX idx_apply_unresolved; CREATE UNIQUE INDEX idx_apply_unresolved ON host_command_receipts(apply_checkout) WHERE apply_state IN ('issuing','partial')`,
		"owner":    `DROP INDEX idx_merge_ref_owner; CREATE UNIQUE INDEX idx_merge_ref_owner ON bot_dispatch_merges(target_ref,binding_id) WHERE state IN ('verifying','issuing','outcome_unknown')`,
		"active":   `DROP INDEX idx_dispatch_merge_active; CREATE INDEX idx_dispatch_merge_active ON bot_dispatch_merges(dispatch_id) WHERE state IN ('staged','queued','verifying','issuing','outcome_unknown','applied','no_change')`,
		"proof":    `DROP TRIGGER apply_keep_proof; CREATE TRIGGER apply_keep_proof BEFORE UPDATE ON host_command_receipts BEGIN SELECT 1; END`,
		"wake":     `DROP TRIGGER merge_terminal_wake; CREATE TRIGGER merge_terminal_wake AFTER UPDATE OF state ON bot_dispatch_merges BEGIN SELECT 'reduce_pending'; END`,
	} {
		t.Run(name, func(t *testing.T) {
			dir, set := t.TempDir(), embeddedUpTo(t, 52)
			w := open(t, dir, set)
			if _, err := w.DB.Exec(damage); err != nil {
				t.Fatal(err)
			}
			closeWS(t, w)
			reopened, err := Open(t.Context(), dir, set)
			if reopened != nil {
				closeWS(t, reopened)
			}
			if !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("admitted damaged %s: %v", name, err)
			}
		})
	}
}

func TestV52DeliverySchema(t *testing.T) {
	set, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	closeWS(t, open(t, dir, embeddedUpTo(t, 51)))
	w := open(t, dir, set)
	defer closeWS(t, w)
	var n int
	if err := w.DB.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name IN ('bot_dispatch_merges','idx_dispatch_merge_active','idx_merge_ref_owner','idx_apply_unresolved','apply_keep_unresolved','apply_keep_proof','merge_approval_identity','merge_manual_required','merge_terminal_wake')`).Scan(&n); err != nil || n != 9 {
		t.Fatalf("0051 upgrade missing publication/receipt guards: %d/9, %v", n, err)
	}
}
