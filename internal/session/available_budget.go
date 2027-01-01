package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// BudgetUnits separates native from external consumption. Counts are integral;
// durations are milliseconds. Both executors consume one attempt.
type BudgetUnits struct {
	Attempts, Requests, Tools, ActiveMS, ExtDispatches, ExtWallMS int64
}

func (u BudgetUnits) sub(v BudgetUnits) BudgetUnits {
	return BudgetUnits{u.Attempts - v.Attempts, u.Requests - v.Requests, u.Tools - v.Tools, u.ActiveMS - v.ActiveMS, u.ExtDispatches - v.ExtDispatches, u.ExtWallMS - v.ExtWallMS}
}
func (u BudgetUnits) fits(l BudgetUnits) bool {
	return u.Attempts <= l.Attempts && u.Requests <= l.Requests && u.Tools <= l.Tools && u.ActiveMS <= l.ActiveMS && u.ExtDispatches <= l.ExtDispatches && u.ExtWallMS <= l.ExtWallMS
}
func (u BudgetUnits) intersect(v BudgetUnits) BudgetUnits {
	return BudgetUnits{min(u.Attempts, v.Attempts), min(u.Requests, v.Requests), min(u.Tools, v.Tools), min(u.ActiveMS, v.ActiveMS), min(u.ExtDispatches, v.ExtDispatches), min(u.ExtWallMS, v.ExtWallMS)}
}
func (u BudgetUnits) controlReason() string {
	switch {
	case u.Attempts <= 0:
		return "budget_attempts"
	case u.Requests <= 0:
		return "budget_requests"
	case u.ActiveMS <= 0:
		return "budget_duration"
	}
	return ""
}
func (b CampaignBudget) remaining() BudgetUnits {
	return BudgetUnits{b.Limits.Attempts - b.Attempts, b.Limits.Requests - b.Requests, b.Limits.Tools - b.Tools, b.Limits.ActiveMS - b.ActiveMS, b.MaxExtDispatches - b.ExtDispatches, b.MaxExtWallMS - b.ExtWallMS}
}
func (b CampaignBudget) unknown() BudgetUnits {
	return BudgetUnits{b.UnknownAttempts, b.UnknownRequests, b.UnknownTools, b.UnknownMS, b.UnknownExtDispatches, b.UnknownExtMS}
}
func dispatchUnits(o dispatch.Order) BudgetUnits {
	if o.SpecVersion == 2 && o.Harness == dispatch.OMP {
		return BudgetUnits{Attempts: 1, ExtDispatches: 1, ExtWallMS: o.Limits.WallMS}
	}
	return BudgetUnits{Attempts: 1, Requests: o.Limits.Requests, Tools: o.Limits.Tools, ActiveMS: o.Limits.WallMS}
}

// Reserved is the lifetime live reservation, not a second debit against the
// scope minimum. Reason describes control admission; dispatch checks its own
// vector (an external order need not have any native requests remaining).
type BudgetAvailability struct {
	Available, Reserved BudgetUnits
	Reason              string
	Window              sql.NullInt64
	NextWindowMS        int64
}

