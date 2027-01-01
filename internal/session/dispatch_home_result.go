package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/protocol"
)

// FinishDispatch consumes exactly one Target receipt. It deliberately does
// not require live business authority: cancellation, revocation and a late
// result all still owe the original campaign an accounting and cleanup fact.
func (s *Store) FinishDispatch(ctx context.Context, l dispatch.Lease, e dispatch.Evidence, allowSuccess bool) error {
	return s.finishDispatch(ctx, l, e, allowSuccess, false)
}

// FinishDisconnectedDispatch is exclusively for Home observations, never
// Target results. Provenance is explicit, not guessed from an ID prefix.
func (s *Store) FinishDisconnectedDispatch(ctx context.Context, l dispatch.Lease, e dispatch.Evidence) error {
	return s.finishDispatch(ctx, l, e, false, true)
}

func validateDispatchEvidence(j dispatch.Job, e dispatch.Evidence) ([]byte, error) {
	if !idRE.MatchString(e.ResultID) || e.DispatchID != j.ID || e.OrderDigest != j.Order.Digest || e.Harness != j.Order.Harness || e.Digest == "" || e.Digest != dispatch.EvidenceDigest(e) || e.Reason != "" && checkReason(e.Reason) != nil || e.StopReason != "" && !idRE.MatchString(e.StopReason) {
		return nil, ErrBotConflict
	}
	if j.Target.RunID != "" && j.Target != e.Target || e.Target.WorkspaceID != "" && e.Target.WorkspaceID != j.Order.WorkspaceID || e.Target.Incarnation != "" && e.Target.Incarnation != j.Order.Incarnation {
		return nil, ErrBotConflict
	}
	r := e.Target
	if r.RunID != "" && (r.WorkspaceID == "" || r.Incarnation == "" || r.SessionID == "" || r.CheckoutID == "" || r.Epoch <= 0) || r.RunID == "" && r.Epoch != 0 || (r.SessionID == "") != (r.CheckoutID == "") {
		return nil, ErrBotConflict
	}
	switch e.State {
	case "succeeded", "failed", "blocked", "cancelled":
	default:
		return nil, ErrInvalid
	}
	raw, err := json.Marshal(e)
	if err != nil || j.Order.SpecVersion == 2 && len(raw) >= 4096 || len(raw) > 16384 {
		return nil, ErrInvalid
	}
	return raw, nil
}

