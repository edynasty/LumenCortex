package session

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (p CardSpec) selectedAction(choice string) (string, error) {
	if choice == "cancel" {
		return "cancel", nil
	}
	if p.Kind == "confirm" {
		switch choice {
		case "confirm":
			return p.ActionRef, nil
		case "reject":
			return "action:reject", nil
		}
	} else {
		for _, o := range p.Options {
			if o.ID == choice {
				return o.ActionRef, nil
			}
		}
	}
	return "", ErrInvalid
}

// Check the historical owner, not its old lease: both the attempt and its
// execution must have settled, and no newer Run may have taken the Session.
func (r cardRecord) waitingOwner(ctx context.Context, c *sql.Conn) (Goal, error) {
	var valid bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s JOIN derived_origins e ON e.session_id=s.id AND e.run_id=s.current_run_id
 WHERE s.id=? AND s.current_run_id=? AND s.run_epoch=? AND s.status='interrupted' AND e.kind='execution' AND e.execution_id=?
 AND e.tool_name='show_card' AND e.outcome='completed' AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=s.id))`, r.SessionID, r.RunID, r.Epoch, r.ExecutionID).Scan(&valid)
	if err != nil {
		return Goal{}, err
	}
	if !valid {
		return Goal{}, ErrBotConflict
	}
	if r.TurnID != "" {
		t, err := botTurn(ctx, c, r.TurnID)
		if err != nil {
			return Goal{}, err
		}
		if t.State != "awaiting_card" || t.SessionID != r.SessionID || t.RunID != r.RunID || t.Epoch != r.Epoch || t.Fence != r.Fence || t.BotID != r.BotID || t.BindingID != r.BindingID || t.AuthorityRevision != r.AuthorityRevision || t.LeaseUntil.UnixMilli() < r.ExpiresMS {
			return Goal{}, ErrBotConflict
		}
		terms, _, err := directCardTerms(ctx, c, t)
		if err != nil {
			return Goal{}, err
		}
		if terms != r.SpecDigest {
			return Goal{}, ErrBotConflict
		}
		return Goal{}, nil
	}
	g, err := readGoal(ctx, c, r.GoalID)
	if err != nil {
		return Goal{}, err
	}
	if g.State != "awaiting_card" || g.Reason != "awaiting_card" || g.Desired != "active" || !g.Enabled || g.EpisodeID != r.EpisodeID || g.Fence != r.Fence || g.PolicyRevision != r.PolicyRevision || g.BotID != r.BotID || g.BindingID != r.BindingID || g.AuthorityRevision != r.AuthorityRevision || cardGoalDigest(g) != r.SpecDigest {
		return Goal{}, ErrBotConflict
	}
	err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goal_attempts a JOIN goal_episodes e USING(goal_id,episode_id)
 WHERE a.attempt_id=? AND a.goal_id=? AND a.episode_id=? AND a.state='settled' AND a.session_id=? AND a.run_id=? AND a.run_epoch=?
 AND a.fence=? AND a.policy_revision=? AND e.state='active' AND e.high_water=?)`, r.AttemptID, g.ID, g.EpisodeID, r.SessionID, r.RunID, r.Epoch, r.Fence, r.PolicyRevision, r.HighWater).Scan(&valid)
	if err != nil {
		return Goal{}, err
	}
	if !valid {
		return Goal{}, ErrBotConflict
	}
	if _, err := admittedRoutine(ctx, c, g, time.Now().UnixMilli()); err != nil {
		return Goal{}, err
	}
	if g.Mode == "watch" && g.BindingID == "" && !isRoutineTimer(g) {
		if err := checkWatchSource(ctx, c, g); err != nil {
			return Goal{}, err
		}
	}
	return g, nil
}

