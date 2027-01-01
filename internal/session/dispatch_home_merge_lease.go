package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// Do not inherit the spent order's clock. Explicit revocation, binding or
// generation changes, source withdrawal and policy changes still fence writes.
func publicationAuthority(ctx context.Context, c *sql.Conn, m dispatch.Merge, j dispatch.Job, g Goal, ms int64) error {
	o := j.Order
	if ms >= m.DeadlineMS || ms >= g.Limits.DeadlineMS || !g.Enabled || g.Desired != "active" ||
		!dispatchWait(g.State) && g.State != "ready" && g.State != "running" || !g.Acceptance.Delivery || g.AcceptanceVersion != 2 ||
		m.VerifyMS < 1 || m.VerifyMS > 86400000 || m.RemainingMS > m.VerifyMS || !dispatch.ValidOID(m.ExpectedOldOID) || len(m.ExpectedOldOID) != len(m.SourceCommit) ||
		g.ID != m.GoalID || g.EpisodeID != m.EpisodeID || g.BindingID != m.BindingID || m.TargetRef != "refs/lcx/delivery/"+g.ID ||
		j.ID != m.DispatchID || j.State != "succeeded" || o.GoalID != g.ID || o.EpisodeID != g.EpisodeID || o.BindingID != g.BindingID ||
		o.BotID != g.BotID || o.AuthorityRevision != g.AuthorityRevision || !o.Delivery || o.AcceptanceMode() != "checks" ||
		dispatch.OrderDigest(o) != o.Digest || j.Evidence == nil || j.Evidence.Certificate == nil || j.Evidence.Certificate.SubjectOID != m.SourceCommit || j.Evidence.Certificate.TreeOID != m.SourceTree {
		return ErrBotAuthority
	}
	if err := checkSeatOrder(ctx, c, o); err != nil {
		return err
	}
	if err := checkAdmittedCandidate(o.Spec, g); err != nil {
		return err
	}
	if o.EnvelopeID != "" {
		if err := checkEnvelopeForOrder(ctx, c, o, ms); err != nil {
			return err
		}
	}
	if m.EnvelopeID != "" {
		if m.EnvelopeID != o.EnvelopeID || m.EnvelopeRevision < 1 || m.EnvelopeDigest == "" {
			return ErrBotAuthority
		}
		var approved bool
		err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_delegation_envelopes WHERE envelope_id=? AND state='active' AND revision=? AND digest=? AND target_ref=?
 AND expires_ms>=? AND json_type(spec,'$.allowAutoMerge')='true' AND json_extract(spec,'$.maxPublishVerifyMs')=?)`, m.EnvelopeID, m.EnvelopeRevision, m.EnvelopeDigest, m.TargetRef, m.DeadlineMS, m.VerifyMS).Scan(&approved)
		if err != nil {
			return err
		}
		if !approved {
			return ErrBotAuthority
		}
	}
	if m.State != "queued" {
		if err := signedPublication(ctx, c, m, o.Issuer); err != nil {
			return err
		}
	}
	if r, err := admittedRoutine(ctx, c, g, ms); err != nil {
		return err
	} else if r.ID != o.RoutineID {
		return ErrBotAuthority
	}
	if state, _ := dispatch.Evaluate(j, *j.Evidence); state != "succeeded" {
		return ErrBotAuthority
	}
	if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
		return err
	}
	var valid bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
 JOIN bot_workspace_bindings b ON b.binding_id=o.binding_id JOIN bot_authority a ON a.bot_id=b.bot_id
 JOIN bot_execution_grants t ON t.grant_id=d.grant_id AND t.order_id=o.order_id
 JOIN bot_dispatch_waits w ON w.dispatch_id=d.dispatch_id JOIN bot_dispatch_reservations r ON r.dispatch_id=d.dispatch_id
 JOIN goal_episodes e ON e.episode_id=d.episode_id AND e.goal_id=d.goal_id
 WHERE d.dispatch_id=? AND d.home=(SELECT value FROM metadata WHERE key=?) AND e.state='active'
 AND t.state='active' AND t.revision=1 AND t.digest=o.digest AND t.client_id=a.client_id AND t.generation=a.generation
 AND o.issuer=a.client_id AND o.authority_revision=a.revision AND b.state='active' AND b.authority_revision=a.revision
 AND b.workspace_id=o.workspace_id AND b.db_incarnation=o.incarnation AND b.scope_generation=o.scope_generation
 AND d.result_id=? AND coalesce(o.envelope_id,'')=? AND r.episode_id=d.episode_id AND r.usage_known AND r.effect_confirmed
 AND w.authority_epoch=(SELECT authority_epoch FROM goals WHERE goal_id=d.goal_id) AND w.policy_revision=? AND w.state='waiting' AND w.decision='' AND r.state='settled' AND NOT EXISTS(
 SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref IN (?,e.session_id)))`, j.ID, DBIncarnationKey, j.Evidence.ResultID, o.EnvelopeID, g.PolicyRevision, g.ControlSessionID).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrBotAuthority
	}
	return nil
}

