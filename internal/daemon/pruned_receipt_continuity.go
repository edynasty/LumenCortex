package daemon

import (
	"context"
	"database/sql"
	"errors"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/internal/session"
)

// This small read-only-history cache lives in the control DB, not in a workspace
// or the HMAC key file that can outlive its replacement. No legacy backfill.
const prunedWorkspaceDDL = `
CREATE TABLE IF NOT EXISTS pruned_workspace_receipt_continuity (
  namespace TEXT NOT NULL,
  workspace_id TEXT NOT NULL,
  principal_id TEXT NOT NULL,
  store_id TEXT NOT NULL,
  db_incarnation TEXT NOT NULL,
  min_seq INTEGER NOT NULL CHECK(min_seq > 0),
  PRIMARY KEY (namespace, workspace_id)
) STRICT;
CREATE INDEX IF NOT EXISTS idx_pruned_ws_id ON pruned_workspace_receipt_continuity(workspace_id);
CREATE INDEX IF NOT EXISTS idx_pruned_ws_principal ON pruned_workspace_receipt_continuity(principal_id);
`

var prunableGlobalNamespaces = `SELECT n.namespace FROM host_command_namespaces n
  WHERE n.status = 'retired'
    AND NOT EXISTS (SELECT 1 FROM host_command_receipts r WHERE r.namespace = n.namespace)
    AND n.namespace NOT IN (SELECT namespace FROM host_command_namespaces WHERE status = 'retired'
      ORDER BY ` + session.HostReceiptTimestampOrderSQL("COALESCE(retired_at, created_at)") + ` DESC, namespace DESC LIMIT ?)`

// Bound rows, not just namespaces: a namespace may have visited many workspaces.
// Retention is independent of the namespace budget; churn in empty namespaces
// cannot invalidate unrelated history proofs. Expired proofs fail closed.
const maxPrunedWorkspaceProofs = 4096

func capturePrunedWorkspaceIn(ctx context.Context, conn *sql.Conn, limit int) error {
	if _, err := conn.ExecContext(ctx, `INSERT INTO pruned_workspace_receipt_continuity
		(namespace, workspace_id, principal_id, store_id, db_incarnation, min_seq)
		SELECT c.namespace, c.workspace_id, c.principal_id, c.store_id, c.db_incarnation, MAX(c.committed_seq, c.pending_seq)
		FROM workspace_receipt_continuity c JOIN host_command_namespaces n ON n.namespace = c.namespace
		WHERE c.status = 'active' AND c.principal_id = n.principal_id AND c.committed_seq > 0
		AND c.namespace IN (`+prunableGlobalNamespaces+`)
		ORDER BY `+session.HostReceiptTimestampOrderSQL("COALESCE(n.retired_at, n.created_at)")+`, c.namespace, c.workspace_id`, limit); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, `DELETE FROM pruned_workspace_receipt_continuity
		WHERE rowid < COALESCE((SELECT rowid FROM pruned_workspace_receipt_continuity
		ORDER BY rowid DESC LIMIT 1 OFFSET ?), 0)`, maxPrunedWorkspaceProofs-1)
	return err
}

// The sentinel is a mutation refusal that history-only callers can distinguish.
// A continuity mismatch consumes the proof permanently, like a live fence.
func verifyPrunedWorkspaceIn(ctx context.Context, conn *sql.Conn, info host.WorkspaceContinuityInfo) (refusal error, err error) {
	var owner, store, incarnation string
	var floor int64
	err = conn.QueryRowContext(ctx, `SELECT principal_id, store_id, db_incarnation, min_seq
		FROM pruned_workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`, info.Namespace, info.WorkspaceID).
		Scan(&owner, &store, &incarnation, &floor)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return session.ErrHostNamespaceAbsent, nil
	case err != nil:
		return nil, err
	case owner != info.PrincipalID:
		return session.ErrHostReceiptForbidden, nil
	case store != info.StoreID || incarnation != info.DBIncarnation || info.CurrentSeq < floor:
		_, err := conn.ExecContext(ctx, `DELETE FROM pruned_workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`, info.Namespace, info.WorkspaceID)
		return session.ErrHostNamespaceUnknown, err
	default:
		return session.ErrHostNamespacePruned, nil
	}
}

// Startup also invalidates history for principals removed while the daemon
// was offline, even if they had no live namespace left to retire.
func revokeUnknownWorkspaceHistoryIn(ctx context.Context, conn *sql.Conn, active map[string]bool) error {
	rows, err := conn.QueryContext(ctx, `SELECT principal_id FROM pruned_workspace_receipt_continuity
		UNION SELECT principal_id FROM workspace_receipt_continuity WHERE status = 'active'`)
	if err != nil {
		return err
	}
	var stale []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !active[id] {
			stale = append(stale, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range stale {
		if err := revokeWorkspaceHistoryIn(ctx, conn, id); err != nil {
			return err
		}
	}
	return nil
}

func revokeWorkspaceHistoryIn(ctx context.Context, conn *sql.Conn, principalID string) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM pruned_workspace_receipt_continuity WHERE principal_id = ?`, principalID); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity SET status = 'fenced' WHERE principal_id = ?`, principalID)
	return err
}
