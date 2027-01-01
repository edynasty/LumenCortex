package session

import (
	"context"
	"database/sql"
	"errors"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func dispatchWait(state string) bool {
	return state == "waiting_dispatch" || state == "waiting_publish" || state == "waiting_reconcile"
}

// Reopen also repairs old waits without a producer and migrated frozen facts.
// A SQL wake is a request to reduce under the writer, never to call a model.
func recoverPublicationWaits(ctx context.Context, c *sql.Conn, botID string, ms int64) error {
	rows, err := c.QueryContext(ctx, `SELECT goal_id FROM goals g WHERE bot_id=? AND active_attempt IS NULL AND (
 (desired='active' AND ((state='ready' AND reason='reduce_pending') OR (state='paused' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile'))))
 OR (acceptance_version=2 AND (reconcile_event_revision IS NOT NULL OR EXISTS(
 SELECT 1 FROM bot_dispatches d JOIN bot_dispatch_reservations r USING(dispatch_id) WHERE d.goal_id=g.goal_id AND r.state='frozen')
 OR EXISTS(SELECT 1 FROM bot_dispatch_merges m WHERE m.goal_id=g.goal_id AND m.state IN ('issuing','outcome_unknown'))
 OR EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.goal_id=g.goal_id AND d.reason='reservation_mismatch')
 OR EXISTS(SELECT 1 FROM campaign_budgets b WHERE b.goal_id=g.goal_id AND (unknown_attempts OR unknown_requests OR unknown_tools OR unknown_ms OR unknown_ext_dispatches OR unknown_ext_ms)))))`, botID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err = reduceAfterFact(ctx, c, id, ms); err != nil {
			return err
		}
	}
	return nil
}

// A waiting row is the single-slot consumption fence. Only the current
// episode can spend it; there are no synthetic result sequence numbers.
type publicationSlot struct {
	dispatchID, outcome, reason, grant, reservation, decision, mergeID, mergeState, mergeReason string
	envelope, envelopeState, observedOID, mergeEnvelope                                         string
	policy, generation, expiresMS                                                               int64
	draft                                                                                       bool
}

func readPublicationSlot(ctx context.Context, c *sql.Conn, g Goal) (publicationSlot, error) {
	var s publicationSlot
	err := c.QueryRowContext(ctx, `SELECT d.dispatch_id,d.state,d.reason,a.state,coalesce(r.state,''),w.decision,w.policy_revision,w.generation,w.direct_draft,
 coalesce(m.merge_id,''),coalesce(m.state,''),coalesce(m.reason,''),coalesce(m.envelope_id,''),coalesce(json_extract(m.verify_step,'$.observedOid'),''),
 coalesce(o.envelope_id,''),coalesce(e.state,''),coalesce(e.expires_ms,0)
 FROM bot_dispatches d JOIN bot_dispatch_waits w USING(dispatch_id) JOIN bot_execution_grants a USING(grant_id)
 JOIN bot_work_orders o ON o.order_id=d.order_id LEFT JOIN bot_delegation_envelopes e ON e.envelope_id=o.envelope_id
 LEFT JOIN bot_dispatch_reservations r ON r.dispatch_id=d.dispatch_id AND r.episode_id=d.episode_id
 LEFT JOIN bot_dispatch_merges m ON m.rowid=(SELECT rowid FROM bot_dispatch_merges WHERE dispatch_id=d.dispatch_id ORDER BY rowid DESC LIMIT 1)
 WHERE d.goal_id=? AND d.episode_id=? AND w.state='waiting' ORDER BY d.rowid DESC LIMIT 1`, g.ID, g.EpisodeID).Scan(
		&s.dispatchID, &s.outcome, &s.reason, &s.grant, &s.reservation, &s.decision, &s.policy, &s.generation, &s.draft, &s.mergeID, &s.mergeState, &s.mergeReason, &s.mergeEnvelope, &s.observedOID, &s.envelope, &s.envelopeState, &s.expiresMS)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	return s, err
}

func publicationDenied(err error) bool {
	return errors.Is(err, ErrBotAuthority) || errors.Is(err, ErrBotConflict) || errors.Is(err, ErrFenced) || errors.Is(err, ErrNotFound) || errors.Is(err, dispatch.ErrContract) || errors.Is(err, ErrInvalid)
}

// Account for all open obligations, not only the row that caused this wake.
// In particular closing one fact never closes a sibling's alert generation.
func reconciliationFacts(ctx context.Context, c *sql.Conn, g Goal, f *ReductionFacts) error {
	var frozen, effects bool
	err := c.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_dispatch_reservations r USING(dispatch_id) WHERE d.goal_id=?1 AND r.state='frozen'),
 EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_dispatch_reservations r USING(dispatch_id) WHERE d.goal_id=?1 AND r.state='frozen' AND NOT r.effect_confirmed)
 OR EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=?1 AND state IN ('issuing','outcome_unknown'))
 OR EXISTS(SELECT 1 FROM bot_dispatches WHERE goal_id=?1 AND reason='reservation_mismatch')
 OR EXISTS(SELECT 1 FROM goal_attempts a JOIN goal_effect_inspections i USING(attempt_id) WHERE a.goal_id=?1 AND i.resolution='')
 OR EXISTS(SELECT 1 FROM goal_attempts a JOIN jobs j ON j.session_id=a.session_id AND j.run_id=a.run_id WHERE a.goal_id=?1 AND a.state='settled' AND j.state IN ('queued','running','outcome_unknown'))`, g.ID).Scan(&frozen, &effects)
	if err != nil {
		return err
	}
	f.Unconfirmed = effects
	f.UnknownUsage = frozen || g.Budget.unknown() != (BudgetUnits{})
	return nil
}

func reduceAfterFact(ctx context.Context, c *sql.Conn, id string, ms int64) error {
	g, err := readGoal(ctx, c, id)
	if err != nil {
		return err
	}
	if g.AcceptanceVersion != 2 {
		return nil
	}
	var f ReductionFacts
	if err = reconciliationFacts(ctx, c, g, &f); err != nil {
		return err
	}
	if g.ActiveAttempt != "" || g.Desired != "active" || !g.Enabled || !dispatchWait(g.State) && g.State != "ready" && g.State != "waiting_event" {
		return writeAlertGeneration(ctx, c, g, ReduceGoal(g, f, ms), ms)
	}
	s, err := readPublicationSlot(ctx, c, g)
	if err != nil {
		return err
	}
	if g.EpisodeID != "" {
		if err = c.QueryRowContext(ctx, `SELECT high_water,stall_count FROM goal_episodes WHERE goal_id=? AND episode_id=?`, g.ID, g.EpisodeID).Scan(&f.HighWater, &f.Stalls); err != nil {
			return err
		}
	}
	if err = requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
		if !publicationDenied(err) {
			return err
		}
		f.StopReason = "authority_revoked"
	}
	if f.StopReason == "" && ms >= g.Limits.DeadlineMS && s.mergeState != "applied" && s.mergeState != "issuing" && s.mergeState != "outcome_unknown" && s.reservation != "held" {
		f.BudgetReason = "budget_deadline"
		return applyReduction(ctx, c, g, s, f, ReduceGoal(g, f, ms), ms)
	}
	r, err := admittedRoutine(ctx, c, g, ms)
	if err != nil {
		if !publicationDenied(err) {
			return err
		}
		f.StopReason = "routine_revoked"
		if errors.Is(err, ErrFenced) {
			f.StopReason = "session_fenced"
		}
	}
	var auto dispatch.Merge
	if f.StopReason == "" {
		b, err := AvailableBudget(ctx, c, g, r, ms)
		if err != nil {
			return err
		}
		f.BudgetReason, f.NextWindowMS = b.Reason, min(b.NextWindowMS, g.Limits.DeadlineMS)
		auto, err = projectSlot(ctx, c, g, s, &f, ms)
		if err != nil {
			return err
		}
	}
	d := ReduceGoal(g, f, ms)
	if d.QueuePublication {
		if err = queueAutomaticPublication(ctx, c, g, auto.Job, auto, ms); err != nil {
			if !publicationDenied(err) {
				return err
			}
			f.StopReason = "envelope_revoked"
			d = ReduceGoal(g, f, ms)
		}
	}
	return applyReduction(ctx, c, g, s, f, d, ms)
}

func projectSlot(ctx context.Context, c *sql.Conn, g Goal, s publicationSlot, f *ReductionFacts, ms int64) (dispatch.Merge, error) {
	var auto dispatch.Merge
	f.DirectDraft = s.draft
	switch {
	case s.dispatchID == "":
		if g.State == "waiting_dispatch" || g.State == "waiting_publish" || g.Reason == "reduce_pending" {
			f.StopReason = "dispatch_revoked"
		}
		return auto, projectContinuation(ctx, c, g, f, ms)
	case s.mergeState == "issuing" || s.mergeState == "outcome_unknown":
		// A revoked authorization cannot tell us what Git did.
		f.Unconfirmed = true
		return auto, nil
	case s.reservation == "" || s.reason == "reservation_mismatch":
		f.StopReason, f.Unconfirmed = "reservation_mismatch", true
	case s.reason == "usage_overflow":
		f.StopReason = "usage_overflow"
	case s.reservation == "frozen":
		// This slot has no authenticated result to consume yet. An unrelated
		// freeze is not a veto on a healthy publication or controller.
		if !f.Unconfirmed {
			f.BudgetReason = "budget_unknown"
		}
	case s.decision == "source_fenced" || s.mergeReason == "source_fenced":
		f.StopReason = "source_fenced"
	case s.envelope != "" && (s.envelopeState != "active" || ms >= s.expiresMS):
		f.StopReason = "envelope_revoked"
		return auto, projectContinuation(ctx, c, g, f, ms)
	case s.grant != "active" || s.policy != g.PolicyRevision:
		f.StopReason = "dispatch_revoked"
		if s.policy == g.PolicyRevision {
			return auto, projectContinuation(ctx, c, g, f, ms)
		}
	case s.reservation == "held" || s.reservation == "conditional":
		if g.State == "waiting_dispatch" && s.generation != g.Revision {
			f.StopReason = "dispatch_revoked"
			break
		}
		f.Live = true
	case s.decision == "owner_rejected" || s.mergeState == "cancelled" && s.mergeReason != "proof_changed":
		f.SettledDecision, f.ResultReason = true, "publication_rejected"
	case s.mergeState == "no_change":
		f.SettledDecision, f.ResultReason = true, "no_change"
	case s.mergeState == "applied":
		return auto, projectApplied(ctx, c, g, s, f)
	case s.reason == "dispatch_reconciled" || s.reason == "dispatch_cancelled":
		// The authoritative charge is not a new execution or a success.
		f.SettledDecision, f.ResultReason = true, s.reason
	case s.outcome != "succeeded":
		if s.reason == "contract_drift" && s.envelope != "" {
			return auto, projectDrift(ctx, c, g, s, f, ms)
		}
		f.StopReason = s.reason
		if f.StopReason == "" {
			f.StopReason = "dispatch_" + s.outcome
		}
	default:
		j, err := readDispatch(ctx, c, s.dispatchID)
		if err != nil {
			return auto, err
		}
		if j.Evidence == nil || j.Order.Digest != dispatch.OrderDigest(j.Order) || j.Order.EnvelopeID != s.envelope {
			f.StopReason = "proof_changed"
			return auto, nil
		}
		if state, _ := dispatch.Evaluate(j, *j.Evidence); state != "succeeded" {
			f.StopReason = "proof_changed"
			return auto, nil
		}
		var envelope dispatch.Envelope
		if s.envelope != "" {
			envelope, err = activeEnvelope(ctx, c, g.ID, ms)
			if err == nil {
				err = verifyDerivedOrderAgainstEnvelope(j.Order, envelope, ms)
			}
			if err != nil {
				if !publicationDenied(err) {
					return auto, err
				}
				f.StopReason = "envelope_revoked"
				return auto, nil
			}
		}
		if !g.Acceptance.Delivery {
			if _, err = checkDispatchOrder(ctx, c, j.Order, g, ms); err != nil {
				if !publicationDenied(err) {
					return auto, err
				}
				f.StopReason = "dispatch_revoked"
				return auto, nil
			}
			projectCandidate(g, j, f)
			return auto, nil
		}
		if j.Evidence.Certificate == nil || j.Order.Candidate == nil || !j.Order.Delivery {
			f.StopReason = "proof_changed"
			return auto, nil
		}
		if s.mergeState == "queued" || s.mergeState == "verifying" || s.mergeState == "staged" {
			f.Live = s.mergeEnvelope != ""
			f.Candidate = !f.Live
			return auto, nil
		}
		f.Candidate = true
		// A failed verification never buys itself another verification
		// interval. A proven superseding head requires a fresh operation.
		if s.envelope == "" || s.mergeID != "" && (s.mergeState != "superseded_base" || s.mergeEnvelope == "" || !dispatch.ValidOID(s.observedOID)) {
			return auto, nil
		}
		auto.EnvelopeID, auto.Job = s.envelope, j
		auto.ExpectedOldOID = j.Order.Candidate.BaseOID
		if s.mergeID != "" {
			auto.ExpectedOldOID = s.observedOID
		}
		auto.EnvelopeRevision, auto.EnvelopeDigest = envelope.Revision, envelope.Digest
		auto.DeadlineMS, auto.VerifyMS = min(g.Limits.DeadlineMS, envelope.ExpiresMS), envelope.MaxPublishVerifyMS
		f.AutoPublish = envelope.AllowAutoMerge
		if f.AutoPublish {
			a, err := botAuthority(ctx, c, g.BotID)
			if err != nil {
				return auto, err
			}
			if !a.ExpiresAt.IsZero() {
				auto.DeadlineMS = min(auto.DeadlineMS, a.ExpiresAt.UnixMilli())
			}
		}
	}
	return auto, nil
}

// A withdrawn grant is not a Goal-wide veto. A replacement envelope can
// authorize new work, never retroactively publish its predecessor's result.
func projectContinuation(ctx context.Context, c *sql.Conn, g Goal, f *ReductionFacts, ms int64) error {
	var wasDelegated, manual bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_delegation_envelopes WHERE goal_id=?1 AND (state='active' OR revision>2)),
 EXISTS(SELECT 1 FROM bot_work_orders o JOIN bot_execution_grants a USING(order_id) WHERE o.goal_id=?1 AND o.envelope_id IS NULL AND a.state='active' AND a.expires_ms>?2
 AND (o.episode_id IS NULL OR o.episode_id=?3) AND NOT EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.order_id=o.order_id)),
 EXISTS(SELECT 1 FROM bot_dispatch_waits w JOIN bot_dispatches d USING(dispatch_id) WHERE d.goal_id=?1 AND d.episode_id=?3 AND w.state='ready')`, g.ID, ms, g.EpisodeID).Scan(&wasDelegated, &manual, &f.Unread)
	if err != nil {
		return err
	}
	if !wasDelegated && !manual {
		return nil
	}
	if !manual {
		_, err = activeEnvelope(ctx, c, g.ID, ms)
		if err != nil {
			if !publicationDenied(err) {
				return err
			}
			f.StopReason = "envelope_revoked"
			return nil
		}
	}
	f.StopReason = ""
	return nil
}

