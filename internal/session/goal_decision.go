package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// Each bit denotes one Owner-specified criterion, never an observation of
// activity. Only the current receipt can pass; history is for progress only.
func goalEvidence(a GoalAcceptance, final string, verified, delivered bool) (int64, bool) {
	if a.Candidate != nil {
		return 0, false // a controller reply is neither a signed Target result nor a publication
	}
	var bits, want int64
	record := func(ok bool) {
		want = want<<1 | 1
		bits <<= 1
		if ok {
			bits |= 1
		}
	}
	if a.Verification {
		record(verified)
	}
	if a.Delivery {
		record(delivered)
	}
	if a.FinalSHA256 != "" {
		record("sha256:"+sha256SumHex(final) == a.FinalSHA256)
	}
	if len(a.RequiredKeys) > 0 {
		// A bounded JSON report with unique keys and nonempty string values.
		// No fuzzy substring search, Markdown stripping or model interpretation.
		report := goalReport(final)
		for _, k := range a.RequiredKeys {
			record(strings.TrimSpace(report[k]) != "")
		}
	}
	return bits, want != 0 && bits == want
}

func goalReport(final string) map[string]string {
	if len(final) > 65536 {
		return nil
	}
	d := json.NewDecoder(strings.NewReader(final))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	fields := make(map[string]string)
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil
		}
		key, ok := k.(string)
		if !ok {
			return nil
		}
		if _, dup := fields[key]; dup {
			return nil
		}
		value, err := d.Token()
		v, ok := value.(string)
		if err != nil || !ok || strings.TrimSpace(v) == "" {
			return nil
		}
		fields[key] = v
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return fields
}

type goalFacts struct {
	status, block string
	bits          int64
	passed        bool
	stoppedMS     int64
}

// Read exactly the admitted Run, without trusting supervisor success or a
// session's newest answer from another epoch. No reasoning column is read.
func goalRunFacts(ctx context.Context, c *sql.Conn, g Goal, a GoalAttempt) (goalFacts, error) {
	var f goalFacts
	if a.RunID == "" {
		return f, nil
	}
	var final, stopped string
	var completed, verified, delivered, confirmed, fenced bool
	err := c.QueryRowContext(ctx, `SELECT s.status,coalesce(s.final,''),coalesce(o.task_completed,0),coalesce(o.verification_passed,0),coalesce(o.delivery_succeeded,0),
 coalesce(json_extract(o.facts_json,'$.status')=s.status AND (s.status!='completed' OR json_extract(o.facts_json,'$.clean')=1),0),
 EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref IN (s.id,?)),
 CASE WHEN s.status IN ('completed','failed','waiting_gate') OR
  (s.status='interrupted' AND coalesce(json_extract(s.error_json,'$.kind'),'')!=?) THEN s.updated_at ELSE '' END
 FROM sessions s LEFT JOIN session_run_outcomes o ON o.session_id=s.id AND o.run_epoch=s.run_epoch AND o.run_id=s.current_run_id
 WHERE s.id=? AND s.current_run_id=? AND s.run_epoch=?`, g.ControlSessionID, KindStaleRunRecovered, a.SessionID, a.RunID, a.Epoch).Scan(&f.status, &final, &completed, &verified, &delivered, &confirmed, &fenced, &stopped)
	if errors.Is(err, sql.ErrNoRows) {
		f.block = "run_unconfirmed"
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if f.status == "running" {
		return f, ErrBotBusy
	}
	// A synthetic recovery interruption is not proof of when work stopped.
	if stopped != "" {
		f.stoppedMS = parseTime(stopped).UnixMilli()
	}
	if fenced {
		f.block = "session_fenced"
		return f, nil
	}
	clean, err := outcomeSettled(ctx, c, RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}, -1)
	if err != nil {
		return f, err
	}
	switch {
	case !clean:
		f.block = "unsettled_work"
	case f.status == "waiting_gate":
		f.block = "waiting_gate"
	case !confirmed:
		f.block = "run_outcome_missing"
	case f.status == "completed" && completed:
		f.bits, f.passed = goalEvidence(g.Acceptance, final, verified, delivered)
	case f.status == "interrupted":
		f.block = "run_interrupted"
	case f.status != "failed":
		f.block = "run_unconfirmed"
	}
	return f, nil
}

