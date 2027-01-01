package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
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
func (s *Store) ReserveVerification(ctx context.Context, t dispatch.Ticket, id string, ms int64) error {
	if !idRE.MatchString(id) || ms < 1 || ms > 86400000 {
		return ErrInvalid
	}
	return s.candidateTx(ctx, t, func(c *sql.Conn) error {
		return updateOne(ctx, c, `UPDATE dispatch_tickets SET verify_remaining_ms=verify_remaining_ms-?3,
   verify_step=json_object('id',?4,'reserved',?3,'closed',0)
   WHERE home=?1 AND dispatch_id=?2 AND spec_version=2 AND acceptance_mode='checks' AND verify_remaining_ms>=?3
   AND deadline_ms-?5>=?3 AND seal_state IN ('none','prepared')
   AND (verify_step IS NULL OR (json_extract(verify_step,'$.closed')=1 AND json_extract(verify_step,'$.id')<>?4))`, []any{t.Home, t.ID, ms, id, time.Now().UnixMilli()})
	})
}
func (s *Store) CloseVerification(ctx context.Context, t dispatch.Ticket, id string, elapsed int64) error {
	return s.candidateTx(ctx, t, func(c *sql.Conn) error {
		return updateOne(ctx, c, `UPDATE dispatch_tickets SET verify_remaining_ms=verify_remaining_ms+max(0,json_extract(verify_step,'$.reserved')-?4),
   verify_step=json_set(verify_step,'$.closed',1) WHERE home=?1 AND dispatch_id=?2
   AND json_extract(verify_step,'$.id')=?3 AND json_extract(verify_step,'$.closed')=0`, []any{t.Home, t.ID, id, max(int64(0), elapsed)})
	})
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
    acceptance_certificate=json_extract(?3,'$.acceptanceCertificate'),verify_step=json_set(verify_step,'$.receipt',json(?3))
    WHERE home=?1 AND dispatch_id=?2 AND candidate_tree=?4 AND candidate_oid=?5 AND base_oid=?6 AND seal_state='prepared'
    AND verify_remaining_ms=?7 AND json_extract(verify_step,'$.closed')=1`, []any{t.Home, t.ID, string(raw), g.TreeOID, g.SubjectOID, g.BaseOID, o.Limits.VerifyMS - e.VerifyMSUsed}); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, `INSERT INTO dispatch_effects(home,dispatch_id,effect,stage,at_ms) VALUES(?,?,'candidate_pin','issuing',?)`, t.Home, t.ID, time.Now().UnixMilli())
		return err
	})
}
func pendingCandidate(ctx context.Context, q rowQuerier, t dispatch.Ticket) (dispatch.Evidence, error) {
	var raw []byte
	var e dispatch.Evidence
	err := q.QueryRowContext(ctx, `SELECT json_extract(verify_step,'$.receipt') FROM dispatch_tickets
 WHERE home=?1 AND dispatch_id=?2 AND state='running' AND seal_state='verified' AND spec_version=2 AND acceptance_mode='checks'
 AND certificate=json_extract(verify_step,'$.receipt.certificate') AND acceptance_certificate=json_extract(verify_step,'$.receipt.acceptanceCertificate')
 AND json_extract(certificate,'$.subjectOid')=candidate_oid AND json_extract(certificate,'$.treeOid')=candidate_tree AND json_extract(certificate,'$.baseOid')=base_oid
 AND EXISTS(SELECT 1 FROM dispatch_effects WHERE home=?1 AND dispatch_id=?2 AND effect='candidate_pin' AND stage='issuing')`, t.Home, t.ID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	if json.Unmarshal(raw, &e) != nil || e.Certificate == nil || e.AcceptanceCertificate == nil || e.Digest != dispatch.EvidenceDigest(e) || e.Target != t.Target || e.DispatchID != t.ID || e.OrderDigest != t.Digest {
		return dispatch.Evidence{}, ErrRunAdmission
	}
	return e, nil
}
func (s *Store) PendingCandidate(ctx context.Context, t dispatch.Ticket) (dispatch.Evidence, error) {
	return pendingCandidate(ctx, s.db, t)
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
