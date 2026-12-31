package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/protocol"
)

// The Hub control plane's durable host state (migration 0013): the free-text steer inbox, the pause a
// run is held at (projected after a restart), Task Lease claims on work units of a Hub task DAG, and
// the host command idempotency records. All of it is metadata and host-authored text: no model
// reasoning and no transcript copy is stored here.

// MaxSteerBytes bounds one steer message; the injected aside shares the request window's budget.
const MaxSteerBytes = 4096

// MaxHubCommandResultBytes bounds what one command result may persist.
const MaxHubCommandResultBytes = 16384

var (
	// ErrSteerExists reports a steer command id reused for the same session with a different body.
	ErrSteerExists = errors.New("steer command id already names a different message")
	// ErrLeaseHeld reports a work unit whose Task Lease a live holder owns.
	ErrLeaseHeld = errors.New("work unit is claimed by a live Task Lease")
	// ErrLeaseNotHeld reports a renew or release whose holder and lease no longer match.
	ErrLeaseNotHeld = errors.New("Task Lease is not held by this holder")
)

// SteerMessage is one queued free-text instruction. AppliedAt is zero until a run injected it; Seq is
// the position that fixes application order, AppliedSeq the transcript row it became (-1 before).
type SteerMessage struct {
	Seq        int64      `json:"seq"`
	SessionID  string     `json:"sessionId"`
	RunID      string     `json:"runId,omitempty"`
	CommandID  string     `json:"commandId"`
	Body       string     `json:"body,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	AppliedAt  *time.Time `json:"appliedAt,omitempty"`
	AppliedSeq int64      `json:"appliedSeq"`
	// ObservedSeq is the first accepted answer that covered AppliedSeq. Never change the Host wire shape.
	ObservedSeq *int64 `json:"-"`
}

// QueueSteerMessage appends one steer message. A command id already used by the session returns the
// stored message (idempotent) and ErrSteerExists when the body differs, so a host retry never queues the
// instruction twice.
func (s *Store) QueueSteerMessage(ctx context.Context, sessionID, runID, commandID, body string) (SteerMessage, error) {
	m := SteerMessage{SessionID: sessionID, RunID: runID, CommandID: commandID, Body: strings.TrimSpace(body), AppliedSeq: -1}
	if len(m.CommandID) == 0 || len(m.CommandID) > 128 || m.SessionID == "" || len(m.RunID) > 128 || len(m.Body) > MaxSteerBytes || !utf8.ValidString(m.Body) || strings.ContainsRune(m.Body, 0) {
		return m, ErrInvalid
	}
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := sessionExists(ctx, conn, sessionID); err != nil {
			return err
		}
		// Managed sessions accept instructions only through an exact Home lease.
		if err := checkDispatchOwner(ctx, conn, sessionID, nil); err != nil {
			return err
		}
		var applied string
		var appliedSeq int64
		var created string
		requested := m.Body
		err := conn.QueryRowContext(ctx, `SELECT seq, run_id, body, created_at, applied_at, applied_seq, observed_seq FROM steer_messages WHERE session_id=? AND command_id=?`, sessionID, commandID).
			Scan(&m.Seq, &m.RunID, &m.Body, &created, &applied, &appliedSeq, &m.ObservedSeq)
		if err == nil {
			if len([]byte(m.Body)) > MaxSteerBytes {
				return ErrInvalid
			}
			m.CreatedAt = parseTime(created)
			m.AppliedSeq = appliedSeq
			if applied != "" {
				at := parseTime(applied)
				m.AppliedAt = &at
			}
			if requested != m.Body {
				return ErrSteerExists
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		m.CreatedAt = time.Now().UTC()
		m.AppliedAt = nil
		m.AppliedSeq = -1
		result, err := conn.ExecContext(ctx, `INSERT INTO steer_messages(session_id, run_id, command_id, body, created_at) VALUES(?,?,?,?,?)`,
			sessionID, m.RunID, m.CommandID, m.Body, m.CreatedAt.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		m.Seq, err = result.LastInsertId()
		return err
	})
	return m, err
}

// PendingSteerMessages returns the session's unapplied steer messages in sequence order, newest last.
// limit bounds the batch (0 means 8).
func (s *Store) PendingSteerMessages(ctx context.Context, sessionID string, limit int) ([]SteerMessage, error) {
	if limit <= 0 {
		limit = 8
	}
	limit = min(limit, 64)
	rows, err := s.db.QueryContext(ctx, `SELECT seq, run_id, command_id, body, created_at FROM steer_messages
WHERE session_id = ? AND applied_at = '' ORDER BY seq LIMIT ?`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SteerMessage{}
	for rows.Next() {
		m := SteerMessage{SessionID: sessionID, AppliedSeq: -1}
		var created string
		if err := rows.Scan(&m.Seq, &m.RunID, &m.CommandID, &m.Body, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = parseTime(created)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SteerMessages returns the session's steer messages in sequence order, applied ones included: the host
// reads what it queued and which transcript row each became.
func (s *Store) SteerMessages(ctx context.Context, sessionID string, limit int) ([]SteerMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	rows, err := s.db.QueryContext(ctx, `SELECT seq, run_id, command_id, body, created_at, applied_at, applied_seq, observed_seq
FROM steer_messages WHERE session_id = ? ORDER BY seq LIMIT ?`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SteerMessage{}
	for rows.Next() {
		m := SteerMessage{SessionID: sessionID}
		var created, applied string
		if err := rows.Scan(&m.Seq, &m.RunID, &m.CommandID, &m.Body, &created, &applied, &m.AppliedSeq, &m.ObservedSeq); err != nil {
			return nil, err
		}
		m.CreatedAt = parseTime(created)
		if applied != "" {
			at := parseTime(applied)
			m.AppliedAt = &at
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// TranscriptMessage is the host-authored row shared by the live and recovered window.
func (m SteerMessage) TranscriptMessage() protocol.Message {
	return protocol.Message{Role: "user", Origin: protocol.OriginSteer, Content: protocol.SteerHeader + "\n" + m.Body}
}

// PersistSteer binds a command to exactly one physical message, even if the
// writer loses the commit acknowledgement. Only the current owner may inject it.
func (s *Store) PersistSteer(ctx context.Context, owner RunOwner, m SteerMessage) (int64, error) {
	if owner.SessionID != m.SessionID || m.Seq <= 0 {
		return 0, ErrInvalid
	}
	raw, err := json.Marshal(m.TranscriptMessage())
	if err != nil {
		return 0, err
	}
	var seq int64
	err = s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireNoticeOwner(ctx, conn, owner); err != nil {
			return err
		}
		if err := checkDispatchOwner(ctx, conn, m.SessionID, &owner); err != nil {
			return err
		}
		if _, fenced, err := consumerFence(ctx, conn, m.SessionID); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		err := conn.QueryRowContext(ctx, `SELECT applied_seq FROM steer_messages
			WHERE session_id=? AND seq=? AND command_id=? AND body=?`, m.SessionID, m.Seq, m.CommandID, m.Body).Scan(&seq)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || seq >= 0 {
			return err
		}
		seq, err = appendMessageRow(ctx, conn, m.SessionID, "user", raw, "")
		if err != nil {
			return err
		}
		res, err := conn.ExecContext(ctx, `UPDATE steer_messages SET applied_at=?, applied_seq=?
			WHERE session_id=? AND seq=? AND applied_seq=-1`, now(), seq, m.SessionID, m.Seq)
		if err != nil {
			return err
		}
		return requireOne(res, m.CommandID)
	})
	return seq, err
}

// FirstUnobservedSteer survives a new run, an unanswered request or a failed capacity retry.
// -1 means that no persisted command still needs exposure.
func (s *Store) FirstUnobservedSteer(ctx context.Context, id string) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MIN(applied_seq), -1) FROM steer_messages
		WHERE session_id=? AND applied_seq>=0 AND observed_seq IS NULL`, id).Scan(&seq)
	return seq, err
}

