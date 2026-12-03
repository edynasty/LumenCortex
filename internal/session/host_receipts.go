package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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

	// DefaultHostMaxActiveReceiptsPerNamespace bounds settled/rejected/tombstone rows accumulated
	// in a single active namespace before runtime rotates to a fresh active namespace (WP-B1).
	DefaultHostMaxActiveReceiptsPerNamespace = 1024
	// DefaultHostMaxRetiredReceipts bounds settled/rejected/tombstone rows retained across retired
	// namespaces for exact replay before older retired rows are deleted (WP-B1).
	DefaultHostMaxRetiredReceipts = 512
	// DefaultHostMaxRetiredNamespaces bounds empty retired namespace rows retained in
	// host_command_namespaces before oldest empty retired fences are deleted (WP-B1).
	DefaultHostMaxRetiredNamespaces = 64
	// DefaultHostMaxUnresolvedPerPrincipal bounds in-flight and unresolved receipts
	// (reserved, admitted, outcome_unknown, cleanup_pending) across ALL namespaces (active and
	// retired) owned by one principal so namespace rotation cannot bypass unresolved bounds (P2-FINAL-02).
	DefaultHostMaxUnresolvedPerPrincipal = 1024
	// DefaultHostMaxUnresolvedTotal bounds unresolved receipts across all principals in one store (P2-FINAL-02).
	DefaultHostMaxUnresolvedTotal = 4096
	// DefaultHostMaxTotalReceipts bounds total rows retained in host_command_receipts across all
	// active and retired namespaces in one store (P2-FINAL-02).
	DefaultHostMaxTotalReceipts = 8192

	// hostReceiptNSSeqPrefix prefixes per-namespace monotonic reservation sequence counters stored
	// in the workspace SQLite metadata table (never decremented by GC/pruning, P2-FINAL-01).
	hostReceiptNSSeqPrefix = "host_receipt_ns_seq:"
)

// HostReceiptRetentionPolicy defines hard storage and admission upper bounds for durable host
// command namespaces and receipts across both Workspace and Global Control receipt stores (WP-B1 / P2-FINAL-02).
type HostReceiptRetentionPolicy struct {
	MaxActiveReceiptsPerNamespace int
	MaxRetiredReceipts            int
	MaxRetiredNamespaces          int
	MaxUnresolvedPerPrincipal     int
	MaxUnresolvedTotal            int
	MaxTotalReceipts              int
}

// DefaultHostReceiptRetentionPolicy returns the production bounded retention and admission policy.
func DefaultHostReceiptRetentionPolicy() HostReceiptRetentionPolicy {
	return HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: DefaultHostMaxActiveReceiptsPerNamespace,
		MaxRetiredReceipts:            DefaultHostMaxRetiredReceipts,
		MaxRetiredNamespaces:          DefaultHostMaxRetiredNamespaces,
		MaxUnresolvedPerPrincipal:     DefaultHostMaxUnresolvedPerPrincipal,
		MaxUnresolvedTotal:            DefaultHostMaxUnresolvedTotal,
		MaxTotalReceipts:              DefaultHostMaxTotalReceipts,
	}
}

// NormalizeHostReceiptRetentionPolicy fills unset (<=0) admission/retention fields with production
// defaults while preserving explicit positive limits (and explicit 0 for retired caps).
func NormalizeHostReceiptRetentionPolicy(p HostReceiptRetentionPolicy) HostReceiptRetentionPolicy {
	d := DefaultHostReceiptRetentionPolicy()
	if p.MaxActiveReceiptsPerNamespace <= 0 {
		p.MaxActiveReceiptsPerNamespace = d.MaxActiveReceiptsPerNamespace
	}
	if p.MaxRetiredReceipts < 0 {
		p.MaxRetiredReceipts = d.MaxRetiredReceipts
	}
	if p.MaxRetiredNamespaces < 0 {
		p.MaxRetiredNamespaces = d.MaxRetiredNamespaces
	}
	if p.MaxUnresolvedPerPrincipal <= 0 {
		p.MaxUnresolvedPerPrincipal = d.MaxUnresolvedPerPrincipal
		if p.MaxUnresolvedPerPrincipal < p.MaxActiveReceiptsPerNamespace {
			p.MaxUnresolvedPerPrincipal = p.MaxActiveReceiptsPerNamespace
		}
	}
	if p.MaxUnresolvedTotal <= 0 {
		p.MaxUnresolvedTotal = d.MaxUnresolvedTotal
		if p.MaxUnresolvedTotal < p.MaxUnresolvedPerPrincipal {
			p.MaxUnresolvedTotal = p.MaxUnresolvedPerPrincipal
		}
	}
	if p.MaxTotalReceipts <= 0 {
		p.MaxTotalReceipts = d.MaxTotalReceipts
		minTotal := p.MaxActiveReceiptsPerNamespace + p.MaxRetiredReceipts + p.MaxUnresolvedTotal
		if p.MaxTotalReceipts < minTotal {
			p.MaxTotalReceipts = minTotal
		}
	}
	return p
}

