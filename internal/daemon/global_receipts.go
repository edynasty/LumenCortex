package daemon

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	_ "github.com/mattn/go-sqlite3"
)

const (
	globalReceiptsDBFile   = "global_receipts.db"
	globalReceiptHMACFile  = "receipt_hmac.key"
	GlobalControlWorkspace = "__daemon_global__"
)

// GlobalReceiptStore owns the dedicated Global Control Receipt Domain (<stateDir>/global_receipts.db)
// for daemon-level and global config/credential/MCP/plugin mutations (P2-ENG-02). It never borrows a
// workspace SQLite database and uses a server-private 0600 HMAC key for credential-sensitive intent
// digests so plaintext secret values or guessable hashes are never persisted.
type GlobalReceiptStore struct {
	db      *sql.DB
	path    string
	hmacKey []byte

	policyMu sync.RWMutex
	policy   session.HostReceiptRetentionPolicy
	commits  atomic.Int64

	// Test-only hooks for deterministic pre-effect crash-window verification (P2-FINAL-01).
	testBeginReserveHook   func(info host.WorkspaceContinuityInfo) error
	testConfirmReserveHook func(info host.WorkspaceContinuityInfo, newSeq int64) error
}

// OpenGlobalReceiptStore opens or creates <stateDir>/global_receipts.db (0600 inside 0700 stateDir)
// under exclusive daemon startup ownership, loading/creating the server-private 32-byte HMAC key
// (<stateDir>/receipt_hmac.key, 0600) and reconciling any crash-orphaned 'reserved' receipts.
// Non-exclusive cross-process administrative tools MUST use OpenGlobalReceiptStoreForAdmin instead
// so they never run full-store orphan recovery against another live principal's in-flight work
// (SOL-P2-INC-03).
func OpenGlobalReceiptStore(ctx context.Context, stateDir string) (*GlobalReceiptStore, error) {
	return openGlobalReceiptStore(ctx, stateDir, true)
}

// OpenGlobalReceiptStoreForAdmin opens or creates <stateDir>/global_receipts.db for non-exclusive
// principal-scoped administrative operations (such as CLI `daemon client revoke`) WITHOUT running
// full-store orphan crash recovery or cross-principal maintenance (SOL-P2-INC-03).
func OpenGlobalReceiptStoreForAdmin(ctx context.Context, stateDir string) (*GlobalReceiptStore, error) {
	return openGlobalReceiptStore(ctx, stateDir, false)
}

func openGlobalReceiptStore(ctx context.Context, stateDir string, exclusiveStartup bool) (*GlobalReceiptStore, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("daemon: global receipt stateDir is required")
	}
	if err := ensurePrivateDir(stateDir); err != nil {
		return nil, err
	}
	hmacKey, err := loadOrCreateHMACKey(filepath.Join(stateDir, globalReceiptHMACFile))
	if err != nil {
		return nil, err
	}

	dbPath := filepath.Join(stateDir, globalReceiptsDBFile)
	// Ensure 0600 permissions before/after SQLite opens the file.
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("daemon: create %s: %w", globalReceiptsDBFile, err)
		}
		_ = f.Close()
	}
	// WAL FULL makes committed pre-effect intent durable across system crashes.
	dsn := fmt.Sprintf("file:%s?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000&_synchronous=FULL", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initGlobalReceiptSchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = os.Chmod(dbPath, 0o600)

	g := &GlobalReceiptStore{
		db:      db,
		path:    dbPath,
		hmacKey: hmacKey,
		policy:  session.DefaultHostReceiptRetentionPolicy(),
	}
	if exclusiveStartup {
		if _, err := g.ReconcileOrphaned(ctx); err != nil {
			_ = db.Close()
			return nil, err
		}
		if _, err := g.Maintain(ctx); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return g, nil
}

// Close closes the dedicated global_receipts.db connection.
func (g *GlobalReceiptStore) Close() error {
	if g == nil || g.db == nil {
		return nil
	}
	return g.db.Close()
}

// Path returns the filesystem path of global_receipts.db.
func (g *GlobalReceiptStore) Path() string { return g.path }

// SensitiveIntentDigest computes a server-keyed HMAC-SHA256 digest over sensitive inputs (such as
// credentials.set secret values) so neither the plaintext secret nor an unsalted SHA-256 ever hits
// SQLite (P2-ENG-02).
func (g *GlobalReceiptStore) SensitiveIntentDigest(method, principalID string, parts ...string) string {
	mac := hmac.New(sha256.New, g.hmacKey)
	mac.Write([]byte(method))
	mac.Write([]byte{0})
	mac.Write([]byte(principalID))
	for _, p := range parts {
		mac.Write([]byte{0})
		mac.Write([]byte(p))
	}
	return "hmac-sha256:" + hex.EncodeToString(mac.Sum(nil))
}

// PlainIntentDigest computes a canonical SHA-256 digest over non-secret request material.
func PlainIntentDigest(method, principalID string, canonicalPayload []byte) string {
	h := sha256.New()
	h.Write([]byte(method))
	h.Write([]byte{0})
	h.Write([]byte(principalID))
	h.Write([]byte{0})
	h.Write(canonicalPayload)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// EnsureActiveNamespace returns or creates the active global control namespace for principalID.
func (g *GlobalReceiptStore) EnsureActiveNamespace(ctx context.Context, principalID string) (session.HostCommandNamespace, error) {
	var out session.HostCommandNamespace
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		row := conn.QueryRowContext(ctx, `SELECT namespace, principal_id, workspace_id, status, created_at, COALESCE(retired_at, '')
			FROM host_command_namespaces
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
			ORDER BY created_at DESC LIMIT 1`, principalID, GlobalControlWorkspace)
		err := row.Scan(&out.Namespace, &out.PrincipalID, &out.WorkspaceID, &out.Status, &out.CreatedAt, &out.RetiredAt)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		ns := "gns_" + hex.EncodeToString(b[:])
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, ns, principalID, GlobalControlWorkspace, at); err != nil {
			return err
		}
		out = session.HostCommandNamespace{
			Namespace:   ns,
			PrincipalID: principalID,
			WorkspaceID: GlobalControlWorkspace,
			Status:      session.HostNamespaceActive,
			CreatedAt:   at,
		}
		return nil
	})
	return out, err
}

