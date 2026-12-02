package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Durable host command receipt phases (migration 0031, P2-ENG-02).
const (
	HostReceiptReserved  = "reserved"
	HostReceiptAdmitted  = "admitted"
	HostReceiptSettled   = "settled"
	HostReceiptRejected  = "rejected"
	HostReceiptTombstone = "tombstone"

	HostNamespaceActive  = "active"
	HostNamespaceRetired = "retired"

	HostDispositionNone           = ""
	HostDispositionCleanupPending = "cleanup_pending"
	HostDispositionOutcomeUnknown = "outcome_unknown"
)

var (
	ErrHostNamespaceUnknown = errors.New("host command namespace is unknown or retired")
	ErrHostReceiptConflict  = errors.New("host command id reused with different intent or scope")
	ErrHostReceiptForbidden = errors.New("host command receipt belongs to another principal")
	ErrHostReceiptNotFound  = errors.New("host command receipt not found")
)

// HostCommandNamespace is one durable namespace owned by (PrincipalID, WorkspaceID).
type HostCommandNamespace struct {
	Namespace   string
	PrincipalID string
	WorkspaceID string
	Status      string
	CreatedAt   string
	RetiredAt   string
}

// HostCommandReceipt is one durable admission/settlement record in host_command_receipts.
// It stores only identities, intent digests, phases, sanitized results/errors and dispositions —
// never raw session transcript content or credentials.
type HostCommandReceipt struct {
	Namespace    string
	CommandID    string
	PrincipalID  string
	WorkspaceID  string
	Method       string
	IntentDigest string
	Phase        string
	SessionID    string
	RunID        string
	RunEpoch     int64
	Outcome      string
	ResultJSON   string
	ErrorJSON    string
	Disposition  string
	CreatedAt    string
	UpdatedAt    string
}

func newHostNamespaceID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "ns_" + hex.EncodeToString(b[:]), nil
}

// EnsureActiveHostNamespace returns the active durable namespace for (principalID, workspaceID),
// creating one atomically if none is active yet.
func (s *Store) EnsureActiveHostNamespace(ctx context.Context, principalID, workspaceID string) (HostCommandNamespace, error) {
	if err := checkHostID("principalId", principalID); err != nil {
		return HostCommandNamespace{}, err
	}
	if err := checkHostID("workspaceId", workspaceID); err != nil {
		return HostCommandNamespace{}, err
	}
	var out HostCommandNamespace
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		row := conn.QueryRowContext(ctx, `SELECT namespace, principal_id, workspace_id, status, created_at, COALESCE(retired_at, '')
			FROM host_command_namespaces
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
			ORDER BY created_at DESC LIMIT 1`, principalID, workspaceID)
		err := row.Scan(&out.Namespace, &out.PrincipalID, &out.WorkspaceID, &out.Status, &out.CreatedAt, &out.RetiredAt)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		ns, err := newHostNamespaceID()
		if err != nil {
			return err
		}
		at := now()
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, ns, principalID, workspaceID, at); err != nil {
			return err
		}
		out = HostCommandNamespace{
			Namespace:   ns,
			PrincipalID: principalID,
			WorkspaceID: workspaceID,
			Status:      HostNamespaceActive,
			CreatedAt:   at,
		}
		return nil
	})
	return out, err
}

// RotateHostNamespace retires any currently active namespace for (principalID, workspaceID) and
// creates a fresh active namespace. Previously recorded command IDs in retired namespaces remain
// readable and replay-fenced; new command IDs in retired namespaces are refused.
func (s *Store) RotateHostNamespace(ctx context.Context, principalID, workspaceID string) (HostCommandNamespace, error) {
	if err := checkHostID("principalId", principalID); err != nil {
		return HostCommandNamespace{}, err
	}
	if err := checkHostID("workspaceId", workspaceID); err != nil {
		return HostCommandNamespace{}, err
	}
	var out HostCommandNamespace
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		at := now()
		if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'`, at, principalID, workspaceID); err != nil {
			return err
		}
		ns, err := newHostNamespaceID()
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, ns, principalID, workspaceID, at); err != nil {
			return err
		}
		out = HostCommandNamespace{
			Namespace:   ns,
			PrincipalID: principalID,
			WorkspaceID: workspaceID,
			Status:      HostNamespaceActive,
			CreatedAt:   at,
		}
		return nil
	})
	return out, err
}