// Compare the mutable operation with the exact intent frozen at approval.
// In particular neither a reclaimed lease nor a new envelope signs a new base.
func signedPublication(ctx context.Context, c *sql.Conn, m dispatch.Merge, issuer string) error {
	var body, digest string
	var bound bool
	err := c.QueryRowContext(ctx, `SELECT a.receipt,a.intent_digest,a.actor=?1 AND CASE WHEN m.envelope_id IS NULL THEN
 m.manual_approval_id=a.operation_id AND a.action=?2 AND a.contract_minor=22 ELSE
 m.manual_approval_id IS NULL AND a.action=?3 AND a.contract_minor=23 END
 FROM bot_dispatch_merges m JOIN bot_dispatch_commands a USING(operation_id) WHERE m.merge_id=?4`, issuer, approvePublication, automaticPublication, m.ID).Scan(&body, &digest, &bound)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBotAuthority
	}
	if err != nil {
		return err
	}
	var signed dispatch.Merge
	if !bound || m.EnvelopeID != "" && digest != "sha256:"+sha256SumHex(body) || json.Unmarshal([]byte(body), &signed) != nil ||
		signed.ID != m.ID || signed.OperationID != m.OperationID || signed.DispatchID != m.DispatchID || signed.GoalID != m.GoalID || signed.EpisodeID != m.EpisodeID ||
		signed.BindingID != m.BindingID || signed.TargetRef != m.TargetRef || signed.SourceCommit != m.SourceCommit || signed.SourceTree != m.SourceTree ||
		signed.EnvelopeID != m.EnvelopeID || signed.ExpectedOldOID != m.ExpectedOldOID || signed.CreatedMS != m.CreatedMS || signed.DeadlineMS != m.DeadlineMS || signed.VerifyMS != m.VerifyMS {
		return ErrBotAuthority
	}
	return nil
}

// Reapproval may advance the epoch, never the check identities, definitions or
// dependencies. Target separately validates the current policy under its lease.
func publicationChecks(cert *dispatch.VerificationCertificate, checks []dispatch.PinnedCheck, base string) bool {
	if cert == nil || len(checks) == 0 || cert.ApprovalEpoch < checks[0].ApprovalEpoch {
		return false
	}
	if cert.ApprovalEpoch != checks[0].ApprovalEpoch {
		checks = slices.Clone(checks)
		for i := range checks {
			checks[i].ApprovalEpoch = cert.ApprovalEpoch
		}
	}
	return cert.Matches(base, checks)
}

func validIntegration(m dispatch.Merge, j dispatch.Job) bool {
	p, guard, business := j.Order.Candidate, m.Certificate, m.AcceptanceCertificate
	if p == nil || !publicationChecks(guard, p.GuardChecks, m.ExpectedOldOID) || !guard.AllPassed(len(p.GuardChecks)) ||
		guard.SubjectOID != m.CandidateOID || guard.TreeOID != m.CandidateTree || m.CandidateOID == m.ExpectedOldOID {
		return false
	}
	if m.ExpectedOldOID == p.BaseOID {
		if m.CandidateOID != m.SourceCommit || m.CandidateTree != m.SourceTree {
			return false
		}
	} else if m.CandidateOID == m.SourceCommit {
		return false
	}
	if len(p.AcceptanceChecks) == 0 {
		return business == nil
	}
	return publicationChecks(business, p.AcceptanceChecks, m.ExpectedOldOID) && business.ApprovalEpoch == guard.ApprovalEpoch &&
		business.VerificationID != guard.VerificationID && business.SubjectOID == m.CandidateOID && business.TreeOID == m.CandidateTree
}