// EnsureActiveNamespaceForHandshake returns principalID's active global namespace, automatically
// rotating to a fresh active namespace if the current active namespace has any fenced workspace
// continuity record (so a client performing a fresh handshake after a workspace restore/rebuild
// receives a clean command namespace for new work, P2-FINAL-01).
func (g *GlobalReceiptStore) EnsureActiveNamespaceForHandshake(ctx context.Context, principalID string) (session.HostCommandNamespace, error) {
	policy := g.RetentionPolicy()
	var out session.HostCommandNamespace
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		row := conn.QueryRowContext(ctx, `SELECT namespace, principal_id, workspace_id, status, created_at, COALESCE(retired_at, '')
			FROM host_command_namespaces
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
			ORDER BY created_at DESC LIMIT 1`, principalID, GlobalControlWorkspace)
		err := row.Scan(&out.Namespace, &out.PrincipalID, &out.WorkspaceID, &out.Status, &out.CreatedAt, &out.RetiredAt)
		if err == nil {
			var fencedCount int
			if ferr := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_receipt_continuity WHERE namespace = ? AND status = 'fenced'`, out.Namespace).Scan(&fencedCount); ferr != nil {
				return ferr
			}
			if fencedCount == 0 {
				return nil
			}
			at := time.Now().UTC().Format(time.RFC3339Nano)
			if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ? WHERE namespace = ? AND status = 'active'`, at, out.Namespace); err != nil {
				return err
			}
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				return err
			}
			fresh := "gns_" + hex.EncodeToString(b[:])
			if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
				VALUES(?, ?, ?, 'active', ?)`, fresh, principalID, GlobalControlWorkspace, at); err != nil {
				return err
			}
			if _, _, err := pruneGlobalRetiredIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); err != nil {
				return err
			}
			out = session.HostCommandNamespace{
				Namespace:   fresh,
				PrincipalID: principalID,
				WorkspaceID: GlobalControlWorkspace,
				Status:      session.HostNamespaceActive,
				CreatedAt:   at,
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		ns := "gns_" + hex.EncodeToString(b[:])
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, ns, principalID, GlobalControlWorkspace, at); err != nil {
			return err
		}
		out = session.HostCommandNamespace{
			Namespace:   ns,
			PrincipalID: principalID,
			WorkspaceID: GlobalControlWorkspace,
			Status:      session.HostNamespaceActive,
			CreatedAt:   at,
		}
		return nil
	})
	return out, err
}

// Verify implements host.WorkspaceContinuityCoordinator: verifies namespace ownership/status and
// proves workspace receipt continuity (store identity, db_incarnation, monotonic seq >= pending_seq
// and committed_seq) against the external Global Control Receipt Domain (P2-FINAL-01 / SOL-P2-INC-01).
// Any continuity refusal durably commits status='fenced' BEFORE returning ErrHostNamespaceUnknown so
// the fence never rolls back with the semantic refusal error.
func (g *GlobalReceiptStore) Verify(ctx context.Context, info host.WorkspaceContinuityInfo) (status string, activeNS string, err error) {
	if strings.TrimSpace(info.Namespace) == "" || strings.TrimSpace(info.WorkspaceID) == "" || strings.TrimSpace(info.PrincipalID) == "" {
		return "", "", session.ErrHostNamespaceUnknown
	}
	var semanticErr error
	txErr := g.writeTx(ctx, func(conn *sql.Conn) error {
		var owner, nsStatus string
		qErr := conn.QueryRowContext(ctx, `SELECT principal_id, status FROM host_command_namespaces WHERE namespace = ?`, info.Namespace).Scan(&owner, &nsStatus)
		if errors.Is(qErr, sql.ErrNoRows) {
			_ = conn.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces
				WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
				ORDER BY created_at DESC LIMIT 1`, info.PrincipalID, GlobalControlWorkspace).Scan(&activeNS)
			semanticErr, qErr = verifyPrunedWorkspaceIn(ctx, conn, info)
			return qErr
		}
		if qErr != nil {
			return qErr
		}
		if owner != info.PrincipalID {
			semanticErr = session.ErrHostReceiptForbidden
			return nil
		}
		if nsStatus == session.HostNamespaceActive {
			activeNS = info.Namespace
		} else {
			_ = conn.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces
				WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
				ORDER BY created_at DESC LIMIT 1`, info.PrincipalID, GlobalControlWorkspace).Scan(&activeNS)
		}

		var (
			cPrincipal string
			cStoreID   string
			cInc       string
			cCommitted int64
			cPending   int64
			cStatus    string
		)
		cErr := conn.QueryRowContext(ctx, `SELECT principal_id, store_id, db_incarnation, committed_seq, pending_seq, status
			FROM workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`,
			info.Namespace, info.WorkspaceID).Scan(&cPrincipal, &cStoreID, &cInc, &cCommitted, &cPending, &cStatus)
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if errors.Is(cErr, sql.ErrNoRows) {
			if nsStatus == session.HostNamespaceRetired && info.CurrentSeq == 0 {
				// A retired namespace that never touched this workspace may not
				// acquire a new binding. Existing history requires positive proof.
				status = nsStatus
				return nil
			}
			// If the workspace already holds a positive sequence for this namespace without an
			// external continuity record, durably commit the 'fenced' record BEFORE returning
			// ErrHostNamespaceUnknown (SOL-P2-INC-01).
			if info.CurrentSeq > 0 {
				if _, ierr := conn.ExecContext(ctx, `INSERT INTO workspace_receipt_continuity(
						namespace, workspace_id, principal_id, store_id, db_incarnation, committed_seq, pending_seq, status, updated_at)
					VALUES(?, ?, ?, ?, ?, ?, ?, 'fenced', ?)`,
					info.Namespace, info.WorkspaceID, info.PrincipalID, info.StoreID, info.DBIncarnation, info.CurrentSeq, info.CurrentSeq, at); ierr != nil {
					return ierr
				}
				activeNS = ""
				semanticErr = session.ErrHostNamespaceUnknown
				return nil
			}
			if _, ierr := conn.ExecContext(ctx, `INSERT INTO workspace_receipt_continuity(
					namespace, workspace_id, principal_id, store_id, db_incarnation, committed_seq, pending_seq, status, updated_at)
				VALUES(?, ?, ?, ?, ?, 0, 0, 'active', ?)`,
				info.Namespace, info.WorkspaceID, info.PrincipalID, info.StoreID, info.DBIncarnation, at); ierr != nil {
				return ierr
			}
			status = nsStatus
			return nil
		}
		if cErr != nil {
			return cErr
		}
		if cPrincipal != info.PrincipalID {
			semanticErr = session.ErrHostReceiptForbidden
			return nil
		}
		if cStatus == "fenced" {
			if activeNS == info.Namespace {
				activeNS = ""
			}
			semanticErr = session.ErrHostNamespaceUnknown
			return nil
		}
		identityChanged := cStoreID != info.StoreID || cInc != info.DBIncarnation
		seqRegressed := info.CurrentSeq < cCommitted || info.CurrentSeq < cPending
		if identityChanged || seqRegressed {
			if _, uerr := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity SET status = 'fenced', updated_at = ?
				WHERE namespace = ? AND workspace_id = ?`, at, info.Namespace, info.WorkspaceID); uerr != nil {
				return uerr
			}
			if activeNS == info.Namespace {
				activeNS = ""
			}
			semanticErr = session.ErrHostNamespaceUnknown
			return nil
		}
		// Normal restart after a crash between workspace Reserve and ConfirmReserve:
		// workspace committed the expected reservation (CurrentSeq >= pending_seq) under the exact
		// same store_id and db_incarnation, so heal committed_seq monotonically.
		if info.CurrentSeq >= cPending && cCommitted < info.CurrentSeq {
			if _, uerr := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity
				SET committed_seq = ?, pending_seq = MAX(pending_seq, ?), updated_at = ?
				WHERE namespace = ? AND workspace_id = ?`, info.CurrentSeq, info.CurrentSeq, at, info.Namespace, info.WorkspaceID); uerr != nil {
				return uerr
			}
		}
		status = nsStatus
		return nil
	})
	if txErr != nil {
		return "", "", txErr
	}
	if semanticErr != nil {
		return "", activeNS, semanticErr
	}
	return status, activeNS, nil
}

// BeginReserve implements host.WorkspaceContinuityCoordinator: durably advances external pending_seq
// in global_receipts.db BEFORE workspace ReserveHostReceipt and BEFORE any side effect (P2-FINAL-01).
// Any continuity refusal durably commits status='fenced' BEFORE returning ErrHostNamespaceUnknown
// (SOL-P2-INC-01), and any fence persistence error fails closed without accepting the namespace.
func (g *GlobalReceiptStore) BeginReserve(ctx context.Context, info host.WorkspaceContinuityInfo) (int64, error) {
	if g.testBeginReserveHook != nil {
		if err := g.testBeginReserveHook(info); err != nil {
			return 0, err
		}
	}
	var expectedSeq int64
	var semanticErr error
	txErr := g.writeTx(ctx, func(conn *sql.Conn) error {
		var owner, nsStatus string
		qErr := conn.QueryRowContext(ctx, `SELECT principal_id, status FROM host_command_namespaces WHERE namespace = ?`, info.Namespace).Scan(&owner, &nsStatus)
		if errors.Is(qErr, sql.ErrNoRows) {
			semanticErr = session.ErrHostNamespaceUnknown
			return nil
		}
		if qErr != nil {
			return qErr
		}
		if owner != info.PrincipalID {
			semanticErr = session.ErrHostReceiptForbidden
			return nil
		}
		if nsStatus != session.HostNamespaceActive {
			semanticErr = session.ErrHostNamespaceUnknown
			return nil
		}

		var (
			cStoreID   string
			cInc       string
			cCommitted int64
			cPending   int64
			cStatus    string
		)
		cErr := conn.QueryRowContext(ctx, `SELECT store_id, db_incarnation, committed_seq, pending_seq, status
			FROM workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`,
			info.Namespace, info.WorkspaceID).Scan(&cStoreID, &cInc, &cCommitted, &cPending, &cStatus)
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if errors.Is(cErr, sql.ErrNoRows) {
			if info.CurrentSeq > 0 {
				if _, ierr := conn.ExecContext(ctx, `INSERT INTO workspace_receipt_continuity(
						namespace, workspace_id, principal_id, store_id, db_incarnation, committed_seq, pending_seq, status, updated_at)
					VALUES(?, ?, ?, ?, ?, ?, ?, 'fenced', ?)`,
					info.Namespace, info.WorkspaceID, info.PrincipalID, info.StoreID, info.DBIncarnation, info.CurrentSeq, info.CurrentSeq, at); ierr != nil {
					return ierr
				}
				semanticErr = session.ErrHostNamespaceUnknown
				return nil
			}
			expectedSeq = 1
			_, err := conn.ExecContext(ctx, `INSERT INTO workspace_receipt_continuity(
					namespace, workspace_id, principal_id, store_id, db_incarnation, committed_seq, pending_seq, status, updated_at)
				VALUES(?, ?, ?, ?, ?, 0, 1, 'active', ?)`,
				info.Namespace, info.WorkspaceID, info.PrincipalID, info.StoreID, info.DBIncarnation, at)
			return err
		}
		if cErr != nil {
			return cErr
		}
		if cStatus != "active" || cStoreID != info.StoreID || cInc != info.DBIncarnation || info.CurrentSeq < cCommitted || info.CurrentSeq < cPending {
			if cStatus != "fenced" {
				if _, uerr := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity SET status = 'fenced', updated_at = ?
					WHERE namespace = ? AND workspace_id = ?`, at, info.Namespace, info.WorkspaceID); uerr != nil {
					return uerr
				}
			}
			semanticErr = session.ErrHostNamespaceUnknown
			return nil
		}
		base := info.CurrentSeq
		if cPending > base {
			base = cPending
		}
		expectedSeq = base + 1
		_, err := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity SET pending_seq = ?, updated_at = ?
			WHERE namespace = ? AND workspace_id = ? AND status = 'active'`, expectedSeq, at, info.Namespace, info.WorkspaceID)
		return err
	})
	if txErr != nil {
		return 0, txErr
	}
	if semanticErr != nil {
		return 0, semanticErr
	}
	return expectedSeq, nil
}

// ConfirmReserve implements host.WorkspaceContinuityCoordinator: durably advances external
// committed_seq after workspace ReserveHostReceipt succeeds and BEFORE any side effect (P2-FINAL-01).
func (g *GlobalReceiptStore) ConfirmReserve(ctx context.Context, info host.WorkspaceContinuityInfo, newSeq int64) error {
	if g.testConfirmReserveHook != nil {
		if err := g.testConfirmReserveHook(info, newSeq); err != nil {
			return err
		}
	}
	return g.writeTx(ctx, func(conn *sql.Conn) error {
		at := time.Now().UTC().Format(time.RFC3339Nano)
		res, err := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity
			SET committed_seq = MAX(committed_seq, ?), pending_seq = MAX(pending_seq, ?), updated_at = ?
			WHERE namespace = ? AND workspace_id = ? AND store_id = ? AND db_incarnation = ? AND status = 'active'`,
			newSeq, newSeq, at, info.Namespace, info.WorkspaceID, info.StoreID, info.DBIncarnation)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return session.ErrHostNamespaceUnknown
		}
		return nil
	})
}