// ReadSteerFloor returns the first unread steer in the physical window, or -1.
// Before the observation ledger, a reset or compaction could retire unanswered
// instructions. Stream only those instructions, never the surrounding history.
func (s *Store) ReadSteerFloor(ctx context.Context, id string, start int64, retired func(int64, protocol.Message) error) (int64, error) {
	if start == 0 {
		return s.FirstUnobservedSteer(ctx, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT applied_seq, CASE WHEN applied_seq < ? THEN body ELSE '' END
		FROM steer_messages WHERE session_id=? AND applied_seq>=0 AND observed_seq IS NULL ORDER BY applied_seq`, start, id)
	if err != nil {
		return -1, err
	}
	defer rows.Close()
	for rows.Next() {
		var m SteerMessage
		if err := rows.Scan(&m.AppliedSeq, &m.Body); err != nil {
			return -1, err
		}
		if m.AppliedSeq >= start {
			return m.AppliedSeq, nil
		}
		if err := retired(m.AppliedSeq, m.TranscriptMessage()); err != nil {
			return -1, err
		}
	}
	return -1, rows.Err()
}

// RunPause is the pause a session's run is held at.
type RunPause struct {
	SessionID string    `json:"sessionId"`
	RunID     string    `json:"runId"`
	Reason    string    `json:"reason,omitempty"`
	Boundary  string    `json:"boundary,omitempty"`
	Step      int64     `json:"step,omitempty"`
	PausedAt  time.Time `json:"pausedAt"`
}

// RecordRunPause stores the pause the run reached. A pause of a different run replaces the old row: the
// row always names the current run's pause.
func (s *Store) RecordRunPause(ctx context.Context, p RunPause) error {
	if p.SessionID == "" || p.RunID == "" || len(p.RunID) > 128 || len(p.Reason) > 128 || len(p.Boundary) > 64 {
		return ErrInvalid
	}
	if p.PausedAt.IsZero() {
		p.PausedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO run_pauses(session_id, run_id, reason, boundary, step, paused_at) VALUES(?,?,?,?,?,?)
ON CONFLICT(session_id) DO UPDATE SET run_id=excluded.run_id, reason=excluded.reason, boundary=excluded.boundary, step=excluded.step, paused_at=excluded.paused_at`,
		p.SessionID, p.RunID, p.Reason, p.Boundary, p.Step, p.PausedAt.Format(time.RFC3339Nano))
	return err
}

// ClearRunPause removes the session's pause record when its run resumed or ended.
func (s *Store) ClearRunPause(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM run_pauses WHERE session_id=?`, sessionID)
	return err
}

// RunPauses returns the pause records of the sessions named; a session without one is absent.
func (s *Store) RunPauses(ctx context.Context, sessionIDs []string) (map[string]RunPause, error) {
	out := map[string]RunPause{}
	for _, id := range sessionIDs {
		if id == "" {
			continue
		}
		var (
			p        RunPause
			pausedAt string
		)
		err := s.db.QueryRowContext(ctx, `SELECT run_id, reason, boundary, step, paused_at FROM run_pauses WHERE session_id=?`, id).
			Scan(&p.RunID, &p.Reason, &p.Boundary, &p.Step, &pausedAt)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		p.SessionID, p.PausedAt = id, parseTime(pausedAt)
		out[id] = p
	}
	return out, nil
}

// TaskLease is one work unit's claim: the single holder allowed to work it until ExpiresAt.
type TaskLease struct {
	RootID    string    `json:"rootId"`
	UnitID    string    `json:"unitId"`
	Holder    string    `json:"holder"`
	LeaseID   string    `json:"leaseId"`
	ExpiresAt time.Time `json:"expiresAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Expired is computed when read; an expired row still exists until it is recovered.
	Expired bool `json:"expired,omitempty"`
}

// ClaimTaskLease takes the unit's lease for holder, setting its expiry. One statement makes it atomic:
// a live claim by another holder matches no row and changes nothing. Claiming a unit whose lease expired
// — or whose holder is the caller — wins; the caller's previous lease id is replaced.
func (s *Store) ClaimTaskLease(ctx context.Context, lease TaskLease, ttl time.Duration) (TaskLease, error) {
	if lease.RootID == "" || lease.UnitID == "" || lease.Holder == "" || lease.LeaseID == "" ||
		len(lease.UnitID) > 128 || len(lease.Holder) > 128 || len(lease.LeaseID) > 128 || ttl <= 0 {
		return lease, ErrInvalid
	}
	at := time.Now().UTC()
	lease.ExpiresAt, lease.UpdatedAt = at.Add(ttl), at
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := sessionExists(ctx, conn, lease.RootID); err != nil {
			return err
		}
		result, err := conn.ExecContext(ctx, `INSERT INTO work_unit_leases(root_id, unit_id, holder, lease_id, expires_at, updated_at)
VALUES(?,?,?,?,?,?)
ON CONFLICT(root_id, unit_id) DO UPDATE SET holder=excluded.holder, lease_id=excluded.lease_id, expires_at=excluded.expires_at, updated_at=excluded.updated_at
WHERE work_unit_leases.expires_at <= ? OR work_unit_leases.holder = excluded.holder`,
			lease.RootID, lease.UnitID, lease.Holder, lease.LeaseID, lease.ExpiresAt.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrLeaseHeld
		}
		return nil
	})
	if err != nil {
		return TaskLease{}, err
	}
	lease.Expired = false
	return lease, nil
}

