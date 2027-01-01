package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// Only one live reservation per Goal is possible. An Attempt's conditional
// handoff is rechecked after local settlement; it cannot compete with a new
// Attempt while the Goal waits. Windows are pinned to this transfer, not to
// the day on which the result happens to arrive.
func dispatchCapacity(ctx context.Context, c *sql.Conn, g Goal, r Routine, o dispatch.Order, ms int64) (sql.NullInt64, error) {
	var window sql.NullInt64
	b, l := g.Budget, o.Limits
	fits := func(limit, used RoutineQuota) bool {
		return used.Attempts < limit.Attempts && l.Requests <= limit.Requests-used.Requests && l.Tools <= limit.Tools-used.Tools && l.WallMS <= limit.ActiveMS-used.ActiveMS
	}
	if ms >= g.Limits.DeadlineMS || b.UnknownRequests > 0 || b.UnknownMS > 0 || !fits(RoutineQuota{g.Limits.Attempts, g.Limits.Requests, g.Limits.Tools, g.Limits.ActiveMS}, RoutineQuota{b.Attempts, b.Requests, b.Tools, b.ActiveMS}) {
		return window, ErrGoalBudget
	}
	if r.Spec.EpisodeLimits == nil && r.Spec.Window == nil {
		return window, nil
	}
	const totals = `SELECT count(*),coalesce(sum(requests),0),coalesce(sum(tools),0),coalesce(sum(active_ms),0)`
	var used RoutineQuota
	if e := r.Spec.EpisodeLimits; e != nil {
		if err := c.QueryRowContext(ctx, totals+` FROM routine_campaign_usage WHERE grant_id=? AND episode_id=? AND attempts=1`, r.GrantID, g.EpisodeID).Scan(&used.Attempts, &used.Requests, &used.Tools, &used.ActiveMS); err != nil {
			return window, err
		}
		if !fits(*e, used) {
			return window, ErrGoalBudget
		}
	}
	if w := r.Spec.Window; w != nil {
		start, _, err := routineWindowBounds(w.Period, ms)
		if err != nil {
			return window, err
		}
		window = sql.NullInt64{Int64: start, Valid: true}
		var episodes int64
		var admitted bool
		err = c.QueryRowContext(ctx, totals+`,count(DISTINCT episode_id),count(*) FILTER (WHERE episode_id=?)>0 FROM routine_campaign_usage WHERE grant_id=? AND window_ms=? AND attempts=1`, g.EpisodeID, r.GrantID, start).Scan(&used.Attempts, &used.Requests, &used.Tools, &used.ActiveMS, &episodes, &admitted)
		if err != nil {
			return window, err
		}
		if !admitted && episodes >= w.MaxEpisodes || !fits(w.Limits, used) {
			return window, ErrGoalBudget
		}
	}
	return window, nil
}

// Preserve known spend even when cleanup failed. Uncertain sends freeze the
// unproven balance; a complete negative admission releases its request slots.
func reservationLimits(ctx context.Context, c *sql.Conn, j *dispatch.Job) error {
	l := &j.Order.Limits
	return c.QueryRowContext(ctx, `SELECT max_requests,max_tools,max_ms,max_verify_ms FROM bot_dispatch_reservations WHERE dispatch_id=? AND episode_id=? AND state='held'`, j.ID, j.Order.EpisodeID).Scan(&l.Requests, &l.Tools, &l.WallMS, &l.VerifyMS)
}

func settleDispatchBudget(ctx context.Context, c *sql.Conn, j dispatch.Job, e dispatch.Evidence) (bool, error) {
	l := j.Order.Limits
	if j.Order.SpecVersion == 2 {
		if err := reservationLimits(ctx, c, &j); err != nil {
			return false, err
		}
		l = j.Order.Limits
		if e.Requests > l.Requests || e.Tools > l.Tools || e.VerifyMSUsed < 0 || e.VerifyMSUsed > l.VerifyMS {
			return false, ErrInvalid
		}
		e.WallMS = min(e.WallMS, l.WallMS)
	}
	if e.Requests < 0 || e.Tools < 0 || e.WallMS < 0 || e.Requests > 1000000 || e.Tools > 1000000 || e.WallMS > 365*86400000 {
		return false, ErrInvalid
	}
	state := "settled"
	var attempts, unknownRequests, unknownTools, unknownMS int64
	if e.Target.RunID != "" || !e.UsageKnown || !e.CleanupConfirmed || e.Requests > 0 || e.Tools > 0 {
		attempts = 1
	}
	if !e.UsageKnown || !e.CleanupConfirmed {
		state = "frozen"
		unknownRequests = max(0, l.Requests-e.Requests)
		unknownTools = max(0, l.Tools-e.Tools)
		unknownMS = max(0, l.WallMS-e.WallMS)
	} else if attempts == 0 && e.WallMS == 0 {
		state = "released"
	}
	if err := updateOne(ctx, c, `UPDATE bot_dispatch_reservations SET state=?,attempts=?,requests=?,tools=?,active_ms=?,unknown_requests=?,unknown_tools=?,unknown_ms=? WHERE dispatch_id=? AND state='held'`, []any{state, attempts, e.Requests, e.Tools, e.WallMS, unknownRequests, unknownTools, unknownMS, j.ID}); err != nil {
		return false, err
	}
	err := updateOne(ctx, c, `UPDATE campaign_budgets SET attempts=attempts+?,requests=requests+?,tools=tools+?,active_ms=active_ms+?,unknown_requests=unknown_requests+?,unknown_ms=unknown_ms+? WHERE goal_id=?`, []any{attempts, e.Requests, e.Tools, e.WallMS, unknownRequests, unknownMS, j.Order.GoalID})
	return state == "frozen", err
}