// AbortReserve implements host.WorkspaceContinuityCoordinator: rolls back pending_seq ONLY when
// workspace ReserveHostReceipt provably refused admission without writing a row.
func (g *GlobalReceiptStore) AbortReserve(ctx context.Context, info host.WorkspaceContinuityInfo, expectedSeq int64) {
	_ = g.writeTx(ctx, func(conn *sql.Conn) error {
		at := time.Now().UTC().Format(time.RFC3339Nano)
		_, err := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity
			SET pending_seq = committed_seq, updated_at = ?
			WHERE namespace = ? AND workspace_id = ? AND status = 'active' AND pending_seq = ? AND committed_seq < ?`,
			at, info.Namespace, info.WorkspaceID, expectedSeq, expectedSeq)
		return err
	})
}

// FilterRetiredNamespaces implements host.WorkspaceContinuityCoordinator: returns the subset of
// namespaces whose authoritative state in global_receipts.db is retired, unknown/pruned, or fenced
// for workspaceID so workspace receipt admission can reconcile stale local active mirrors before
// enforcing hard storage bounds (SOL-P2-INC-02).
func (g *GlobalReceiptStore) FilterRetiredNamespaces(ctx context.Context, workspaceID string, namespaces []string) ([]string, error) {
	if len(namespaces) == 0 {
		return nil, nil
	}
	var retired []string
	seen := make(map[string]struct{}, len(namespaces))
	for _, ns := range namespaces {
		ns = strings.TrimSpace(ns)
		if ns == "" {
			continue
		}
		if _, dup := seen[ns]; dup {
			continue
		}
		seen[ns] = struct{}{}
		var nsStatus string
		err := g.db.QueryRowContext(ctx, `SELECT status FROM host_command_namespaces WHERE namespace = ?`, ns).Scan(&nsStatus)
		if errors.Is(err, sql.ErrNoRows) {
			retired = append(retired, ns)
			continue
		}
		if err != nil {
			return nil, err
		}
		if nsStatus != session.HostNamespaceActive {
			retired = append(retired, ns)
			continue
		}
		if workspaceID != "" {
			var cStatus string
			cerr := g.db.QueryRowContext(ctx, `SELECT status FROM workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`, ns, workspaceID).Scan(&cStatus)
			if cerr == nil && cStatus == "fenced" {
				retired = append(retired, ns)
				continue
			}
			if cerr != nil && !errors.Is(cerr, sql.ErrNoRows) {
				return nil, cerr
			}
		}
	}
	return retired, nil
}

// ReconcileWorkspaceOnOpen checks all recorded namespace continuity bindings for workspaceID when
// the daemon opens or reopens a workspace engine. Any restored/rebuilt workspace database immediately
// fences all affected namespaces in global_receipts.db AND retires stale local mirrors (P2-FINAL-01).
func (g *GlobalReceiptStore) ReconcileWorkspaceOnOpen(
	ctx context.Context,
	workspaceID, storeID, dbIncarnation string,
	readSeq func(ctx context.Context, namespace string) (int64, error),
	retireLocal func(ctx context.Context, namespace, principalID, workspaceID string) error,
) error {
	type binding struct {
		namespace    string
		principalID  string
		storeID      string
		incarnation  string
		committedSeq int64
		pendingSeq   int64
		status       string
	}
	var bindings []binding
	rows, err := g.db.QueryContext(ctx, `SELECT namespace, principal_id, store_id, db_incarnation, committed_seq, pending_seq, status
		FROM workspace_receipt_continuity WHERE workspace_id = ?
		UNION ALL
		SELECT namespace, principal_id, store_id, db_incarnation, min_seq, min_seq, 'pruned'
		FROM pruned_workspace_receipt_continuity WHERE workspace_id = ?`, workspaceID, workspaceID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var b binding
		if err := rows.Scan(&b.namespace, &b.principalID, &b.storeID, &b.incarnation, &b.committedSeq, &b.pendingSeq, &b.status); err != nil {
			rows.Close()
			return err
		}
		bindings = append(bindings, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	var toFence []binding
	type healItem struct {
		namespace string
		seq       int64
	}
	var toHeal []healItem
	for _, b := range bindings {
		wsSeq, rerr := readSeq(ctx, b.namespace)
		if rerr != nil {
			toFence = append(toFence, b)
			continue
		}
		if b.status == "fenced" || b.storeID != storeID || b.incarnation != dbIncarnation || wsSeq < b.committedSeq || wsSeq < b.pendingSeq {
			toFence = append(toFence, b)
			continue
		}
		if b.status != "pruned" && wsSeq >= b.pendingSeq && b.committedSeq < wsSeq {
			toHeal = append(toHeal, healItem{namespace: b.namespace, seq: wsSeq})
		}
	}

	if len(toFence) > 0 || len(toHeal) > 0 {
		if err := g.writeTx(ctx, func(conn *sql.Conn) error {
			at := time.Now().UTC().Format(time.RFC3339Nano)
			for _, b := range toFence {
				if _, err := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity SET status = 'fenced', updated_at = ?
					WHERE namespace = ? AND workspace_id = ?`, at, b.namespace, workspaceID); err != nil {
					return err
				}
				if _, err := conn.ExecContext(ctx, `DELETE FROM pruned_workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`, b.namespace, workspaceID); err != nil {
					return err
				}
			}
			for _, h := range toHeal {
				if _, err := conn.ExecContext(ctx, `UPDATE workspace_receipt_continuity
					SET committed_seq = ?, pending_seq = MAX(pending_seq, ?), updated_at = ?
					WHERE namespace = ? AND workspace_id = ? AND status = 'active'`,
					h.seq, h.seq, at, h.namespace, workspaceID); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	for _, b := range toFence {
		if retireLocal != nil {
			_ = retireLocal(ctx, b.namespace, b.principalID, workspaceID)
		}
	}
	return nil
}

// SetRetentionPolicy configures the bounded runtime retention policy for global_receipts.db (WP-B1).
func (g *GlobalReceiptStore) SetRetentionPolicy(p session.HostReceiptRetentionPolicy) {
	g.policyMu.Lock()
	g.policy = session.NormalizeHostReceiptRetentionPolicy(p)
	g.policyMu.Unlock()
}

// RetentionPolicy returns the active bounded retention policy for global_receipts.db.
func (g *GlobalReceiptStore) RetentionPolicy() session.HostReceiptRetentionPolicy {
	g.policyMu.RLock()
	p := g.policy
	g.policyMu.RUnlock()
	if p.MaxActiveReceiptsPerNamespace <= 0 {
		return session.DefaultHostReceiptRetentionPolicy()
	}
	return p
}

// RotateNamespace retires principalID's current active global namespace, creates a fresh active
// namespace, and runs bounded GC inside the same BEGIN IMMEDIATE transaction (WP-B1).
func (g *GlobalReceiptStore) RotateNamespace(ctx context.Context, principalID string) (session.HostCommandNamespace, error) {
	policy := g.RetentionPolicy()
	var out session.HostCommandNamespace
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'`, at, principalID, GlobalControlWorkspace); err != nil {
			return err
		}
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		ns := "gns_" + hex.EncodeToString(b[:])
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, ns, principalID, GlobalControlWorkspace, at); err != nil {
			return err
		}
		if _, _, err := pruneGlobalRetiredIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); err != nil {
			return err
		}
		out = session.HostCommandNamespace{
			Namespace:   ns,
			PrincipalID: principalID,
			WorkspaceID: GlobalControlWorkspace,
			Status:      session.HostNamespaceActive,
			CreatedAt:   at,
		}
		return nil
	})
	return out, err
}

