package session

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrGoalBudget = errors.New("campaign budget unavailable")

func (b CampaignBudget) Exhausted(ms int64) string {
	switch {
	case b.unknown() != (BudgetUnits{}):
		return "budget_unknown"
	case ms >= b.Limits.DeadlineMS:
		return "budget_deadline"
	case b.Attempts >= b.Limits.Attempts:
		return "budget_attempts"
	case b.Requests >= b.Limits.Requests:
		return "budget_requests"
	case b.ActiveMS >= b.Limits.ActiveMS:
		return "budget_duration"
	}
	return ""
}

const attemptSQL = `SELECT attempt_id,goal_id,episode_id,session_id,owner,coalesce(run_id,''),state,reason,ordinal,fence,lease_ms,started_ms,deadline_ms,request_limit,tool_limit,coalesce(run_epoch,0),policy_revision FROM goal_attempts `

func scanAttempt(row interface{ Scan(...any) error }) (GoalAttempt, error) {
	var a GoalAttempt
	err := row.Scan(&a.ID, &a.GoalID, &a.EpisodeID, &a.SessionID, &a.Owner, &a.RunID, &a.State, &a.Reason, &a.Ordinal, &a.Fence, &a.LeaseMS, &a.StartedMS, &a.DeadlineMS, &a.RequestLimit, &a.ToolLimit, &a.Epoch, &a.PolicyRevision)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return a, err
}
func readAttempt(ctx context.Context, q rowQuerier, id string) (GoalAttempt, error) {
	return scanAttempt(q.QueryRowContext(ctx, attemptSQL+`WHERE attempt_id=?`, id))
}
func (s *Store) GoalAttempt(ctx context.Context, id string) (GoalAttempt, error) {
	return readAttempt(ctx, s.db, id)
}

// ClaimGoal serializes manual turns and goals in the same BEGIN IMMEDIATE.
// The hard Run deadline is at most 120s; a fixed longer lease includes cleanup.
// No extension or TTL takeover can authorize another worker.
func (s *Store) ClaimGoal(ctx context.Context, id string, revision int64, owner string) (GoalAttempt, error) {
	return s.claimGoal(ctx, id, revision, owner, time.Now)
}