// DispatchReservation projects the one live handoff into the existing
// campaign budget view. Never mix post-settlement balances with a stale Goal.
// Conditional reservations still belong to the running Home attempt.
func (s *Store) DispatchReservation(ctx context.Context, g Goal) (RoutineQuota, error) {
	var q RoutineQuota
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(r.max_requests,0),coalesce(r.max_tools,0),coalesce(r.max_ms,0)
 FROM goals g LEFT JOIN (bot_dispatches d JOIN bot_dispatch_reservations r USING(dispatch_id))
 ON d.goal_id=g.goal_id AND r.state='held' WHERE g.goal_id=? AND g.revision=?`, g.ID, g.Revision).Scan(&q.Requests, &q.Tools, &q.ActiveMS)
	if errors.Is(err, sql.ErrNoRows) {
		return q, ErrBotConflict
	}
	return q, err
}

func waitAvailable(ctx context.Context, c *sql.Conn, goalID string) error {
	var pending bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id) WHERE d.goal_id=?1 AND r.state IN ('conditional','held','frozen'))
 OR EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=?1 AND settled_ms IS NULL)`, goalID).Scan(&pending)
	if err != nil {
		return err
	}
	if pending {
		return ErrInvalidTransition
	}
	return nil
}

// The scheduler only needs one instant. A live worker excludes all queued
// starts; its expiry permits inspection and cleanup, never a second Start.
func (s *Store) NextDispatchDue(ctx context.Context) (time.Time, error) {
	var due sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(at_ms) FROM (SELECT coalesce((SELECT lease_ms FROM bot_dispatches WHERE owner<>''),
 (SELECT min(created_ms) FROM bot_dispatches WHERE state IN ('queued','cancelling') AND owner='')) AS at_ms
 UNION ALL SELECT min(retry_ms) FROM bot_dispatch_outbox WHERE kind='ack')`).Scan(&due)
	if err != nil || !due.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(due.Int64), nil
}

const dispatchLeaseMS = 60000

func (s *Store) ClaimDispatch(ctx context.Context, owner string) (dispatch.Job, error) {
	if !idRE.MatchString(owner) {
		return dispatch.Job{}, ErrInvalid
	}
	var out dispatch.Job
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		j, err := scanDispatch(c.QueryRowContext(ctx, dispatchSQL+`WHERE d.owner<>'' OR (d.state IN ('queued','cancelling') AND EXISTS(SELECT 1 FROM bot_dispatch_outbox x WHERE x.dispatch_id=d.dispatch_id AND x.kind IN ('start','cancel')))
 ORDER BY d.owner<>'' DESC,d.state='cancelling' DESC,d.created_ms,d.dispatch_id LIMIT 1`))
		if err != nil {
			return err
		}
		if j.UntilMS > ms {
			return ErrNotFound
		}
		if j.Order.SpecVersion == 2 {
			if err := reservationLimits(ctx, c, &j); err != nil {
				return err
			}
		}
		if j.Home != s.DBIncarnation() {
			return ErrBotConflict
		}
		state, reason := "reconciling", j.Reason
		if j.State == "cancelling" {
			state = "cancelling"
		}
		if j.State == "queued" {
			state = "admitting"
			j.StartedMS = ms
			if j.Order.SpecVersion != 2 {
				j.DeadlineMS = min(j.DeadlineMS, ms+j.Order.Limits.WallMS)
			}
			if err := dispatchAuthorized(ctx, c, j, ms); errors.Is(err, ErrBotAuthority) || errors.Is(err, ErrFenced) || errors.Is(err, ErrBotConflict) {
				state, reason = "cancelling", "authority_expired"
			} else if err != nil {
				return err
			}
		}
		if j.StartedMS == 0 {
			j.StartedMS = ms
			if j.Order.SpecVersion != 2 {
				j.DeadlineMS = min(j.DeadlineMS, ms+j.Order.Limits.WallMS)
			}
		}
		if err := updateOne(ctx, c, `UPDATE bot_dispatches SET state=?,reason=?,owner=?,fence=fence+1,lease_ms=?,started_ms=?,deadline_ms=?,control_revision=control_revision+? WHERE dispatch_id=? AND fence=? AND state=? AND lease_ms<=?`, []any{state, reason, owner, ms + dispatchLeaseMS, j.StartedMS, j.DeadlineMS, state == "cancelling" && j.State != "cancelling", j.ID, j.Fence, j.State, ms}); err != nil {
			return err
		}
		out, err = readDispatch(ctx, c, j.ID)
		if err == nil && out.Order.SpecVersion == 2 {
			out.Order.Limits = j.Order.Limits
		}
		return err
	})
	if err != nil {
		return dispatch.Job{}, err
	}
	return out, nil
}

func dispatchAuthorized(ctx context.Context, c *sql.Conn, j dispatch.Job, ms int64) error {
	if ms >= j.DeadlineMS || j.Order.State != "consumed" {
		return ErrBotAuthority
	}
	g, err := readGoal(ctx, c, j.Order.GoalID)
	if err != nil {
		return err
	}
	if g.State != "waiting_dispatch" || g.EpisodeID != j.Order.EpisodeID {
		return ErrBotAuthority
	}
	var live bool
	err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatch_waits w JOIN bot_dispatch_reservations b USING(dispatch_id) WHERE dispatch_id=? AND w.generation=? AND w.policy_revision=? AND w.state='waiting' AND b.state='held')`, j.ID, g.Revision, g.PolicyRevision).Scan(&live)
	if err != nil {
		return err
	}
	if !live {
		return ErrBotConflict
	}
	_, err = checkDispatchOrder(ctx, c, j.Order, g, ms)
	return err
}

