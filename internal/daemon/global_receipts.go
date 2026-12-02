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
	"time"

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
}

// OpenGlobalReceiptStore opens or creates <stateDir>/global_receipts.db (0600 inside 0700 stateDir)
// and loads/creates the server-private 32-byte HMAC key (<stateDir>/receipt_hmac.key, 0600).
func OpenGlobalReceiptStore(ctx context.Context, stateDir string) (*GlobalReceiptStore, error) {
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
	dsn := fmt.Sprintf("file:%s?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000&_synchronous=NORMAL", filepath.ToSlash(dbPath))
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
	}
	if _, err := g.ReconcileOrphaned(ctx); err != nil {
		_ = db.Close()
		return nil, err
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

// RotateNamespace retires principalID's current active global namespace and creates a fresh active
// namespace. Previously recorded receipts remain readable and replay-fenced.
func (g *GlobalReceiptStore) RotateNamespace(ctx context.Context, principalID string) (session.HostCommandNamespace, error) {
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

// LookupNamespace checks whether namespace belongs to principalID and returns its status
// ("active" or "retired") alongside principalID's current active namespace.
func (g *GlobalReceiptStore) LookupNamespace(ctx context.Context, namespace, principalID string) (status string, activeNS string, err error) {
	var owner string
	qErr := g.db.QueryRowContext(ctx, `SELECT principal_id, status FROM host_command_namespaces WHERE namespace = ?`, namespace).Scan(&owner, &status)
	if errors.Is(qErr, sql.ErrNoRows) {
		if active, aerr := g.EnsureActiveNamespace(ctx, principalID); aerr == nil {
			activeNS = active.Namespace
		}
		return "", activeNS, session.ErrHostNamespaceUnknown
	}
	if qErr != nil {
		return "", "", qErr
	}
	if owner != principalID {
		return "", "", session.ErrHostReceiptForbidden
	}
	if status != session.HostNamespaceActive {
		if active, aerr := g.EnsureActiveNamespace(ctx, principalID); aerr == nil {
			activeNS = active.Namespace
		}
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
// receipt for exact replay; if conflicting, returns session.ErrHostReceiptConflict.
func (g *GlobalReceiptStore) Reserve(ctx context.Context, rec session.HostCommandReceipt) (*session.HostCommandReceipt, bool, error) {
	if rec.WorkspaceID == "" {
		rec.WorkspaceID = GlobalControlWorkspace
	}
	var existing *session.HostCommandReceipt
	var created bool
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
	return existing, created, err
}

// Commit settles or rejects a global control receipt atomically (preserving monotonicity).
func (g *GlobalReceiptStore) Commit(ctx context.Context, rec session.HostCommandReceipt) error {
	if rec.WorkspaceID == "" {
		rec.WorkspaceID = GlobalControlWorkspace
	}
	return g.writeTx(ctx, func(conn *sql.Conn) error {
		return session.RecordHostReceiptIn(ctx, conn, rec)
	})
}

// Get reads a global control receipt verifying principal ownership.
func (g *GlobalReceiptStore) Get(ctx context.Context, namespace, commandID, principalID string) (session.HostCommandReceipt, error) {
	var nsPrincipal string
	err := g.db.QueryRowContext(ctx, `SELECT principal_id FROM host_command_namespaces WHERE namespace = ?`, namespace).Scan(&nsPrincipal)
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
		return session.HostCommandReceipt{}, session.ErrHostReceiptNotFound
	}
	return rec, nil
}

// ReconcileOrphaned marks any surviving 'reserved' global receipts after a crash as 'settled' with
// disposition 'outcome_unknown' so replay never silently re-runs a global mutation.
func (g *GlobalReceiptStore) ReconcileOrphaned(ctx context.Context) (int, error) {
	n := 0
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'settled', disposition = 'outcome_unknown', updated_at = ?
			WHERE phase = 'reserved'`, time.Now().UTC().Format(time.RFC3339Nano))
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
`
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