// RetireAndRotateIfActive atomically retires namespace for principalID if it is still active,
// creates a fresh active namespace, and runs bounded GC under BEGIN IMMEDIATE (linearized with
// concurrent Reserve/Commit). If namespace is already retired or unknown, it returns the current
// active namespace without double-rotating (WP-B1).
func (g *GlobalReceiptStore) RetireAndRotateIfActive(ctx context.Context, principalID, namespace string) (activeNS string, rotated bool, err error) {
	policy := g.RetentionPolicy()
	err = g.writeTx(ctx, func(conn *sql.Conn) error {
		var owner, status string
		qErr := conn.QueryRowContext(ctx, `SELECT principal_id, status FROM host_command_namespaces WHERE namespace = ?`, namespace).Scan(&owner, &status)
		if errors.Is(qErr, sql.ErrNoRows) {
			return nil
		}
		if qErr != nil {
			return qErr
		}
		if owner != principalID {
			return session.ErrHostReceiptForbidden
		}
		if status != session.HostNamespaceActive {
			_ = conn.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces
				WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
				ORDER BY created_at DESC LIMIT 1`, principalID, GlobalControlWorkspace).Scan(&activeNS)
			return nil
		}
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
			WHERE namespace = ? AND status = 'active'`, at, namespace); err != nil {
			return err
		}
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		activeNS = "gns_" + hex.EncodeToString(b[:])
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, activeNS, principalID, GlobalControlWorkspace, at); err != nil {
			return err
		}
		if _, _, err := pruneGlobalRetiredIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); err != nil {
			return err
		}
		rotated = true
		return nil
	})
	return activeNS, rotated, err
}

