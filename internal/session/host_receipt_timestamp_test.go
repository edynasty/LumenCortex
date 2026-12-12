package session

import (
	"context"
	"database/sql"
	"testing"
)

func TestHostReceiptChronologicalRetention(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Use persisted UTC text with mixed precision, NULL retirement fallback,
	// and equivalent instants with different fractional widths.
	if err := s.writeTx(ctx, func(c *sql.Conn) error {
		for _, row := range []struct {
			ns, created string
			retired     any
		}{
			{"old-z", "2026-01-01T00:00:00Z", nil},
			{"late-a", "2025-12-31T23:59:59Z", "2026-01-01T00:00:00.000000001Z"},
			{"tie-z", "2025-12-31T23:59:59Z", "2026-01-01T00:00:00.000000001Z"},
			{"receipt-ns", "2025-12-31T23:59:59Z", nil},
		} {
			if _, err := c.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace,principal_id,workspace_id,status,created_at,retired_at) VALUES (?, 'p','w','retired',?,?)`, row.ns, row.created, row.retired); err != nil {
				return err
			}
		}
		for _, r := range [][2]string{{"earlier", "2026-01-01T00:00:00Z"}, {"later-first", "2026-01-01T00:00:00.1Z"}, {"later-last", "2026-01-01T00:00:00.100000000Z"}} {
			if _, err := c.ExecContext(ctx, `INSERT INTO host_command_receipts(namespace,command_id,principal_id,workspace_id,method,intent_digest,phase,created_at,updated_at) VALUES ('receipt-ns',?,'p','w','m','d','settled',?,?)`, r[0], r[1], r[1]); err != nil {
				return err
			}
		}
		receipts, namespaces, err := pruneRetiredHostReceiptsIn(ctx, c, 1, 1)
		if err != nil {
			return err
		}
		if receipts != 2 || namespaces != 2 {
			t.Fatalf("pruned receipts/namespaces = %d/%d, want 2/2", receipts, namespaces)
		}
		var empty, retained, ts string
		if err := c.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces WHERE namespace != 'receipt-ns'`).Scan(&empty); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx, `SELECT command_id,updated_at FROM host_command_receipts`).Scan(&retained, &ts); err != nil {
			return err
		}
		if empty != "tie-z" || retained != "later-last" || ts != "2026-01-01T00:00:00.100000000Z" {
			t.Fatalf("survivors = %q / %q @ %q", empty, retained, ts)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