// HostReceiptMaintenanceResult reports concrete actions performed by one linearized maintenance pass.
type HostReceiptMaintenanceResult struct {
	RotatedLocalNamespaces    int
	SaturatedDaemonNamespaces []string
	DeletedRetiredReceipts    int
	DeletedRetiredNamespaces  int
}

// HostReceiptStats reports exact table counts for bounded-growth verification and diagnostics.
type HostReceiptStats struct {
	ActiveNamespaces   int
	RetiredNamespaces  int
	TotalReceipts      int
	RetiredReceipts    int
	ProtectedReceipts  int
	TombstoneReceipts  int
	ActiveReceiptsByNS map[string]int
}

var (
	ErrHostNamespaceUnknown        = errors.New("host command namespace is unknown or retired")
	ErrHostReceiptConflict         = errors.New("host command id reused with different intent or scope")
	ErrHostReceiptForbidden        = errors.New("host command receipt belongs to another principal")
	ErrHostReceiptNotFound         = errors.New("host command receipt not found")
	ErrHostReceiptCapacityExceeded = errors.New("host command receipt admission capacity exceeded")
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

func sha256SumHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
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

// SetHostReceiptRetentionPolicy configures the runtime bounded retention policy for this store.
func (s *Store) SetHostReceiptRetentionPolicy(p HostReceiptRetentionPolicy) {
	s.receiptPolicyMu.Lock()
	s.receiptPolicy = NormalizeHostReceiptRetentionPolicy(p)
	s.receiptPolicyMu.Unlock()
}

// HostReceiptRetentionPolicy returns the effective bounded retention policy for this store.
func (s *Store) HostReceiptRetentionPolicy() HostReceiptRetentionPolicy {
	s.receiptPolicyMu.RLock()
	p := s.receiptPolicy
	s.receiptPolicyMu.RUnlock()
	if p.MaxActiveReceiptsPerNamespace <= 0 {
		return DefaultHostReceiptRetentionPolicy()
	}
	return p
}

// RotateHostNamespace retires any currently active namespace for (principalID, workspaceID),
// creates a fresh active namespace, and runs bounded retired-receipt GC inside the same
// BEGIN IMMEDIATE transaction (linearized with concurrent Reserve/Commit).
func (s *Store) RotateHostNamespace(ctx context.Context, principalID, workspaceID string) (HostCommandNamespace, error) {
	if err := checkHostID("principalId", principalID); err != nil {
		return HostCommandNamespace{}, err
	}
	if err := checkHostID("workspaceId", workspaceID); err != nil {
		return HostCommandNamespace{}, err
	}
	policy := s.HostReceiptRetentionPolicy()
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
		if _, _, err := pruneRetiredHostReceiptsIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); err != nil {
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

// HostReceiptStoreID returns a deterministic opaque store identity bound to this workspace
// database's canonical on-disk path (P2-FINAL-01).
func (s *Store) HostReceiptStoreID() string {
	p := strings.TrimSpace(s.Path())
	if p == "" {
		return ""
	}
	sum := sha256SumHex(p)
	return "store_" + sum[:32]
}

// HostReceiptContinuitySeq reads the monotonic reservation counter persisted in metadata for
// namespace inside this workspace SQLite database. GC and compaction never decrement it (P2-FINAL-01).
func (s *Store) HostReceiptContinuitySeq(ctx context.Context, namespace string) (int64, error) {
	if err := checkHostID("namespace", namespace); err != nil {
		return 0, err
	}
	return readHostNamespaceSeqIn(ctx, s.db, namespace)
}

func readHostNamespaceSeqIn(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, namespace string) (int64, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key = ?`, hostReceiptNSSeqPrefix+namespace).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var seq int64
	if _, serr := fmt.Sscanf(strings.TrimSpace(raw), "%d", &seq); serr != nil || seq < 0 {
		return 0, fmt.Errorf("session: invalid continuity seq for %q: %q", namespace, raw)
	}
	return seq, nil
}

func bumpHostNamespaceSeqIn(ctx context.Context, conn *sql.Conn, namespace string, minSeq int64) (int64, error) {
	cur, err := readHostNamespaceSeqIn(ctx, conn, namespace)
	if err != nil {
		return 0, err
	}
	next := cur + 1
	if minSeq > next {
		next = minSeq
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO metadata(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		hostReceiptNSSeqPrefix+namespace, fmt.Sprintf("%d", next)); err != nil {
		return 0, err
	}
	return next, nil
}

// RetireHostNamespaceIfPresent retires an existing local mirror of namespace in this workspace DB
// without creating one if it does not exist. Used when external control continuity fails closed
// or the global domain has retired/pruned the namespace (P2-FINAL-01).
func (s *Store) RetireHostNamespaceIfPresent(ctx context.Context, namespace, principalID, workspaceID string) error {
	if err := checkHostID("namespace", namespace); err != nil {
		return err
	}
	policy := s.HostReceiptRetentionPolicy()
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		cur, found, err := getHostNamespace(ctx, conn, namespace)
		if err != nil || !found {
			return err
		}
		if principalID != "" && cur.PrincipalID != principalID {
			return ErrHostReceiptForbidden
		}
		if workspaceID != "" && cur.WorkspaceID != workspaceID {
			return ErrHostReceiptConflict
		}
		if cur.Status == HostNamespaceActive {
			if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ? WHERE namespace = ?`, now(), namespace); err != nil {
				return err
			}
			_, _, err = pruneRetiredHostReceiptsIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces)
			return err
		}
		return nil
	})
}