// RenewTaskLease extends one lease the holder still owns. An expired lease cannot be renewed: the unit
// may already belong to another worker, so the holder must claim it again.
func (s *Store) RenewTaskLease(ctx context.Context, root, unit, holder, leaseID string, ttl time.Duration) (TaskLease, error) {
	if root == "" || unit == "" || holder == "" || leaseID == "" || ttl <= 0 {
		return TaskLease{}, ErrInvalid
	}
	at := time.Now().UTC()
	expires := at.Add(ttl)
	result, err := s.db.ExecContext(ctx, `UPDATE work_unit_leases SET expires_at=?, updated_at=?
WHERE root_id=? AND unit_id=? AND holder=? AND lease_id=? AND expires_at > ?`,
		expires.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano), root, unit, holder, leaseID, at.Format(time.RFC3339Nano))
	if err != nil {
		return TaskLease{}, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return TaskLease{}, err
	}
	if changed == 0 {
		return TaskLease{}, ErrLeaseNotHeld
	}
	return TaskLease{RootID: root, UnitID: unit, Holder: holder, LeaseID: leaseID, ExpiresAt: expires, UpdatedAt: at}, nil
}

// RenewHeldTaskLeases extends every live lease holder owns, whatever its root, and returns them. It is
// the step-boundary renewal of a worker's own claims; nothing is written for a holder that owns none.
// Unlike writeTx (which commits with context.WithoutCancel), renewal observes ctx cancellation strictly
// up to the SQLite COMMIT boundary so a cancelled run never durably mutates a held lease tuple after
// cancellation.
func (s *Store) RenewHeldTaskLeases(ctx context.Context, holder string, ttl time.Duration) ([]TaskLease, error) {
	if holder == "" || ttl <= 0 {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		}
	}()
	at := time.Now().UTC()
	expires := at.Add(ttl)
	var out []TaskLease
	rows, err := conn.QueryContext(ctx, `SELECT root_id, unit_id, lease_id, expires_at FROM work_unit_leases WHERE holder=? AND expires_at > ?`, holder, at.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		l := TaskLease{Holder: holder, UpdatedAt: at, ExpiresAt: expires}
		var prior string
		if err := rows.Scan(&l.RootID, &l.UnitID, &l.LeaseID, &prior); err != nil {
			rows.Close()
			return nil, err
		}
		_ = prior
		out = append(out, l)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	if _, err := conn.ExecContext(ctx, `UPDATE work_unit_leases SET expires_at=?, updated_at=? WHERE holder=? AND expires_at > ?`,
		expires.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano), holder, at.Format(time.RFC3339Nano)); err != nil {
		return nil, err
	}
	// Linearization boundary: never commit a cancelled renewal via context.WithoutCancel(ctx).
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return nil, err
	}
	committed = true
	s.writeSeq.Add(1)
	return out, nil
}

