package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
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

	// Classified admission refusals (P2INC-OPUS-F02/F05). Each wraps ErrHostReceiptCapacityExceeded
	// so existing errors.Is checks keep matching; callers pick the remedy from the class.
	//
	// ErrHostNamespaceSaturated: the requester's active namespace holds MaxActiveReceiptsPerNamespace
	// rows while the unresolved bounds still allow new work. The remedy is rotating to a fresh
	// namespace through the namespace authority (unresolved bounds count across all namespaces of a
	// principal, so rotation never bypasses them).
	ErrHostNamespaceSaturated = fmt.Errorf("%w: the active command namespace is saturated", ErrHostReceiptCapacityExceeded)
	// ErrHostUnresolvedCapacityExceeded: in-flight or outcome-unknown/cleanup-pending receipts reached
	// the per-principal or store-wide unresolved bound. Rotation cannot help; settle, finish cleanup,
	// or acknowledge outcome-unknown receipts.
	ErrHostUnresolvedCapacityExceeded = fmt.Errorf("%w: unresolved receipt bound reached", ErrHostReceiptCapacityExceeded)
	// ErrHostStoreCapacityExceeded: the store-wide row bound is reached and this store could not
	// reclaim enough clean history by itself (only unreclaimable rows remain, or the remaining
	// candidates are daemon-issued namespaces whose rotation the daemon authority must coordinate).
	ErrHostStoreCapacityExceeded = fmt.Errorf("%w: store-wide receipt bound reached", ErrHostReceiptCapacityExceeded)
	// ErrHostNamespaceRotatedByReclaim: store-wide reclaim retired the requester's own active
	// namespace; the command was not admitted and must be resent in the fresh namespace.
	ErrHostNamespaceRotatedByReclaim = fmt.Errorf("%w: rotated by store-wide reclaim", ErrHostNamespaceUnknown)
	// Absence is not evidence of a valid prune or of workspace lineage.
	ErrHostNamespaceAbsent = fmt.Errorf("%w: the control domain holds no record of it", ErrHostNamespaceUnknown)
	// ErrHostNamespacePruned is a verified, read/ACK-only workspace proof.
	ErrHostNamespacePruned = fmt.Errorf("%w: verified history of a pruned namespace", ErrHostNamespaceUnknown)

	// ErrHostReceiptNotAcknowledgeable: the receipt is not a settled outcome-unknown receipt (still in
	// flight, rejected, or settled with a known outcome and no reconciliation duty).
	ErrHostReceiptNotAcknowledgeable = errors.New("host command receipt has no outcome-unknown reconciliation to acknowledge")
	// ErrHostReceiptCleanupPending: the receipt carries a cleanup obligation that only Core can
	// discharge after verifying the cleanup; acknowledgement never releases it.
	ErrHostReceiptCleanupPending = errors.New("host command receipt has a pending cleanup obligation")
)

// IsHostAdmissionRefusal reports whether err is a classified admission refusal that wrote no receipt
// row. The admission transaction may still have committed bounded maintenance (pruning, victim
// rotation) that must be kept.
func IsHostAdmissionRefusal(err error) bool {
	return errors.Is(err, ErrHostReceiptCapacityExceeded) || errors.Is(err, ErrHostNamespaceRotatedByReclaim)
}