// ActiveSyncedHostNamespaces lists all locally-active daemon-synced ('gns_*') command namespaces
// mirrored in this workspace DB for workspaceID (SOL-P2-INC-02).
func (s *Store) ActiveSyncedHostNamespaces(ctx context.Context, workspaceID string) ([]string, error) {
	if err := checkHostID("workspaceId", workspaceID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT namespace FROM host_command_namespaces
		WHERE workspace_id = ? AND status = 'active' AND namespace LIKE 'gns_%'`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ns string
		if err := rows.Scan(&ns); err != nil {
			return nil, err
		}
		out = append(out, ns)
	}
	return out, rows.Err()
}

// RetireHostNamespaces marks verified externally-retired daemon namespaces in workspaceID as
// 'retired' inside one BEGIN IMMEDIATE transaction and runs bounded retired-receipt GC without
// deleting active or unresolved/protected rows (SOL-P2-INC-02).
func (s *Store) RetireHostNamespaces(ctx context.Context, workspaceID string, namespaces []string) (int, error) {
	if err := checkHostID("workspaceId", workspaceID); err != nil {
		return 0, err
	}
	if len(namespaces) == 0 {
		return 0, nil
	}
	policy := s.HostReceiptRetentionPolicy()
	retired := 0
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		at := now()
		seen := make(map[string]struct{}, len(namespaces))
		for _, ns := range namespaces {
			ns = strings.TrimSpace(ns)
			if ns == "" || !strings.HasPrefix(ns, "gns_") {
				continue
			}
			if _, dup := seen[ns]; dup {
				continue
			}
			seen[ns] = struct{}{}
			res, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces
				SET status = 'retired', retired_at = ?
				WHERE workspace_id = ? AND namespace = ? AND status = 'active'`, at, workspaceID, ns)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				retired += int(n)
			}
		}
		if retired > 0 {
			if _, _, err := pruneRetiredHostReceiptsIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); err != nil {
				return err
			}
		}
		return nil
	})
	return retired, err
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
	policy := s.HostReceiptRetentionPolicy()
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
				if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ? WHERE namespace = ?`, now(), namespace); err != nil {
					return err
				}
				_, _, err = pruneRetiredHostReceiptsIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces)
				return err
			}
			return nil
		}
		at := now()
		var retired any
		if status == HostNamespaceRetired {
			retired = at
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at, retired_at)
			VALUES(?, ?, ?, ?, ?, ?)`, namespace, principalID, workspaceID, status, at, retired); err != nil {
			return err
		}
		if status == HostNamespaceRetired {
			_, _, err = pruneRetiredHostReceiptsIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces)
			return err
		}
		return nil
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
		// If the namespace is retired, a missing receipt may have been pruned by bounded GC;
		// fail closed with ErrHostNamespaceUnknown (RECONCILIATION_REQUIRED) rather than NOT_FOUND
		// so callers never mistake a GC'd retired command for an unexecuted one (WP-B1).
		if nsRow.Status == HostNamespaceRetired {
			return HostCommandReceipt{}, ErrHostNamespaceUnknown
		}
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
//     (principalID, workspaceID), inserts phase='reserved', atomically increments the workspace
//     continuity counter for namespace (P2-FINAL-01), and returns (nil, true, nil).
func (s *Store) ReserveHostReceipt(ctx context.Context, rec HostCommandReceipt) (*HostCommandReceipt, bool, error) {
	existing, created, _, err := s.ReserveHostReceiptWithContinuity(ctx, rec, 0)
	return existing, created, err
}