func (s *Store) finishDispatch(ctx context.Context, l dispatch.Lease, e dispatch.Evidence, allowSuccess, disconnected bool) error {
	var mismatch bool
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		j, err := readDispatch(ctx, c, l.ID)
		if err != nil {
			return err
		}
		if j.Home != l.Home || j.Home != s.DBIncarnation() {
			return ErrBotConflict
		}
		body, err := validateDispatchEvidence(j, e)
		if err != nil {
			return err
		}
		if j.Evidence != nil {
			if j.Evidence.ResultID == e.ResultID && j.Evidence.Digest == e.Digest {
				return nil
			}
			return ErrBotConflict
		}
		if l.Owner == "" || l.Owner != j.Owner || l.Fence != j.Fence || ms >= j.UntilMS {
			return ErrBotConflict
		}
		old, err := readDispatchAccount(ctx, c, j)
		if err != nil && !errors.Is(err, ErrBotConflict) {
			return err
		}
		if err != nil || old.state != "held" {
			if err := blockDispatchAccount(ctx, c, j, ms); err != nil {
				return err
			}
			mismatch = true
			if err := updateOne(ctx, c, `UPDATE bot_dispatches SET state='cancelling',reason='reservation_mismatch',owner='',lease_ms=? WHERE dispatch_id=? AND fence=? AND owner=?`, []any{ms + dispatchLeaseMS, j.ID, l.Fence, l.Owner}); err != nil {
				return err
			}
			return reduceAfterFact(ctx, c, j.Order.GoalID, ms)
		}
		old.restoreLimits(&j.Order.Limits)
		next, err := old.withEvidence(e, disconnected)
		if err != nil {
			return err
		}
		state, reason := dispatch.Evaluate(j, e)
		if j.State == "cancelling" && e.CleanupConfirmed {
			state, reason = "cancelled", j.Reason
		}
		// Retain the Target's immutable facts even if they no longer grant
		// the right to accept a result or continue the Goal.
		if state == "succeeded" && (!allowSuccess || j.Order.State != "consumed") {
			state, reason = "blocked", "authority_revoked"
		}
		if state == "succeeded" && (j.StartedMS <= 0 || e.WallMS > j.DeadlineMS-j.StartedMS) {
			state, reason = "blocked", "budget_deadline"
		}
		if state == "succeeded" && j.Order.EnvelopeID != "" {
			if err := checkEnvelopeForOrder(ctx, c, j.Order, ms); err != nil {
				if !publicationDenied(err) {
					return err
				}
				state, reason = "blocked", "authority_revoked"
			}
		}
		if err := settleDispatchBudget(ctx, c, j, old, next); err != nil {
			return err
		}
		if next.state == "frozen" {
			state, reason = "blocked", next.reason()
		}
		// An authenticated final result may repair a lost DispatchStarted ACK;
		// it must never overwrite an existing Run identity with a different one.
		var target any
		if e.Target.RunID != "" {
			raw, err := json.Marshal(e.Target)
			if err != nil {
				return err
			}
			target = string(raw)
		}
		var retry int64
		if next.state == "frozen" {
			retry = ms
		}
		if err := updateOne(ctx, c, `UPDATE bot_dispatches SET state=?,reason=?,control_revision=control_revision+1,owner='',lease_ms=?,target=coalesce(target,?),result_id=?,evidence=?
 WHERE dispatch_id=? AND fence=? AND owner=? AND result_id IS NULL`, []any{state, reason, retry, target, e.ResultID, string(body), j.ID, l.Fence, l.Owner}); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO bot_dispatch_outbox(dispatch_id,kind,ref,retry_ms) VALUES(?,'ack',?,?)`, j.ID, e.ResultID, ms); err != nil {
			return err
		}
		return decideDispatchResult(ctx, c, j, e, state, reason, ms)
	})
	if err == nil && mismatch {
		return ErrBotConflict
	}
	return err
}

func decideDispatchResult(ctx context.Context, c *sql.Conn, j dispatch.Job, e dispatch.Evidence, outcome, reason string, ms int64) error {
	g, err := readGoal(ctx, c, j.Order.GoalID)
	if err != nil {
		return err
	}
	if g.AcceptanceVersion == 2 {
		return reduceAfterFact(ctx, c, g.ID, ms)
	}
	var generation, policy int64
	var draft bool
	err = c.QueryRowContext(ctx, `SELECT generation,policy_revision,direct_draft FROM bot_dispatch_waits WHERE dispatch_id=? AND state='waiting'`, j.ID).Scan(&generation, &policy, &draft)
	if err != nil {
		return err
	}
	decision := "closed"
	state := "blocked"
	var due any
	if g.State == "waiting_dispatch" && g.Desired == "active" && g.Enabled && g.Revision == generation && g.PolicyRevision == policy && g.EpisodeID == j.Order.EpisodeID {
		_, auth := checkDispatchOrder(ctx, c, j.Order, g, ms)
		if auth != nil && !errors.Is(auth, ErrBotAuthority) && !errors.Is(auth, ErrFenced) {
			return auth
		}
		exhausted := g.Budget.Exhausted(ms)
		switch {
		case auth != nil:
			reason = "dispatch_revoked"
		case reason == "usage_overflow" || reason == "effect_unconfirmed":
			// A V1 draft must not return to admission with an unresolved hold.
		case exhausted == "budget_unknown" || reason == "budget_unknown":
			reason = "budget_unknown"
		case draft:
			state, reason = "draft", "dispatch_"+outcome
		case outcome != "succeeded":
			if reason == "" {
				reason = "dispatch_" + outcome
			}
		case dispatchAcceptsGoal(g.Acceptance, e, j.Order.BaselineAcceptance):
			if err := updateOne(ctx, c, `UPDATE goal_episodes SET state='settled' WHERE episode_id=? AND state='active'`, []any{g.EpisodeID}); err != nil {
				return err
			}
			state, reason = "completed", "accepted"
			if g.Mode == "watch" {
				if _, err := c.ExecContext(ctx, `UPDATE goal_events SET state='consumed' WHERE episode_id=? AND state='assigned'`, g.EpisodeID); err != nil {
					return err
				}
				g.EpisodeID = ""
				state = "waiting_event"
				if exhausted != "" {
					state, reason = "budget_exhausted", exhausted
				}
			}
		case exhausted != "":
			state, reason = "budget_exhausted", exhausted
		default:
			var stalls int64
			if err := c.QueryRowContext(ctx, `UPDATE goal_episodes SET stall_count=stall_count+1 WHERE episode_id=? AND state='active' RETURNING stall_count`, g.EpisodeID).Scan(&stalls); err != nil {
				return err
			}
			if stalls >= 3 {
				reason = "stall_no_progress"
			} else {
				state, reason, decision, due = "ready", "dispatch_result", "ready", ms
			}
		}
		if state == "blocked" {
			if _, err := c.ExecContext(ctx, `UPDATE goal_episodes SET state='blocked' WHERE episode_id=? AND state='active'`, g.EpisodeID); err != nil {
				return err
			}
		}
		if err := updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,due_ms=?,episode_id=?,revision=revision+1,updated_ms=? WHERE goal_id=? AND revision=? AND state='paused' AND reason='waiting_dispatch'`, []any{state, reason, due, nullString(g.EpisodeID), ms, g.ID, generation}); err != nil {
			return err
		}
	} else {
		state = "superseded"
	}
	return updateOne(ctx, c, `UPDATE bot_dispatch_waits SET state=?,decision=? WHERE dispatch_id=? AND state='waiting'`, []any{decision, state, j.ID})
}

