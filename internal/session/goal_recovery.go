package session

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RecoverGoals is called only by the exclusive Home opener, after native Run
// reconciliation and authority revocation, before the scheduler starts. An
// expired lease alone is not proof that the native executor has stopped.
func (s *Store) RecoverGoals(ctx context.Context, botID string) error {
	return s.recoverGoals(ctx, botID, time.Now)
}

func (s *Store) recoverGoals(ctx context.Context, botID string, now func() time.Time) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		var l GoalLease
		err := c.QueryRowContext(ctx, `SELECT a.attempt_id,a.owner,a.fence FROM goal_attempts a JOIN goals g ON g.goal_id=a.goal_id WHERE g.bot_id=? AND a.state!='settled'`, botID).Scan(&l.ID, &l.Owner, &l.Fence)
		ms := now().UnixMilli()
		if err == nil {
			if err := finishGoal(ctx, c, l, "", true, ms); err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return recoverPublicationWaits(ctx, c, botID, ms)
	})
}

type GoalEffect struct{ AttemptID, ExecutionID, Outcome, Disposition, Resolution string }

// Observe the authoritative facts only. Missing post-state, local absence of a
// diff, a finished job, or a model claiming success cannot prove an external
// write did not happen. All nested calls are included, keyed by ExecutionID.
func inspectGoalEffects(ctx context.Context, c *sql.Conn, a GoalAttempt) (bool, error) {
	if a.RunID == "" {
		return false, nil
	}
	_, err := c.ExecContext(ctx, `INSERT INTO goal_effect_inspections(attempt_id,execution_id,outcome,disposition)
 SELECT ?1,execution_id,outcome,CASE
 WHEN outcome='admitted' THEN 'running'
 WHEN substr(tool_name,1,5)='mcp__' OR tool_name='bash' THEN 'external_unknown'
 WHEN coverage='partial' THEN 'partial' ELSE 'unverifiable' END
 FROM derived_origins WHERE kind='execution' AND session_id=?2 AND run_id=?3 AND outcome IN ('admitted','outcome_unknown')
 ON CONFLICT(attempt_id,execution_id) DO UPDATE SET outcome=excluded.outcome,disposition=excluded.disposition
 WHERE goal_effect_inspections.resolution=''`, a.ID, a.SessionID, a.RunID)
	if err != nil {
		return false, err
	}
	var unresolved bool
	err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goal_effect_inspections WHERE attempt_id=?1 AND resolution='')
 OR EXISTS(SELECT 1 FROM jobs WHERE session_id=?2 AND run_id=?3 AND state IN ('queued','running','outcome_unknown'))`, a.ID, a.SessionID, a.RunID).Scan(&unresolved)
	return unresolved, err
}

func (s *Store) GoalEffects(ctx context.Context, id string) ([]GoalEffect, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.attempt_id,i.execution_id,i.outcome,i.disposition,i.resolution
 FROM goal_effect_inspections i JOIN goal_attempts a ON a.attempt_id=i.attempt_id WHERE a.goal_id=? ORDER BY a.fence,i.execution_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GoalEffect
	for rows.Next() {
		var e GoalEffect
		if err := rows.Scan(&e.AttemptID, &e.ExecutionID, &e.Outcome, &e.Disposition, &e.Resolution); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Inspection and Owner acknowledgement do not rewrite execution history,
// restore an uncertain budget, synthesize acceptance or authorize a retry.
func (s *Store) InspectGoal(ctx context.Context, id string, revision int64) (Goal, error) {
	return s.goalInspection(ctx, id, revision, GoalEffect{})
}
func (s *Store) ResolveGoalEffect(ctx context.Context, id string, revision int64, choice GoalEffect) (Goal, error) {
	if !idRE.MatchString(choice.ExecutionID) || !idRE.MatchString(choice.AttemptID) {
		return Goal{}, ErrInvalid
	}
	switch choice.Resolution {
	case "applied", "not_applied", "abandon":
	default:
		return Goal{}, ErrInvalid
	}
	return s.goalInspection(ctx, id, revision, choice)
}
func (s *Store) goalInspection(ctx context.Context, id string, revision int64, choice GoalEffect) (Goal, error) {
	var out Goal
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		g, err := readGoal(ctx, c, id)
		if err != nil {
			return err
		}
		if g.Revision != revision {
			return ErrBotConflict
		}
		if g.State != "blocked" && !(g.AcceptanceVersion == 2 && g.State == "waiting_reconcile") || g.Reason == "session_fenced" || g.Fence == 0 {
			return ErrInvalidTransition
		}
		if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
			return err
		}
		a, err := scanAttempt(c.QueryRowContext(ctx, attemptSQL+`WHERE goal_id=? AND fence=? AND state='settled'`, g.ID, g.Fence))
		if err != nil {
			return err
		}
		if _, fenced, err := sessionFence(ctx, c, a.SessionID); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		if _, err = inspectGoalEffects(ctx, c, a); err != nil {
			return err
		}
		if choice.Resolution != "" {
			if a.ID != choice.AttemptID {
				return ErrBotConflict
			}
			if err = updateOne(ctx, c, `UPDATE goal_effect_inspections SET resolution=? WHERE attempt_id=? AND execution_id=? AND resolution='' AND outcome='outcome_unknown'`, []any{choice.Resolution, a.ID, choice.ExecutionID}); err != nil {
				return err
			}
			if choice.Resolution == "abandon" {
				g.State, g.Reason = "failed", "owner_abandoned"
			}
		}
		state := g.State
		if dispatchWait(state) {
			state = "paused"
		}
		if _, err = c.ExecContext(ctx, `UPDATE goals SET state=?,reason=?,revision=revision+1 WHERE goal_id=?`, state, g.Reason, id); err != nil {
			return err
		}
		if g.AcceptanceVersion == 2 {
			if err = reduceAfterFact(ctx, c, id, time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		out, err = readGoal(ctx, c, id)
		return err
	})
	return out, err
}