// ReserveHostReceiptWithContinuity is ReserveHostReceipt that also returns the updated monotonic
// workspace continuity sequence when a new reservation is created (P2-FINAL-01) and atomically
// enforces active-namespace, per-principal unresolved, store-wide unresolved, and total-row
// admission bounds inside BEGIN IMMEDIATE (P2-FINAL-02).
func (s *Store) ReserveHostReceiptWithContinuity(ctx context.Context, rec HostCommandReceipt, minSeq int64) (*HostCommandReceipt, bool, int64, error) {
	if err := validateReceiptKey(rec); err != nil {
		return nil, false, 0, err
	}
	policy := s.HostReceiptRetentionPolicy()
	var existing *HostCommandReceipt
	var created bool
	var newSeq int64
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
		if err := CheckHostReceiptAdmissionIn(ctx, conn, policy, rec.Namespace, rec.PrincipalID, pruneRetiredHostReceiptsIn); err != nil {
			return err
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
		seq, err := bumpHostNamespaceSeqIn(ctx, conn, rec.Namespace, minSeq)
		if err != nil {
			return err
		}
		newSeq = seq
		created = true
		return nil
	})
	return existing, created, newSeq, err
}

// CheckHostReceiptAdmissionIn atomically enforces per-active-namespace, per-principal unresolved
// (across active + retired namespaces), store-wide unresolved, and total-row bounds inside an open
// BEGIN IMMEDIATE transaction before admitting a genuinely NEW receipt (P2-FINAL-02).
// Existing command lookups/replays bypass this check so authorized reconciliation is never blocked.
func CheckHostReceiptAdmissionIn(
	ctx context.Context,
	conn *sql.Conn,
	policy HostReceiptRetentionPolicy,
	namespace, principalID string,
	pruneRetired func(ctx context.Context, conn *sql.Conn, maxRetiredReceipts, maxRetiredNamespaces int) (int, int, error),
) error {
	policy = NormalizeHostReceiptRetentionPolicy(policy)

	var nsCount int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts WHERE namespace = ?`, namespace).Scan(&nsCount); err != nil {
		return err
	}
	if nsCount >= policy.MaxActiveReceiptsPerNamespace {
		return ErrHostReceiptCapacityExceeded
	}

	var principalUnresolved int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts
		WHERE principal_id = ?
		  AND (phase IN ('reserved', 'admitted') OR disposition IN ('outcome_unknown', 'cleanup_pending'))`, principalID).Scan(&principalUnresolved); err != nil {
		return err
	}
	if principalUnresolved >= policy.MaxUnresolvedPerPrincipal {
		return ErrHostReceiptCapacityExceeded
	}

	var totalUnresolved int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts
		WHERE phase IN ('reserved', 'admitted') OR disposition IN ('outcome_unknown', 'cleanup_pending')`).Scan(&totalUnresolved); err != nil {
		return err
	}
	if totalUnresolved >= policy.MaxUnresolvedTotal {
		return ErrHostReceiptCapacityExceeded
	}

	var totalRows int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts`).Scan(&totalRows); err != nil {
		return err
	}
	if totalRows >= policy.MaxTotalReceipts {
		// Reclaim clean retired receipts first (NEVER touching active, reserved, admitted,
		// outcome_unknown, or cleanup_pending rows), then re-check the total ceiling.
		if pruneRetired != nil {
			if _, _, err := pruneRetired(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); err != nil {
				return err
			}
			if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts`).Scan(&totalRows); err != nil {
				return err
			}
		}
		if totalRows >= policy.MaxTotalReceipts {
			return ErrHostReceiptCapacityExceeded
		}
	}
	return nil
}

// AcknowledgeRetiredOutcomeUnknownIn explicitly reconciles and acknowledges a settled
// 'outcome_unknown' receipt in a RETIRED namespace by transitioning it to a payload-free tombstone
// with outcome='outcome_unknown' and disposition=” inside BEGIN IMMEDIATE (P2-FINAL-02).
// It NEVER touches active namespaces, in-flight ('reserved'/'admitted') rows, or 'cleanup_pending'
// rows, and NEVER fabricates 'succeeded' or 'failed'.
func AcknowledgeRetiredOutcomeUnknownIn(ctx context.Context, conn *sql.Conn, namespace, commandID, principalID string, at string) (bool, error) {
	if err := checkHostID("namespace", namespace); err != nil {
		return false, err
	}
	if err := checkHostID("commandId", commandID); err != nil {
		return false, err
	}
	nsRow, foundNS, err := getHostNamespace(ctx, conn, namespace)
	if err != nil {
		return false, err
	}
	if !foundNS {
		return false, ErrHostNamespaceUnknown
	}
	if principalID != "" && nsRow.PrincipalID != principalID {
		return false, ErrHostReceiptForbidden
	}
	if nsRow.Status != HostNamespaceRetired {
		return false, ErrHostReceiptConflict
	}
	rec, found, err := getHostReceiptRow(ctx, conn, namespace, commandID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, ErrHostReceiptNotFound
	}
	if principalID != "" && rec.PrincipalID != principalID {
		return false, ErrHostReceiptForbidden
	}
	if rec.Phase == HostReceiptTombstone && rec.Outcome == "outcome_unknown" && rec.Disposition == "" {
		return false, nil
	}
	if rec.Phase != HostReceiptSettled || rec.Disposition != HostDispositionOutcomeUnknown {
		return false, ErrHostReceiptConflict
	}
	if _, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
		SET phase = 'tombstone', outcome = 'outcome_unknown', result_json = NULL, error_json = NULL, disposition = '', updated_at = ?
		WHERE namespace = ? AND command_id = ?`, at, namespace, commandID); err != nil {
		return false, err
	}
	return true, nil
}