// ReleaseTaskLease drops one lease the holder owns, returning its unit to ready at once.
func (s *Store) ReleaseTaskLease(ctx context.Context, root, unit, holder, leaseID string) error {
	if root == "" || unit == "" || holder == "" {
		return ErrInvalid
	}
	query := `DELETE FROM work_unit_leases WHERE root_id=? AND unit_id=? AND holder=?`
	args := []any{root, unit, holder}
	if leaseID != "" {
		query += ` AND lease_id=?`
		args = append(args, leaseID)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return ErrLeaseNotHeld
	}
	return nil
}

// ReleaseTaskLeasesOf drops every lease the holder owns, whatever the root: a run that ends (finished or
// cancelled) leaves no claim a scheduler has to expire. It returns the released leases.
func (s *Store) ReleaseTaskLeasesOf(ctx context.Context, holder string) ([]TaskLease, error) {
	var out []TaskLease
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, `SELECT root_id, unit_id, lease_id, expires_at, updated_at FROM work_unit_leases WHERE holder=?`, holder)
		if err != nil {
			return err
		}
		for rows.Next() {
			var l TaskLease
			var expires, updated string
			if err := rows.Scan(&l.RootID, &l.UnitID, &l.LeaseID, &expires, &updated); err != nil {
				rows.Close()
				return err
			}
			l.Holder, l.ExpiresAt, l.UpdatedAt = holder, parseTime(expires), parseTime(updated)
			out = append(out, l)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `DELETE FROM work_unit_leases WHERE holder=?`, holder)
		return err
	})
	return out, err
}