// SyncHostNamespace registers or retires a daemon-issued command namespace in this workspace's
// SQLite database so a single client handshake namespace works across global and workspace domains
// while keeping workspace receipts durable inside lumencortex.db. It refuses principal hijacking.
func (s *Store) SyncHostNamespace(ctx context.Context, namespace, principalID, workspaceID, status string) error {
	if err := checkHostID("namespace", namespace); err != nil {
		return err
	}
	if err := checkHostID("principalId", principalID); err != nil {
		return err
	}
	if err := checkHostID("workspaceId", workspaceID); err != nil {
		return err
	}
	if status != HostNamespaceActive && status != HostNamespaceRetired {
		return fmt.Errorf("session: invalid namespace status %q", status)
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		cur, found, err := getHostNamespace(ctx, conn, namespace)
		if err != nil {
			return err
		}
		if found {
			if cur.PrincipalID != principalID {
				return ErrHostReceiptForbidden
			}
			if cur.WorkspaceID != workspaceID {
				return ErrHostReceiptConflict
			}
			if cur.Status == HostNamespaceActive && status == HostNamespaceRetired {
				_, err = conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ? WHERE namespace = ?`, now(), namespace)
				return err
			}
			return nil
		}
		at := now()
		var retired any
		if status == HostNamespaceRetired {
			retired = at
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at, retired_at)
			VALUES(?, ?, ?, ?, ?, ?)`, namespace, principalID, workspaceID, status, at, retired)
		return err
	})
}

// GetHostReceipt reads one durable receipt by (namespace, commandID) while verifying principal and
// workspace ownership.
func (s *Store) GetHostReceipt(ctx context.Context, namespace, commandID, principalID, workspaceID string) (HostCommandReceipt, error) {
	nsRow, foundNS, err := getHostNamespace(ctx, s.db, namespace)
	if err != nil {
		return HostCommandReceipt{}, err
	}
	if !foundNS {
		return HostCommandReceipt{}, ErrHostNamespaceUnknown
	}
	if nsRow.PrincipalID != principalID {
		return HostCommandReceipt{}, ErrHostReceiptForbidden
	}
	if workspaceID != "" && nsRow.WorkspaceID != workspaceID {
		return HostCommandReceipt{}, ErrHostNamespaceUnknown
	}
	rec, found, err := getHostReceiptRow(ctx, s.db, namespace, commandID)
	if err != nil {
		return HostCommandReceipt{}, err
	}
	if !found {
		return HostCommandReceipt{}, ErrHostReceiptNotFound
	}
	if rec.PrincipalID != principalID {
		return HostCommandReceipt{}, ErrHostReceiptForbidden
	}
	return rec, nil
}