// AcknowledgeRetiredHostReceiptOutcomeUnknown explicitly acknowledges a reconciled outcome_unknown
// receipt in a retired namespace so operator/host reconciliation can safely release unresolved
// budget without deleting unresolved truth or fabricating an outcome (P2-FINAL-02).
func (s *Store) AcknowledgeRetiredHostReceiptOutcomeUnknown(ctx context.Context, namespace, commandID, principalID string) (bool, error) {
	var acked bool
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		var aerr error
		acked, aerr = AcknowledgeRetiredOutcomeUnknownIn(ctx, conn, namespace, commandID, principalID, now())
		return aerr
	})
	return acked, err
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
// transaction and enforces runtime bounded retention (auto-rotation of saturated workspace-local
// namespaces + true deletion GC of retired rows beyond policy limits).
func (s *Store) CommitHostReceipt(ctx context.Context, rec HostCommandReceipt) error {
	policy := s.HostReceiptRetentionPolicy()
	n := s.receiptCommits.Add(1)
	checkMaintain := rec.Phase == HostReceiptSettled || rec.Phase == HostReceiptRejected || rec.Phase == HostReceiptTombstone
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := RecordHostReceiptIn(ctx, conn, rec); err != nil {
			return err
		}
		if !checkMaintain {
			return nil
		}
		// Run saturation check + bounded GC on every terminal commit when caps are small, every
		// 16 terminal commits under default bounds, or immediately whenever this namespace reaches
		// MaxActiveReceiptsPerNamespace so non-multiple-of-16 caps rotate promptly (WP-B1 / P2-FINAL-02).
		shouldMaintain := policy.MaxActiveReceiptsPerNamespace <= 64 || policy.MaxRetiredReceipts <= 64 || n%16 == 0
		if !shouldMaintain {
			var nsCount int
			if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts WHERE namespace = ?`, rec.Namespace).Scan(&nsCount); err != nil {
				return err
			}
			shouldMaintain = nsCount >= policy.MaxActiveReceiptsPerNamespace
		}
		if shouldMaintain {
			_, err := maintainHostReceiptsIn(ctx, conn, policy)
			return err
		}
		return nil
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

		// 3. Reconcile 'admitted' delete receipts with cleanup_pending ONLY when a cleaned privacy
		// fence exists for session_id, no uncleaned privacy fence remains, and the session row is
		// purged (Opus F03 / P2-FINAL-03). Transition to tombstone/succeeded with cleared disposition
		// so command.receipt accurately reports completed deletion without vacuous promotion.
		resDel, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'tombstone', outcome = 'succeeded', disposition = '', updated_at = ?
			WHERE phase = 'admitted' AND disposition = 'cleanup_pending' AND session_id IS NOT NULL
			  AND EXISTS (
				SELECT 1 FROM source_fences f
				WHERE f.scope_kind = 'privacy' AND f.scope_ref = host_command_receipts.session_id AND f.state = 'cleaned'
			  )
			  AND NOT EXISTS (
				SELECT 1 FROM source_fences f
				WHERE f.scope_kind = 'privacy' AND f.scope_ref = host_command_receipts.session_id AND f.state <> 'cleaned'
			  )
			  AND NOT EXISTS (
				SELECT 1 FROM sessions s WHERE s.id = host_command_receipts.session_id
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
// 'admitted', 'outcome_unknown', or 'cleanup_pending' receipts.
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
			  AND disposition NOT IN ('outcome_unknown', 'cleanup_pending')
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

// MaintainHostReceipts runs one linearized retention/rotation/GC pass under BEGIN IMMEDIATE (WP-B1):
//  1. Auto-rotates saturated workspace-local ('ns_*') active namespaces reaching
//     MaxActiveReceiptsPerNamespace and reports any saturated daemon-synced ('gns_*') namespaces
//     so the Daemon rotates both domains in lockstep.
//  2. Truly DELETES retired settled/rejected/tombstone receipts beyond MaxRetiredReceipts while
//     preserving all active, reserved, admitted, outcome_unknown, and cleanup_pending receipts.
//  3. Truly DELETES empty retired namespace rows beyond MaxRetiredNamespaces (deleted retired
//     namespaces remain permanently replay-fenced because unknown namespaces fail closed with
//     ErrHostNamespaceUnknown / RECONCILIATION_REQUIRED).
func (s *Store) MaintainHostReceipts(ctx context.Context) (HostReceiptMaintenanceResult, error) {
	policy := s.HostReceiptRetentionPolicy()
	var res HostReceiptMaintenanceResult
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		var merr error
		res, merr = maintainHostReceiptsIn(ctx, conn, policy)
		return merr
	})
	return res, err
}

// ActiveHostNamespaceSaturated reports whether an active namespace has accumulated at least
// MaxActiveReceiptsPerNamespace total rows (with at least one terminal receipt) and should be rotated.
func (s *Store) ActiveHostNamespaceSaturated(ctx context.Context, namespace string) (bool, error) {
	policy := s.HostReceiptRetentionPolicy()
	var status string
	var totalCount, termCount int
	err := s.db.QueryRowContext(ctx, `SELECT n.status,
		(SELECT COUNT(*) FROM host_command_receipts r WHERE r.namespace = n.namespace),
		(SELECT COUNT(*) FROM host_command_receipts r
		 WHERE r.namespace = n.namespace
		   AND r.phase IN ('settled', 'rejected', 'tombstone'))
		FROM host_command_namespaces n WHERE n.namespace = ?`, namespace).Scan(&status, &totalCount, &termCount)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == HostNamespaceActive && totalCount >= policy.MaxActiveReceiptsPerNamespace && termCount > 0, nil
}

// HostReceiptStats returns exact namespace and receipt counts for bounded-storage verification.
func (s *Store) HostReceiptStats(ctx context.Context) (HostReceiptStats, error) {
	stats := HostReceiptStats{ActiveReceiptsByNS: map[string]int{}}
	if err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 'retired' THEN 1 ELSE 0 END), 0)
		FROM host_command_namespaces`).Scan(&stats.ActiveNamespaces, &stats.RetiredNamespaces); err != nil {
		return HostReceiptStats{}, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN n.status = 'retired' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN r.phase IN ('reserved', 'admitted') OR r.disposition IN ('outcome_unknown', 'cleanup_pending') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN r.phase = 'tombstone' THEN 1 ELSE 0 END), 0)
		FROM host_command_receipts r
		JOIN host_command_namespaces n ON n.namespace = r.namespace`).Scan(
		&stats.TotalReceipts, &stats.RetiredReceipts, &stats.ProtectedReceipts, &stats.TombstoneReceipts); err != nil {
		return HostReceiptStats{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.namespace, COUNT(*)
		FROM host_command_receipts r
		JOIN host_command_namespaces n ON n.namespace = r.namespace
		WHERE n.status = 'active'
		GROUP BY r.namespace`)
	if err != nil {
		return HostReceiptStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var ns string
		var c int
		if err := rows.Scan(&ns, &c); err != nil {
			return HostReceiptStats{}, err
		}
		stats.ActiveReceiptsByNS[ns] = c
	}
	return stats, rows.Err()
}