// AnswerCard records the original command and its one possible continuation
// in the Home transaction. Replaying a lost receipt never repeats a control
// change, even if the continuation has since been consumed or invalidated.
func (s *Store) AnswerCard(ctx context.Context, id string, revision int64, digest, choice, actor, operation, intent string) (Card, error) {
	if !idRE.MatchString(id) || revision < 1 || !digestRE.MatchString(digest) || !idRE.MatchString(actor) || !idRE.MatchString(operation) || !botIntentDigest.MatchString(intent) {
		return Card{}, ErrInvalid
	}
	var out Card
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		r, err := readCard(ctx, c, `WHERE s.card_id=? AND s.published_ms IS NOT NULL`, id)
		if err != nil {
			return err
		}
		if err = requireBotAuthority(ctx, c, r.BotID, r.AuthorityRevision, r.BindingID); err != nil {
			return err
		}
		if digest != r.Digest {
			return ErrBotConflict
		}
		var same bool
		err = c.QueryRowContext(ctx, `SELECT card_id=? AND choice_id=? AND actor=? AND intent_digest=? AND observed_revision=? AND decision_digest=?
   FROM sentinel_decisions WHERE operation_id=?`, id, choice, actor, intent, revision, digest, operation).Scan(&same)
		if err == nil {
			if !same {
				return ErrBotConflict
			}
			out = r.Card
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if r.State != "pending" || revision != r.Revision {
			return ErrBotConflict
		}
		action, err := r.Spec.selectedAction(choice)
		if err != nil {
			return err
		}
		g, err := r.waitingOwner(ctx, c)
		if err != nil {
			return err
		}
		ms := time.Now().UnixMilli()
		if ms >= r.ExpiresMS {
			if err := expireCard(ctx, c, id, ms); err != nil {
				return err
			}
			return commitThen{ErrBotConflict}
		}
		r.ChoiceID, r.DecisionID, r.State = choice, newGoalID("decision_"), "answered"
		switch action {
		case "action:reject":
			r.State = "rejected"
		case "cancel":
			r.State = "cancelled"
		}
		if err = updateOne(ctx, c, `UPDATE sentinel_cards SET state=?,revision=revision+1,reason='' WHERE card_id=? AND state='pending' AND revision=? AND decision_digest=? AND expires_ms>?`, []any{r.State, id, revision, digest, ms}); err != nil {
			return err
		}
		r.Revision++
		if _, err = c.ExecContext(ctx, `INSERT INTO sentinel_decisions(decision_id,card_id,choice_id,action_ref,decision_digest,observed_revision,actor,operation_id,intent_digest,created_ms)
   VALUES(?,?,?,?,?,?,?,?,?,?)`, r.DecisionID, id, choice, action, digest, revision, actor, operation, intent, ms); err != nil {
			return err
		}
		if err = r.applyDecision(ctx, c, g, action, ms); err != nil {
			return err
		}
		out = r.Card
		return nil
	})
	if err != nil {
		return Card{}, err
	}
	return out, nil
}