// ReserveHostReceipt performs a pre-effect durable reservation (phase='reserved') for (namespace,
// commandID) in one BEGIN IMMEDIATE transaction (P2-ENG-02).
//
//   - If (namespace, commandID) already exists: verifies principal, workspace, method, and
//     intentDigest match (returning ErrHostReceiptConflict on mismatch), and returns (existing, false, nil)
//     even when namespace is retired (replay fence).
//   - If (namespace, commandID) does not exist: requires namespace to be 'active' and owned by
//     (principalID, workspaceID), inserts phase='reserved', and returns (nil, true, nil).
func (s *Store) ReserveHostReceipt(ctx context.Context, rec HostCommandReceipt) (*HostCommandReceipt, bool, error) {
	if err := validateReceiptKey(rec); err != nil {
		return nil, false, err
	}
	var existing *HostCommandReceipt
	var created bool
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		nsRow, foundNS, err := getHostNamespace(ctx, conn, rec.Namespace)
		if err != nil {
			return err
		}
		if !foundNS {
			return ErrHostNamespaceUnknown
		}
		if nsRow.PrincipalID != rec.PrincipalID {
			return ErrHostReceiptForbidden
		}
		if nsRow.WorkspaceID != rec.WorkspaceID {
			return ErrHostReceiptConflict
		}

		cur, found, err := getHostReceiptRow(ctx, conn, rec.Namespace, rec.CommandID)
		if err != nil {
			return err
		}
		if found {
			if cur.PrincipalID != rec.PrincipalID {
				return ErrHostReceiptForbidden
			}
			if cur.WorkspaceID != rec.WorkspaceID || cur.Method != rec.Method || cur.IntentDigest != rec.IntentDigest {
				return ErrHostReceiptConflict
			}
			existing = &cur
			return nil
		}
		if nsRow.Status != HostNamespaceActive {
			return ErrHostNamespaceUnknown
		}
		at := now()
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_receipts(
				namespace, command_id, principal_id, workspace_id, method, intent_digest,
				phase, session_id, run_id, run_epoch, outcome, result_json, error_json, disposition, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, 'reserved', ?, NULL, 0, NULL, NULL, NULL, '', ?, ?)`,
			rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID, rec.Method, rec.IntentDigest,
			nullIfEmpty(rec.SessionID), at, at); err != nil {
			return err
		}
		created = true
		return nil
	})
	return existing, created, err
}

// RecordHostReceiptIn atomically records or advances a durable command receipt inside an existing
// Core write transaction (such as BeginRun or BeginPrivacyDeletion). It enforces principal, method,
// and intent-digest binding and refuses to overwrite a committed admitted/settled receipt with
// rejected (V12-04 monotonicity).
func RecordHostReceiptIn(ctx context.Context, conn *sql.Conn, rec HostCommandReceipt) error {
	if err := validateReceiptKey(rec); err != nil {
		return err
	}
	if rec.Phase == "" {
		rec.Phase = HostReceiptAdmitted
	}
	nsRow, foundNS, err := getHostNamespace(ctx, conn, rec.Namespace)
	if err != nil {
		return err
	}
	if !foundNS {
		return ErrHostNamespaceUnknown
	}
	if nsRow.PrincipalID != rec.PrincipalID {
		return ErrHostReceiptForbidden
	}
	if nsRow.WorkspaceID != rec.WorkspaceID {
		return ErrHostReceiptConflict
	}

	cur, found, err := getHostReceiptRow(ctx, conn, rec.Namespace, rec.CommandID)
	if err != nil {
		return err
	}
	at := now()
	if !found {
		if nsRow.Status != HostNamespaceActive {
			return ErrHostNamespaceUnknown
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO host_command_receipts(
				namespace, command_id, principal_id, workspace_id, method, intent_digest,
				phase, session_id, run_id, run_epoch, outcome, result_json, error_json, disposition, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID, rec.Method, rec.IntentDigest,
			rec.Phase, nullIfEmpty(rec.SessionID), nullIfEmpty(rec.RunID), rec.RunEpoch,
			nullIfEmpty(rec.Outcome), nullIfEmpty(rec.ResultJSON), nullIfEmpty(rec.ErrorJSON),
			rec.Disposition, at, at)
		return err
	}
	if cur.PrincipalID != rec.PrincipalID {
		return ErrHostReceiptForbidden
	}
	if cur.WorkspaceID != rec.WorkspaceID || cur.Method != rec.Method || cur.IntentDigest != rec.IntentDigest {
		return ErrHostReceiptConflict
	}
	// Monotonicity: once admitted, settled, or tombstoned, never regress to reserved or rejected!
	if (cur.Phase == HostReceiptAdmitted || cur.Phase == HostReceiptSettled || cur.Phase == HostReceiptTombstone) &&
		(rec.Phase == HostReceiptReserved || rec.Phase == HostReceiptRejected) {
		return nil
	}
	// Disposition monotonicity: outcome_unknown is absorbing; cleanup_pending clears only when a
	// completed deletion transitions to tombstone/settled with an empty disposition.
	disp := rec.Disposition
	if cur.Disposition == HostDispositionOutcomeUnknown {
		disp = HostDispositionOutcomeUnknown
	} else if disp == "" {
		if cur.Disposition != HostDispositionCleanupPending || (rec.Phase != HostReceiptTombstone && rec.Phase != HostReceiptSettled) {
			disp = cur.Disposition
		}
	}
	sessionID := rec.SessionID
	if sessionID == "" {
		sessionID = cur.SessionID
	}
	runID := rec.RunID
	if runID == "" {
		runID = cur.RunID
	}
	runEpoch := rec.RunEpoch
	if runEpoch == 0 {
		runEpoch = cur.RunEpoch
	}
	outcome := rec.Outcome
	if outcome == "" {
		outcome = cur.Outcome
	}
	resultJSON := rec.ResultJSON
	if resultJSON == "" {
		resultJSON = cur.ResultJSON
	}
	errJSON := rec.ErrorJSON
	if errJSON == "" && rec.Phase == HostReceiptRejected {
		errJSON = cur.ErrorJSON
	}
	_, err = conn.ExecContext(ctx, `UPDATE host_command_receipts
		SET phase = ?, session_id = ?, run_id = ?, run_epoch = ?, outcome = ?,
			result_json = ?, error_json = ?, disposition = ?, updated_at = ?
		WHERE namespace = ? AND command_id = ?`,
		rec.Phase, nullIfEmpty(sessionID), nullIfEmpty(runID), runEpoch,
		nullIfEmpty(outcome), nullIfEmpty(resultJSON), nullIfEmpty(errJSON),
		disp, at, rec.Namespace, rec.CommandID)
	return err
}

// CommitHostReceipt records or advances a durable command receipt in its own BEGIN IMMEDIATE
// transaction.
func (s *Store) CommitHostReceipt(ctx context.Context, rec HostCommandReceipt) error {
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		return RecordHostReceiptIn(ctx, conn, rec)
	})
}

// AttachHostReceiptDisposition monotonically updates a receipt's disposition (e.g. cleanup_pending
// or outcome_unknown). Once outcome_unknown, it never downgrades.
func (s *Store) AttachHostReceiptDisposition(ctx context.Context, namespace, commandID, disposition string) error {
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		cur, found, err := getHostReceiptRow(ctx, conn, namespace, commandID)
		if err != nil {
			return err
		}
		if !found {
			return ErrHostReceiptNotFound
		}
		if cur.Disposition == HostDispositionOutcomeUnknown {
			return nil
		}
		_, err = conn.ExecContext(ctx, `UPDATE host_command_receipts SET disposition = ?, updated_at = ? WHERE namespace = ? AND command_id = ?`,
			disposition, now(), namespace, commandID)
		return err
	})
}

// SettleRunReceipt transitions any admitted durable receipt bound to (sessionID, runID, epoch) into
// settled with the exact terminal outcome.
func (s *Store) SettleRunReceipt(ctx context.Context, sessionID, runID string, epoch int64, outcome, errJSON string) error {
	if sessionID == "" || runID == "" || epoch <= 0 {
		return nil
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'settled', outcome = ?, error_json = COALESCE(?, error_json), updated_at = ?
			WHERE session_id = ? AND run_id = ? AND run_epoch = ? AND phase = 'admitted'`,
			nullIfEmpty(outcome), nullIfEmpty(errJSON), now(), sessionID, runID, epoch)
		return err
	})
}