// HostNamespaceRotator retires (and, when this store is the namespace authority, replaces) one
// active namespace chosen as a store-wide reclaim victim, inside the admission transaction. It
// returns handled=false, writing nothing, when the store is not the authority for the namespace
// (daemon-issued namespaces mirrored in a workspace store): the daemon must coordinate that rotation.
type HostNamespaceRotator func(ctx context.Context, conn *sql.Conn, ns HostCommandNamespace) (handled bool, err error)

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
		layout, err := hostReceiptLayoutIn(ctx, s.db)
		if err != nil {
			return HostCommandReceipt{}, err
		}
		if layout.apply {
			rec, err = lookupApplyResolution(ctx, s.db, namespace, commandID)
			if err != nil && !errors.Is(err, ErrHostReceiptNotFound) {
				return HostCommandReceipt{}, err
			}
			found = err == nil
		}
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
	if rec.WorkspaceID != nsRow.WorkspaceID {
		return HostCommandReceipt{}, ErrHostNamespaceUnknown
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
	var semanticErr error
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
		layout, err := hostReceiptLayoutIn(ctx, conn)
		if err != nil {
			return err
		}
		if err := layout.checkApplyResolutionID(ctx, conn, rec); err != nil {
			return err
		}
		if err := layout.checkAdmission(ctx, conn, policy, rec.Namespace, rec.PrincipalID, pruneRetiredHostReceiptsIn, rotateLocalHostNamespaceIn); err != nil {
			if IsHostAdmissionRefusal(err) {
				// No row was written for this command; keep the bounded maintenance the admission
				// check performed (pruning / victim rotation) and report the classified refusal.
				semanticErr = err
				return nil
			}
			return err
		}
		at := now()
		if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_receipts(
				namespace, command_id, principal_id, workspace_id, method, intent_digest,
				phase, session_id, run_id, run_epoch, outcome, result_json, error_json, disposition, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, 'reserved', ?, ?, ?, NULL, ?, NULL, '', ?, ?)`,
			rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID, rec.Method, rec.IntentDigest,
			nullIfEmpty(rec.SessionID), nullIfEmpty(rec.RunID), rec.RunEpoch, nullIfEmpty(rec.ResultJSON), at, at); err != nil {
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
	if err == nil && semanticErr != nil {
		return nil, false, 0, semanticErr
	}
	return existing, created, newSeq, err
}

// CheckHostReceiptAdmissionIn atomically enforces the admission bounds inside an open BEGIN IMMEDIATE
// transaction before admitting a genuinely NEW receipt (P2-FINAL-02), and classifies every refusal
// (P2INC-OPUS-F02/F05). Existing command lookups/replays bypass this check so authorized
// reconciliation is never blocked. Order matters:
//
//  1. Unresolved bounds (per principal across ALL its namespaces, then store-wide) first: when they
//     are reached nothing else can help, so the refusal is ErrHostUnresolvedCapacityExceeded.
//  2. Namespace saturation: ErrHostNamespaceSaturated. The remedy (rotation) belongs to the namespace
//     authority, never to this check, so a saturated namespace is never silently replaced here.
//  3. Store-wide row bound: clean history is reclaimed in a bounded, deterministic way (see
//     reclaimStoreCapacityIn). Only when only unreclaimable rows remain (or the remaining candidates
//     need another authority) is the refusal ErrHostStoreCapacityExceeded. If reclaim retired the
//     requester's own namespace, the refusal is ErrHostNamespaceRotatedByReclaim.
//
// Unresolved rows (reserved, admitted, outcome_unknown, cleanup_pending) are never deleted.
func CheckHostReceiptAdmissionIn(
	ctx context.Context,
	conn *sql.Conn,
	policy HostReceiptRetentionPolicy,
	namespace, principalID string,
	pruneRetired func(ctx context.Context, conn *sql.Conn, maxRetiredReceipts, maxRetiredNamespaces int) (int, int, error),
	rotate HostNamespaceRotator,
) error {
	layout, err := hostReceiptLayoutIn(ctx, conn)
	if err != nil {
		return err
	}
	return layout.checkAdmission(ctx, conn, policy, namespace, principalID, pruneRetired, rotate)
}

func (layout hostReceiptLayout) checkAdmission(ctx context.Context, conn *sql.Conn, policy HostReceiptRetentionPolicy,
	namespace, principalID string, pruneRetired func(context.Context, *sql.Conn, int, int) (int, int, error), rotate HostNamespaceRotator,
) error {
	policy = NormalizeHostReceiptRetentionPolicy(policy)
	var principalUnresolved, totalUnresolved int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE r.principal_id = ?), COUNT(*)
		FROM host_command_receipts r WHERE `+layout.unresolved(), principalID).Scan(&principalUnresolved, &totalUnresolved); err != nil {
		return err
	}
	if principalUnresolved >= policy.MaxUnresolvedPerPrincipal || totalUnresolved >= policy.MaxUnresolvedTotal {
		return ErrHostUnresolvedCapacityExceeded
	}

	var nsCount int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts WHERE namespace = ?`, namespace).Scan(&nsCount); err != nil {
		return err
	}
	if nsCount >= policy.MaxActiveReceiptsPerNamespace {
		return ErrHostNamespaceSaturated
	}

	var totalRows int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts`).Scan(&totalRows); err != nil {
		return err
	}
	if totalRows < policy.MaxTotalReceipts {
		return nil
	}
	if err := reclaimStoreCapacityIn(ctx, conn, policy, pruneRetired, rotate); err != nil {
		return err
	}
	var status string
	if err := conn.QueryRowContext(ctx, `SELECT status FROM host_command_namespaces WHERE namespace = ?`, namespace).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrHostNamespaceRotatedByReclaim
		}
		return err
	}
	if status != HostNamespaceActive {
		return ErrHostNamespaceRotatedByReclaim
	}
	return nil
}