func maintainHostReceiptsIn(ctx context.Context, conn *sql.Conn, policy HostReceiptRetentionPolicy) (HostReceiptMaintenanceResult, error) {
	policy = NormalizeHostReceiptRetentionPolicy(policy)
	var out HostReceiptMaintenanceResult

	// 1. Identify saturated active namespaces (>= MaxActiveReceiptsPerNamespace total rows with
	// at least one terminal receipt so partially-unresolved active namespaces rotate cleanly instead
	// of deadlocking at the admission ceiling, while unresolved rows remain bounded globally by
	// MaxUnresolvedPerPrincipal / MaxUnresolvedTotal).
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

	at := now()
	for _, item := range saturated {
		if strings.HasPrefix(item.ns, "gns_") {
			// Daemon-issued namespace: report so Daemon rotates global_receipts.db in lockstep.
			out.SaturatedDaemonNamespaces = append(out.SaturatedDaemonNamespaces, item.ns)
			continue
		}
		if _, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
			WHERE namespace = ? AND status = 'active'`, at, item.ns); err != nil {
			return out, err
		}
		fresh, err := newHostNamespaceID()
		if err != nil {
			return out, err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
			VALUES(?, ?, ?, 'active', ?)`, fresh, item.principal, item.workspace, at); err != nil {
			return out, err
		}
		out.RotatedLocalNamespaces++
	}

	// 2. Truly DELETE excess retired terminal receipts and excess empty retired namespaces.
	delRecs, delNS, err := pruneRetiredHostReceiptsIn(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces)
	if err != nil {
		return out, err
	}
	out.DeletedRetiredReceipts = delRecs
	out.DeletedRetiredNamespaces = delNS
	return out, nil
}