// ReconcileOrphanedHostReceipts runs during Engine startup recovery:
//   - Any 'admitted' run receipt whose session row is already in a terminal status (or superseded
//     epoch / deleted) transitions durably to 'settled' with the exact stored terminal outcome (or
//     'outcome_unknown' if the original terminal decision cannot be proven).
//   - Any 'reserved' receipt surviving a process crash (between pre-effect reservation and atomic
//     commit/fence) transitions durably to 'settled' with disposition='outcome_unknown', preserving
//     its replay fence so replaying the command NEVER re-executes destructive side effects.
func (s *Store) ReconcileOrphanedHostReceipts(ctx context.Context) (int, error) {
	reconciled := 0
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		at := now()
		// 1. Any surviving 'reserved' receipt lost its process before atomic commit/fence:
		// mark settled + outcome_unknown (never deleted, never replayed).
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'settled', disposition = 'outcome_unknown', updated_at = ?
			WHERE phase = 'reserved'`, at)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			reconciled += int(n)
		}

		// 2. Reconcile 'admitted' run receipts against durable session rows.
		rows, err := conn.QueryContext(ctx, `SELECT namespace, command_id, COALESCE(session_id, ''), COALESCE(run_id, ''), run_epoch, disposition
			FROM host_command_receipts
			WHERE phase = 'admitted' AND run_id IS NOT NULL`)
		if err != nil {
			return err
		}
		type pendingRun struct {
			ns, cid, sid, rid string
			epoch             int64
			disp              string
		}
		var pending []pendingRun
		for rows.Next() {
			var p pendingRun
			if err := rows.Scan(&p.ns, &p.cid, &p.sid, &p.rid, &p.epoch, &p.disp); err != nil {
				rows.Close()
				return err
			}
			pending = append(pending, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, p := range pending {
			var status, curRunID string
			var curEpoch int64
			err := conn.QueryRowContext(ctx, `SELECT status, COALESCE(current_run_id, ''), run_epoch FROM sessions WHERE id = ?`, p.sid).
				Scan(&status, &curRunID, &curEpoch)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				// Session was purged: settle honestly with outcome_unknown.
				if _, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
					SET phase = 'settled', outcome = 'outcome_unknown', disposition = 'outcome_unknown', updated_at = ?
					WHERE namespace = ? AND command_id = ?`, at, p.ns, p.cid); err != nil {
					return err
				}
				reconciled++
			case err != nil:
				return err
			case curRunID == p.rid && curEpoch == p.epoch:
				switch status {
				case "completed", "failed", "interrupted", "waiting_gate":
					outcome := mapSessionStatusToOutcome(status)
					if _, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
						SET phase = 'settled', outcome = ?, updated_at = ?
						WHERE namespace = ? AND command_id = ?`, outcome, at, p.ns, p.cid); err != nil {
						return err
					}
					reconciled++
				}
			default:
				// Superseded by a later run epoch: original run ended, exact terminal decision not on current row.
				if _, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
					SET phase = 'settled', outcome = 'outcome_unknown', disposition = 'outcome_unknown', updated_at = ?
					WHERE namespace = ? AND command_id = ?`, at, p.ns, p.cid); err != nil {
					return err
				}
				reconciled++
			}
		}

		// 3. Reconcile 'admitted' delete receipts with cleanup_pending whose privacy fence is now cleaned.
		resDel, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'settled', disposition = '', updated_at = ?
			WHERE phase = 'admitted' AND disposition = 'cleanup_pending' AND session_id IS NOT NULL
			  AND NOT EXISTS (
				SELECT 1 FROM source_fences f
				WHERE f.scope_kind = 'privacy' AND f.scope_ref = host_command_receipts.session_id AND f.state <> 'cleaned'
			  )`, at)
		if err != nil {
			return err
		}
		if n, _ := resDel.RowsAffected(); n > 0 {
			reconciled += int(n)
		}
		return nil
	})
	return reconciled, err
}

// CompactRetiredHostReceipts compacts settled/rejected receipts in retired namespaces beyond
// keepRows into payload-free 'tombstone' rows that preserve the exact (namespace, command_id,
// principal_id, workspace_id, method, intent_digest) replay fence. It NEVER touches 'reserved',
// 'admitted', or 'outcome_unknown' receipts.
func (s *Store) CompactRetiredHostReceipts(ctx context.Context, keepRows int) (int, error) {
	if keepRows < 0 {
		keepRows = 0
	}
	compacted := 0
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		at := now()
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'tombstone', result_json = NULL, error_json = NULL, updated_at = ?
			WHERE phase IN ('settled', 'rejected')
			  AND disposition <> 'outcome_unknown'
			  AND namespace IN (SELECT namespace FROM host_command_namespaces WHERE status = 'retired')
			  AND (namespace, command_id) NOT IN (
				SELECT namespace, command_id FROM host_command_receipts
				WHERE phase IN ('settled', 'rejected')
				ORDER BY updated_at DESC LIMIT ?
			  )`, at, keepRows)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			compacted = int(n)
		}
		return nil
	})
	return compacted, err
}