// NativeCommandID deterministically binds native recovery to the original Host
// intent and its authenticated principal, logical namespace and DB incarnation.
// The receipt's workspace identity is independently checked by the caller.
func NativeCommandID(rec HostCommandReceipt, dbIncarnation string) string {
	h := sha256.New()
	h.Write([]byte("lc.d10.nativecmd.v1\x00"))
	var length [8]byte
	for _, field := range []string{rec.PrincipalID, dbIncarnation, rec.Namespace, rec.CommandID, rec.Method, rec.IntentDigest} {
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		h.Write(length[:])
		h.Write([]byte(field))
	}
	return "hcmd_" + hex.EncodeToString(h.Sum(nil))[:48]
}

// Global Control shares the receipt algorithms but not the workspace schema.
// Determine the layout on the same connection before preparing any checkout SQL.
type hostReceiptLayout struct{ workspace, apply bool }

func hostReceiptLayoutIn(ctx context.Context, q rowQuerier) (hostReceiptLayout, error) {
	var l hostReceiptLayout
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='child_recovery_grants'),
		(SELECT user_version FROM pragma_user_version)>=52 AND EXISTS(SELECT 1 FROM pragma_table_info('host_command_receipts') WHERE name='apply_state')`).Scan(&l.workspace, &l.apply)
	l.apply = l.workspace && l.apply
	return l, err
}

const unresolvedApplyStates = `('issuing','partial','outcome_unknown')`

func (l hostReceiptLayout) unresolved() string {
	const pending = `r.phase IN ('reserved','admitted') OR r.disposition IN ('outcome_unknown','cleanup_pending')`
	if l.apply {
		return pending + ` OR r.apply_state IN ` + unresolvedApplyStates
	}
	return pending
}

func (l hostReceiptLayout) excludeApply(qual string) string {
	if !l.apply {
		return ""
	}
	return ` AND (` + qual + `apply_state IS NULL OR ` + qual + `apply_state NOT IN ` + unresolvedApplyStates + `)`
}

// Resolution is a second command fenced inside the original row, not a fresh
// admission. A generic writer must not reuse its key, even after rotation.
func (layout hostReceiptLayout) checkApplyResolutionID(ctx context.Context, conn *sql.Conn, rec HostCommandReceipt) error {
	if !layout.apply {
		return nil
	}
	_, err := lookupApplyResolution(ctx, conn, rec.Namespace, rec.CommandID)
	if errors.Is(err, ErrHostReceiptNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrHostReceiptConflict
}

// Only the checkout CAS may settle or resolve an issued apply. A reservation
// rejected before issue has no checkout state and keeps ordinary Host semantics.
func hasApplyState(ctx context.Context, conn *sql.Conn, rec HostCommandReceipt) (bool, error) {
	if rec.Method != "worktrees.verifyAndApply" {
		return false, nil
	}
	layout, err := hostReceiptLayoutIn(ctx, conn)
	if err != nil || !layout.apply {
		return false, err
	}
	var issued bool
	err = conn.QueryRowContext(ctx, `SELECT apply_state IS NOT NULL FROM host_command_receipts WHERE namespace=? AND command_id=?`, rec.Namespace, rec.CommandID).Scan(&issued)
	return issued, err
}

// cleanReceiptPredicate selects terminal receipts with no unresolved duty.
// Workspace receipts additionally protect the successful H1 for the current
// tuple until its unique native grant is consumed. Global Control stores share
// the reclaim algorithm but do not own the native recovery tables.
func (layout hostReceiptLayout) cleanReceiptPredicate(alias string) string {
	qual := alias + "."
	predicate := qual + "phase IN ('settled', 'rejected', 'tombstone') AND " + qual + "disposition NOT IN ('outcome_unknown', 'cleanup_pending')"
	if !layout.workspace {
		return predicate
	}
	if layout.apply {
		// A resolution may use an active namespace after its execution namespace
		// retires. Preserve both replay fences until both namespaces retire.
		predicate += layout.excludeApply(qual) + ` AND CASE WHEN ` + qual + `apply_state='resolved' THEN NOT EXISTS (
			SELECT 1 FROM host_command_namespaces a WHERE a.status='active' AND a.namespace<>` + qual + `namespace
			 AND a.namespace=json_extract(` + qual + `result_json,'$.resolution.namespace')) ELSE 1 END`
	}
	// Protect a live, unconsumed H1 even after an explicit acknowledgement
	// moved it to a tombstone. Rejected attempts and ordinary tombstones do
	// not own the grant. Old successful rows without the private binding
	// use the tuple; new binding envelopes must identify the native grant.
	return predicate + ` AND NOT (` + qual + `method='recovery.child.authorize'
		AND ` + qual + `result_json IS NOT NULL AND ` + qual + `error_json IS NULL
		AND ((` + qual + `phase='settled' AND ` + qual + `outcome='succeeded')
		  OR (` + qual + `phase='tombstone' AND ` + qual + `outcome IN ('acknowledged_outcome_unknown', 'acknowledged_succeeded')))
		AND EXISTS (
			SELECT 1 FROM child_recovery_grants g JOIN sessions s ON s.id=g.child_id
			WHERE g.child_id=` + qual + `session_id AND g.previous_run=` + qual + `run_id
			  AND g.previous_epoch=` + qual + `run_epoch AND s.current_run_id=g.previous_run AND s.run_epoch=g.previous_epoch
			  AND s.status <> 'closed'
			  AND CASE WHEN json_valid(` + qual + `result_json)
			    THEN COALESCE(json_extract(` + qual + `result_json, '$.Native'), g.command_id) = g.command_id
			    ELSE 1 END
			  AND NOT EXISTS (SELECT 1 FROM child_recovery_commands c WHERE c.command_id=g.command_id)
		))`
}

// reclaimStoreCapacityIn frees exactly enough rows for one admission when the store-wide bound is
// reached. It never deletes an unresolved row or a row of an active namespace:
//
//  1. Prune retired history to the retention policy.
//  2. If still full, delete only the oldest clean rows of RETIRED namespaces that are needed (retired
//     history beyond what the hard bound allows; lookups of a pruned command fail closed with
//     RECONCILIATION_REQUIRED, never NOT_FOUND, so it is never re-executed).
//  3. If retired history cannot cover the need, rotate ONE active namespace with reclaimable clean
//     rows - the one with the most clean rows, then the oldest, then by name - so the heaviest
//     history is reclaimed first and a principal is not penalized again until it is the heaviest
//     again. Its rows become retired history and step 2 runs again.
//
// The loop is bounded by the number of active namespaces; candidates the rotator cannot handle
// (another authority) are skipped. Returns ErrHostStoreCapacityExceeded when nothing reclaimable is
// left.
func reclaimStoreCapacityIn(
	ctx context.Context,
	conn *sql.Conn,
	policy HostReceiptRetentionPolicy,
	pruneRetired func(ctx context.Context, conn *sql.Conn, maxRetiredReceipts, maxRetiredNamespaces int) (int, int, error),
	rotate HostNamespaceRotator,
) error {
	if pruneRetired != nil {
		if _, _, err := pruneRetired(ctx, conn, policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces); err != nil {
			return err
		}
	}
	layout, err := hostReceiptLayoutIn(ctx, conn)
	if err != nil {
		return err
	}
	predicate := layout.cleanReceiptPredicate("r")
	skipped := map[string]bool{}
	for {
		var total int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_command_receipts`).Scan(&total); err != nil {
			return err
		}
		if total < policy.MaxTotalReceipts {
			return nil
		}
		need := total - policy.MaxTotalReceipts + 1
		res, err := conn.ExecContext(ctx, `DELETE FROM host_command_receipts WHERE rowid IN (
			SELECT r.rowid FROM host_command_receipts r
			JOIN host_command_namespaces n ON n.namespace = r.namespace
			WHERE n.status = 'retired' AND `+predicate+`
			ORDER BY `+HostReceiptTimestampOrderSQL("r.updated_at")+` ASC, r.rowid ASC
			LIMIT ?)`, need)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); int(n) >= need {
			return nil
		}
		victims, err := hostReclaimCandidatesIn(ctx, conn)
		if err != nil {
			return err
		}
		rotated := false
		for _, v := range victims {
			if skipped[v.Namespace] || rotate == nil {
				continue
			}
			handled, err := rotate(ctx, conn, v)
			if err != nil {
				return err
			}
			if !handled {
				skipped[v.Namespace] = true
				continue
			}
			rotated = true
			break
		}
		if !rotated {
			return ErrHostStoreCapacityExceeded
		}
	}
}

