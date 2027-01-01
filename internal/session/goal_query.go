package session

import (
	"context"
	"database/sql"
	"time"
)

// GoalHistory exposes control facts, not the transcripts or any display
// thoughts. The caller must re-authorize the Home and current target scope.
type GoalHistory struct {
	AttemptID, SessionID, RunID, EpisodeID, State, Decision, Reason string
	Fence, Epoch, Ordinal, StartedMS, SettledMS, Evidence, Stalls   int64
}

func (s *Store) GoalHistory(ctx context.Context, id string, after int64, limit int) ([]GoalHistory, error) {
	if after < 0 || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.attempt_id,a.session_id,coalesce(a.run_id,''),a.episode_id,a.state,coalesce(d.state,''),a.reason,
 a.fence,coalesce(a.run_epoch,0),a.ordinal,a.started_ms,coalesce(a.settled_ms,0),coalesce(d.evidence,0),coalesce(d.stalls,0)
 FROM goal_attempts a LEFT JOIN goal_decisions d ON d.attempt_id=a.attempt_id WHERE a.goal_id=? AND a.fence>? ORDER BY a.fence LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]GoalHistory, 0)
	for rows.Next() {
		var h GoalHistory
		if err := rows.Scan(&h.AttemptID, &h.SessionID, &h.RunID, &h.EpisodeID, &h.State, &h.Decision, &h.Reason, &h.Fence, &h.Epoch, &h.Ordinal, &h.StartedMS, &h.SettledMS, &h.Evidence, &h.Stalls); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) GoalIDs(ctx context.Context, after string, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, `SELECT goal_id FROM goals WHERE goal_id>? ORDER BY goal_id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// IncreaseGoalBudget never resets the campaign, releases uncertainty or
// implies consent to resume. An exhausted target moves only to paused.
func (s *Store) IncreaseGoalBudget(ctx context.Context, id string, rev int64, limits CampaignLimits) (Goal, error) {
	var updated Goal
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		g, err := readGoal(ctx, c, id)
		if err != nil {
			return err
		}
		if g.Revision != rev {
			return ErrBotConflict
		}
		if g.AcceptanceVersion != 1 || g.State != "paused" && g.State != "budget_exhausted" {
			return ErrInvalidTransition
		}
		if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
			return err
		}
		// A Goal budget mutation must never rewrite a Routine grant.
		if err := requireManualGoal(ctx, c, id); err != nil {
			return err
		}
		// An increase cannot substitute for a missing or invalidated human
		// decision, even if the Campaign ran out at exactly the same instant.
		if g.EpisodeID != "" {
			var resumable bool
			if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goal_episodes e WHERE e.goal_id=? AND e.episode_id=? AND e.state='active'
			 AND NOT EXISTS(SELECT 1 FROM sentinel_cards k LEFT JOIN sentinel_continuations n USING(card_id)
			 WHERE k.episode_id=e.episode_id AND (k.state='expired' OR n.state='invalidated')))`, g.ID, g.EpisodeID).Scan(&resumable); err != nil {
				return err
			}
			if !resumable {
				return ErrInvalidTransition
			}
		}
		l := g.Limits
		ms := time.Now().UnixMilli()
		if !limits.valid(ms) || limits == l || limits.Attempts < l.Attempts || limits.Requests < l.Requests || limits.Tools < l.Tools || limits.ActiveMS < l.ActiveMS || limits.DeadlineMS < l.DeadlineMS {
			return ErrInvalid
		}
		if _, err = c.ExecContext(ctx, `UPDATE campaign_budgets SET max_attempts=?,max_requests=?,max_tools=?,max_active_ms=?,deadline_ms=? WHERE goal_id=?`, limits.Attempts, limits.Requests, limits.Tools, limits.ActiveMS, limits.DeadlineMS, id); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, `UPDATE goals SET state='paused',desired='paused',reason='',updated_ms=?,revision=revision+1 WHERE goal_id=?`, ms, id); err != nil {
			return err
		}
		updated, err = readGoal(ctx, c, id)
		return err
	})
	return updated, err
}