// Ignore a healthy owner rather than starving unrelated heads. An unknown
// observation blocks only its own managed ref and never enters the worker set.
const claimableMerge = ` FROM bot_dispatch_merges m WHERE m.state IN ('queued','verifying','issuing')
 AND (m.state<>'queued' OR NOT EXISTS(SELECT 1 FROM bot_dispatch_merges x WHERE x.binding_id=m.binding_id AND x.target_ref=m.target_ref AND x.state IN ('verifying','issuing','outcome_unknown')))`

const pendingDeadline = ` FROM goals g JOIN campaign_budgets b USING(goal_id)
 LEFT JOIN bot_delegation_envelopes e ON e.goal_id=g.goal_id AND e.state='active' AND EXISTS(
 SELECT 1 FROM bot_work_orders o JOIN bot_dispatches d USING(order_id) JOIN bot_dispatch_waits w USING(dispatch_id)
 WHERE o.envelope_id=e.envelope_id AND d.episode_id=g.episode_id AND w.state='waiting')
 WHERE g.state='paused' AND g.reason='waiting_publish' AND g.desired='active'
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges m WHERE m.goal_id=g.goal_id AND m.settled_ms IS NULL)`

func (s *Store) NextMergeDue(ctx context.Context) (time.Time, error) {
	var due sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(at_ms) FROM (SELECT min(CASE WHEN m.state='queued' THEN m.created_ms ELSE m.lease_ms END) AS at_ms`+claimableMerge+`
 UNION ALL SELECT min(min(b.deadline_ms,coalesce(e.expires_ms,b.deadline_ms)))`+pendingDeadline+`)`).Scan(&due)
	if err != nil || !due.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(due.Int64), nil
}

func (s *Store) ClaimMerge(ctx context.Context, owner string, leaseMS int64) (dispatch.Merge, error) {
	var out dispatch.Merge
	if !idRE.MatchString(owner) || leaseMS <= 0 || leaseMS > 86400000 {
		return out, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		var id string
		err := c.QueryRowContext(ctx, `SELECT m.merge_id`+claimableMerge+` AND m.lease_ms<=? ORDER BY m.created_ms,m.ordinal,m.rowid LIMIT 1`, ms).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			// A never-approved candidate also has an absolute expiry. This
			// wake belongs to the publication worker, not the model scheduler.
			err = c.QueryRowContext(ctx, `SELECT g.goal_id`+pendingDeadline+` AND min(b.deadline_ms,coalesce(e.expires_ms,b.deadline_ms))<=? LIMIT 1`, ms).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if err := reduceAfterFact(ctx, c, id, ms); err != nil {
				return err
			}
			return commitThen{ErrNotFound}
		}
		if err != nil {
			return err
		}
		if err := updateOne(ctx, c, `UPDATE bot_dispatch_merges SET owner=?,lease_ms=?,fence=fence+1,
 state=CASE state WHEN 'queued' THEN 'verifying' ELSE state END WHERE merge_id=? AND lease_ms<=? AND state IN ('queued','verifying','issuing')`, []any{owner, ms + leaseMS, id, ms}); err != nil {
			return err
		}
		out, err = readMerge(ctx, c, id)
		return err
	})
	if err != nil {
		return dispatch.Merge{}, err
	}
	return out, nil
}

func (s *Store) RenewMerge(ctx context.Context, m dispatch.Merge, leaseMS int64) error {
	if m.Owner == "" || leaseMS <= 0 || leaseMS > 86400000 {
		return ErrInvalid
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		err := updateOne(ctx, c, `UPDATE bot_dispatch_merges SET lease_ms=? WHERE merge_id=? AND owner=? AND fence=? AND lease_ms>? AND state IN ('verifying','issuing')`, []any{ms + leaseMS, m.ID, m.Owner, m.Fence, ms})
		if errors.Is(err, ErrNotFound) {
			return ErrBotConflict
		}
		return err
	})
}

func livePublication(ctx context.Context, c *sql.Conn, claim dispatch.Merge, authorize bool) (dispatch.Merge, error) {
	m, err := readMerge(ctx, c, claim.ID)
	if err != nil {
		return m, err
	}
	ms := time.Now().UnixMilli()
	if claim.Owner == "" || m.Owner != claim.Owner || m.Fence != claim.Fence || m.LeaseMS <= ms || m.State != "verifying" && m.State != "issuing" ||
		m.OperationID != claim.OperationID || m.GoalID != claim.GoalID || m.EpisodeID != claim.EpisodeID || m.DispatchID != claim.DispatchID ||
		m.EnvelopeID != claim.EnvelopeID || m.EnvelopeDigest != claim.EnvelopeDigest || m.EnvelopeRevision != claim.EnvelopeRevision ||
		m.BindingID != claim.BindingID || m.TargetRef != claim.TargetRef || m.SourceCommit != claim.SourceCommit || m.SourceTree != claim.SourceTree ||
		m.ExpectedOldOID != claim.ExpectedOldOID || m.DeadlineMS != claim.DeadlineMS || m.VerifyMS != claim.VerifyMS ||
		m.State == "issuing" && (m.CandidateOID != claim.CandidateOID || m.CandidateTree != claim.CandidateTree || m.VerificationPolicy != claim.VerificationPolicy) {
		return m, ErrBotConflict
	}
	if !authorize {
		return m, nil
	}
	g, err := readGoal(ctx, c, m.GoalID)
	if err != nil {
		return m, err
	}
	if err := publicationAuthority(ctx, c, m, m.Job, g, ms); err != nil {
		if publicationDenied(err) {
			return m, ErrBotAuthority
		}
		return m, err
	}
	if m.State == "issuing" && !validIntegration(m, m.Job) {
		return m, ErrBotConflict
	}
	return m, nil
}

func (s *Store) CheckMerge(ctx context.Context, m dispatch.Merge) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		_, err := livePublication(ctx, c, m, true)
		return err
	})
}

// A single publication interval pre-debits all usable credit. The exact
// monotonic deadline returned to the caller is its one-shot refund handle.
func (s *Store) ReserveMergeVerification(ctx context.Context, claim dispatch.Merge) (time.Time, error) {
	var deadline time.Time
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		m, err := livePublication(ctx, c, claim, true)
		if err != nil {
			return err
		}
		if m.State != "verifying" {
			return ErrInvalidTransition
		}
		now := time.Now()
		reserved := min(m.RemainingMS, m.DeadlineMS-now.UnixMilli())
		if reserved <= 0 {
			return ErrVerificationTimeout
		}
		deadline = now.Add(time.Duration(reserved) * time.Millisecond)
		return updateOne(ctx, c, `UPDATE bot_dispatch_merges SET verify_remaining_ms=verify_remaining_ms-?1,
 verify_step=json_object('deadline',?2,'reserved',?1,'fence',?3,'closed',0)
 WHERE merge_id=?4 AND fence=?3 AND owner=?5 AND lease_ms>?6 AND state='verifying' AND (verify_step IS NULL OR json_extract(verify_step,'$.closed')=1)`, []any{reserved, deadline.UnixNano(), m.Fence, m.ID, m.Owner, now.UnixMilli()})
	})
	if err != nil {
		return time.Time{}, err
	}
	return deadline, nil
}

func (s *Store) CloseMergeVerification(ctx context.Context, m dispatch.Merge, deadline time.Time) error {
	if deadline == deadline.Round(0) || m.Owner == "" {
		return ErrBotConflict // a reconstructed wall clock cannot refund a crashed segment
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		now := time.Now()
		if !now.Before(deadline) || now.UnixMilli() >= m.DeadlineMS {
			return ErrVerificationTimeout
		}
		return updateOne(ctx, c, `UPDATE bot_dispatch_merges SET verify_remaining_ms=verify_remaining_ms+?1,verify_step=json_set(verify_step,'$.closed',1)
 WHERE merge_id=?2 AND owner=?3 AND fence=?4 AND lease_ms>?5 AND state='verifying' AND publish_deadline_ms>?5
 AND json_extract(verify_step,'$.fence')=?4 AND json_extract(verify_step,'$.deadline')=?6
 AND json_extract(verify_step,'$.reserved')>=?1 AND json_extract(verify_step,'$.closed')=0`, []any{deadline.Sub(now).Milliseconds(), m.ID, m.Owner, m.Fence, now.UnixMilli(), deadline.UnixNano()})
	})
}

// Take the Home writer before the daemon's authority guard. The guard must
// not open a second Home transaction or perform Git IO under this writer.
func (s *Store) IssueMerge(ctx context.Context, claim dispatch.Merge, guards ...func(context.Context, func() error) error) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		if len(guards) == 0 {
			return issuePublication(ctx, c, claim)
		}
		if len(guards) != 1 || guards[0] == nil {
			return ErrBotAuthority
		}
		issued := ErrBotAuthority
		err := guards[0](ctx, func() error {
			issued = issuePublication(ctx, c, claim)
			return issued
		})
		if err != nil {
			return err
		}
		return issued
	})
}

func issuePublication(ctx context.Context, c *sql.Conn, claim dispatch.Merge) error {
	m, err := livePublication(ctx, c, claim, true)
	if err != nil {
		return err
	}
	if m.State != "verifying" || !validIntegration(claim, m.Job) || !digestRE.MatchString(claim.VerificationPolicy) || (claim.Certificate.ApprovalEpoch == m.Job.Order.Candidate.GuardChecks[0].ApprovalEpoch && claim.VerificationPolicy != m.Job.Order.DeliveryPolicy) {
		return ErrBotConflict
	}
	guard, err := json.Marshal(claim.Certificate)
	if err != nil {
		return err
	}
	var business any
	if claim.AcceptanceCertificate != nil {
		raw, err := json.Marshal(claim.AcceptanceCertificate)
		if err != nil {
			return err
		}
		business = string(raw)
	}
	source := m.Job.Evidence
	reused := *claim.Certificate == *source.Certificate && (claim.AcceptanceCertificate == nil || source.AcceptanceCertificate != nil && *claim.AcceptanceCertificate == *source.AcceptanceCertificate)
	ms := time.Now().UnixMilli()
	if err := updateOne(ctx, c, `UPDATE bot_dispatch_merges SET state='issuing',candidate_oid=?1,candidate_tree=?2,certificate=?3,acceptance_certificate=?4,verify_step=json_set(coalesce(verify_step,'{}'),'$.policy',?10)
 WHERE merge_id=?5 AND owner=?6 AND fence=?7 AND lease_ms>?8 AND publish_deadline_ms>?8 AND state='verifying'
 AND ((?9 AND verify_step IS NULL) OR (json_extract(verify_step,'$.closed')=1 AND json_extract(verify_step,'$.fence')=?7))`, []any{claim.CandidateOID, claim.CandidateTree, string(guard), business, m.ID, m.Owner, m.Fence, ms, reused, claim.VerificationPolicy}); err != nil {
		return err
	}
	return reduceAfterFact(ctx, c, m.GoalID, ms)
}

// Closing an issued operation is a fact, not permission to do Git IO. A stale
// owner cannot even record a negative observation. Unknown keeps the unique
// ref slot but clears its worker and requires an explicit human resolution.
func (s *Store) FinishMerge(ctx context.Context, claim dispatch.Merge, state, reason string) error {
	if reason != "" && checkReason(reason) != nil || claim.EvidenceDigest != "" && !digestRE.MatchString(claim.EvidenceDigest) {
		return ErrInvalid
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		m, err := livePublication(ctx, c, claim, false)
		if err != nil {
			return err
		}
		if m.State == "issuing" {
			if claim.EvidenceDigest == "" || state != "applied" && state != "cancelled" && state != "superseded_base" && state != "outcome_unknown" {
				return ErrInvalidTransition
			}
		} else {
			switch state {
			case "cancelled", "superseded_base", "blocked", "no_change", "conflict", "check_failed":
			default:
				return ErrInvalidTransition
			}
		}
		ms := time.Now().UnixMilli()
		if err := updateOne(ctx, c, `UPDATE bot_dispatch_merges SET state=?1,reason=?2,owner='',lease_ms=0,
 settled_ms=CASE WHEN ?1='outcome_unknown' THEN NULL ELSE ?3 END,verify_step=json_set(coalesce(verify_step,'{}'),'$.evidenceDigest',?4,'$.observedOid',?9)
 WHERE merge_id=?5 AND state=?6 AND owner=?7 AND fence=?8 AND lease_ms>?3`, []any{state, reason, ms, claim.EvidenceDigest, m.ID, m.State, m.Owner, m.Fence, claim.ObservedOID}); err != nil {
			return err
		}
		return reduceAfterFact(ctx, c, m.GoalID, ms)
	})
}