// pruneRetiredHostReceiptsIn truly deletes oldest settled/rejected/tombstone rows in retired
// namespaces beyond maxRetiredReceipts (never touching active, reserved, admitted, outcome_unknown,
// or cleanup_pending rows), then deletes oldest empty retired namespaces beyond maxRetiredNamespaces.
func pruneRetiredHostReceiptsIn(ctx context.Context, conn *sql.Conn, maxRetiredReceipts, maxRetiredNamespaces int) (deletedReceipts int, deletedNamespaces int, err error) {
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

	resNS, err := conn.ExecContext(ctx, `DELETE FROM host_command_namespaces
		WHERE status = 'retired'
		  AND NOT EXISTS (
			SELECT 1 FROM host_command_receipts r WHERE r.namespace = host_command_namespaces.namespace
		  )
		  AND namespace NOT IN (
			SELECT namespace FROM host_command_namespaces
			WHERE status = 'retired'
			ORDER BY COALESCE(retired_at, created_at) DESC, namespace DESC
			LIMIT ?
		  )`, maxRetiredNamespaces)
	if err != nil {
		return deletedReceipts, 0, err
	}
	if n, _ := resNS.RowsAffected(); n > 0 {
		deletedNamespaces = int(n)
	}
	return deletedReceipts, deletedNamespaces, nil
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