func projectCandidate(g Goal, j dispatch.Job, f *ReductionFacts) {
	e := j.Evidence
	f.SettledDecision, f.ResultReason = true, "acceptance_pending"
	f.CurrentValid = dispatchAcceptsGoal(g.Acceptance, *e, j.Order.BaselineAcceptance)
	switch g.Acceptance.Candidate.Mode {
	case "checks":
		if a := e.AcceptanceCertificate; a != nil {
			f.Criteria, f.CurrentBits = len(g.Acceptance.Candidate.AcceptanceChecks), int64(a.PassedBitmap)
			if !a.AllPassed(f.Criteria) && a.Matches(g.Acceptance.Candidate.BaseOID, g.Acceptance.Candidate.AcceptanceChecks) {
				f.CurrentValid = true
			}
		}
	case "report_keys":
		f.Criteria, f.CurrentBits = len(g.Acceptance.Candidate.RequiredKeys), int64(e.MatchedKeyBitmap)
	case "final_sha256":
		f.Criteria, f.CurrentBits = 1, 1
	}
}

func projectApplied(ctx context.Context, c *sql.Conn, g Goal, s publicationSlot, f *ReductionFacts) error {
	m, err := readMerge(ctx, c, s.mergeID)
	if err != nil {
		return err
	}
	if m.Reason != "" {
		f.StopReason = m.Reason
		return nil
	}
	if err = signedPublication(ctx, c, m, m.Job.Order.Issuer); err != nil {
		if !publicationDenied(err) {
			return err
		}
		f.StopReason = "proof_changed"
		return nil
	}
	p := m.Job.Order.Candidate
	if !g.Acceptance.Delivery || p == nil || m.Job.Evidence == nil || m.Job.Evidence.Certificate == nil ||
		m.Job.Evidence.Certificate.SubjectOID != m.SourceCommit || m.Job.Evidence.Certificate.TreeOID != m.SourceTree ||
		m.Job.Order.EpisodeID != g.EpisodeID || m.Job.Order.GoalID != g.ID || s.outcome != "succeeded" || s.reservation != "settled" ||
		!validIntegration(m, m.Job) || !digestRE.MatchString(m.EvidenceDigest) || m.Job.Order.Digest != dispatch.OrderDigest(m.Job.Order) {
		f.StopReason = "proof_changed"
		return nil
	}
	if outcome, _ := dispatch.Evaluate(m.Job, *m.Job.Evidence); outcome != "succeeded" {
		f.StopReason = "proof_changed"
		return nil
	}
	want := *g.Acceptance.Candidate
	want.BaseOID = p.BaseOID
	if !p.MatchesGoal(&want) {
		f.StopReason = "proof_changed"
		return nil
	}
	// Target's Synthesize refuses an unchanged tree even for the initial
	// publication. Compare prior managed trees as well, never just commit IDs.
	err = c.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=? AND state='applied' AND candidate_oid=? AND candidate_tree=?)`, g.ID, m.ExpectedOldOID, m.CandidateTree).Scan(&f.TreeChanged)
	if err != nil {
		return err
	}
	f.SettledDecision, f.ResultReason = true, "acceptance_pending"
	if a := m.AcceptanceCertificate; a != nil {
		f.Criteria, f.CurrentBits = len(want.AcceptanceChecks), int64(a.PassedBitmap)
		baseline := m.Job.Order.BaselineReview()
		f.CurrentValid = p.AllowPrePassingAcceptance || baseline != nil && baseline.Status == dispatch.BaselineNotGreen && baseline.BaseOID == p.BaseOID && baseline.CheckSetDigest == a.CheckSetDigest && baseline.ApprovalEpoch == a.ApprovalEpoch
	}
	return nil
}

func projectDrift(ctx context.Context, c *sql.Conn, g Goal, s publicationSlot, f *ReductionFacts, ms int64) error {
	j, err := readDispatch(ctx, c, s.dispatchID)
	if err != nil {
		return err
	}
	o, e := j.Order, j.Evidence
	if e == nil || e.Drift == nil || o.WorkUnitID == "" || o.ContractRev <= 0 || o.WorkUnitID != e.Drift.WorkUnitID || o.ContractRev != e.Drift.ContractRev || e.Digest != dispatch.EvidenceDigest(*e) || e.OrderDigest != o.Digest || o.Digest != dispatch.OrderDigest(o) {
		f.StopReason = "contract_drift"
		return nil
	}
	var previous int64
	err = c.QueryRowContext(ctx, `SELECT coalesce(max(o.contract_rev),0) FROM bot_work_orders o JOIN bot_dispatches d USING(order_id)
 WHERE d.goal_id=? AND d.episode_id=? AND o.work_unit_id=? AND d.dispatch_id<>? AND d.reason='contract_drift'`, g.ID, g.EpisodeID, o.WorkUnitID, j.ID).Scan(&previous)
	if err != nil {
		return err
	}
	// A report, repeated or not, is never an upgrade. Only a separately
	// approved, exact successor for the same work unit counts as progress.
	if previous == 0 {
		var next dispatch.Order
		err = scanOrder(c.QueryRowContext(ctx, `SELECT `+orderColumns+orderFrom+`WHERE o.work_unit_id=? AND o.goal_id=? AND o.episode_id=? AND o.contract_rev=? AND a.state='active' AND d.dispatch_id IS NULL`, o.WorkUnitID, g.ID, g.EpisodeID, o.ContractRev+1), &next)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err == nil && next.EnvelopeID == o.EnvelopeID && next.State == "authorized" {
			if _, err = checkDispatchOrder(ctx, c, next, g, ms); err != nil && !publicationDenied(err) {
				return err
			}
			f.DriftAdvanced = err == nil
		}
	}
	if !f.DriftAdvanced {
		f.StopReason = "contract_drift"
	}
	f.SettledDecision, f.ResultReason = true, "contract_drift"
	return nil
}

func alertValue(d Decision) any {
	if d.ReconcileEventRevision == 0 {
		return nil
	}
	return d.ReconcileEventRevision
}

func writeAlertGeneration(ctx context.Context, c *sql.Conn, g Goal, d Decision, ms int64) error {
	if g.ReconcileEventRevision == d.ReconcileEventRevision {
		return nil
	}
	return updateOne(ctx, c, `UPDATE goals SET reconcile_event_revision=?,revision=revision+1,updated_ms=? WHERE goal_id=? AND revision=?`, []any{alertValue(d), ms, g.ID, g.Revision})
}

func applyReduction(ctx context.Context, c *sql.Conn, g Goal, s publicationSlot, f ReductionFacts, d Decision, ms int64) error {
	state := d.State
	if dispatchWait(state) {
		state = "paused"
	}
	if d.State == g.State && d.Reason == g.Reason && d.DueMS == g.DueMS && d.ReconcileEventRevision == g.ReconcileEventRevision && !f.SettledDecision && !d.QueuePublication {
		return nil
	}
	if g.EpisodeID != "" && (d.Accepted || d.State == "blocked" || d.HighWater != f.HighWater || d.Stalls != f.Stalls) {
		episode := "active"
		if d.Accepted {
			episode = "settled"
		} else if d.State == "blocked" {
			episode = "blocked"
		}
		if _, err := c.ExecContext(ctx, `UPDATE goal_episodes SET state=?,high_water=?,stall_count=? WHERE goal_id=? AND episode_id=? AND state='active'`, episode, d.HighWater, d.Stalls, g.ID, g.EpisodeID); err != nil {
			return err
		}
		if d.Accepted && g.Mode == "watch" {
			if _, err := c.ExecContext(ctx, `UPDATE goal_events SET state='consumed' WHERE episode_id=? AND state='assigned'`, g.EpisodeID); err != nil {
				return err
			}
			g.EpisodeID = ""
		}
	}
	if s.dispatchID != "" && !dispatchWait(d.State) && s.reservation != "held" && s.reservation != "conditional" {
		wait := "closed"
		if d.State == "ready" {
			wait = "ready"
		}
		if err := updateOne(ctx, c, `UPDATE bot_dispatch_waits SET state=?,decision=? WHERE dispatch_id=? AND state='waiting'`, []any{wait, d.State, s.dispatchID}); err != nil {
			return err
		}
	}
	if d.State == "waiting_dispatch" && s.reservation == "held" && s.generation == g.Revision {
		// C still fences the sole live owner with the Goal revision. Only the
		// matching generation follows an alert-only change, never a stale wait.
		if err := updateOne(ctx, c, `UPDATE bot_dispatch_waits SET generation=? WHERE dispatch_id=? AND state='waiting' AND generation=?`, []any{g.Revision + 1, s.dispatchID, g.Revision}); err != nil {
			return err
		}
	}
	var due any
	if d.State == "ready" {
		due = d.DueMS
	}
	return updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,due_ms=?,reconcile_event_revision=?,episode_id=?,revision=revision+1,updated_ms=? WHERE goal_id=? AND revision=? AND active_attempt IS NULL AND desired='active'`, []any{state, d.Reason, due, alertValue(d), nullString(g.EpisodeID), ms, g.ID, g.Revision})
}