// TaskLeaseRef names one exact live Task Lease row to verify and transfer. All fields
// (root, unit, holder, lease ID, expiry, and UpdatedAt version token) are checked atomically
// inside a BEGIN IMMEDIATE transaction.
type TaskLeaseRef struct {
	RootID    string    `json:"rootId"`
	UnitID    string    `json:"unitId"`
	Holder    string    `json:"holder,omitempty"`
	LeaseID   string    `json:"leaseId"`
	ExpiresAt time.Time `json:"expiresAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// TaskLeaseTransfer describes an atomic exact-identity Task Lease transfer from From to To.
// Every lease in Leases must still be live (ExpiresAt > now) and match its exact holder,
// lease ID, expiry, and UpdatedAt version token; otherwise the entire transfer fails closed
// with ErrLeaseNotHeld and modifies zero rows.
type TaskLeaseTransfer struct {
	From   string
	To     string
	TTL    time.Duration
	Leases []TaskLeaseRef
	// Transferred, when non-nil, receives the exact committed before/after lease receipts
	// after the enclosing transaction commits.
	Transferred *[]TransferredTaskLease
}

// TransferredTaskLease records the exact pre-transfer and post-transfer identity of one
// transferred row so audit events and explicit rollback target only that exact transfer.
type TransferredTaskLease struct {
	Before TaskLease
	After  TaskLease
}

func newTaskLeaseID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "tl_" + hex.EncodeToString(b[:]), nil
}

// MoveTaskLeases reassigns every live lease of from to to, the handoff of a unit's ownership, and gives
// the moved rows the ttl of the new holder's claim: the target renews only at its step boundaries, and its
// first one is a whole model request away, so the source's remaining time cannot bound the new claim.
// Expired rows are never moved or resurrected, each moved row receives a fresh lease ID and advanced
// UpdatedAt version token, and a non-positive ttl is refused.
func (s *Store) MoveTaskLeases(ctx context.Context, from, to string, ttl time.Duration) (int, error) {
	if from == "" || to == "" || from == to || ttl <= 0 {
		return 0, ErrInvalid
	}
	var moved int
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		at := time.Now().UTC()
		rows, err := conn.QueryContext(ctx,
			`SELECT root_id, unit_id, lease_id, expires_at, updated_at FROM work_unit_leases WHERE holder=? ORDER BY root_id, unit_id`,
			from)
		if err != nil {
			return err
		}
		type liveRow struct {
			rootID, unitID, leaseID string
			expiresStr, updatedStr  string
			updatedAt               time.Time
		}
		var live []liveRow
		for rows.Next() {
			var r liveRow
			if err := rows.Scan(&r.rootID, &r.unitID, &r.leaseID, &r.expiresStr, &r.updatedStr); err != nil {
				rows.Close()
				return err
			}
			expiresAt := parseTime(r.expiresStr)
			if expiresAt.IsZero() || !expiresAt.After(at) {
				continue
			}
			r.updatedAt = parseTime(r.updatedStr)
			live = append(live, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(live) == 0 {
			return nil
		}
		nextExpires := at.Add(ttl).Format(time.RFC3339Nano)
		for _, r := range live {
			nextID, err := newTaskLeaseID()
			if err != nil {
				return err
			}
			nextUpdated := at
			if !nextUpdated.After(r.updatedAt) {
				nextUpdated = r.updatedAt.Add(time.Nanosecond)
			}
			result, err := conn.ExecContext(ctx,
				`UPDATE work_unit_leases SET holder=?, lease_id=?, expires_at=?, updated_at=?
WHERE root_id=? AND unit_id=? AND holder=? AND lease_id=? AND expires_at=? AND updated_at=?`,
				to, nextID, nextExpires, nextUpdated.Format(time.RFC3339Nano),
				r.rootID, r.unitID, from, r.leaseID, r.expiresStr, r.updatedStr)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrLeaseNotHeld
			}
			moved++
		}
		return nil
	})
	return moved, err
}

// TransferTaskLeases atomically verifies and transfers the exact live leases named in transfer
// from transfer.From to transfer.To. Every lease must match its exact root, unit, holder, lease ID,
// expiry, and UpdatedAt version token and remain unexpired; any mismatch rolls back the entire batch
// with ErrLeaseNotHeld. Each transferred lease receives a fresh lease ID, advanced UpdatedAt version,
// and full receiver TTL.
func (s *Store) TransferTaskLeases(ctx context.Context, transfer TaskLeaseTransfer) ([]TransferredTaskLease, error) {
	var moved []TransferredTaskLease
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		var txErr error
		moved, txErr = transferTaskLeasesIn(ctx, conn, transfer.To, &transfer)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	if transfer.Transferred != nil {
		*transfer.Transferred = append([]TransferredTaskLease(nil), moved...)
	}
	return moved, nil
}

// transferTaskLeasesIn executes an exact-identity Task Lease transfer on an open BEGIN IMMEDIATE
// connection so callers (TransferTaskLeases or BeginRun) can couple lease transfer atomically with
// target admission.
func transferTaskLeasesIn(ctx context.Context, conn *sql.Conn, targetSessionID string, transfer *TaskLeaseTransfer) ([]TransferredTaskLease, error) {
	if transfer == nil {
		return nil, nil
	}
	if transfer.From == "" || len(transfer.From) > 128 ||
		transfer.To == "" || len(transfer.To) > 128 ||
		(targetSessionID != "" && targetSessionID != transfer.To) ||
		transfer.TTL <= 0 || len(transfer.Leases) == 0 {
		return nil, ErrInvalid
	}
	type unitKey struct{ rootID, unitID string }
	seen := make(map[unitKey]struct{}, len(transfer.Leases))
	for _, ref := range transfer.Leases {
		if ref.RootID == "" || len(ref.RootID) > 128 ||
			ref.UnitID == "" || len(ref.UnitID) > 128 ||
			ref.LeaseID == "" || len(ref.LeaseID) > 128 ||
			ref.ExpiresAt.IsZero() || ref.UpdatedAt.IsZero() {
			return nil, ErrInvalid
		}
		if ref.Holder != "" && ref.Holder != transfer.From {
			return nil, ErrLeaseNotHeld
		}
		k := unitKey{rootID: ref.RootID, unitID: ref.UnitID}
		if _, dup := seen[k]; dup {
			return nil, ErrInvalid
		}
		seen[k] = struct{}{}
	}
	if err := sessionExists(ctx, conn, transfer.From); err != nil {
		return nil, err
	}
	if err := sessionExists(ctx, conn, transfer.To); err != nil {
		return nil, err
	}
	if _, fenced, err := consumerFence(ctx, conn, transfer.To); err != nil {
		return nil, err
	} else if fenced {
		return nil, ErrFenced
	}
	at := time.Now().UTC()
	nextExpires := at.Add(transfer.TTL)
	nextExpiresStr := nextExpires.Format(time.RFC3339Nano)
	moved := make([]TransferredTaskLease, 0, len(transfer.Leases))
	for _, ref := range transfer.Leases {
		if err := sessionExists(ctx, conn, ref.RootID); err != nil {
			return nil, err
		}
		var holder, leaseID, expiresStr, updatedStr string
		err := conn.QueryRowContext(ctx,
			`SELECT holder, lease_id, expires_at, updated_at FROM work_unit_leases WHERE root_id=? AND unit_id=?`,
			ref.RootID, ref.UnitID,
		).Scan(&holder, &leaseID, &expiresStr, &updatedStr)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrLeaseNotHeld
			}
			return nil, err
		}
		storedExpires := parseTime(expiresStr)
		storedUpdated := parseTime(updatedStr)
		if holder != transfer.From ||
			leaseID != ref.LeaseID ||
			storedExpires.IsZero() || !storedExpires.After(at) ||
			!storedExpires.Equal(ref.ExpiresAt) ||
			storedUpdated.IsZero() || !storedUpdated.Equal(ref.UpdatedAt) {
			return nil, ErrLeaseNotHeld
		}
		nextLeaseID, err := newTaskLeaseID()
		if err != nil {
			return nil, err
		}
		for nextLeaseID == leaseID {
			if nextLeaseID, err = newTaskLeaseID(); err != nil {
				return nil, err
			}
		}
		nextUpdated := at
		if !nextUpdated.After(storedUpdated) {
			nextUpdated = storedUpdated.Add(time.Nanosecond)
		}
		nextUpdatedStr := nextUpdated.Format(time.RFC3339Nano)
		result, err := conn.ExecContext(ctx,
			`UPDATE work_unit_leases SET holder=?, lease_id=?, expires_at=?, updated_at=?
WHERE root_id=? AND unit_id=? AND holder=? AND lease_id=? AND expires_at=? AND updated_at=?`,
			transfer.To, nextLeaseID, nextExpiresStr, nextUpdatedStr,
			ref.RootID, ref.UnitID, transfer.From, leaseID, expiresStr, updatedStr)
		if err != nil {
			return nil, err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if changed != 1 {
			return nil, ErrLeaseNotHeld
		}
		moved = append(moved, TransferredTaskLease{
			Before: TaskLease{
				RootID:    ref.RootID,
				UnitID:    ref.UnitID,
				Holder:    transfer.From,
				LeaseID:   leaseID,
				ExpiresAt: storedExpires,
				UpdatedAt: storedUpdated,
			},
			After: TaskLease{
				RootID:    ref.RootID,
				UnitID:    ref.UnitID,
				Holder:    transfer.To,
				LeaseID:   nextLeaseID,
				ExpiresAt: nextExpires,
				UpdatedAt: nextUpdated,
			},
		})
	}
	return moved, nil
}

// RollbackTaskLeases reverses only the exact lease transfers recorded in moved. Each row is restored
// to its original Before identity (holder, lease ID, expiry, UpdatedAt) ONLY if the current row still
// matches After exactly (root, unit, holder, lease ID, expiry, UpdatedAt). Pre-existing leases of the
// target, released leases, or leases renewed/reclaimed after transfer are never touched.
func (s *Store) RollbackTaskLeases(ctx context.Context, moved []TransferredTaskLease) (int, error) {
	if len(moved) == 0 {
		return 0, nil
	}
	for _, entry := range moved {
		if entry.Before.RootID == "" || entry.Before.UnitID == "" ||
			entry.Before.Holder == "" || entry.Before.LeaseID == "" ||
			entry.Before.ExpiresAt.IsZero() || entry.Before.UpdatedAt.IsZero() ||
			entry.After.RootID != entry.Before.RootID || entry.After.UnitID != entry.Before.UnitID ||
			entry.After.Holder == "" || entry.After.LeaseID == "" ||
			entry.After.ExpiresAt.IsZero() || entry.After.UpdatedAt.IsZero() {
			return 0, ErrInvalid
		}
	}
	var restored int
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		for _, entry := range moved {
			var holder, leaseID, expiresStr, updatedStr string
			err := conn.QueryRowContext(ctx,
				`SELECT holder, lease_id, expires_at, updated_at FROM work_unit_leases WHERE root_id=? AND unit_id=?`,
				entry.After.RootID, entry.After.UnitID,
			).Scan(&holder, &leaseID, &expiresStr, &updatedStr)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if holder != entry.After.Holder ||
				leaseID != entry.After.LeaseID ||
				!parseTime(expiresStr).Equal(entry.After.ExpiresAt) ||
				!parseTime(updatedStr).Equal(entry.After.UpdatedAt) {
				continue
			}
			result, err := conn.ExecContext(ctx,
				`UPDATE work_unit_leases SET holder=?, lease_id=?, expires_at=?, updated_at=?
WHERE root_id=? AND unit_id=? AND holder=? AND lease_id=? AND expires_at=? AND updated_at=?`,
				entry.Before.Holder, entry.Before.LeaseID,
				entry.Before.ExpiresAt.Format(time.RFC3339Nano),
				entry.Before.UpdatedAt.Format(time.RFC3339Nano),
				entry.After.RootID, entry.After.UnitID,
				holder, leaseID, expiresStr, updatedStr)
			if err != nil {
				return err
			}
			changed, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if changed == 1 {
				restored++
			}
		}
		return nil
	})
	return restored, err
}

// LiveTaskLeasesOnRoot returns only non-expired leases under root, ordered by unit_id.
func (s *Store) LiveTaskLeasesOnRoot(ctx context.Context, root string) ([]TaskLease, error) {
	all, err := s.TaskLeases(ctx, root)
	if err != nil {
		return nil, err
	}
	live := make([]TaskLease, 0, len(all))
	for _, l := range all {
		if !l.Expired {
			live = append(live, l)
		}
	}
	return live, nil
}

// LiveTaskLeasesHeldBy returns only non-expired leases holder owns, ordered by root_id, unit_id.
func (s *Store) LiveTaskLeasesHeldBy(ctx context.Context, holder string) ([]TaskLease, error) {
	all, err := s.TaskLeasesHeldBy(ctx, holder)
	if err != nil {
		return nil, err
	}
	live := make([]TaskLease, 0, len(all))
	for _, l := range all {
		if !l.Expired {
			live = append(live, l)
		}
	}
	return live, nil
}

// TaskLeases returns the leases under root. Expired rows are reported with Expired set; recovery deletes
// them, so a reader sees the state that a claim would see.
func (s *Store) TaskLeases(ctx context.Context, root string) ([]TaskLease, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT unit_id, holder, lease_id, expires_at, updated_at FROM work_unit_leases WHERE root_id=? ORDER BY unit_id`, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := time.Now().UTC()
	out := []TaskLease{}
	for rows.Next() {
		l := TaskLease{RootID: root}
		var expires, updated string
		if err := rows.Scan(&l.UnitID, &l.Holder, &l.LeaseID, &expires, &updated); err != nil {
			return nil, err
		}
		l.ExpiresAt, l.UpdatedAt = parseTime(expires), parseTime(updated)
		l.Expired = !l.ExpiresAt.After(at)
		out = append(out, l)
	}
	return out, rows.Err()
}