// hostReclaimCandidatesIn lists active namespaces holding clean (reclaimable) rows, heaviest first,
// then oldest, then by name (deterministic victim order).
func hostReclaimCandidatesIn(ctx context.Context, conn interface {
	rowsQuerier
	rowQuerier
}) ([]HostCommandNamespace, error) {
	layout, err := hostReceiptLayoutIn(ctx, conn)
	if err != nil {
		return nil, err
	}
	eligible := `SELECT r.namespace FROM host_command_receipts r WHERE ` + layout.cleanReceiptPredicate("r")
	if layout.apply {
		// A namespace whose only command is an inline resolution is also a
		// rotation candidate. Otherwise a full store can never free that row.
		eligible += ` UNION ALL SELECT json_extract(result_json,'$.resolution.namespace') FROM host_command_receipts
			WHERE apply_state='resolved' AND namespace<>json_extract(result_json,'$.resolution.namespace')`
	}
	rows, err := conn.QueryContext(ctx, `SELECT n.namespace, n.principal_id, n.workspace_id, n.status, n.created_at, COALESCE(n.retired_at, ''), COUNT(*) AS clean
		FROM host_command_namespaces n
		JOIN (`+eligible+`) r ON r.namespace = n.namespace
		WHERE n.status = 'active'
		GROUP BY n.namespace
		ORDER BY clean DESC, `+HostReceiptTimestampOrderSQL("n.created_at")+` ASC, n.namespace ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HostCommandNamespace
	for rows.Next() {
		var ns HostCommandNamespace
		var clean int
		if err := rows.Scan(&ns.Namespace, &ns.PrincipalID, &ns.WorkspaceID, &ns.Status, &ns.CreatedAt, &ns.RetiredAt, &clean); err != nil {
			return nil, err
		}
		out = append(out, ns)
	}
	return out, rows.Err()
}

type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// HostReclaimCandidates lists active namespaces of this store holding reclaimable clean rows in
// victim order. The daemon uses it to coordinate rotation of daemon-issued namespaces that a
// workspace store cannot rotate itself (P2INC-OPUS-F05).
func (s *Store) HostReclaimCandidates(ctx context.Context) ([]HostCommandNamespace, error) {
	return hostReclaimCandidatesIn(ctx, s.db)
}

// rotateLocalHostNamespaceIn is the workspace store's reclaim rotator: workspace-local namespaces
// are rotated in place (retire + fresh active for the same principal and workspace); daemon-issued
// gns_ mirrors are left to the daemon authority (handled=false, nothing written).
func rotateLocalHostNamespaceIn(ctx context.Context, conn *sql.Conn, ns HostCommandNamespace) (bool, error) {
	if strings.HasPrefix(ns.Namespace, "gns_") {
		return false, nil
	}
	at := now()
	res, err := conn.ExecContext(ctx, `UPDATE host_command_namespaces SET status = 'retired', retired_at = ?
		WHERE namespace = ? AND status = 'active'`, at, ns.Namespace)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	fresh, err := newHostNamespaceID()
	if err != nil {
		return false, err
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO host_command_namespaces(namespace, principal_id, workspace_id, status, created_at)
		VALUES(?, ?, ?, 'active', ?)`, fresh, ns.PrincipalID, ns.WorkspaceID, at); err != nil {
		return false, err
	}
	return true, nil
}