func liveDispatch(ctx context.Context, c *sql.Conn, l dispatch.Lease, ms int64) (dispatch.Job, error) {
	j, err := readDispatch(ctx, c, l.ID)
	if err != nil {
		return dispatch.Job{}, err
	}
	if j.Home != l.Home || l.Owner == "" || l.Owner != j.Owner || l.Fence != j.Fence || ms >= j.UntilMS {
		return dispatch.Job{}, ErrBotConflict
	}
	return j, nil
}

func dispatchBusiness(ctx context.Context, c *sql.Conn, l dispatch.Lease) (dispatch.Job, error) {
	ms := time.Now().UnixMilli()
	j, err := liveDispatch(ctx, c, l, ms)
	if err != nil {
		return dispatch.Job{}, err
	}
	if j.State != "admitting" && j.State != "running" {
		return dispatch.Job{}, ErrBotConflict
	}
	if err := dispatchAuthorized(ctx, c, j, ms); err != nil {
		return dispatch.Job{}, err
	}
	return j, nil
}

// CheckCandidateRecovery permits only completion of a fenced issuance.
// Do not expand dispatchBusiness: a recovery claim must never start a Run.
func (s *Store) CheckCandidateRecovery(ctx context.Context, l dispatch.Lease) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		j, err := liveDispatch(ctx, c, l, ms)
		if err != nil {
			return err
		}
		if j.State != "reconciling" || j.Order.SpecVersion != 2 || j.Order.AcceptanceMode() != "checks" {
			return ErrBotConflict
		}
		return dispatchAuthorized(ctx, c, j, ms)
	})
}

func (s *Store) CheckDispatch(ctx context.Context, l dispatch.Lease) error {
	return s.writeTx(ctx, func(c *sql.Conn) error { _, err := dispatchBusiness(ctx, c, l); return err })
}
func (s *Store) RenewDispatch(ctx context.Context, l dispatch.Lease) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		if l.Owner == "" || l.Home != s.DBIncarnation() {
			return ErrBotConflict
		}
		err := updateOne(ctx, c, `UPDATE bot_dispatches SET lease_ms=? WHERE home=? AND dispatch_id=? AND owner=? AND fence=? AND lease_ms>?`, []any{ms + dispatchLeaseMS, l.Home, l.ID, l.Owner, l.Fence, ms})
		if errors.Is(err, ErrNotFound) {
			return ErrBotConflict
		}
		return err
	})
}