// RetireActiveForPrincipal retires any active namespace owned strictly by principalID WITHOUT
// creating a replacement and WITHOUT touching any other principal's active namespaces or any
// receipt row (used on permanent client revocation, WP-B1 / Opus O05 / SOL-P2-INC-03).
//
// SOL-P2-INC-04: in the same transaction it enforces the empty-retired-namespace retention bound
// with pruneGlobalEmptyRetiredNamespacesIn, which deletes namespace metadata only (never a receipt,
// never an active namespace). The full pruneGlobalRetiredIn (which also deletes other principals'
// retired receipts) stays off this path.
func (g *GlobalReceiptStore) RetireActiveForPrincipal(ctx context.Context, principalID string) error {
	policy := g.RetentionPolicy()
	return g.writeTx(ctx, func(conn *sql.Conn) error {
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if err := revokeWorkspaceHistoryIn(ctx, conn, principalID); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'`, at, principalID, GlobalControlWorkspace); err != nil {
			return err
		}
		_, err := pruneGlobalEmptyRetiredNamespacesIn(ctx, conn, policy.MaxRetiredNamespaces)
		return err
	})
}

// RetireActiveForRevokedOrUnknownPrincipals retires every active namespace in global_receipts.db
// whose principal_id is NOT in activeClientIDs (reconciling offline CLI revocations and removed
// clients on daemon startup, Opus O05).
func (g *GlobalReceiptStore) RetireActiveForRevokedOrUnknownPrincipals(ctx context.Context, activeClientIDs []string) (int, error) {
	activeSet := make(map[string]bool, len(activeClientIDs))
	for _, id := range activeClientIDs {
		activeSet[id] = true
	}
	policy := g.RetentionPolicy()
	retiredCount := 0
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, `SELECT namespace, principal_id FROM host_command_namespaces
			WHERE workspace_id = ? AND status = 'active'`, GlobalControlWorkspace)
		if err != nil {
			return err
		}
		var staleNS []string
		for rows.Next() {
			var ns, pid string
			if err := rows.Scan(&ns, &pid); err != nil {
				rows.Close()
				return err
			}
			if !activeSet[pid] {
				staleNS = append(staleNS, ns)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if err := revokeUnknownWorkspaceHistoryIn(ctx, conn, activeSet); err != nil {
			return err
		}
		at := time.Now().UTC().Format(time.RFC3339Nano)
		for _, ns := range staleNS {
			res, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
				WHERE namespace = ? AND status = 'active'`, at, ns)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				retiredCount += int(n)
			}
		}
		if retiredCount > 0 {
			_, _, err := pruneGlobalRetiredIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces)
			return err
		}
		return nil
	})
	return retiredCount, err
}

// LookupNamespace checks whether namespace belongs to principalID and returns its status
// ("active" or "retired") alongside principalID's current active namespace (without minting a new
// active namespace for revoked principals, Opus O05).
func (g *GlobalReceiptStore) LookupNamespace(ctx context.Context, namespace, principalID string) (status string, activeNS string, err error) {
	var owner string
	qErr := g.db.QueryRowContext(ctx, `SELECT principal_id, status FROM host_command_namespaces WHERE namespace = ?`, namespace).Scan(&owner, &status)
	if errors.Is(qErr, sql.ErrNoRows) {
		_ = g.db.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
			ORDER BY created_at DESC LIMIT 1`, principalID, GlobalControlWorkspace).Scan(&activeNS)
		return "", activeNS, session.ErrHostNamespaceAbsent
	}
	if qErr != nil {
		return "", "", qErr
	}
	if owner != principalID {
		return "", "", session.ErrHostReceiptForbidden
	}
	if status != session.HostNamespaceActive {
		_ = g.db.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
			ORDER BY created_at DESC LIMIT 1`, principalID, GlobalControlWorkspace).Scan(&activeNS)
	} else {
		activeNS = namespace
	}
	return status, activeNS, nil
}

// AttachDisposition attaches a crash/encode-failure disposition to an existing global receipt
// without downgrading its phase.
func (g *GlobalReceiptStore) AttachDisposition(ctx context.Context, namespace, commandID, disposition string) error {
	return g.writeTx(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `UPDATE host_command_receipts SET disposition = ?, updated_at = ?
			WHERE namespace = ? AND command_id = ?`, disposition, time.Now().UTC().Format(time.RFC3339Nano), namespace, commandID)
		return err
	})
}

// Reserve reserves (namespace, commandID) in global_receipts.db BEFORE the global control effect
// executes. If already recorded with matching principal/method/intentDigest, returns the existing
// receipt for exact replay (even at 100% capacity); if conflicting, returns
// session.ErrHostReceiptConflict; for genuinely new commands, atomically enforces active-namespace,
// per-principal unresolved, store-wide unresolved, and total-row admission bounds inside
// BEGIN IMMEDIATE (P2-FINAL-02).
func (g *GlobalReceiptStore) Reserve(ctx context.Context, rec session.HostCommandReceipt) (*session.HostCommandReceipt, bool, error) {
	if rec.WorkspaceID == "" {
		rec.WorkspaceID = GlobalControlWorkspace
	}
	policy := g.RetentionPolicy()
	var existing *session.HostCommandReceipt
	var created bool
	var semanticErr error
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		var nsPrincipal, nsWorkspace, nsStatus string
		err := conn.QueryRowContext(ctx, `SELECT principal_id, workspace_id, status FROM host_command_namespaces WHERE namespace = ?`, rec.Namespace).
			Scan(&nsPrincipal, &nsWorkspace, &nsStatus)
		if errors.Is(err, sql.ErrNoRows) {
			return session.ErrHostNamespaceUnknown
		}
		if err != nil {
			return err
		}
		if nsPrincipal != rec.PrincipalID {
			return session.ErrHostReceiptForbidden
		}
		if nsWorkspace != rec.WorkspaceID {
			return session.ErrHostReceiptConflict
		}

		cur, found, err := scanGlobalReceipt(ctx, conn, rec.Namespace, rec.CommandID)
		if err != nil {
			return err
		}
		if found {
			if cur.PrincipalID != rec.PrincipalID {
				return session.ErrHostReceiptForbidden
			}
			if cur.WorkspaceID != rec.WorkspaceID || cur.Method != rec.Method || cur.IntentDigest != rec.IntentDigest {
				return session.ErrHostReceiptConflict
			}
			existing = &cur
			return nil
		}
		if nsStatus != session.HostNamespaceActive {
			return session.ErrHostNamespaceUnknown
		}
		if err := session.CheckHostReceiptAdmissionIn(ctx, conn, policy, rec.Namespace, rec.PrincipalID, pruneGlobalRetiredIn, rotateGlobalNamespaceIn); err != nil {
			if session.IsHostAdmissionRefusal(err) {
				// No row written; keep the bounded reclaim (pruning / victim rotation) committed.
				semanticErr = err
				return nil
			}
			return err
		}
		at := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_receipts(
				namespace, command_id, principal_id, workspace_id, method, intent_digest,
				phase, session_id, run_id, run_epoch, outcome, result_json, error_json, disposition, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, 'reserved', NULL, NULL, 0, NULL, NULL, NULL, '', ?, ?)`,
			rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID, rec.Method, rec.IntentDigest, at, at); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err == nil && semanticErr != nil {
		return nil, false, semanticErr
	}
	return existing, created, err
}