// HostReceiptAcknowledgement reports the result of acknowledging an outcome-unknown receipt.
type HostReceiptAcknowledgement struct {
	// Acknowledged is true when this call recorded the acknowledgement.
	Acknowledged bool
	// AlreadyAcknowledged is true when an earlier call had recorded it (idempotent replay).
	AlreadyAcknowledged bool
	// Receipt is the receipt after the call.
	Receipt HostCommandReceipt
}

// Durable outcome values of an acknowledged outcome-unknown receipt (SOL-P2-CONS-03 /
// NEON-P2-CONSOL-02). Only AcknowledgeHostReceiptOutcomeUnknownIn writes them: no settlement,
// recovery or compaction path produces them, so an ordinary tombstone (a clean session.delete, a
// compacted clean receipt) can never look acknowledged. Each keeps the original outcome: unknown, or
// succeeded when the effect was known to have committed but its reply was lost.
const (
	hostOutcomeAcknowledgedUnknown   = "acknowledged_outcome_unknown"
	hostOutcomeAcknowledgedSucceeded = "acknowledged_succeeded"
)

// AcknowledgedOutcome reports whether rec is an acknowledged outcome-unknown receipt and, if so, its
// original outcome ('outcome_unknown' or 'succeeded'). The durable shape is a payload-preserving
// tombstone without disposition (no reconciliation duty left) whose outcome is one of the
// acknowledgement-only values above.
func AcknowledgedOutcome(rec HostCommandReceipt) (original string, ok bool) {
	if rec.Phase != HostReceiptTombstone || rec.Disposition != HostDispositionNone {
		return "", false
	}
	switch rec.Outcome {
	case hostOutcomeAcknowledgedUnknown:
		return "outcome_unknown", true
	case hostOutcomeAcknowledgedSucceeded:
		return "succeeded", true
	default:
		return "", false
	}
}