// TaskLeasesHeldBy returns the leases holder owns, whatever their root. Expired rows are reported with
// Expired set, as TaskLeases does.
func (s *Store) TaskLeasesHeldBy(ctx context.Context, holder string) ([]TaskLease, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT root_id, unit_id, lease_id, expires_at, updated_at FROM work_unit_leases WHERE holder=? ORDER BY root_id, unit_id`, holder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := time.Now().UTC()
	out := []TaskLease{}
	for rows.Next() {
		l := TaskLease{Holder: holder}
		var expires, updated string
		if err := rows.Scan(&l.RootID, &l.UnitID, &l.LeaseID, &expires, &updated); err != nil {
			return nil, err
		}
		l.ExpiresAt, l.UpdatedAt = parseTime(expires), parseTime(updated)
		l.Expired = !l.ExpiresAt.After(at)
		out = append(out, l)
	}
	return out, rows.Err()
}

// RecoverExpiredTaskLeases deletes the expired leases under root and returns them: their work units are
// ready again, and the next claim by any worker wins.
func (s *Store) RecoverExpiredTaskLeases(ctx context.Context, root string) ([]TaskLease, error) {
	var out []TaskLease
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		at := time.Now().UTC()
		rows, err := conn.QueryContext(ctx, `SELECT unit_id, holder, lease_id, expires_at, updated_at FROM work_unit_leases WHERE root_id=? AND expires_at <= ?`, root, at.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		for rows.Next() {
			var expires, updated string
			l := TaskLease{RootID: root, Expired: true}
			if err := rows.Scan(&l.UnitID, &l.Holder, &l.LeaseID, &expires, &updated); err != nil {
				rows.Close()
				return err
			}
			l.ExpiresAt, l.UpdatedAt = parseTime(expires), parseTime(updated)
			out = append(out, l)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `DELETE FROM work_unit_leases WHERE root_id=? AND expires_at <= ?`, root, at.Format(time.RFC3339Nano))
		return err
	})
	return out, err
}

// HubCommandRecord is one host command's persisted result, keyed by its CommandID.
type HubCommandRecord struct {
	CommandID string
	SessionID string
	RunID     string
	Verb      string
	Result    []byte
	CreatedAt time.Time
}

// ReserveHubCommand journals a command id before the command runs, with r.Result as its provisional
// result. When the id is already journalled - by an execution that finished, is still running, or died
// before recording its outcome - nothing is written and the existing record is returned with
// reserved=false, so one command id is executed at most once.
func (s *Store) ReserveHubCommand(ctx context.Context, r HubCommandRecord) (record HubCommandRecord, reserved bool, err error) {
	if err := validHubCommandRecord(r); err != nil {
		return HubCommandRecord{}, false, err
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	err = s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := sessionExists(ctx, conn, r.SessionID); err != nil {
			return err
		}
		result, err := conn.ExecContext(ctx, `INSERT INTO hub_commands(command_id, session_id, run_id, verb, result, created_at) VALUES(?,?,?,?,?,?)
ON CONFLICT(command_id) DO NOTHING`, r.CommandID, r.SessionID, r.RunID, r.Verb, string(r.Result), r.CreatedAt.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if inserted == 0 {
			var created, raw string
			if err := conn.QueryRowContext(ctx, `SELECT command_id, session_id, run_id, verb, result, created_at FROM hub_commands WHERE command_id=?`, r.CommandID).
				Scan(&record.CommandID, &record.SessionID, &record.RunID, &record.Verb, &raw, &created); err != nil {
				return err
			}
			if isInspectionVerb(record.Verb) {
				return ErrInvalid
			}
			record.Result, record.CreatedAt = []byte(raw), parseTime(created)
			return nil
		}
		record, reserved = r, true
		// Retention: a command record is only useful while a host may retry it.
		_, err = conn.ExecContext(ctx, `DELETE FROM hub_commands WHERE session_id=? AND verb NOT IN ('effect.inspect','effect.review') AND command_id NOT IN
(SELECT command_id FROM hub_commands WHERE session_id=? AND verb NOT IN ('effect.inspect','effect.review') ORDER BY created_at DESC LIMIT 1000)`, r.SessionID, r.SessionID)
		return err
	})
	if err != nil {
		return HubCommandRecord{}, false, err
	}
	return record, reserved, nil
}

// CompleteHubCommand replaces the provisional result of a reserved command id with the command's
// outcome. ErrNotFound reports that the reservation is gone (its session was deleted, or retention
// evicted it), so the outcome could not be recorded.
func (s *Store) CompleteHubCommand(ctx context.Context, r HubCommandRecord) error {
	if err := validHubCommandRecord(r); err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		result, err := conn.ExecContext(ctx, `UPDATE hub_commands SET run_id=?, result=? WHERE command_id=? AND session_id=? AND verb=?`,
			r.RunID, string(r.Result), r.CommandID, r.SessionID, r.Verb)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// isInspectionVerb reports the reserved verbs of inspection receipts: they are written only by the inspector, never by
// the generic reserve or complete, and they are exempt from ordinary command retention.
func isInspectionVerb(verb string) bool {
	return verb == verbInspect || verb == verbReview
}

func validHubCommandRecord(r HubCommandRecord) error {
	if isInspectionVerb(r.Verb) {
		return ErrInvalid
	}
	if r.CommandID == "" || len(r.CommandID) > 128 || r.SessionID == "" || len(r.RunID) > 128 || r.Verb == "" || len(r.Verb) > 32 ||
		len(r.Result) == 0 || len(r.Result) > MaxHubCommandResultBytes {
		return ErrInvalid
	}
	return nil
}
