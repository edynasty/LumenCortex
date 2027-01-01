package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// DispatchReservation projects all held handoffs into the existing
// campaign budget view. Never mix post-settlement balances with a stale Goal.
// Conditional reservations still belong to the running Home attempt.
func (s *Store) DispatchReservation(ctx context.Context, g Goal) (RoutineQuota, error) {
	var q RoutineQuota
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(sum(r.max_requests),0),coalesce(sum(r.max_tools),0),coalesce(sum(r.max_ms),0)
 FROM goals g LEFT JOIN (bot_dispatches d JOIN bot_dispatch_reservations r USING(dispatch_id))
 ON d.goal_id=g.goal_id AND r.state='held' WHERE g.goal_id=? AND g.revision=? GROUP BY g.goal_id`, g.ID, g.Revision).Scan(&q.Requests, &q.Tools, &q.ActiveMS)
	if errors.Is(err, sql.ErrNoRows) {
		return q, ErrBotConflict
	}
	return q, err
}

func waitAvailable(ctx context.Context, c *sql.Conn, goalID string) error {
	var pending bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id) JOIN goals g USING(goal_id) WHERE d.goal_id=?1 AND (r.state IN ('conditional','held') OR (r.state='frozen' AND g.acceptance_version=1)))
 OR EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=?1 AND settled_ms IS NULL)`, goalID).Scan(&pending)
	if err != nil {
		return err
	}
	if pending {
		return ErrInvalidTransition
	}
	return nil
}

// Only unexpired claims use capacity. With no free slot the next worker
// wake is the earliest expiry, not an immediate spin on a queued row.
const MaxDispatchWorkers = 4
const dispatchDueRows = ` (d.owner<>'' OR (d.state IN ('queued','cancelling') AND EXISTS(SELECT 1 FROM bot_dispatch_outbox x WHERE x.dispatch_id=d.dispatch_id AND x.kind IN ('start','cancel')))) `
const dispatchDueAt = `CASE WHEN d.owner<>'' THEN d.lease_ms ELSE max(d.created_ms,d.lease_ms) END`

func (s *Store) NextDispatchDue(ctx context.Context) (time.Time, error) {
	var due sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(at_ms) FROM (SELECT min(`+dispatchDueAt+`) AS at_ms FROM bot_dispatches d WHERE `+dispatchDueRows+`
 AND (d.owner<>'' OR (SELECT count(*) FROM bot_dispatches WHERE owner<>'' AND lease_ms>?1)<?2)
 UNION ALL SELECT min(retry_ms) FROM bot_dispatch_outbox WHERE kind='ack'
 UNION ALL SELECT min(d.lease_ms) `+frozenDispatchFrom+`)`, time.Now().UnixMilli(), MaxDispatchWorkers).Scan(&due)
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
		j, err := scanDispatch(c.QueryRowContext(ctx, dispatchSQL+`WHERE `+dispatchDueRows+` AND `+dispatchDueAt+`<=?1
 AND (SELECT count(*) FROM bot_dispatches WHERE owner<>'' AND lease_ms>?1)<?2
 ORDER BY `+dispatchDueAt+`,d.created_ms,d.slot_no,d.rowid LIMIT 1`, ms, MaxDispatchWorkers))
		if err != nil {
			return err
		}
		if j.Home != s.DBIncarnation() {
			return ErrBotConflict
		}
		state, reason := "reconciling", j.Reason
		r, err := readDispatchAccount(ctx, c, j)
		if err != nil && !errors.Is(err, ErrBotConflict) {
			return err
		}
		if err != nil || r.state != "held" {
			// No execution capability without a proven reservation. Still
			// permit cancellation of an already-issued Target operation.
			if err := blockDispatchAccount(ctx, c, j, ms); err != nil {
				return err
			}
			j, err = readDispatch(ctx, c, j.ID)
			if err != nil {
				return err
			}
			state, reason = "cancelling", "reservation_mismatch"
		} else {
			r.restoreLimits(&j.Order.Limits)
		}
		if j.State == "cancelling" {
			state = "cancelling"
		}
		if j.State == "queued" && state != "cancelling" {
			state = "admitting"
			j.StartedMS = ms
			if j.Order.SpecVersion != 2 {
				j.DeadlineMS = min(j.DeadlineMS, ms+j.Order.Limits.WallMS)
			}
			if err := dispatchAuthorized(ctx, c, j, ms); publicationDenied(err) {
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
		if reason == "reservation_mismatch" {
			if err := reduceAfterFact(ctx, c, j.Order.GoalID, ms); err != nil {
				return err
			}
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
	if (g.State != "waiting_dispatch" && g.State != "running" && g.State != "ready") || g.EpisodeID != j.Order.EpisodeID || !g.Enabled || g.Desired != "active" {
		return ErrBotAuthority
	}
	if j.Order.EnvelopeID != "" {
		if err := checkEnvelopeForOrder(ctx, c, j.Order, ms); err != nil {
			return err
		}
	}
	var live bool
	err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatch_waits w JOIN bot_dispatch_reservations b USING(dispatch_id) JOIN bot_dispatches d USING(dispatch_id) JOIN goals g ON g.goal_id=d.goal_id
 WHERE d.dispatch_id=? AND w.authority_epoch=g.authority_epoch AND g.desired='active' AND (g.state IN ('ready','running') OR (g.state='paused' AND g.reason='waiting_dispatch')) AND w.policy_revision=? AND w.state='waiting' AND b.state='held' AND b.episode_id=d.episode_id AND d.episode_id=? AND d.goal_id=? AND d.grant_id=?)`, j.ID, g.PolicyRevision, j.Order.EpisodeID, g.ID, j.Order.GrantID).Scan(&live)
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