// SettleGoal is the only live worker decision point. All consumption,
// evidence, stall high-water and the next wake commit together, including on
// cancellation. Expiry is not a new owner's permission to replay.
func (s *Store) SettleGoal(ctx context.Context, l GoalLease, reason string) error {
	if reason != "" && checkReason(reason) != nil {
		return ErrInvalid
	}
	return s.writeTx(ctx, func(c *sql.Conn) error { return finishGoal(ctx, c, l, reason, false, time.Now().UnixMilli()) })
}

func finishGoal(ctx context.Context, c *sql.Conn, l GoalLease, reason string, recovering bool, ms int64) error {
	a, err := readAttempt(ctx, c, l.ID)
	if err != nil {
		return err
	}
	if a.Lease() != l {
		return ErrBotConflict
	}
	if a.State == "settled" {
		return nil
	}
	g, err := readGoal(ctx, c, a.GoalID)
	if err != nil {
		return err
	}
	if g.ActiveAttempt != a.ID || g.Fence != l.Fence || (!recovering && a.LeaseMS <= ms) {
		return ErrBotConflict
	}
	f, err := goalRunFacts(ctx, c, g, a)
	if err != nil {
		return err
	}
	if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); errors.Is(err, ErrBotAuthority) {
		reason = "authority_revoked"
	} else if err != nil {
		return err
	}
	if g.Desired == "active" {
		// Recheck today's grant, scope and fences. Its admission deadline
		// applies to the work, not to the time an exclusive opener settles it.
		if _, err := admittedRoutine(ctx, c, g, a.StartedMS); errors.Is(err, ErrBotAuthority) {
			reason = "routine_revoked"
		} else if errors.Is(err, ErrFenced) {
			reason = "session_fenced"
		} else if err != nil {
			return err
		}
		if f.passed && (f.stoppedMS < a.StartedMS || f.stoppedMS >= a.DeadlineMS) {
			f.passed, f.bits, f.block = false, 0, "run_outside_deadline"
		}
	}
	if g.Mode == "watch" && g.BindingID == "" && !isRoutineTimer(g) && checkWatchSource(ctx, c, g) != nil {
		reason = "event_source_changed"
	}
	if g.Reason != "" {
		reason = g.Reason
	}
	unresolved, err := inspectGoalEffects(ctx, c, a)
	if err != nil {
		return err
	}
	if unresolved && reason == "" {
		reason = "effect_outcome_unknown"
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	var cardStop int64
	if f.status == "interrupted" && reason == "" && g.Desired == "active" && g.Enabled {
		cardStop, err = cardStopEvidence(ctx, c, owner, recovering)
		if err != nil {
			return err
		}
	}
	end := ms
	if recovering {
		end = f.stoppedMS
		if end == 0 {
			// Only a proven, final committed card can time a stale interruption.
			end = cardStop
		}
	}
	b, err := settleCampaign(ctx, c, g, a, end)
	if err != nil {
		return err
	}
	var high, stalls int64
	if err := c.QueryRowContext(ctx, `SELECT high_water,stall_count FROM goal_episodes WHERE episode_id=? AND state='active'`, a.EpisodeID).Scan(&high, &stalls); err != nil {
		return err
	}
	if g.AcceptanceVersion == 1 {
		if f.bits&^high != 0 {
			stalls = 0
			high |= f.bits
		} else if a.RunID != "" && reason == "" && g.Desired == "active" && f.block == "" {
			stalls++
		}
	}
	exhausted := b.Exhausted(ms)
	var card string
	if a.RunID != "" {
		card, err = publishCard(ctx, c, owner, cardStop > 0 && exhausted != "budget_unknown")
		if err != nil {
			return err
		}
	}
	// The campaign and Routine rows now contain this Attempt's charge. End
	// its reservation before promoting the conditional dispatch, in the same
	// writer transaction. No later admission can spend this Attempt again.
	if err := updateOne(ctx, c, `UPDATE goal_attempts SET state='settled',settled_ms=? WHERE attempt_id=? AND owner=? AND fence=? AND state<>'settled'`, []any{ms, a.ID, l.Owner, l.Fence}); err != nil {
		return err
	}
	g.Budget = b
	handoff, err := settleStagedDispatch(ctx, c, g, a, reason == "" && g.Desired == "active" && g.Enabled && card == "" && f.status == "interrupted" && f.block == "run_interrupted" && f.stoppedMS >= a.StartedMS && f.stoppedMS < a.DeadlineMS, ms)
	if err != nil {
		return err
	}
	// Consume only a prefix proved visible in an answered physical request.
	page, err := consumeDispatchPage(ctx, c, a, reason == "" && !unresolved && g.Desired == "active" && g.Enabled && (f.status == "completed" && f.block == "" || handoff == "waiting_dispatch"))
	if err != nil {
		return err
	}
	if g.AcceptanceVersion == 2 && g.Desired == "active" && g.Enabled && card == "" && reason == "" {
		var batch bool
		if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_dispatch_waits w USING(dispatch_id) WHERE d.episode_id=? AND d.batch_id<>'' AND w.state='waiting')`, g.EpisodeID).Scan(&batch); err != nil {
			return err
		}
		if batch || page && (recovering || f.block == "" || handoff == "waiting_dispatch") {
			// Drop only this fenced owner. Nothing can claim the intermediate row:
			// the same writer folds concurrent completions and any newly staged work.
			if err = updateOne(ctx, c, `UPDATE goals SET state='ready',reason='dispatch_result',due_ms=?,active_attempt=NULL,revision=revision+1,updated_ms=? WHERE goal_id=? AND active_attempt=? AND fence=?`, []any{ms, ms, g.ID, a.ID, l.Fence}); err != nil {
				return err
			}
			if err = reduceAfterFact(ctx, c, g.ID, ms); err != nil {
				return err
			}
			resolved, err := readGoal(ctx, c, g.ID)
			if err != nil {
				return err
			}
			if err = updateOne(ctx, c, `UPDATE goal_attempts SET reason=? WHERE attempt_id=?`, []any{resolved.Reason, a.ID}); err != nil {
				return err
			}
			return updateOne(ctx, c, `INSERT INTO goal_decisions(attempt_id,state,reason,evidence,stalls,decided_ms) SELECT ?,?,?,?,stall_count,? FROM goal_episodes WHERE episode_id=?`, []any{a.ID, resolved.State, resolved.Reason, f.bits, ms, a.EpisodeID})
		}
	}
	state, episode := "blocked", "active"
	var generation any
	var projection ReductionFacts
	if g.AcceptanceVersion == 2 {
		projection.HighWater, projection.Stalls = high, stalls
		if err = reconciliationFacts(ctx, c, g, &projection); err != nil {
			return err
		}
		generation = alertValue(ReduceGoal(g, projection, ms))
	}
	switch {
	case g.Desired == "cancelled":
		state, reason, episode = "cancelled", "cancelled", "cancelled"
	case reason != "" && !(g.AcceptanceVersion == 2 && reason == "effect_outcome_unknown" && unresolved && g.Desired == "active"): // external authority, cleanup or admission failure
	case exhausted == "budget_unknown" && g.AcceptanceVersion == 1:
		reason = exhausted
	case card == "awaiting_card":
		state, reason = "awaiting_card", card
	case card != "":
		reason = card
	case g.AcceptanceVersion == 2 && g.Desired == "active" && g.Enabled:
		// Only the fenced owner can project its own removal. Asynchronous
		// facts see the persisted ActiveAttempt and cannot clear it.
		g.ActiveAttempt = ""
		projection.Live = handoff == "waiting_dispatch"
		if projection.Live {
			projection.BudgetReason = exhausted
		} else {
			r, err := admittedRoutine(ctx, c, g, ms)
			if err != nil && !publicationDenied(err) {
				return err
			}
			if err != nil {
				projection.StopReason = "routine_revoked"
			} else {
				available, err := AvailableBudget(ctx, c, g, r, ms)
				if err != nil {
					return err
				}
				projection.BudgetReason, projection.NextWindowMS = available.Reason, min(available.NextWindowMS, g.Limits.DeadlineMS)
				if err = projectContinuation(ctx, c, g, &projection, ms); err != nil {
					return err
				}
			}
		}
		switch {
		case projection.Live, projection.StopReason != "", unresolved, projection.BudgetReason == "budget_unknown":
		case handoff != "":
			projection.StopReason = handoff
		case f.block != "":
			projection.StopReason = f.block
		case a.RunID == "" && !recovering:
			projection.StopReason = "admission_failed"
		default:
			projection.SettledDecision = a.RunID != ""
		}
		d := ReduceGoal(g, projection, ms)
		state, reason, high, stalls, generation = d.State, d.Reason, d.HighWater, d.Stalls, alertValue(d)
		if state == "ready" && reason != "budget_window" {
			reason = "acceptance_incomplete"
		}
	case handoff == "waiting_dispatch":
		state, reason = handoff, handoff
	case handoff != "" && g.Desired == "active":
		reason = handoff
	case f.block != "" && !(g.Desired == "paused" && f.status == "interrupted" && (f.block == "run_interrupted" || f.block == "run_outcome_missing")):
		reason = f.block
	case g.Desired == "paused" || !g.Enabled:
		state, reason = "paused", "paused"
	case f.passed:
		episode, reason = "settled", "accepted"
		switch {
		case g.Mode == "continuous":
			state = "completed"
		case exhausted != "":
			state, reason = "budget_exhausted", exhausted
		default:
			state = "waiting_event"
		}
	case stalls >= 3:
		// A coincident quota stop must not turn a tripped breaker into a
		// resumable Goal on the next budget increase.
		reason = "stall_no_progress"
	case exhausted != "":
		state, reason = "budget_exhausted", exhausted
	case a.RunID == "" && !recovering:
		reason = "admission_failed"
	default:
		state, reason = "ready", "acceptance_incomplete"
	}
	if state == "cancelled" {
		if err := closeGoalInbox(ctx, c, g.ID); err != nil {
			return err
		}
	}
	if state == "blocked" {
		episode = "blocked"
	}
	if _, err := c.ExecContext(ctx, `UPDATE goal_episodes SET high_water=?,stall_count=?,state=? WHERE episode_id=?`, high, stalls, episode, a.EpisodeID); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `UPDATE goal_attempts SET reason=? WHERE attempt_id=?`, reason, a.ID); err != nil {
		return err
	}
	if episode == "settled" && g.Mode == "watch" {
		if _, err := c.ExecContext(ctx, `UPDATE goal_events SET state='consumed' WHERE episode_id=? AND state='assigned'`, a.EpisodeID); err != nil {
			return err
		}
		g.EpisodeID = ""
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO goal_decisions(attempt_id,state,reason,evidence,stalls,decided_ms) VALUES(?,?,?,?,?,?)`, a.ID, state, reason, f.bits, stalls, ms); err != nil {
		return err
	}
	// Schema 40 already has a non-runnable state without a live reservation.
	// The durable reason distinguishes a pending decision from an Owner pause.
	if state == "awaiting_card" || dispatchWait(state) {
		state = "paused"
	}
	var due any
	// A real (persisted) backoff, not a sleep or a provider retry. No worker
	// or workspace reference is retained between attempts.
	if state == "ready" {
		due = min(ms+250, g.Limits.DeadlineMS)
		if reason == "budget_window" {
			due = projection.NextWindowMS
		}
	}
	return updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,episode_id=?,due_ms=?,active_attempt=NULL,reconcile_event_revision=?,revision=revision+1,updated_ms=? WHERE goal_id=? AND active_attempt=? AND fence=?`, []any{state, reason, nullString(g.EpisodeID), due, generation, ms, g.ID, a.ID, l.Fence})
}
