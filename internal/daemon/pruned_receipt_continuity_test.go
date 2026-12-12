package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestPrunedReceiptContinuityMigrationAndFences(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	g, err := OpenGlobalReceiptStoreForAdmin(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	info := func(principal string) host.WorkspaceContinuityInfo {
		t.Helper()
		ns, err := g.EnsureActiveNamespace(ctx, principal)
		if err != nil {
			t.Fatal(err)
		}
		i := host.WorkspaceContinuityInfo{Namespace: ns.Namespace, PrincipalID: principal, WorkspaceID: "workspace", StoreID: "store", DBIncarnation: "incarnation"}
		n, err := g.BeginReserve(ctx, i)
		if err != nil {
			t.Fatal(err)
		}
		i.CurrentSeq = n
		if err := g.ConfirmReserve(ctx, i, i.CurrentSeq); err != nil {
			t.Fatal(err)
		}
		return i
	}
	require := func(i host.WorkspaceContinuityInfo, want error) {
		t.Helper()
		if status, _, err := g.Verify(ctx, i); !errors.Is(err, want) || (want == nil && status != session.HostNamespaceActive) {
			t.Fatalf("namespace %s; expected %v; status=%q error=%v", i.Namespace, want, status, err)
		}
	}
	good, fenced, revoked, prior := info("good"), info("fenced"), info("revoked"), info("absent")
	rollback := fenced
	rollback.CurrentSeq--
	require(rollback, session.ErrHostNamespaceUnknown)
	// Simulate a legacy schema with an already-lost binding; startup must add the
	// proof table while preserving the live bindings, and must not invent history.
	if _, err := g.db.Exec(`DELETE FROM host_command_namespaces WHERE namespace = ?`, prior.Namespace); err != nil {
		t.Fatal(err)
	}
	if _, err := g.db.Exec(`DROP TABLE pruned_workspace_receipt_continuity`); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	g, err = OpenGlobalReceiptStoreForAdmin(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	require(good, nil)
	require(prior, session.ErrHostNamespaceAbsent)
	g.SetRetentionPolicy(session.HostReceiptRetentionPolicy{MaxRetiredNamespaces: 1})
	for _, i := range []host.WorkspaceContinuityInfo{good, fenced, revoked} {
		if _, err := g.RotateNamespace(ctx, i.PrincipalID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.RotateNamespace(ctx, "revoked"); err != nil {
		t.Fatal(err)
	}
	require(good, session.ErrHostNamespacePruned)
	require(fenced, session.ErrHostNamespaceAbsent)
	require(revoked, session.ErrHostNamespacePruned)
	foreign := good
	foreign.PrincipalID = "another"
	require(foreign, session.ErrHostReceiptForbidden)
	if _, err := g.BeginReserve(ctx, good); !errors.Is(err, session.ErrHostNamespaceUnknown) {
		t.Fatalf("history proof admitted a command: %v", err)
	}
	if _, err := g.RetireActiveForRevokedOrUnknownPrincipals(ctx, []string{"good", "fenced"}); err != nil {
		t.Fatal(err)
	}
	require(revoked, session.ErrHostNamespaceAbsent)
	// Restore an older copy of the same workspace. Opening it invalidates the proof
	// even without a historical receipt lookup; switching back cannot revive it.
	if err := g.ReconcileWorkspaceOnOpen(ctx, good.WorkspaceID, good.StoreID, good.DBIncarnation,
		func(context.Context, string) (int64, error) { return good.CurrentSeq - 1, nil }, nil); err != nil {
		t.Fatal(err)
	}
	require(good, session.ErrHostNamespaceAbsent)
}

func TestPrunedReceiptContinuityCapsWorkspaceProofsNotNamespaces(t *testing.T) {
	ctx := context.Background()
	g, err := OpenGlobalReceiptStoreForAdmin(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ns, err := g.EnsureActiveNamespace(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.writeTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `WITH RECURSIVE ids(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM ids WHERE n < ?)
		INSERT INTO workspace_receipt_continuity(namespace, workspace_id, principal_id, store_id, db_incarnation, committed_seq, pending_seq, status, updated_at)
		SELECT ?, printf('w%06d', n), 'owner', 'store', 'inc', 1, 1, 'active', 'now' FROM ids`, maxPrunedWorkspaceProofs, ns.Namespace)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	g.SetRetentionPolicy(session.HostReceiptRetentionPolicy{MaxRetiredNamespaces: 1})
	if _, err := g.RotateNamespace(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	// Make the proof-bearing namespace strictly older than the next
	// retirement. Equal clock ticks otherwise sort by random namespace ID.
	if err := g.writeTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, `UPDATE host_command_namespaces SET retired_at = ?
			WHERE namespace = ? AND status = 'retired'`, "2000-01-01T00:00:00Z", ns.Namespace)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("expected one retired fixture namespace, updated %d", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.RotateNamespace(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM pruned_workspace_receipt_continuity`).Scan(&n); err != nil || n != maxPrunedWorkspaceProofs {
		t.Fatalf("proof bound = %d, %v", n, err)
	}
	for _, index := range []int{0, maxPrunedWorkspaceProofs} {
		want := session.ErrHostNamespacePruned
		if index == 0 {
			want = session.ErrHostNamespaceAbsent
		}
		i := host.WorkspaceContinuityInfo{Namespace: ns.Namespace, PrincipalID: "owner", WorkspaceID: fmt.Sprintf("w%06d", index), StoreID: "store", DBIncarnation: "inc", CurrentSeq: 1}
		if _, _, err := g.Verify(ctx, i); !errors.Is(err, want) {
			t.Fatalf("proof %d: %v, want %v", index, err, want)
		}
	}
	t.Run("chronological-retention", testGlobalChronologicalRetention)
}

func testGlobalChronologicalRetention(t *testing.T) {
	ctx := context.Background()
	g, err := OpenGlobalReceiptStoreForAdmin(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if err := g.writeTx(ctx, func(c *sql.Conn) error {
		for _, r := range [][2]string{{"old-z", "2026-01-01T00:00:00Z"}, {"late-a", "2026-01-01T00:00:00.000000001Z"}, {"tie-z", "2026-01-01T00:00:00.000000001Z"}} {
			if _, err := c.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace,principal_id,workspace_id,status,created_at,retired_at) VALUES (?, 'p','w','retired',?,?)`, r[0], r[1], r[1]); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO workspace_receipt_continuity(namespace,workspace_id,principal_id,store_id,db_incarnation,committed_seq,pending_seq,status,updated_at) VALUES (?, 'w','p','store','inc',1,1,'active',?)`, r[0], r[1]); err != nil {
				return err
			}
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace,principal_id,workspace_id,status,created_at) VALUES ('receipt-ns','p','w','retired','2025-12-31T23:59:59Z')`); err != nil {
			return err
		}
		for _, r := range [][2]string{{"earlier", "2026-01-01T00:00:00Z"}, {"later-first", "2026-01-01T00:00:00.1Z"}, {"later-last", "2026-01-01T00:00:00.100000000Z"}} {
			if _, err := c.ExecContext(ctx, `INSERT INTO host_command_receipts(namespace,command_id,principal_id,workspace_id,method,intent_digest,phase,created_at,updated_at) VALUES ('receipt-ns',?,'p','w','m','d','settled',?,?)`, r[0], r[1], r[1]); err != nil {
				return err
			}
		}
		nr, nn, err := pruneGlobalRetiredIn(ctx, c, 1, 1)
		if err != nil {
			return err
		}
		if nr != 2 || nn != 2 {
			t.Fatalf("pruned receipts/namespaces = %d/%d, want 2/2", nr, nn)
		}
		var empty, retained, first, last string
		if err := c.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces WHERE namespace!='receipt-ns'`).Scan(&empty); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx, `SELECT command_id FROM host_command_receipts`).Scan(&retained); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx, `SELECT namespace FROM pruned_workspace_receipt_continuity ORDER BY rowid ASC LIMIT 1`).Scan(&first); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx, `SELECT namespace FROM pruned_workspace_receipt_continuity ORDER BY rowid DESC LIMIT 1`).Scan(&last); err != nil {
			return err
		}
		if empty != "tie-z" || retained != "later-last" || first != "old-z" || last != "late-a" {
			t.Fatalf("survivors %q/%q, captured order %q/%q", empty, retained, first, last)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