// rotateGlobalNamespaceIn is the global store's store-wide reclaim rotator (P2INC-OPUS-F05). The
// global store is the authority for every gns_ namespace, so a victim is retired and its principal
// receives a fresh active namespace in the same transaction (the same shape as saturation rotation
// in maintainGlobalIn). Workspace mirrors learn the retirement through Verify/BeginReserve and
// SOL-P2-INC-02 reconciliation.
func rotateGlobalNamespaceIn(ctx context.Context, conn *sql.Conn, ns session.HostCommandNamespace) (bool, error) {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
		WHERE namespace = ? AND status = 'active'`, at, ns.Namespace)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return false, err
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
		VALUES(?, ?, ?, 'active', ?)`, "gns_"+hex.EncodeToString(b[:]), ns.PrincipalID, ns.WorkspaceID, at); err != nil {
		return false, err
	}
	return true, nil
}

// ReclaimNamespace rotates the daemon-issued namespace a workspace store selected as a store-wide
// reclaim victim, whichever principal owns it (P2INC-OPUS-F05). The authority retires it first and
// mints the owner's fresh active namespace in one BEGIN IMMEDIATE transaction; an already retired or
// unknown namespace is reported without rotating again (idempotent under concurrent reclaim).
// Unresolved receipts are untouched: they keep counting against their principal's bounds.
func (g *GlobalReceiptStore) ReclaimNamespace(ctx context.Context, namespace string) (principalID, activeNS string, rotated bool, err error) {
	policy := g.RetentionPolicy()
	err = g.writeTx(ctx, func(conn *sql.Conn) error {
		var ns session.HostCommandNamespace
		qErr := conn.QueryRowContext(ctx, `SELECT namespace, principal_id, workspace_id, status FROM host_command_namespaces WHERE namespace = ?`, namespace).
			Scan(&ns.Namespace, &ns.PrincipalID, &ns.WorkspaceID, &ns.Status)
		if errors.Is(qErr, sql.ErrNoRows) {
			return nil
		}
		if qErr != nil {
			return qErr
		}
		principalID = ns.PrincipalID
		if ns.Status == session.HostNamespaceActive {
			ok, rerr := rotateGlobalNamespaceIn(ctx, conn, ns)
			if rerr != nil {
				return rerr
			}
			rotated = ok
			if _, _, perr := pruneGlobalRetiredIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); perr != nil {
				return perr
			}
		}
		_ = conn.QueryRowContext(ctx, `SELECT namespace FROM host_command_namespaces
			WHERE principal_id = ? AND workspace_id = ? AND status = 'active'
			ORDER BY created_at DESC LIMIT 1`, ns.PrincipalID, GlobalControlWorkspace).Scan(&activeNS)
		return nil
	})
	return principalID, activeNS, rotated, err
}

// AcknowledgeOutcomeUnknown records principalID's acknowledgement of a settled outcome-unknown global
// receipt in an active or retired namespace (P2INC-OPUS-F03). See
// session.AcknowledgeHostReceiptOutcomeUnknownIn for the exact semantics. It reserves nothing and
// ignores admission bounds, so it stays reachable when the principal's new-command budget is spent.
func (g *GlobalReceiptStore) AcknowledgeOutcomeUnknown(ctx context.Context, namespace, commandID, principalID string) (session.HostReceiptAcknowledgement, error) {
	var out session.HostReceiptAcknowledgement
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		var aerr error
		out, aerr = session.AcknowledgeHostReceiptOutcomeUnknownIn(ctx, conn, namespace, commandID, principalID, GlobalControlWorkspace, time.Now().UTC().Format(time.RFC3339Nano))
		return aerr
	})
	return out, err
}

// AcknowledgeRetiredOutcomeUnknown explicitly acknowledges a reconciled settled/outcome_unknown
// receipt in a retired global namespace without fabricating success/failure or touching active or
// in-flight receipts (P2-FINAL-02).
func (g *GlobalReceiptStore) AcknowledgeRetiredOutcomeUnknown(ctx context.Context, namespace, commandID, principalID string) (bool, error) {
	var acked bool
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		var aerr error
		acked, aerr = session.AcknowledgeRetiredOutcomeUnknownIn(ctx, conn, namespace, commandID, principalID, time.Now().UTC().Format(time.RFC3339Nano))
		return aerr
	})
	return acked, err
}

