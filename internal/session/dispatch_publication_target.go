package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// PublicationProof is Target-local. It contains neither an order nor paths,
// commands or model text. The ticket's original result remains immutable.
type PublicationProof struct {
	GoalID, SubjectOID, TreeOID, BranchDigest, Policy, SetDigest, SourceDigest, GuardDigest string
	ApprovalEpoch                                                                           int64
	Checks                                                                                  []string
}

// An acknowledged result is not permission to use deleted or retracted input.
// A Home receipt alone is not evidence that the Target finished and cleaned up.
func checkDeliverySource(ctx context.Context, q rowQuerier, j dispatch.Job) error {
	t, err := targetForJob(ctx, q, j)
	if err != nil {
		return err
	}
	if t.State != "settled" || t.Harness != dispatch.Native || j.State != "succeeded" || j.Evidence == nil {
		return ErrRunAdmission
	}
	e, err := readDispatchResult(ctx, q, t)
	if err != nil {
		return err
	}
	if e.State != "succeeded" || !e.SettingsConfirmed || !e.CleanupConfirmed || e.Forced || !e.UsageKnown || !e.Verified || e.Certificate == nil || e.Digest != j.Evidence.Digest || dispatch.EvidenceDigest(*j.Evidence) != e.Digest || !j.Order.Accepts(e) {
		return ErrRunAdmission
	}
	var ok bool
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_tickets t JOIN sessions s ON s.id=t.session_id
  WHERE t.home=? AND t.dispatch_id=? AND t.seal_state='pinned' AND t.executor_unconfirmed=0 AND t.effect_unconfirmed=0 AND t.candidate_oid=? AND t.candidate_tree=?
  AND t.spec_version=2 AND t.acceptance_mode='checks' AND t.base_oid=? AND t.state='settled'
  AND EXISTS(SELECT 1 FROM dispatch_effects e WHERE e.home=t.home AND e.dispatch_id=t.dispatch_id AND effect='candidate_pin' AND stage='confirmed')
  AND NOT EXISTS(SELECT 1 FROM source_fences f WHERE f.scope_kind IN ('session','privacy') AND f.scope_ref=t.session_id))`, j.Home, j.ID, e.Certificate.SubjectOID, e.Certificate.TreeOID, e.Certificate.BaseOID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrFenced
	}
	return nil
}

func (s *Store) CheckDeliverySource(ctx context.Context, j dispatch.Job) error {
	return checkDeliverySource(ctx, s.db, j)
}

// RecordPublishedDelivery is idempotent across a crash after the ref CAS and
// before Home settlement. Never authorize an apply from a merely issuing row.
func (s *Store) RecordPublishedDelivery(ctx context.Context, j dispatch.Job, p PublicationProof) error {
	if !j.Order.Delivery || j.Order.GoalID != p.GoalID || !dispatch.ValidOID(p.SubjectOID) || !dispatch.ValidOID(p.TreeOID) || p.ApprovalEpoch <= 0 || len(p.Checks) == 0 || len(p.Checks) > 32 || !digestRE.MatchString(p.GuardDigest) || !digestRE.MatchString(p.BranchDigest) || !digestRE.MatchString(p.Policy) || j.Evidence == nil || j.Evidence.Digest != p.SourceDigest {
		return ErrInvalid
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		if err := checkDeliverySource(ctx, c, j); err != nil {
			return err
		}
		return updateOne(ctx, c, `UPDATE dispatch_tickets SET verify_step=json_set(verify_step,'$.published',json(?3))
   WHERE home=?1 AND dispatch_id=?2 AND state='settled' AND seal_state='pinned'
    AND (json_extract(verify_step,'$.published') IS NULL OR json_extract(verify_step,'$.published')=json(?3))`, []any{j.Home, j.ID, string(raw)})
	})
}

// PublishedDelivery reads the publication witness and its still-live source
// together. A receipt surviving privacy erasure is not reusable authority.
func (s *Store) PublishedDelivery(ctx context.Context, goalID, oid string) (PublicationProof, error) {
	var p PublicationProof
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(t.verify_step,'$.published') FROM dispatch_tickets t
 JOIN dispatch_results r USING(home,dispatch_id) JOIN sessions s ON s.id=t.session_id
 WHERE t.incarnation=? AND t.spec_version=2 AND t.seal_state='pinned' AND t.executor_unconfirmed=0 AND t.effect_unconfirmed=0 AND t.state='settled'
 AND json_extract(t.verify_step,'$.published.GoalID')=? AND json_extract(t.verify_step,'$.published.SubjectOID')=?
 AND json_extract(t.verify_step,'$.published.SourceDigest')=r.digest AND json_extract(r.evidence,'$.Digest')=r.digest
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=t.session_id)`, s.DBIncarnation(), goalID, oid).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrFenced
	}
	if err != nil {
		return p, err
	}
	if json.Unmarshal(raw, &p) != nil || p.GoalID != goalID || p.SubjectOID != oid || !digestRE.MatchString(p.GuardDigest) || len(p.Checks) == 0 || len(p.Checks) > 32 {
		return PublicationProof{}, ErrFenced
	}
	return p, nil
}

// CheckDeliveryRetention is the Home half of explicit Owner maintenance.
// No pending decisions, unsettled accounting or evidence consumers may remain.
func (s *Store) CheckDeliveryRetention(ctx context.Context, m dispatch.Merge, cutoffMS int64) error {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatch_merges m JOIN goals g USING(goal_id)
  WHERE m.merge_id=?1 AND m.goal_id=?2 AND m.candidate_oid=?3 AND m.state='applied' AND m.reason=''
  AND m.settled_ms<=?4 AND g.state='completed' AND g.updated_ms<=?4 AND g.active_attempt IS NULL
  AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=?2 AND (settled_ms IS NULL OR settled_ms>?4))
  AND NOT EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_dispatch_waits w USING(dispatch_id)
    JOIN bot_dispatch_reservations r USING(dispatch_id) WHERE d.goal_id=?2 AND (w.state='waiting' OR r.state<>'settled')))`, m.ID, m.GoalID, m.CandidateOID, cutoffMS).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrFenced
	}
	return nil
}

// CheckApplyRetention requires a surviving successful application. A forgotten
// receipt is not proof of abandonment. Unresolved checkouts always win.
func (s *Store) CheckApplyRetention(ctx context.Context, m dispatch.Merge, checkout string, cutoffMS int64) error {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM host_command_receipts
 WHERE method='worktrees.verifyAndApply' AND apply_state='applied' AND apply_checkout=?1
 AND json_extract(apply_proof,'$.goalId')=?2 AND json_extract(apply_proof,'$.deliveryOid')=?3
 AND unixepoch(updated_at,'subsec')*1000<=?4)
 AND NOT EXISTS(SELECT 1 FROM host_command_receipts WHERE apply_state IN ('issuing','partial','outcome_unknown'))`, checkout, m.GoalID, m.CandidateOID, cutoffMS).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrFenced
	}
	return nil
}
