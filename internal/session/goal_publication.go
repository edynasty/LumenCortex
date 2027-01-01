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

// Recovery and ordinary mutations use the same single-slot reduction. The
// waiting row is the consumption fence: a closed result cannot be counted as a
// second decision, even after a SQL trigger wakes the Goal during settlement.
func recoverPublicationWaits(ctx context.Context, c *sql.Conn, botID string, ms int64) error {
	rows, err := c.QueryContext(ctx, `SELECT goal_id FROM goals WHERE bot_id=? AND active_attempt IS NULL AND desired='active'
 AND ((state='ready' AND reason='reduce_pending') OR (state='paused' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile')))`, botID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := reducePublication(ctx, c, id, ms); err != nil {
			return err
		}
	}
	return nil
}

type publicationSlot struct {
	dispatchID, outcome, reason, grant, reservation, decision, mergeID, mergeState, mergeReason string
	policy                                                                                      int64
	draft                                                                                       bool
}

func reducePublication(ctx context.Context, c *sql.Conn, id string, ms int64) error {
	g, err := readGoal(ctx, c, id)
	if err != nil {
		return err
	}
	if g.ActiveAttempt != "" || g.Desired != "active" || !(dispatchWait(g.State) || g.State == "ready" && g.Reason == "reduce_pending") {
		return nil
	}
	var slot publicationSlot
	err = c.QueryRowContext(ctx, `SELECT d.dispatch_id,d.state,d.reason,a.state,r.state,w.decision,w.policy_revision,w.direct_draft,coalesce(m.merge_id,''),coalesce(m.state,''),coalesce(m.reason,'')
 FROM bot_dispatches d JOIN bot_dispatch_waits w USING(dispatch_id) JOIN bot_execution_grants a USING(grant_id)
 JOIN bot_dispatch_reservations r USING(dispatch_id)
 LEFT JOIN bot_dispatch_merges m ON m.rowid=(SELECT rowid FROM bot_dispatch_merges WHERE dispatch_id=d.dispatch_id ORDER BY rowid DESC LIMIT 1)
 WHERE d.goal_id=? AND d.episode_id=? AND w.state='waiting' ORDER BY d.rowid DESC LIMIT 1`, g.ID, g.EpisodeID).Scan(
		&slot.dispatchID, &slot.outcome, &slot.reason, &slot.grant, &slot.reservation, &slot.decision, &slot.policy, &slot.draft, &slot.mergeID, &slot.mergeState, &slot.mergeReason)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	state, reason := "blocked", "dispatch_revoked"
	switch {
	case slot.dispatchID == "":
		// No live producer. Never leave a lost pre-upgrade wait runnable.
	case slot.mergeState == "issuing" || slot.mergeState == "outcome_unknown":
		// A revoked business authorization cannot tell us what Git did.
		state, reason = "paused", "waiting_reconcile"
	case slot.decision == "source_fenced" || slot.mergeReason == "source_fenced":
		reason = "source_fenced"
	case slot.grant != "active" || !g.Enabled || slot.policy != g.PolicyRevision:
	case slot.mergeState == "cancelled" && slot.mergeReason == "proof_changed":
		state, reason = "paused", "waiting_publish"
	case slot.reservation == "held" && (slot.outcome == "queued" || slot.outcome == "admitting" || slot.outcome == "running" || slot.outcome == "reconciling" || slot.outcome == "cancelling"):
		state, reason = "paused", "waiting_dispatch"
	case slot.reservation == "frozen" || g.Budget.Exhausted(ms) == "budget_unknown":
		state, reason = "paused", "waiting_reconcile"
	case !g.Acceptance.Delivery || g.AcceptanceVersion != 2:
	case slot.outcome != "succeeded":
		reason = slot.reason
		if reason == "" {
			reason = "dispatch_" + slot.outcome
		}
	case ms >= g.Limits.DeadlineMS:
		state, reason = "budget_exhausted", "budget_deadline"
	default:
		if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
			if !errors.Is(err, ErrBotAuthority) {
				return err
			}
			break
		}
		if slot.decision == "owner_rejected" || slot.mergeState == "applied" || slot.mergeState == "cancelled" || slot.mergeState == "no_change" {
			state, reason, err = consumePublication(ctx, c, g, slot, ms)
			if err != nil {
				return err
			}
		} else {
			// A failed integration or superseded base needs a *new* approval.
			// Neither spends a model turn nor closes the original candidate.
			state, reason = "paused", "waiting_publish"
		}
	}
	if state == "paused" && g.State == reason {
		return nil
	}
	if state == "blocked" {
		if _, err := c.ExecContext(ctx, `UPDATE goal_episodes SET state='blocked' WHERE goal_id=? AND episode_id=? AND state='active'`, g.ID, g.EpisodeID); err != nil {
			return err
		}
	}
	var due any
	if state == "ready" {
		due = ms
	}
	if err := updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,due_ms=?,revision=revision+1,updated_ms=? WHERE goal_id=? AND revision=? AND active_attempt IS NULL AND desired='active'`, []any{state, reason, due, ms, g.ID, g.Revision}); err != nil {
		return err
	}
	if state == "paused" && reason == "waiting_reconcile" && slot.reservation == "frozen" {
		return publicationAlert(ctx, c, g.ID)
	}
	// A live cancellation still owes a final Target result and accounting.
	if state == "paused" || slot.dispatchID == "" || slot.reservation == "held" {
		return nil
	}
	decision := "closed"
	if state == "ready" {
		decision = "ready"
	}
	return updateOne(ctx, c, `UPDATE bot_dispatch_waits SET state=?,decision=? WHERE dispatch_id=? AND state='waiting'`, []any{decision, state, slot.dispatchID})
}

func publicationAlert(ctx context.Context, c *sql.Conn, id string) error {
	_, err := c.ExecContext(ctx, `INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',goal_id,revision,'goal.reconciliation_required',bot_id,authority_revision,binding_id,control_session_id,goal_id FROM goals
 WHERE goal_id=? AND reason<>'session_fenced' AND objective<>'' ON CONFLICT(source_kind,source_id,source_revision,event_type) DO NOTHING`, id)
	return err
}

func consumePublication(ctx context.Context, c *sql.Conn, g Goal, slot publicationSlot, ms int64) (string, string, error) {
	var bits uint32
	var accepted, changed bool
	reason := "publication_rejected"
	if slot.mergeState == "applied" {
		m, err := readMerge(ctx, c, slot.mergeID)
		if err != nil {
			return "", "", err
		}
		if m.Reason != "" {
			// Preserve the physical outcome without promoting a retracted
			// source or a superseded verification policy to Goal success.
			return "blocked", m.Reason, nil
		}
		if !validIntegration(m, m.Job) || !digestRE.MatchString(m.EvidenceDigest) {
			return "blocked", "proof_changed", nil
		}
		changed, reason = true, "acceptance_pending"
		if a := m.AcceptanceCertificate; a != nil {
			bits = a.PassedBitmap
			contract := m.Job.Order.Candidate
			baseline := m.Job.Order.BaselineReview()
			accepted = a.AllPassed(len(contract.AcceptanceChecks)) && (contract.AllowPrePassingAcceptance ||
				baseline != nil && baseline.Status == dispatch.BaselineNotGreen && baseline.BaseOID == contract.BaseOID &&
					baseline.CheckSetDigest == a.CheckSetDigest && baseline.ApprovalEpoch == a.ApprovalEpoch)
		}
	} else if slot.mergeState == "no_change" {
		reason = "no_change"
	}
	var stalls int64
	err := c.QueryRowContext(ctx, `UPDATE goal_episodes SET stall_count=CASE WHEN ?1 OR (?2 & ~high_water)<>0 THEN 0 ELSE stall_count+1 END,
 high_water=high_water | ?2,state=CASE WHEN ?3 THEN 'settled' ELSE state END
 WHERE goal_id=?4 AND episode_id=?5 AND state='active' RETURNING stall_count`, changed, int64(bits), accepted, g.ID, g.EpisodeID).Scan(&stalls)
	if err != nil {
		return "", "", err
	}
	if accepted {
		return "completed", "accepted", nil
	}
	if stalls >= 3 {
		return "blocked", "stall_no_progress", nil
	}
	if exhausted := g.Budget.Exhausted(ms); exhausted != "" {
		return "budget_exhausted", exhausted, nil
	}
	if slot.draft {
		return "draft", reason, nil
	}
	return "ready", "dispatch_result", nil
}