func (r *cardRecord) applyDecision(ctx context.Context, c *sql.Conn, g Goal, action string, ms int64) error {
	state, reason, desired := "blocked", "owner_declined", "active"
	var due any
	switch action {
	case "action:continue":
		r.ContinuationID, r.ContinuationState = newGoalID("continuation_"), "ready"
		if r.TurnID != "" {
			state, reason = "interrupted", "card_answered"
			if _, _, _, _, err := turnRemainder(ctx, c, r.SessionID); errors.Is(err, ErrGoalBudget) {
				state, reason, r.ContinuationState = "blocked", "budget_exhausted", "invalidated"
			} else if err != nil {
				return err
			}
		} else if exhausted := g.Budget.Exhausted(ms); exhausted != "" {
			state, reason, r.ContinuationState = "budget_exhausted", exhausted, "invalidated"
			if exhausted == "budget_unknown" {
				state = "blocked"
			}
		} else {
			state, reason, due = "ready", "", ms
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO sentinel_continuations(continuation_id,decision_id,card_id,state,created_ms) VALUES(?,?,?,?,?)`, r.ContinuationID, r.DecisionID, r.ID, r.ContinuationState, ms); err != nil {
			return err
		}
	case "action:pause":
		state, reason, desired = "paused", "owner_paused", "paused"
		if r.TurnID != "" {
			state = "interrupted"
		}
	case "cancel":
		reason = "card_cancelled"
	case "action:reject":
	default:
		return ErrInvalid
	}
	if r.TurnID != "" {
		return updateOne(ctx, c, `UPDATE bot_turns SET state=?,reason=? WHERE turn_id=? AND fence=? AND state='awaiting_card'`, []any{state, reason, r.TurnID, r.Fence})
	}
	if state == "blocked" || r.ContinuationState == "invalidated" {
		if err := updateOne(ctx, c, `UPDATE goal_episodes SET state='blocked' WHERE episode_id=? AND state='active'`, []any{r.EpisodeID}); err != nil {
			return err
		}
	}
	return updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,desired=?,due_ms=?,revision=revision+1,updated_ms=?
 WHERE goal_id=? AND revision=? AND state='paused' AND reason='awaiting_card' AND episode_id=? AND active_attempt IS NULL`, []any{state, reason, desired, due, ms, g.ID, g.Revision, r.EpisodeID})
}

// Waiting never reserves capacity. The scheduler only needs the next expiry
// or a direct continuation; ready Goals already have their own wake time.
func (s *Store) NextCardDue(ctx context.Context) (time.Time, error) {
	var ms sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(due) FROM (
 SELECT min(expires_ms) AS due FROM sentinel_cards WHERE state='pending'
 UNION ALL SELECT min(CASE WHEN s.turn_id IS NOT NULL AND k.state='ready' THEN k.created_ms ELSE s.expires_ms END)
 FROM sentinel_continuations k JOIN sentinel_cards s USING(card_id) WHERE k.state IN ('ready','admitting'))`).Scan(&ms)
	if err != nil || !ms.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(ms.Int64), nil
}

func (s *Store) ExpireCards(ctx context.Context, at time.Time) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		ms := at.UnixMilli()
		ids, err := selectStrings(ctx, c, `SELECT card_id FROM sentinel_cards WHERE state='pending' AND expires_ms<=?1
   UNION ALL SELECT card_id FROM sentinel_continuations k JOIN sentinel_cards s USING(card_id)
   WHERE k.state IN ('ready','admitting') AND s.expires_ms<=?1`, ms)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err = expireCard(ctx, c, id, ms); err != nil {
				return err
			}
		}
		return nil
	})
}

// A late scheduler must also catch an answer waiting for a runner. Keep its
// decision, invalidate only the unconsumed intent and block the same Episode.
func expireCard(ctx context.Context, c *sql.Conn, id string, ms int64) error {
	if _, err := c.ExecContext(ctx, `UPDATE sentinel_cards SET state='expired',reason='card_expired',revision=revision+1 WHERE card_id=? AND state='pending'`, id); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `UPDATE sentinel_continuations SET state='invalidated' WHERE card_id=? AND state IN ('ready','admitting')`, id); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `UPDATE bot_turns SET state='blocked',reason='card_expired' WHERE turn_id=(SELECT turn_id FROM sentinel_cards WHERE card_id=?) AND
  (state='awaiting_card' OR (state='interrupted' AND reason='card_answered'))`, id); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `UPDATE goals SET
  state=CASE WHEN goals.active_attempt IS NOT NULL THEN goals.state WHEN b.deadline_ms<=?1 THEN 'budget_exhausted' ELSE 'blocked' END,
  reason=CASE WHEN b.deadline_ms<=?1 THEN 'budget_deadline' ELSE 'card_expired' END,due_ms=NULL,updated_ms=?1,revision=goals.revision+1
  FROM sentinel_cards s JOIN campaign_budgets b ON s.goal_id=b.goal_id WHERE s.card_id=?2 AND goals.goal_id=s.goal_id
  AND goals.episode_id=s.episode_id AND goals.desired='active' AND (goals.state IN ('ready','running') OR (goals.state='paused' AND goals.reason='awaiting_card'))`, ms, id); err != nil {
		return err
	}
	_, err := c.ExecContext(ctx, `UPDATE goal_episodes SET state='blocked' WHERE state='active' AND episode_id IN (
  SELECT g.episode_id FROM goals g JOIN sentinel_cards s ON g.goal_id=s.goal_id AND g.episode_id=s.episode_id WHERE s.card_id=? AND g.state IN ('blocked','budget_exhausted'))`, id)
	return err
}