func (s *Store) claimGoal(ctx context.Context, id string, revision int64, owner string, now func() time.Time) (GoalAttempt, error) {
	if !idRE.MatchString(owner) {
		return GoalAttempt{}, ErrInvalid
	}
	var a GoalAttempt
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		g, err := readGoal(ctx, c, id)
		if err != nil {
			return err
		}
		ms := now().UnixMilli()
		if g.Revision != revision {
			return ErrBotConflict
		}
		if g.State == "ready" && g.Reason == "reduce_pending" {
			if err := reduceAfterFact(ctx, c, id, ms); err != nil {
				return err
			}
			// The caller must refetch the reduced revision. A SQL wake-up
			// never authorizes a turn, even when the campaign can afford it.
			return commitThen{ErrBotConflict}
		}
		if g.State != "ready" || g.Desired != "active" || !g.Enabled || g.ActiveAttempt != "" || g.DueMS > ms {
			return ErrInvalidTransition
		}
		if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
			return err
		}
		if g.Mode == "watch" && g.BindingID == "" && !isRoutineTimer(g) {
			if err := checkWatchSource(ctx, c, g); err != nil {
				return err
			}
		}
		r, err := admittedRoutine(ctx, c, g, ms)
		if err != nil {
			return err
		}
		var busy bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_turns WHERE state IN ('pending','running')) OR EXISTS(SELECT 1 FROM goal_attempts WHERE state!='settled')`).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrBotBusy
		}
		budget, err := AvailableBudget(ctx, c, g, r, ms)
		if err != nil {
			return err
		}
		if budget.Reason != "" {
			if err := reduceAfterFact(ctx, c, id, ms); err != nil {
				return err
			}
			live, err := readGoal(ctx, c, id)
			if err != nil {
				return err
			}
			if live.Revision != g.Revision || live.State != "ready" {
				return commitThen{ErrGoalBudget}
			}
			state, reason := "budget_exhausted", budget.Reason
			var due any
			switch reason {
			case "budget_episode":
				state = "blocked"
				if err := updateOne(ctx, c, `UPDATE goal_episodes SET state='blocked' WHERE episode_id=? AND state='active'`, []any{g.EpisodeID}); err != nil {
					return err
				}
			case "budget_window":
				state, due = "ready", min(budget.NextWindowMS, g.Limits.DeadlineMS)
			case "budget_unknown":
				state = "blocked"
				if g.AcceptanceVersion == 2 {
					state, reason = "paused", "waiting_reconcile"
				}
			case "waiting_dispatch":
				state = "paused"
			}
			if err := updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,due_ms=?,updated_ms=?,revision=revision+1 WHERE goal_id=? AND revision=?`, []any{state, reason, due, ms, id, g.Revision}); err != nil {
				return err
			}
			return commitThen{ErrGoalBudget}
		}
		free := budget.Available
		a = GoalAttempt{GoalID: id, EpisodeID: g.EpisodeID, Owner: owner, Fence: g.Fence + 1, State: "reserved", PolicyRevision: g.PolicyRevision, StartedMS: ms, LeaseMS: ms + 300000,
			DeadlineMS: min(g.Limits.DeadlineMS, ms+120000, ms+free.ActiveMS), RequestLimit: min(8, free.Requests), ToolLimit: max(0, min(8, free.Tools))}
		metered := r.Spec.EpisodeLimits != nil || r.Spec.Window != nil
		a.ID = newGoalID("attempt_")
		if err := c.QueryRowContext(ctx, `UPDATE goal_episodes SET attempts=attempts+1 WHERE goal_id=? AND episode_id=? AND state='active' RETURNING session_id,attempts`, id, a.EpisodeID).Scan(&a.SessionID, &a.Ordinal); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO goal_attempts(attempt_id,goal_id,episode_id,ordinal,owner,fence,lease_ms,policy_revision,started_ms,deadline_ms,request_limit,tool_limit,state,session_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,'reserved',?)`, a.ID, id, a.EpisodeID, a.Ordinal, a.Owner, a.Fence, a.LeaseMS, a.PolicyRevision, ms, a.DeadlineMS, a.RequestLimit, a.ToolLimit, a.SessionID); err != nil {
			return err
		}
		if err := updateOne(ctx, c, `UPDATE goal_attempts SET observed_seq=(SELECT result_seq FROM goal_episodes WHERE episode_id=?) WHERE attempt_id=?`, []any{g.EpisodeID, a.ID}); err != nil {
			return err
		}
		if metered {
			if err := updateOne(ctx, c, `INSERT INTO routine_usage(attempt_id,grant_id,episode_id,window_ms) VALUES(?,?,?,?)`, []any{a.ID, r.GrantID, a.EpisodeID, budget.Window}); err != nil {
				return err
			}
		}
		if err := bindGoalDecision(ctx, c, g, a, ms); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `UPDATE goals SET state='running',reason='',active_attempt=?,fence=?,due_ms=NULL,updated_ms=?,revision=revision+1 WHERE goal_id=?`, a.ID, a.Fence, ms, id)
		return err
	})
	if err != nil {
		return GoalAttempt{}, err
	}
	return a, nil
}

func liveGoal(ctx context.Context, c *sql.Conn, a GoalAttempt, lease GoalLease) error {
	ms := time.Now().UnixMilli()
	if a.Lease() != lease || a.LeaseMS <= ms || a.DeadlineMS <= ms {
		return ErrBotConflict
	}
	g, err := readGoal(ctx, c, a.GoalID)
	if err != nil {
		return err
	}
	if g.State != "running" || g.ActiveAttempt != a.ID || g.Fence != a.Fence || g.Desired != "active" || !g.Enabled || g.PolicyRevision != a.PolicyRevision || g.Reason != "" {
		return ErrBotConflict
	}
	if _, err := admittedRoutine(ctx, c, g, ms); err != nil {
		return err
	}
	if g.Mode == "watch" && g.BindingID == "" && !isRoutineTimer(g) {
		if err := checkWatchSource(ctx, c, g); err != nil {
			return err
		}
	}
	return requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID)
}

func admitGoal(ctx context.Context, c *sql.Conn, lease GoalLease, row Session, start RunStart) error {
	a, err := readAttempt(ctx, c, lease.ID)
	if err != nil {
		return err
	}
	if a.State != "reserved" || a.SessionID != row.ID || start.BotTurn != nil || start.RunID == "" || row.Executor.Harness != "lcx" || start.Recovery != nil || (row.RunEpoch == 1) != (start.Input != nil) {
		return ErrRunAdmission
	}
	if err := liveGoal(ctx, c, a, lease); err != nil {
		return err
	}
	return updateOne(ctx, c, `UPDATE goal_attempts SET run_id=?,run_epoch=?,state='running' WHERE attempt_id=? AND state='reserved'`, []any{row.CurrentRunID, row.RunEpoch, a.ID})
}