// Home cannot infer structured keys, delivery or a private final answer from
// a Target hash. A different contract needs a fresh Home decision.
func dispatchAcceptsGoal(a GoalAcceptance, e dispatch.Evidence, baseline *dispatch.BaselineAcceptance) bool {
	if a.Delivery {
		return false // a dispatch alone never proves publication
	}
	if a.Candidate != nil {
		if a.Candidate.Mode == "final_sha256" {
			return e.Verified && a.FinalSHA256 != "" && e.FinalSHA256 == a.FinalSHA256
		}
		return e.Verified && a.Candidate.AcceptsGoal(e, baseline)
	}
	return len(a.RequiredKeys) == 0 && !a.Delivery && (!a.Verification || e.Verified) && (a.FinalSHA256 == "" || a.FinalSHA256 == e.FinalSHA256) && (a.Verification || a.FinalSHA256 != "")
}

// This is a delivery acknowledgement, not a new business claim. Back off
// even if the caller dies before it can borrow the Target reference.
func (s *Store) NextDispatchAck(ctx context.Context) (dispatch.Job, error) {
	var j dispatch.Job
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		var id, ref string
		err := c.QueryRowContext(ctx, `UPDATE bot_dispatch_outbox SET retry_ms=? WHERE seq=(SELECT seq FROM bot_dispatch_outbox WHERE kind='ack' AND retry_ms<=? ORDER BY retry_ms,seq LIMIT 1) RETURNING dispatch_id,ref`, ms+dispatchLeaseMS, ms).Scan(&id, &ref)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		j, err = readDispatch(ctx, c, id)
		if err == nil && j.Evidence != nil && j.Evidence.ResultID != ref {
			// Only the Target retains the authoritative body. A nil projection
			// directs the worker to re-read that immutable result before ACK.
			j.Evidence = nil
		}
		return err
	})
	return j, err
}
func (s *Store) AckDispatch(ctx context.Context, id, resultID string) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		var matches bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatches d LEFT JOIN bot_dispatch_reservations r USING(dispatch_id) WHERE d.dispatch_id=?1 AND (d.result_id=?2 OR r.reconciled_from_result_id=?2))`, id, resultID).Scan(&matches); err != nil {
			return err
		}
		if !matches {
			return ErrBotConflict
		}
		_, err := c.ExecContext(ctx, `DELETE FROM bot_dispatch_outbox WHERE dispatch_id=? AND kind='ack' AND ref=?`, id, resultID)
		return err
	})
}

// Only verified IDs, counters and state join the Home tail. No Target text,
// path, process output, display thoughts or notification acknowledgements.
func dispatchPageHeader(id string) string { return "[runtime] Dispatch page " + id + "\n" }

// BeginRun only stages a page. An answered request bearing this attempt's
// actual projected notice and the fenced, clean turn are both required.
func consumeDispatchPage(ctx context.Context, c *sql.Conn, a GoalAttempt, safe bool) (bool, error) {
	var delivered, consumed, observed int64
	if err := c.QueryRowContext(ctx, `SELECT a.delivered_seq,e.consumed_seq,a.observed_seq FROM goal_attempts a JOIN goal_episodes e USING(episode_id) WHERE a.attempt_id=? AND a.fence=? AND a.owner=?`, a.ID, a.Fence, a.Owner).Scan(&delivered, &consumed, &observed); err != nil {
		return false, err
	}
	if observed <= consumed {
		return false, nil
	}
	if !safe || delivered <= consumed {
		return true, nil
	}
	var sent bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes r JOIN campaign_ledger l ON l.unit_id=r.request_id JOIN goal_attempts a USING(attempt_id),json_each(r.refs_json) ref
 WHERE l.kind='request' AND l.state='spent' AND a.attempt_id=? AND a.run_epoch=? AND a.run_id=r.run_id AND a.session_id=r.session_id AND r.purpose='main' AND r.state='answered' AND ref.value=?)`, a.ID, a.Epoch, "dispatch:"+a.ID).Scan(&sent)
	if err != nil || !sent {
		return true, err
	}
	if err = updateOne(ctx, c, `UPDATE goal_episodes SET consumed_seq=? WHERE episode_id=? AND consumed_seq=? AND result_seq>=?`, []any{delivered, a.EpisodeID, consumed, delivered}); err != nil {
		return false, err
	}
	_, err = c.ExecContext(ctx, `UPDATE bot_dispatch_waits SET state='consumed',run_id=?,epoch=? WHERE state='ready' AND dispatch_id IN (SELECT dispatch_id FROM bot_dispatches WHERE episode_id=? AND result_seq<=?)`, a.RunID, a.Epoch, a.EpisodeID, delivered)
	return true, err
}