func mapSessionStatusToOutcome(status string) string {
	switch status {
	case "completed":
		return "succeeded"
	case "failed":
		return "failed"
	case "interrupted":
		return "interrupted"
	case "waiting_gate":
		return "waiting_gate"
	default:
		return "outcome_unknown"
	}
}

func getHostNamespace(ctx context.Context, q rowQuerier, namespace string) (HostCommandNamespace, bool, error) {
	var out HostCommandNamespace
	err := q.QueryRowContext(ctx, `SELECT namespace, principal_id, workspace_id, status, created_at, COALESCE(retired_at, '')
		FROM host_command_namespaces WHERE namespace = ?`, namespace).
		Scan(&out.Namespace, &out.PrincipalID, &out.WorkspaceID, &out.Status, &out.CreatedAt, &out.RetiredAt)
	if errors.Is(err, sql.ErrNoRows) {
		return HostCommandNamespace{}, false, nil
	}
	if err != nil {
		return HostCommandNamespace{}, false, err
	}
	return out, true, nil
}

func getHostReceiptRow(ctx context.Context, q rowQuerier, namespace, commandID string) (HostCommandReceipt, bool, error) {
	var out HostCommandReceipt
	err := q.QueryRowContext(ctx, `SELECT namespace, command_id, principal_id, workspace_id, method, intent_digest,
			phase, COALESCE(session_id, ''), COALESCE(run_id, ''), run_epoch, COALESCE(outcome, ''),
			COALESCE(result_json, ''), COALESCE(error_json, ''), disposition, created_at, updated_at
		FROM host_command_receipts WHERE namespace = ? AND command_id = ?`, namespace, commandID).
		Scan(&out.Namespace, &out.CommandID, &out.PrincipalID, &out.WorkspaceID, &out.Method, &out.IntentDigest,
			&out.Phase, &out.SessionID, &out.RunID, &out.RunEpoch, &out.Outcome,
			&out.ResultJSON, &out.ErrorJSON, &out.Disposition, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return HostCommandReceipt{}, false, nil
	}
	if err != nil {
		return HostCommandReceipt{}, false, err
	}
	return out, true, nil
}

func validateReceiptKey(rec HostCommandReceipt) error {
	for name, val := range map[string]string{
		"namespace":    rec.Namespace,
		"commandId":    rec.CommandID,
		"principalId":  rec.PrincipalID,
		"workspaceId":  rec.WorkspaceID,
		"method":       rec.Method,
		"intentDigest": rec.IntentDigest,
	} {
		if err := checkHostID(name, val); err != nil {
			return err
		}
	}
	return nil
}

func checkHostID(name, val string) error {
	val = strings.TrimSpace(val)
	if len(val) == 0 || len(val) > 128 {
		return fmt.Errorf("session: %s must be 1-128 bytes", name)
	}
	return nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
