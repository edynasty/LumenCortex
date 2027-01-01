package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/runlock"
)

// Only the original ticket owner may buy verification time. A lost segment
// remains charged: opening a database is never evidence of a closed interval.
func (s *Store) candidateTx(ctx context.Context, t dispatch.Ticket, fn func(*sql.Conn) error) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		current, err := matchTargetTicket(ctx, c, t)
		if err != nil {
			return err
		}
		if !liveTarget(current) {
			return ErrFenced
		}
		if err := candidateSource(ctx, c, current.Target.SessionID); err != nil {
			return err
		}
		return fn(c)
	})
}
func candidateSource(ctx context.Context, c *sql.Conn, id string) error {
	var fenced bool
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=?)`, id).Scan(&fenced); err != nil {
		return err
	}
	if fenced {
		return ErrFenced
	}
	return nil
}
func (s *Store) VerificationClock(ctx context.Context, t dispatch.Ticket) (created, remaining, started int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT created_ms,verify_remaining_ms,worker_started_ms FROM dispatch_tickets
 WHERE home=? AND dispatch_id=? AND owner=? AND fence=? AND spec_version=2`, t.Home, t.ID, t.Owner, t.Fence).Scan(&created, &remaining, &started)
	return
}

var ErrVerificationTimeout = errors.New("verification budget or deadline exhausted")

// VerificationReservation carries the only refundable interval. Its Store and
// monotonic start are deliberately never reconstructed from verify_step.
type VerificationReservation struct {
	store    *Store
	ticket   dispatch.Ticket
	start    time.Time
	reserved int64
	token    string
}

func (r *VerificationReservation) Deadline() time.Time {
	return r.start.Add(time.Duration(r.reserved) * time.Millisecond)
}