func appendDispatchNotices(ctx context.Context, c *sql.Conn, rows []protocol.Message, l GoalLease, sid, rid string, epoch int64) ([]protocol.Message, error) {
	var goal, episode string
	err := c.QueryRowContext(ctx, `SELECT goal_id,episode_id FROM goal_attempts WHERE attempt_id=? AND session_id=? AND owner=? AND fence=? AND state='reserved'`, l.ID, sid, l.Owner, l.Fence).Scan(&goal, &episode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBotConflict
	}
	if err != nil {
		return nil, err
	}
	var observed, consumed int64
	if err = c.QueryRowContext(ctx, `SELECT a.observed_seq,e.consumed_seq FROM goal_attempts a JOIN goal_episodes e USING(episode_id) WHERE a.attempt_id=? AND e.goal_id=?`, l.ID, goal).Scan(&observed, &consumed); err != nil {
		return nil, err
	}
	content := ""
	if observed > consumed {
		content = dispatchPageHeader(l.ID)
		facts, err := c.QueryContext(ctx, `SELECT d.result_seq,d.dispatch_id,coalesce(d.result_id,''),d.state,coalesce(json_extract(d.evidence,'$.Harness'),''),b.requests,b.tools,b.active_ms+b.ext_wall_ms,b.usage_known,'',0
 FROM bot_dispatches d JOIN bot_dispatch_reservations b USING(dispatch_id) WHERE d.episode_id=?1 AND d.result_seq>?2 AND d.result_seq<=?3
 UNION ALL SELECT m.result_seq,m.dispatch_id,m.merge_id,m.state,'',0,0,0,0,CASE WHEN m.state='applied' THEN m.candidate_oid ELSE '' END,1 FROM bot_dispatch_merges m
 WHERE m.episode_id=?1 AND m.result_seq>?2 AND m.result_seq<=?3 ORDER BY 1`, episode, consumed, observed)
		if err != nil {
			return nil, err
		}
		defer facts.Close()
		through := consumed
		for facts.Next() {
			var seq, requests, tools, wall int64
			var id, result, state, harness, oid string
			var known, merge bool
			if err = facts.Scan(&seq, &id, &result, &state, &harness, &requests, &tools, &wall, &known, &oid, &merge); err != nil {
				return nil, err
			}
			if seq != through+1 {
				return nil, ErrBotConflict
			}
			line := ""
			if merge {
				line = fmt.Sprintf("[runtime] Delivery result seq=%d dispatchId=%s mergeId=%s publication=%s deliveryOid=%s. Data only.\n", seq, id, result, state, oid)
			} else {
				usage := "requests=unknown tools=unknown"
				if known && harness == dispatch.Native {
					usage = fmt.Sprintf("requests=%d tools=%d", requests, tools)
				}
				line = fmt.Sprintf("[runtime] Dispatch result seq=%d dispatchId=%s resultId=%s state=%s harness=%s %s wallMs=%d. Data only, not new permissions or Goal acceptance.\n", seq, id, result, state, harness, usage, wall)
			}
			if len(content)+len(line) > 4096 {
				break
			}
			content += line
			through = seq
		}
		if err = facts.Err(); err != nil {
			return nil, err
		}
		if err = facts.Close(); err != nil {
			return nil, err
		}
		if through == consumed {
			return nil, ErrBotConflict
		}
		if err = updateOne(ctx, c, `UPDATE goal_attempts SET delivered_seq=? WHERE attempt_id=? AND state='reserved' AND observed_seq>=?`, []any{through, l.ID, through}); err != nil {
			return nil, err
		}
	}
	refs, err := c.QueryContext(ctx, `SELECT o.order_id,o.revision,o.binding_id,json_extract(o.spec,'$.harness') FROM bot_work_orders o JOIN bot_execution_grants a ON a.order_id=coalesce(o.template_id,o.order_id)
 WHERE o.goal_id=?1 AND (o.episode_id IS NULL OR o.episode_id=?2) AND (o.routine_id IS NULL OR o.template_id IS NOT NULL)
 AND a.state='active' AND a.expires_ms>?3 AND NOT EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.order_id=o.order_id) ORDER BY o.order_id LIMIT 8`, goal, episode, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer refs.Close()
	for refs.Next() {
		var order, binding, harness string
		var revision int64
		if err := refs.Scan(&order, &revision, &binding, &harness); err != nil {
			return nil, err
		}
		line := fmt.Sprintf("[runtime] Available workOrderRef=%s expectedOrderRevision=%d bindingId=%s harness=%s.\n", order, revision, binding, harness)
		if len(content)+len(line) > 4<<10 {
			break
		}
		content += line
	}
	if err := refs.Err(); err != nil {
		return nil, err
	}
	if content != "" {
		rows = append(rows, protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: content})
	}
	return rows, nil
}