// Commit settles or rejects a global control receipt atomically (preserving monotonicity) and
// runs bounded retention/auto-rotation/GC under the same BEGIN IMMEDIATE transaction (WP-B1).
// A cleanup_pending receipt is committed together with one durable cleanup obligation per Engine
// state directory whose teardown it waits for, and refused without one: an obligation Core cannot
// verify would hold the unresolved budget forever (SOL-P2-CONS-01).
func (g *GlobalReceiptStore) Commit(ctx context.Context, rec session.HostCommandReceipt, cleanupStateDirs ...string) error {
	if rec.WorkspaceID == "" {
		rec.WorkspaceID = GlobalControlWorkspace
	}
	if (rec.Disposition == session.HostDispositionCleanupPending) != (len(cleanupStateDirs) > 0) {
		return errors.New("daemon: a cleanup_pending global receipt needs the Engine teardowns it waits for, and only it")
	}
	policy := g.RetentionPolicy()
	n := g.commits.Add(1)
	checkMaintain := rec.Phase == session.HostReceiptSettled || rec.Phase == session.HostReceiptRejected || rec.Phase == session.HostReceiptTombstone
	return g.writeTx(ctx, func(conn *sql.Conn) error {
		// Generic settlement must not modify an armed or legacy cleanup receipt.
		cur, found, err := scanGlobalReceipt(ctx, conn, rec.Namespace, rec.CommandID)
		if err != nil {
			return err
		}
		if found && cur.Disposition == session.HostDispositionCleanupPending {
			return session.ErrHostReceiptCleanupPending
		}
		if len(cleanupStateDirs) != 0 && (!found || cur.Phase != session.HostReceiptReserved || cur.Disposition != "") {
			return session.ErrHostReceiptConflict
		}
		if err := session.RecordHostReceiptIn(ctx, conn, rec); err != nil {
			return err
		}
		if err := insertCleanupObligationsIn(ctx, conn, rec.Namespace, rec.CommandID, cleanupStateDirs); err != nil {
			return err
		}
		if !checkMaintain {
			return nil
		}
		shouldMaintain := policy.MaxActiveReceiptsPerNamespace <= 64 || policy.MaxRetiredReceipts <= 64 || n%16 == 0
		if !shouldMaintain {
			var nsCount int
			if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts WHERE namespace = ?`, rec.Namespace).Scan(&nsCount); err != nil {
				return err
			}
			shouldMaintain = nsCount >= policy.MaxActiveReceiptsPerNamespace
		}
		if shouldMaintain {
			_, err := maintainGlobalIn(ctx, conn, policy)
			return err
		}
		return nil
	})
}

// Get reads a global control receipt verifying principal ownership. When a receipt is absent from a
// retired namespace, it returns session.ErrHostNamespaceUnknown (RECONCILIATION_REQUIRED) rather
// than ErrHostReceiptNotFound so GC'd retired commands are never mistaken for unexecuted ones.
func (g *GlobalReceiptStore) Get(ctx context.Context, namespace, commandID, principalID string) (session.HostCommandReceipt, error) {
	var nsPrincipal, nsStatus string
	err := g.db.QueryRowContext(ctx, `SELECT principal_id, status FROM host_command_namespaces WHERE namespace = ?`, namespace).Scan(&nsPrincipal, &nsStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return session.HostCommandReceipt{}, session.ErrHostNamespaceUnknown
	}
	if err != nil {
		return session.HostCommandReceipt{}, err
	}
	if nsPrincipal != principalID {
		return session.HostCommandReceipt{}, session.ErrHostReceiptForbidden
	}
	rec, found, err := scanGlobalReceipt(ctx, g.db, namespace, commandID)
	if err != nil {
		return session.HostCommandReceipt{}, err
	}
	if !found {
		if nsStatus == session.HostNamespaceRetired {
			return session.HostCommandReceipt{}, session.ErrHostNamespaceUnknown
		}
		return session.HostCommandReceipt{}, session.ErrHostReceiptNotFound
	}
	return rec, nil
}

// Maintain runs one linearized retention/rotation/GC pass over global_receipts.db (WP-B1).
func (g *GlobalReceiptStore) Maintain(ctx context.Context) (session.HostReceiptMaintenanceResult, error) {
	policy := g.RetentionPolicy()
	var out session.HostReceiptMaintenanceResult
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		var merr error
		out, merr = maintainGlobalIn(ctx, conn, policy)
		return merr
	})
	return out, err
}

// Stats returns exact global namespace and receipt counts for bounded-storage verification.
func (g *GlobalReceiptStore) Stats(ctx context.Context) (session.HostReceiptStats, error) {
	stats := session.HostReceiptStats{ActiveReceiptsByNS: map[string]int{}}
	if err := g.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 'retired' THEN 1 ELSE 0 END), 0)
		FROM host_command_namespaces`).Scan(&stats.ActiveNamespaces, &stats.RetiredNamespaces); err != nil {
		return session.HostReceiptStats{}, err
	}
	if err := g.db.QueryRowContext(ctx, `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN n.status = 'retired' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN r.phase IN ('reserved', 'admitted') OR r.disposition IN ('outcome_unknown', 'cleanup_pending') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN r.phase = 'tombstone' THEN 1 ELSE 0 END), 0)
		FROM host_command_receipts r
		JOIN host_command_namespaces n ON n.namespace = r.namespace`).Scan(
		&stats.TotalReceipts, &stats.RetiredReceipts, &stats.ProtectedReceipts, &stats.TombstoneReceipts); err != nil {
		return session.HostReceiptStats{}, err
	}
	rows, err := g.db.QueryContext(ctx, `SELECT r.namespace, COUNT(*)
		FROM host_command_receipts r
		JOIN host_command_namespaces n ON n.namespace = r.namespace
		WHERE n.status = 'active'
		GROUP BY r.namespace`)
	if err != nil {
		return session.HostReceiptStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var ns string
		var c int
		if err := rows.Scan(&ns, &c); err != nil {
			return session.HostReceiptStats{}, err
		}
		stats.ActiveReceiptsByNS[ns] = c
	}
	return stats, rows.Err()
}

func maintainGlobalIn(ctx context.Context, conn *sql.Conn, policy session.HostReceiptRetentionPolicy) (session.HostReceiptMaintenanceResult, error) {
	policy = session.NormalizeHostReceiptRetentionPolicy(policy)
	var out session.HostReceiptMaintenanceResult

	rows, err := conn.QueryContext(ctx, `SELECT n.namespace, n.principal_id, n.workspace_id
		FROM host_command_namespaces n
		WHERE n.status = 'active'
		  AND (SELECT COUNT(*) FROM host_command_receipts r
		       WHERE r.namespace = n.namespace) >= ?
		  AND EXISTS (SELECT 1 FROM host_command_receipts r
		       WHERE r.namespace = n.namespace
		         AND r.phase IN ('settled', 'rejected', 'tombstone'))`, policy.MaxActiveReceiptsPerNamespace)
	if err != nil {
		return out, err
	}
	type satNS struct{ ns, principal, workspace string }
	var saturated []satNS
	for rows.Next() {
		var item satNS
		if err := rows.Scan(&item.ns, &item.principal, &item.workspace); err != nil {
			rows.Close()
			return out, err
		}
		saturated = append(saturated, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	at := time.Now().UTC().Format(time.RFC3339Nano)
	for _, item := range saturated {
		if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
			WHERE namespace = ? AND status = 'active'`, at, item.ns); err != nil {
			return out, err
		}
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return out, err
		}
		fresh := "gns_" + hex.EncodeToString(b[:])
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, fresh, item.principal, item.workspace, at); err != nil {
			return out, err
		}
		out.RotatedLocalNamespaces++
	}

	delRecs, delNS, err := pruneGlobalRetiredIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces)
	if err != nil {
		return out, err
	}
	out.DeletedRetiredReceipts = delRecs
	out.DeletedRetiredNamespaces = delNS
	return out, nil
}

func pruneGlobalRetiredIn(ctx context.Context, conn *sql.Conn, maxRetiredReceipts, maxRetiredNamespaces int) (deletedReceipts int, deletedNamespaces int, err error) {
	if maxRetiredReceipts < 0 {
		maxRetiredReceipts = 0
	}
	if maxRetiredNamespaces < 0 {
		maxRetiredNamespaces = 0
	}
	resRec, err := conn.ExecContext(ctx, `DELETE FROM host_command_receipts
		WHERE phase IN ('settled', 'rejected', 'tombstone')
		  AND disposition NOT IN ('outcome_unknown', 'cleanup_pending')
		  AND namespace IN (SELECT namespace FROM host_command_namespaces WHERE status = 'retired')
		  AND rowid NOT IN (
			SELECT r2.rowid FROM host_command_receipts r2
			JOIN host_command_namespaces n2 ON n2.namespace = r2.namespace
			WHERE n2.status = 'retired'
			  AND r2.phase IN ('settled', 'rejected', 'tombstone')
			  AND r2.disposition NOT IN ('outcome_unknown', 'cleanup_pending')
			ORDER BY r2.updated_at DESC, r2.rowid DESC
			LIMIT ?
		  )`, maxRetiredReceipts)
	if err != nil {
		return 0, 0, err
	}
	if n, _ := resRec.RowsAffected(); n > 0 {
		deletedReceipts = int(n)
	}

	deletedNamespaces, err = pruneGlobalEmptyRetiredNamespacesIn(ctx, conn, maxRetiredNamespaces)
	return deletedReceipts, deletedNamespaces, err
}

// pruneGlobalEmptyRetiredNamespacesIn removes only empty retired namespaces.
// Copy bounded positive workspace proofs in the same transaction as deletion.
// A proof can authorize existing receipt history, never a command namespace.
func pruneGlobalEmptyRetiredNamespacesIn(ctx context.Context, conn *sql.Conn, maxRetiredNamespaces int) (int, error) {
	if maxRetiredNamespaces < 0 {
		maxRetiredNamespaces = 0
	}
	if err := capturePrunedWorkspaceIn(ctx, conn, maxRetiredNamespaces); err != nil {
		return 0, err
	}
	res, err := conn.ExecContext(ctx, `DELETE FROM host_command_namespaces WHERE namespace IN (`+prunableGlobalNamespaces+`)`, maxRetiredNamespaces)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ReconcileOrphaned fences interrupted work. Legacy reservations for cleanup
// commands may already have entered teardown without recording an obligation.
func (g *GlobalReceiptStore) ReconcileOrphaned(ctx context.Context) (int, error) {
	n := 0
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'settled', disposition = CASE
				WHEN disposition = 'cleanup_pending' OR method IN (?, ?) THEN 'cleanup_pending'
				ELSE 'outcome_unknown' END, updated_at = ?
			WHERE phase = 'reserved'`, hostapi.MethodWorkspaceClose, hostapi.MethodMCPConfigUpdate, time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		if rows, _ := res.RowsAffected(); rows > 0 {
			n = int(rows)
		}
		return nil
	})
	return n, err
}

func (g *GlobalReceiptStore) writeTx(ctx context.Context, fn func(*sql.Conn) error) error {
	conn, err := g.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		}
	}()
	if err := fn(conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), `COMMIT`); err != nil {
		return err
	}
	committed = true
	return nil
}