// AvailableBudget computes the minimum L-S-U-R across the campaign, episode
// and UTC grant window in the caller's snapshot. Only the exact conditional
// members being promoted may be replaced; their frozen window never follows now.
func AvailableBudget(ctx context.Context, q rowQuerier, g Goal, r Routine, ms int64, exclude ...string) (BudgetAvailability, error) {
	var out BudgetAvailability
	replace := "[]"
	if len(exclude) > 8 {
		return out, ErrInvalid
	}
	if len(exclude) > 0 {
		raw, err := json.Marshal(exclude)
		if err != nil {
			return out, err
		}
		replace = string(raw)
		err = q.QueryRowContext(ctx, `SELECT r.window_ms FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.dispatch_id IN (SELECT value FROM json_each(?)) AND d.goal_id=? AND d.episode_id=? AND r.episode_id=d.episode_id AND coalesce(r.grant_id,'')=? AND r.state='conditional' AND d.state='staged'
 GROUP BY r.window_ms,d.batch_id,d.attempt_id HAVING count(*)=? AND min(d.batch_size)=count(*) AND max(d.batch_size)=count(*)`, replace, g.ID, g.EpisodeID, r.GrantID, len(exclude)).Scan(&out.Window)
		if errors.Is(err, sql.ErrNoRows) || err == nil && out.Window.Valid != (r.Spec.Window != nil) {
			return out, ErrBotConflict
		}
		if err != nil {
			return out, err
		}
	}
	v := &out.Reserved
	err := q.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(req),0),coalesce(sum(tools),0),coalesce(sum(ms),0),coalesce(sum(ext),0),coalesce(sum(ext_ms),0) FROM (
  SELECT request_limit req,tool_limit tools,deadline_ms-started_ms ms,0 ext,0 ext_ms FROM goal_attempts WHERE goal_id=?1 AND state!='settled'
  UNION ALL SELECT r.max_requests,r.max_tools,r.max_ms,r.max_ext_dispatches,r.max_ext_ms FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
   WHERE d.goal_id=?1 AND r.state IN ('conditional','held') AND r.dispatch_id NOT IN (SELECT value FROM json_each(?2)))`, g.ID, replace).Scan(&v.Attempts, &v.Requests, &v.Tools, &v.ActiveMS, &v.ExtDispatches, &v.ExtWallMS)
	if err != nil {
		return out, err
	}
	settled := g.Budget.remaining()
	unfrozen := settled.sub(g.Budget.unknown())
	out.Available = unfrozen.sub(*v)
	switch {
	case ms >= g.Limits.DeadlineMS:
		out.Reason = "budget_deadline"
	case settled.controlReason() != "":
		out.Reason = settled.controlReason()
	case unfrozen.controlReason() != "":
		out.Reason = "budget_unknown"
	case out.Available.controlReason() != "":
		out.Reason = "waiting_dispatch"
	}
	if e := r.Spec.EpisodeLimits; e != nil && g.EpisodeID != "" {
		if err := out.applyGrant(ctx, q, r.GrantID, g.EpisodeID, replace, *e, 0); err != nil {
			return out, err
		}
	}
	if w := r.Spec.Window; w != nil {
		if out.Window.Valid {
			ms = out.Window.Int64
		}
		start, next, err := routineWindowBounds(w.Period, ms)
		if err != nil {
			return out, err
		}
		if out.Window.Valid && out.Window.Int64 != start {
			return out, ErrBotConflict
		}
		out.Window = sql.NullInt64{Int64: start, Valid: true}
		out.NextWindowMS = next
		if err := out.applyGrant(ctx, q, r.GrantID, g.EpisodeID, replace, w.Limits, w.MaxEpisodes); err != nil {
			return out, err
		}
	}
	return out, nil
}

// routine_campaign_usage already includes live/settled dispatches and every
// charged control attempt. Only the unsettled control reservation is missing.
func (b *BudgetAvailability) applyGrant(ctx context.Context, q rowQuerier, grant, episode, replace string, l RoutineQuota, maxEpisodes int64) error {
	var used, held, unknown BudgetUnits
	var episodes int64
	var admitted bool
	where, reason, key := "u.episode_id=?4", "budget_episode", any(episode)
	if maxEpisodes > 0 {
		where, reason, key = "u.window_ms=?4", "budget_window", b.Window.Int64
	}
	err := q.QueryRowContext(ctx, `WITH usage AS (
	 SELECT u.episode_id,CASE WHEN a.attempt_id IS NOT NULL THEN 1 ELSE u.attempts END attempts,
	  coalesce(a.request_limit,u.requests) requests,coalesce(a.tool_limit,u.tools) tools,
	  coalesce(a.deadline_ms-a.started_ms,u.active_ms) active_ms,u.ext_dispatches,u.ext_wall_ms,
	  a.attempt_id IS NOT NULL OR d.state IN ('held','conditional') live,
	  coalesce(d.unknown_attempts,0) ua, coalesce(d.unknown_requests,r.unknown_requests) ur,coalesce(d.unknown_ms,r.unknown_ms) um
	 FROM routine_campaign_usage u LEFT JOIN goal_attempts a ON a.attempt_id=u.attempt_id AND a.state!='settled' AND u.attempts=0
	 LEFT JOIN routine_usage r ON r.attempt_id=u.attempt_id
	 LEFT JOIN bot_dispatch_reservations d ON d.dispatch_id=u.dispatch_id
	 WHERE u.grant_id=?1 AND (u.dispatch_id IS NULL OR u.dispatch_id NOT IN (SELECT value FROM json_each(?2))) AND `+where+`)
	 SELECT coalesce(sum(attempts),0),coalesce(sum(requests),0),coalesce(sum(tools),0),coalesce(sum(active_ms),0),
	 coalesce(sum(ext_dispatches),0),coalesce(sum(ext_wall_ms),0),count(DISTINCT episode_id) FILTER(WHERE attempts>0),count(*) FILTER(WHERE attempts>0 AND episode_id=?3)>0,
	 coalesce(sum(attempts) FILTER(WHERE live),0),coalesce(sum(requests) FILTER(WHERE live),0),coalesce(sum(active_ms) FILTER(WHERE live),0),
	 coalesce(sum(ua),0),coalesce(sum(ur),0),coalesce(sum(um),0) FROM usage`, grant, replace, episode, key).
		Scan(&used.Attempts, &used.Requests, &used.Tools, &used.ActiveMS, &used.ExtDispatches, &used.ExtWallMS, &episodes, &admitted,
			&held.Attempts, &held.Requests, &held.ActiveMS, &unknown.Attempts, &unknown.Requests, &unknown.ActiveMS)
	if err != nil {
		return err
	}
	// Signed sublimits contain no external grant. Zero is a hard cap.
	limit := BudgetUnits{Attempts: l.Attempts, Requests: l.Requests, Tools: l.Tools, ActiveMS: l.ActiveMS}
	free := limit.sub(used)
	if maxEpisodes > 0 && !admitted && episodes >= maxEpisodes {
		free.Attempts = 0
	}
	b.Available = b.Available.intersect(free)
	if b.Reason == "" && free.controlReason() != "" {
		switch {
		case limit.sub(used.sub(held)).controlReason() == "" && held.Attempts > 0:
			b.Reason = "waiting_dispatch"
		case limit.sub(used.sub(held).sub(unknown)).controlReason() == "" && unknown != (BudgetUnits{}):
			b.Reason = "budget_unknown"
		default:
			b.Reason = reason
		}
	}
	return nil
}

func dispatchCapacity(ctx context.Context, c *sql.Conn, g Goal, r Routine, o dispatch.Order, ms int64, exclude ...string) (sql.NullInt64, error) {
	if err := checkSeatCapacity(ctx, c, o, ""); err != nil {
		return sql.NullInt64{}, err
	}
	b, err := AvailableBudget(ctx, c, g, r, ms, exclude...)
	if err != nil {
		return sql.NullInt64{}, err
	}
	if ms >= g.Limits.DeadlineMS || !dispatchUnits(o).fits(b.Available) {
		return b.Window, ErrGoalBudget
	}
	return b.Window, nil
}

// AvailableBudget projects a single read snapshot. A concurrent transition
// invalidates the caller's Goal rather than mixing old spend with new holds.
func (s *Store) AvailableBudget(ctx context.Context, g Goal) (BudgetAvailability, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return BudgetAvailability{}, err
	}
	defer tx.Rollback()
	live, err := readGoal(ctx, tx, g.ID)
	if err != nil {
		return BudgetAvailability{}, err
	}
	if live.Revision != g.Revision || live.Budget != g.Budget {
		return BudgetAvailability{}, ErrBotConflict
	}
	r, err := readRoutine(ctx, tx, `WHERE r.goal_id=?`, g.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return BudgetAvailability{}, err
	}
	return AvailableBudget(ctx, tx, live, r, time.Now().UnixMilli())
}