// IsAcknowledgedOutcomeUnknown reports the durable shape of an acknowledged outcome-unknown receipt.
func IsAcknowledgedOutcomeUnknown(rec HostCommandReceipt) bool {
	_, ok := AcknowledgedOutcome(rec)
	return ok
}

// AcknowledgeHostReceiptOutcomeUnknownIn records, inside an open BEGIN IMMEDIATE transaction, that the
// owning principal has reconciled a settled outcome_unknown receipt in an active OR retired namespace
// (P2INC-OPUS-F03, extending the P2-FINAL-02 retired-only primitive). Semantics:
//
//   - Authorization binds principal, workspace (when given), namespace, command id and the actual
//     receipt row; another principal gets ErrHostReceiptForbidden, another workspace
//     ErrHostNamespaceUnknown.
//   - Only phase='settled' with disposition='outcome_unknown' is acknowledgeable. In-flight rows
//     (reserved/admitted), rejected rows and clean settled rows return ErrHostReceiptNotAcknowledgeable;
//     cleanup_pending returns ErrHostReceiptCleanupPending and is never released here.
//   - Acknowledging confirms the unknown result, NOT the original execution: the stored outcome keeps
//     the original truth ('succeeded' stays succeeded, anything else stays unknown; never 'failed' or a
//     fabricated success) in an acknowledgement-only value, so a clean tombstone is never mistaken
//     for an acknowledgement. The row keeps its identity, method, intent digest, session/run binding and
//     sanitized payload, so replay of the command id still returns the fenced receipt and is never
//     executed again.
//   - The row becomes a tombstone without disposition: it no longer counts against the unresolved
//     bounds, and like any clean row it is reclaimable once its namespace is retired. No extra row or
//     audit table is written; updated_at and the tombstone shape are the durable audit record.
//   - Idempotent: a repeated call returns AlreadyAcknowledged. Every other tombstone (clean deletion,
//     compacted history) returns ErrHostReceiptNotAcknowledgeable.
func AcknowledgeHostReceiptOutcomeUnknownIn(ctx context.Context, conn *sql.Conn, namespace, commandID, principalID, workspaceID, at string) (HostReceiptAcknowledgement, error) {
	var out HostReceiptAcknowledgement
	if err := checkHostID("namespace", namespace); err != nil {
		return out, err
	}
	if err := checkHostID("commandId", commandID); err != nil {
		return out, err
	}
	if err := checkHostID("principalId", principalID); err != nil {
		return out, err
	}
	nsRow, foundNS, err := getHostNamespace(ctx, conn, namespace)
	if err != nil {
		return out, err
	}
	if !foundNS {
		return out, ErrHostNamespaceUnknown
	}
	if nsRow.PrincipalID != principalID {
		return out, ErrHostReceiptForbidden
	}
	if workspaceID != "" && nsRow.WorkspaceID != workspaceID {
		return out, ErrHostNamespaceUnknown
	}
	rec, found, err := getHostReceiptRow(ctx, conn, namespace, commandID)
	if err != nil {
		return out, err
	}
	if !found {
		if nsRow.Status == HostNamespaceRetired {
			return out, ErrHostNamespaceUnknown
		}
		return out, ErrHostReceiptNotFound
	}
	if rec.PrincipalID != principalID {
		return out, ErrHostReceiptForbidden
	}
	if workspaceID != "" && rec.WorkspaceID != workspaceID {
		return out, ErrHostNamespaceUnknown
	}
	if issued, err := hasApplyState(ctx, conn, rec); err != nil {
		return out, err
	} else if issued {
		return out, ErrHostReceiptNotAcknowledgeable
	}
	if _, ok := AcknowledgedOutcome(rec); ok {
		out.AlreadyAcknowledged = true
		out.Receipt = rec
		return out, nil
	}
	if rec.Disposition == HostDispositionCleanupPending {
		return out, ErrHostReceiptCleanupPending
	}
	if rec.Phase != HostReceiptSettled || rec.Disposition != HostDispositionOutcomeUnknown {
		return out, ErrHostReceiptNotAcknowledgeable
	}
	acknowledged := hostOutcomeAcknowledgedUnknown
	if rec.Outcome == "succeeded" {
		acknowledged = hostOutcomeAcknowledgedSucceeded
	}
	if _, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
		SET phase = 'tombstone', outcome = ?, disposition = '', updated_at = ?
		WHERE namespace = ? AND command_id = ? AND phase = 'settled' AND disposition = 'outcome_unknown'`,
		acknowledged, at, namespace, commandID); err != nil {
		return out, err
	}
	rec, _, err = getHostReceiptRow(ctx, conn, namespace, commandID)
	if err != nil {
		return out, err
	}
	out.Acknowledged = true
	out.Receipt = rec
	return out, nil
}

// AcknowledgeHostReceiptOutcomeUnknown is AcknowledgeHostReceiptOutcomeUnknownIn in its own
// BEGIN IMMEDIATE transaction. It never reserves a receipt or consults admission bounds, so it stays
// reachable when every new-command budget is exhausted.
func (s *Store) AcknowledgeHostReceiptOutcomeUnknown(ctx context.Context, namespace, commandID, principalID, workspaceID string) (HostReceiptAcknowledgement, error) {
	var out HostReceiptAcknowledgement
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		var aerr error
		out, aerr = AcknowledgeHostReceiptOutcomeUnknownIn(ctx, conn, namespace, commandID, principalID, workspaceID, now())
		return aerr
	})
	return out, err
}

// AcknowledgeRetiredOutcomeUnknownIn is the P2-FINAL-02 retired-namespace-only form, kept for its
// existing callers: it refuses active namespaces with ErrHostReceiptConflict and otherwise delegates
// to AcknowledgeHostReceiptOutcomeUnknownIn.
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
	if principalID == "" {
		principalID = nsRow.PrincipalID
	}
	res, err := AcknowledgeHostReceiptOutcomeUnknownIn(ctx, conn, namespace, commandID, principalID, "", at)
	if errors.Is(err, ErrHostReceiptNotAcknowledgeable) || errors.Is(err, ErrHostReceiptCleanupPending) {
		return false, ErrHostReceiptConflict
	}
	if err != nil {
		return false, err
	}
	return res.Acknowledged, nil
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
		layout, err := hostReceiptLayoutIn(ctx, conn)
		if err != nil {
			return err
		}
		if err := layout.checkApplyResolutionID(ctx, conn, rec); err != nil {
			return err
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
	if issued, err := hasApplyState(ctx, conn, cur); err != nil {
		return err
	} else if issued {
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
		if issued, err := hasApplyState(ctx, conn, cur); err != nil {
			return err
		} else if issued {
			return ErrHostReceiptConflict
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
		layout, err := hostReceiptLayoutIn(ctx, conn)
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'settled', outcome = ?, error_json = COALESCE(?, error_json), updated_at = ?
			WHERE session_id = ? AND run_id = ? AND run_epoch = ? AND phase = 'admitted'`+layout.excludeApply(""),
			nullIfEmpty(outcome), nullIfEmpty(errJSON), now(), sessionID, runID, epoch)
		return err
	})
}