func initGlobalReceiptSchema(ctx context.Context, db *sql.DB) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS host_command_namespaces (
  namespace    TEXT PRIMARY KEY CHECK(length(namespace) BETWEEN 1 AND 128),
  principal_id TEXT NOT NULL CHECK(length(principal_id) BETWEEN 1 AND 128),
  workspace_id TEXT NOT NULL CHECK(length(workspace_id) BETWEEN 1 AND 128),
  status       TEXT NOT NULL CHECK(status IN ('active', 'retired')),
  created_at   TEXT NOT NULL,
  retired_at   TEXT
) STRICT;
CREATE INDEX IF NOT EXISTS idx_global_cmd_ns_principal ON host_command_namespaces(principal_id, workspace_id, status);
CREATE TABLE IF NOT EXISTS host_command_receipts (
  namespace     TEXT NOT NULL REFERENCES host_command_namespaces(namespace),
  command_id    TEXT NOT NULL CHECK(length(command_id) BETWEEN 1 AND 128),
  principal_id  TEXT NOT NULL CHECK(length(principal_id) BETWEEN 1 AND 128),
  workspace_id  TEXT NOT NULL CHECK(length(workspace_id) BETWEEN 1 AND 128),
  method        TEXT NOT NULL CHECK(length(method) BETWEEN 1 AND 128),
  intent_digest TEXT NOT NULL CHECK(length(intent_digest) BETWEEN 1 AND 128),
  phase         TEXT NOT NULL CHECK(phase IN ('reserved', 'admitted', 'settled', 'rejected', 'tombstone')),
  session_id    TEXT,
  run_id        TEXT,
  run_epoch     INTEGER NOT NULL DEFAULT 0 CHECK(run_epoch >= 0),
  outcome       TEXT,
  result_json   TEXT,
  error_json    TEXT,
  disposition   TEXT NOT NULL DEFAULT '' CHECK(disposition IN ('', 'cleanup_pending', 'outcome_unknown')),
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  PRIMARY KEY (namespace, command_id)
) STRICT;
CREATE TABLE IF NOT EXISTS workspace_receipt_continuity (
  namespace      TEXT NOT NULL REFERENCES host_command_namespaces(namespace) ON DELETE CASCADE,
  workspace_id   TEXT NOT NULL CHECK(length(workspace_id) BETWEEN 1 AND 128),
  principal_id   TEXT NOT NULL CHECK(length(principal_id) BETWEEN 1 AND 128),
  store_id       TEXT NOT NULL CHECK(length(store_id) BETWEEN 1 AND 128),
  db_incarnation TEXT NOT NULL CHECK(length(db_incarnation) BETWEEN 1 AND 128),
  committed_seq  INTEGER NOT NULL DEFAULT 0 CHECK(committed_seq >= 0),
  pending_seq    INTEGER NOT NULL DEFAULT 0 CHECK(pending_seq >= 0),
  status         TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active', 'fenced')),
  updated_at     TEXT NOT NULL,
  PRIMARY KEY (namespace, workspace_id)
) STRICT;
CREATE INDEX IF NOT EXISTS idx_global_ws_continuity_ws ON workspace_receipt_continuity(workspace_id, status);
CREATE TABLE IF NOT EXISTS global_cleanup_obligations (
  namespace  TEXT NOT NULL,
  command_id TEXT NOT NULL,
  state_dir  TEXT NOT NULL CHECK(length(state_dir) BETWEEN 1 AND 4096),
  owner_pid  INTEGER NOT NULL CHECK(owner_pid > 0),
  created_at TEXT NOT NULL,
  PRIMARY KEY (namespace, command_id, state_dir),
  FOREIGN KEY (namespace, command_id) REFERENCES host_command_receipts(namespace, command_id) ON DELETE CASCADE
) STRICT;
` + prunedWorkspaceDDL
	_, err := db.ExecContext(ctx, ddl)
	return err
}

type globalQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanGlobalReceipt(ctx context.Context, q globalQuerier, namespace, commandID string) (session.HostCommandReceipt, bool, error) {
	var out session.HostCommandReceipt
	err := q.QueryRowContext(ctx, `SELECT namespace, command_id, principal_id, workspace_id, method, intent_digest,
			phase, COALESCE(session_id, ''), COALESCE(run_id, ''), run_epoch, COALESCE(outcome, ''),
			COALESCE(result_json, ''), COALESCE(error_json, ''), disposition, created_at, updated_at
		FROM host_command_receipts WHERE namespace = ? AND command_id = ?`, namespace, commandID).
		Scan(&out.Namespace, &out.CommandID, &out.PrincipalID, &out.WorkspaceID, &out.Method, &out.IntentDigest,
			&out.Phase, &out.SessionID, &out.RunID, &out.RunEpoch, &out.Outcome,
			&out.ResultJSON, &out.ErrorJSON, &out.Disposition, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return session.HostCommandReceipt{}, false, nil
	}
	if err != nil {
		return session.HostCommandReceipt{}, false, err
	}
	return out, true, nil
}

func loadOrCreateHMACKey(path string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil {
		if key, derr := hex.DecodeString(strings.TrimSpace(string(raw))); derr == nil && len(key) == 32 {
			_ = os.Chmod(path, 0o600)
			return key, nil
		}
		return nil, fmt.Errorf("daemon: corrupted HMAC key file %q", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	if err := writeFileAtomicPrivate(path, []byte(hex.EncodeToString(key[:])+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key[:], nil
}
