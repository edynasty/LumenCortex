package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestHostReceiptsMigration30To31AndDowngradeGuard(t *testing.T) {
	ctx := context.Background()
	set := embeddedSet(t)
	if set.Latest() < 31 {
		t.Fatalf("Latest() = %d, want >= 31", set.Latest())
	}

	// Start from schema 30, upgrade cleanly to 31.
	dir := t.TempDir()
	v30 := embeddedUpTo(t, 30)
	ws30, err := Open(ctx, dir, v30)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws30.Close(); err != nil {
		t.Fatal(err)
	}

	ws31, err := Open(ctx, dir, set)
	if err != nil {
		t.Fatalf("upgrade 30->%d failed: %v", set.Latest(), err)
	}
	if ws31.From != 30 || ws31.To != set.Latest() {
		t.Fatalf("upgrade From=%d To=%d, want 30->%d", ws31.From, ws31.To, set.Latest())
	}

	// Seed a namespace and test each blocking condition for downgrade below 31.
	if _, err := ws31.DB.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
		VALUES('ns1', 'p1', 'ws1', 'active', '2026-12-02T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := ws31.Close(); err != nil {
		t.Fatal(err)
	}

	blockCases := []struct {
		name        string
		phase       string
		disposition string
	}{
		{"reserved", "reserved", ""},
		{"admitted", "admitted", ""},
		{"outcome_unknown", "settled", "outcome_unknown"},
	}

	for _, tc := range blockCases {
		t.Run("refuses_"+tc.name, func(t *testing.T) {
			ws, err := Open(ctx, dir, set)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ws.DB.ExecContext(ctx, `INSERT OR REPLACE INTO host_command_receipts(
					namespace, command_id, principal_id, workspace_id, method, intent_digest,
					phase, disposition, created_at, updated_at)
				VALUES('ns1', 'cmd-block', 'p1', 'ws1', 'session.delete', 'sha256:abc', ?, ?, '2026-12-02T00:00:00Z', '2026-12-02T00:00:00Z')`,
				tc.phase, tc.disposition)
			if err != nil {
				t.Fatal(err)
			}
			_ = ws.Close()

			from, now, err := Downgrade(ctx, dir, set, 30)
			if !errors.Is(err, ErrActiveCommandReceipts) || from != set.Latest() || now != set.Latest() {
				t.Fatalf("Downgrade with %s receipt: from=%d now=%d err=%v, want ErrActiveCommandReceipts", tc.name, from, now, err)
			}
			if uv := qInt(t, inspect(t, filepath.Join(dir, dbFile)), `PRAGMA user_version`); uv != set.Latest() {
				t.Fatalf("user_version changed on refused downgrade: %d", uv)
			}
		})
	}

	// Settled normal receipt allows clean downgrade to 30 and re-upgrade to 31.
	ws, err := Open(ctx, dir, set)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.DB.ExecContext(ctx, `UPDATE host_command_receipts SET phase = 'settled', disposition = '' WHERE command_id = 'cmd-block'`); err != nil {
		t.Fatal(err)
	}
	_ = ws.Close()

	from, now, err := Downgrade(ctx, dir, set, 30)
	if err != nil || from != set.Latest() || now != 30 {
		t.Fatalf("clean downgrade 31->30 failed: from=%d now=%d err=%v", from, now, err)
	}
	wsRe, err := Open(ctx, dir, set)
	if err != nil {
		t.Fatalf("re-upgrade 30->%d failed: %v", set.Latest(), err)
	}
	_ = wsRe.Close()
}