// ReserveVerification samples V and UTC time only after acquiring the writer.
// The credit and its identity become visible in one commit before any checks.
func (s *Store) ReserveVerification(ctx context.Context, t dispatch.Ticket, step string) (*VerificationReservation, error) {
	if step != "baseline" && step != "terminal" {
		return nil, ErrInvalid
	}
	r := &VerificationReservation{store: s, ticket: t, token: rand.Text()}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		current, err := matchTargetTicket(ctx, c, t)
		if err != nil {
			return err
		}
		if err := candidateSource(ctx, c, t.Target.SessionID); err != nil {
			return err
		}
		var balance int64
		if err := c.QueryRowContext(ctx, `SELECT verify_remaining_ms FROM dispatch_tickets WHERE home=? AND dispatch_id=? AND spec_version=2 AND acceptance_mode='checks'`, t.Home, t.ID).Scan(&balance); err != nil {
			return err
		}
		r.start = time.Now()
		ms := r.start.UnixMilli()
		r.reserved = min(balance, current.DeadlineMS-ms)
		if r.reserved <= 0 {
			return ErrVerificationTimeout
		}
		if current.UntilMS <= ms {
			return ErrFenced
		}
		return updateOne(ctx, c, `UPDATE dispatch_tickets SET verify_remaining_ms=verify_remaining_ms-?3,
   verify_step=json_object('id',?4,'reserved',?3,'closed',0,'token',?5)
   WHERE home=?1 AND dispatch_id=?2 AND (
    (?4='baseline' AND state='preparing' AND seal_state='none' AND verify_step IS NULL)
    OR (?4='terminal' AND state='running' AND seal_state='prepared' AND json_extract(verify_step,'$.id')='baseline' AND json_extract(verify_step,'$.closed')=1))`, []any{t.Home, t.ID, r.reserved, step, r.token})
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// CloseVerification refunds only a matching, still-open debit. A second close
// (even using a copied handle) cannot meet the transactional predicate.
func (s *Store) CloseVerification(ctx context.Context, r *VerificationReservation) error {
	if r == nil || r.store != s {
		return ErrFenced
	}
	elapsed := max(int64(0), time.Since(r.start).Milliseconds())
	t := r.ticket
	if elapsed >= r.reserved || time.Now().UnixMilli() >= t.DeadlineMS {
		return ErrVerificationTimeout
	}
	return s.candidateTx(ctx, t, func(c *sql.Conn) error {
		return updateOne(ctx, c, `UPDATE dispatch_tickets SET verify_remaining_ms=verify_remaining_ms+?4,
   verify_step=json_set(verify_step,'$.closed',1) WHERE home=?1 AND dispatch_id=?2
   AND json_extract(verify_step,'$.token')=?3 AND json_extract(verify_step,'$.closed')=0`, []any{t.Home, t.ID, r.token, r.reserved - elapsed})
	})
}

// openStore can run alongside an active supervisor. It holds runs/<session>
// from before preparation through settlement. Only seal orphaned exact debits;
// never refund, nor mistake an observer opening the same DB for a crash.
func (s *Store) sealInterruptedVerification(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT session_id,verify_step FROM dispatch_tickets WHERE spec_version=2 AND verify_step IS NOT NULL AND json_extract(verify_step,'$.closed')=0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type debit struct{ id, step string }
	var interrupted []debit
	dir := filepath.Join(filepath.Dir(s.path), "runs")
	for rows.Next() {
		var d debit
		if err = rows.Scan(&d.id, &d.step); err != nil {
			return err
		}
		held, err := runlock.ExclusiveHeld(dir, d.id)
		if err != nil {
			return err
		}
		if !held {
			interrupted = append(interrupted, d)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, d := range interrupted {
		if _, err = s.db.ExecContext(ctx, `UPDATE dispatch_tickets SET verify_step=json_set(verify_step,'$.closed','unknown') WHERE session_id=? AND verify_step=?`, d.id, d.step); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) PrepareCandidate(ctx context.Context, t dispatch.Ticket, base, tree, oid string) error {
	if !dispatch.ValidOID(tree) || !dispatch.ValidOID(oid) || len(base) != len(tree) || len(base) != len(oid) {
		return ErrInvalid
	}
	return s.candidateTx(ctx, t, func(c *sql.Conn) error {
		return updateOne(ctx, c, `UPDATE dispatch_tickets SET candidate_tree=?3,candidate_oid=?4,seal_state='prepared'
   WHERE home=?1 AND dispatch_id=?2 AND state='running' AND seal_state='none' AND base_oid=?5 AND spec_version=2 AND acceptance_mode='checks'`, []any{t.Home, t.ID, tree, oid, base})
	})
}

// IssueCandidate persists the complete body-free receipt *before* crossing
// the Git boundary. There is no retry transition from issuing to prepared.
func (s *Store) IssueCandidate(ctx context.Context, t dispatch.Ticket, o dispatch.Order, e dispatch.Evidence) error {
	if o.SpecVersion != 2 || o.Digest != t.Digest || dispatch.OrderDigest(o) != t.Digest || e.DispatchID != t.ID || e.OrderDigest != t.Digest || e.Target != t.Target || e.Digest != dispatch.EvidenceDigest(e) || e.State != "succeeded" || e.Certificate == nil || !o.Accepts(e) {
		return ErrRunAdmission
	}
	if state, _ := dispatch.Evaluate(dispatch.Job{Lease: t.Lease, Order: o, Target: t.Target}, e); state != "succeeded" {
		return ErrRunAdmission
	}
	raw, err := json.Marshal(e)
	if err != nil || len(raw) >= 4096 {
		return ErrInvalid
	}
	return s.candidateTx(ctx, t, func(c *sql.Conn) error {
		if err := proveDispatchSuccess(ctx, c, t, e); err != nil {
			return err
		}
		g := e.Certificate
		if err := updateOne(ctx, c, `UPDATE dispatch_tickets SET seal_state='verified',certificate=json_extract(?3,'$.certificate'),
    acceptance_certificate=json_extract(?3,'$.acceptanceCertificate'),verify_step=json_set(verify_step,'$.receipt',json(?3),'$.acceptanceCount',?8)
    WHERE home=?1 AND dispatch_id=?2 AND candidate_tree=?4 AND candidate_oid=?5 AND base_oid=?6 AND seal_state='prepared'
    AND verify_remaining_ms=?7 AND json_extract(verify_step,'$.closed')=1`, []any{t.Home, t.ID, string(raw), g.TreeOID, g.SubjectOID, g.BaseOID, o.Limits.VerifyMS - e.VerifyMSUsed, len(o.Candidate.AcceptanceChecks)}); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, `INSERT INTO dispatch_effects(home,dispatch_id,effect,stage,at_ms) VALUES(?,?,'candidate_pin','issuing',?)`, t.Home, t.ID, time.Now().UnixMilli())
		return err
	})
}

// An issuing row is an irreversible boundary. Distinguish no issuance from
// damaged proof: the latter must not be retried as a new worker or a new pin.
func pendingCandidate(ctx context.Context, q rowQuerier, t dispatch.Ticket) (dispatch.Evidence, error) {
	var raw []byte
	var e dispatch.Evidence
	var bound bool
	err := q.QueryRowContext(ctx, `SELECT coalesce(json_extract(verify_step,'$.receipt'),'{}'),coalesce(
   certificate=json_extract(verify_step,'$.receipt.certificate') AND acceptance_certificate IS json_extract(verify_step,'$.receipt.acceptanceCertificate')
   AND (acceptance_certificate IS NULL)=(coalesce(json_extract(verify_step,'$.acceptanceCount'),1)=0)
   AND json_extract(certificate,'$.subjectOid')=candidate_oid AND json_extract(certificate,'$.treeOid')=candidate_tree AND json_extract(certificate,'$.baseOid')=base_oid
   AND json_extract(verify_step,'$.closed')=1
   AND EXISTS(SELECT 1 FROM dispatch_effects WHERE home=?1 AND dispatch_id=?2 AND effect='candidate_pin' AND stage='issuing'),0)
   FROM dispatch_tickets WHERE home=?1 AND dispatch_id=?2 AND state IN ('running','cancelled') AND seal_state='verified' AND spec_version=2 AND acceptance_mode='checks'`, t.Home, t.ID).Scan(&raw, &bound)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	if json.Unmarshal(raw, &e) != nil || e.Digest != dispatch.EvidenceDigest(e) || e.Target != t.Target || e.DispatchID != t.ID || e.OrderDigest != t.Digest || e.Harness != t.Harness || e.State != "succeeded" {
		return dispatch.Evidence{}, ErrRunAdmission
	}
	if !bound || e.Certificate == nil {
		return e, ErrRunAdmission
	}
	return e, nil
}

func (s *Store) PendingCandidate(ctx context.Context, t dispatch.Ticket) (dispatch.Evidence, error) {
	return pendingCandidate(ctx, s.db, t)
}

// ResumeCandidatePin fences a missing-ref CAS with the *current* Target
// cancellation state. A new Home lease can finish this exact issuance, not
// inherit the original execution capability. The callback only touches Git.
func (s *Store) ResumeCandidatePin(ctx context.Context, j dispatch.Job, t dispatch.Ticket, e dispatch.Evidence, pin func(context.Context) error) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		current, err := matchTargetTicket(ctx, c, t)
		if err != nil {
			return err
		}
		ms := time.Now().UnixMilli()
		until := min(current.DeadlineMS, j.DeadlineMS)
		switch {
		case j.Fence == current.Fence && j.Owner == current.Owner:
			until = min(until, current.UntilMS)
		case j.State == "reconciling" && j.Fence > current.Fence && ms >= current.UntilMS:
			until = min(until, j.UntilMS)
		default:
			return ErrFenced
		}
		if ms >= until || current.State != "running" || j.State == "cancelling" {
			return ErrFenced
		}
		if err := candidateSource(ctx, c, t.Target.SessionID); err != nil {
			return err
		}
		saved, err := pendingCandidate(ctx, c, current)
		if err != nil {
			return err
		}
		if saved.Digest != e.Digest {
			return ErrBotConflict
		}
		if err = proveDispatchSuccess(ctx, c, current, saved); err != nil {
			return err
		}
		req, tools, known, err := targetUsage(ctx, c, current)
		if err != nil {
			return err
		}
		if !known || req != saved.Requests || tools != saved.Tools {
			return ErrRunAdmission
		}
		bounded, cancel := context.WithDeadline(ctx, time.UnixMilli(until))
		defer cancel()
		return pin(bounded)
	})
}

func confirmCandidate(ctx context.Context, c *sql.Conn, t dispatch.Ticket, e dispatch.Evidence) error {
	saved, err := pendingCandidate(ctx, c, t)
	if err != nil {
		return err
	}
	if saved.Digest != e.Digest {
		return ErrBotConflict
	}
	if err := updateOne(ctx, c, `UPDATE dispatch_tickets SET seal_state='pinned' WHERE home=? AND dispatch_id=? AND seal_state='verified'`, []any{t.Home, t.ID}); err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO dispatch_effects(home,dispatch_id,effect,stage,at_ms) VALUES(?,?,'candidate_pin','confirmed',?)`, t.Home, t.ID, time.Now().UnixMilli())
	return err
}
func GoalReportBitmap(final string, keys []string) uint32 {
	report := goalReport(final)
	var bits uint32
	for i, key := range keys {
		if report[key] != "" {
			bits |= 1 << i
		}
	}
	return bits
}
