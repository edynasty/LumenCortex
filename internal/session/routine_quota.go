package session

import (
	"context"
	"database/sql"
	"time"
)

// routineWindowBounds returns a half-open UTC calendar period. Anchor months
// at day one before advancing, so short months cannot skip a boundary.
func routineWindowBounds(period string, ms int64) (int64, int64, error) {
	t := time.UnixMilli(ms).UTC()
	day := t.Truncate(24 * time.Hour)
	switch period {
	case "daily":
		return day.UnixMilli(), day.AddDate(0, 0, 1).UnixMilli(), nil
	case "weekly":
		monday := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
		return monday.UnixMilli(), monday.AddDate(0, 0, 7).UnixMilli(), nil
	case "monthly":
		first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		return first.UnixMilli(), first.AddDate(0, 1, 0).UnixMilli(), nil
	default:
		return 0, 0, ErrInvalid
	}
}

// Each scope can only narrow the lifetime reservation. Tools may be zero;
// an attempt still needs one request slot and positive active time.
func clampRoutineQuota(a *GoalAttempt, limit, used RoutineQuota) bool {
	a.RequestLimit = min(a.RequestLimit, limit.Requests-used.Requests)
	a.ToolLimit = min(a.ToolLimit, limit.Tools-used.Tools)
	a.DeadlineMS = min(a.DeadlineMS, a.StartedMS+limit.ActiveMS-used.ActiveMS)
	return used.Attempts < limit.Attempts && a.RequestLimit > 0 && a.DeadlineMS > a.StartedMS
}

// ClaimGoal holds the sole writer and has excluded every other live attempt.
// Only charged rows count, including for distinct Episode admission. Unknown
// receipts already freeze the whole campaign before any scope is considered.
func reserveRoutineQuota(ctx context.Context, c *sql.Conn, r Routine, a *GoalAttempt) (sql.NullInt64, error) {
	const totals = `SELECT count(*),coalesce(sum(requests),0),coalesce(sum(tools),0),coalesce(sum(active_ms),0)`
	var start sql.NullInt64
	if limits := r.Spec.EpisodeLimits; limits != nil {
		var used RoutineQuota
		err := c.QueryRowContext(ctx, totals+` FROM routine_campaign_usage WHERE grant_id=? AND episode_id=? AND attempts=1`, r.GrantID, a.EpisodeID).
			Scan(&used.Attempts, &used.Requests, &used.Tools, &used.ActiveMS)
		if err != nil {
			return start, err
		}
		if !clampRoutineQuota(a, *limits, used) {
			if err := updateOne(ctx, c, `UPDATE goal_episodes SET state='blocked' WHERE episode_id=? AND state='active'`, []any{a.EpisodeID}); err != nil {
				return start, err
			}
			if err := updateOne(ctx, c, `UPDATE goals SET state='blocked',reason='budget_episode',due_ms=NULL,updated_ms=?,revision=revision+1 WHERE goal_id=?`, []any{a.StartedMS, a.GoalID}); err != nil {
				return start, err
			}
			return start, commitThen{ErrGoalBudget}
		}
	}
	if w := r.Spec.Window; w != nil {
		ms, next, err := routineWindowBounds(w.Period, a.StartedMS)
		if err != nil {
			return start, err
		}
		start = sql.NullInt64{Int64: ms, Valid: true}
		var used RoutineQuota
		var episodes int64
		var admitted bool
		err = c.QueryRowContext(ctx, totals+`,count(DISTINCT episode_id),count(*) FILTER (WHERE episode_id=?)>0
			FROM routine_campaign_usage WHERE grant_id=? AND window_ms=? AND attempts=1`, a.EpisodeID, r.GrantID, ms).
			Scan(&used.Attempts, &used.Requests, &used.Tools, &used.ActiveMS, &episodes, &admitted)
		if err != nil {
			return start, err
		}
		if !admitted && episodes >= w.MaxEpisodes || !clampRoutineQuota(a, w.Limits, used) {
			due := min(next, r.Spec.Limits.DeadlineMS)
			if err := updateOne(ctx, c, `UPDATE goals SET reason='budget_window',due_ms=?,updated_ms=?,revision=revision+1 WHERE goal_id=? AND state='ready'`, []any{due, a.StartedMS, a.GoalID}); err != nil {
				return start, err
			}
			return start, commitThen{ErrGoalBudget}
		}
	}
	return start, nil
}