// ReconcileOrphanedHostReceipts runs after Engine checkout recovery. Never
// infer a Git outcome from a Run (including a missing Run) or a privacy fence.
//   - Any 'admitted' run receipt whose session row is already in a terminal status (or superseded
//     epoch / deleted) transitions durably to 'settled' with the exact stored terminal outcome (or
//     'outcome_unknown' if the original terminal decision cannot be proven).
//   - Any 'reserved' receipt surviving a process crash (between pre-effect reservation and atomic
//     commit/fence) transitions durably to 'settled' with disposition='outcome_unknown', preserving
//     its replay fence so replaying the command NEVER re-executes destructive side effects.
func (s *Store) ReconcileOrphanedHostReceipts(ctx context.Context) (int, error) {
	reconciled := 0
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		layout, err := hostReceiptLayoutIn(ctx, conn)
		if err != nil {
			return err
		}
		ordinary := layout.excludeApply("")
		at := now()
		// 1. Any surviving 'reserved' receipt lost its process before atomic commit/fence:
		// mark settled + outcome_unknown (never deleted, never replayed).
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET phase = 'settled', disposition = 'outcome_unknown', updated_at = ?
			WHERE phase = 'reserved'`+ordinary, at)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			reconciled += int(n)
		}

		// 2. Reconcile 'admitted' run receipts against durable session rows.
		rows, err := conn.QueryContext(ctx, `SELECT namespace, command_id, COALESCE(session_id, ''), COALESCE(run_id, ''), run_epoch, disposition
			FROM host_command_receipts
			WHERE phase = 'admitted' AND run_id IS NOT NULL`+ordinary)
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
			  )`+ordinary, at)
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
// 'admitted', 'outcome_unknown', 'cleanup_pending', or live unconsumed H1 receipts.
func (s *Store) CompactRetiredHostReceipts(ctx context.Context, keepRows int) (int, error) {
	if keepRows < 0 {
		keepRows = 0
	}
	compacted := 0
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		layout, err := hostReceiptLayoutIn(ctx, conn)
		if err != nil {
			return err
		}
		predicate := layout.cleanReceiptPredicate("r")
		at := now()
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts AS r
			SET phase = 'tombstone', result_json = NULL, error_json = NULL, updated_at = ?
			WHERE r.phase IN ('settled', 'rejected') AND `+predicate+`
			  AND r.namespace IN (SELECT namespace FROM host_command_namespaces WHERE status = 'retired')
			  AND (r.namespace, r.command_id) NOT IN (
				SELECT namespace, command_id FROM host_command_receipts
				WHERE phase IN ('settled', 'rejected')
				ORDER BY `+HostReceiptTimestampOrderSQL("updated_at")+` DESC, rowid DESC LIMIT ?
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
	layout, err := hostReceiptLayoutIn(ctx, s.db)
	if err != nil {
		return HostReceiptStats{}, err
	}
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
		COALESCE(SUM(CASE WHEN `+layout.unresolved()+` THEN 1 ELSE 0 END), 0),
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
	layout, err := hostReceiptLayoutIn(ctx, conn)
	if err != nil {
		return 0, 0, err
	}
	predicate := layout.cleanReceiptPredicate("r")
	resRec, err := conn.ExecContext(ctx, `WITH reclaimable AS (
			SELECT r.rowid, ROW_NUMBER() OVER (ORDER BY `+HostReceiptTimestampOrderSQL("r.updated_at")+` DESC, r.rowid DESC) AS keep
			FROM host_command_receipts r
			JOIN host_command_namespaces n ON n.namespace=r.namespace
			WHERE n.status='retired' AND `+predicate+`
		)
		DELETE FROM host_command_receipts WHERE rowid IN (SELECT rowid FROM reclaimable WHERE keep > ?)`, maxRetiredReceipts)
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
			ORDER BY `+HostReceiptTimestampOrderSQL("COALESCE(retired_at, created_at)")+` DESC, namespace DESC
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

// HostTerminalStartProofs returns the sealed private proofs of settled successful terminal.start
// receipts of one principal in one workspace+session scope whose reply targets exactly
// terminalID. At most two rows are read: zero means no proof exists, one is the unique proof a
// lost-terminal decision requires, two or more can never authorize uniqueness. This is the ONLY
// read terminal.list performs — a query-side lookup, never a write.
func (s *Store) HostTerminalStartProofs(ctx context.Context, principalID, workspaceID, sessionID, terminalID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT result_json FROM host_command_receipts WHERE principal_id=? AND workspace_id=? AND coalesce(session_id,'')=? AND method='terminal.start' AND phase='settled' AND outcome='succeeded' AND disposition='' AND CASE WHEN json_valid(result_json) THEN json_extract(result_json,'$.reply.target.terminalId') END=? LIMIT 2`, principalID, workspaceID, sessionID, terminalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
