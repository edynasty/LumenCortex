package session

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/edynasty/LumenCortex/pluginapi"
)

// Only exact source/type matches enter here. For Home sources, re-check the
// durable event on this writer; for a bound source the daemon reads it under
// the scoped workspace reference. Neither event.Data nor free-form text is
// used as a selector, an objective, or an action. Discovery is one work item
// per Task (or Run without a Task); a transport ID alone is not evidence.
func selectRoutineEvent(ctx context.Context, c *sql.Conn, r Routine, e pluginapi.Event) (bool, error) {
	if r.BindingID == "" {
		var matches bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runtime_events WHERE id=? AND session_id=? AND type=? AND cursor=? AND run_id=? AND coalesce(json_extract(event_json,'$.taskId'),'')=?)`, e.ID, e.SessionID, e.Type, e.Cursor, e.RunID, e.TaskID).Scan(&matches); err != nil {
			return false, err
		}
		if !matches {
			return false, ErrBotAuthority
		}
	}
	if !r.Spec.Discovery {
		return true, nil
	}
	key := ""
	switch {
	case e.TaskID != "":
		if !idRE.MatchString(e.TaskID) {
			return false, nil
		}
		key = "task:" + e.TaskID
	case idRE.MatchString(e.RunID):
		key = "run:" + e.RunID
	default:
		return false, nil
	}
	result, err := c.ExecContext(ctx, `INSERT INTO routine_work(routine_id,work_key,event_id) VALUES(?,?,?) ON CONFLICT DO NOTHING`, r.ID, key, e.ID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// NextRoutineDue participates in the existing Scheduler. No interval is polled
// while an Episode is outstanding; deadlines still run during suspension.
// Buffered work is due at settlement, independently of the next source scan.
func (s *Store) NextRoutineDue(ctx context.Context) (time.Time, error) {
	var due sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(due) FROM (
	 SELECT min(deadline_ms) AS due FROM routines WHERE state IN ('proposed','approved_disabled','enabled','paused','disabled')
	 UNION ALL SELECT min(CASE WHEN EXISTS(SELECT 1 FROM goal_events e WHERE e.goal_id=g.goal_id AND e.state='received')
	 THEN g.updated_ms ELSE r.next_ms END) AS due FROM routines r JOIN goals g ON g.goal_id=r.goal_id
	 WHERE r.state='enabled' AND r.next_ms IS NOT NULL AND g.state='waiting_event')`).Scan(&due)
	if err != nil || !due.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(due.Int64), nil
}

// A single due-page transaction reserves at most one occurrence per waiting
// Routine, in the same commit as the cursor and Episode. An observed deadline
// always wins over a timer, even if the scheduler missed many slots.
func (s *Store) AdvanceRoutines(ctx context.Context, at time.Time) error {
	ms := at.UnixMilli()
	return s.writeTx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, `UPDATE routines SET state=CASE state WHEN 'proposed' THEN 'invalidated' ELSE 'expired' END,
		 reason='budget_deadline',revision=revision+1 WHERE routine_id IN (
		 SELECT routine_id FROM routines WHERE state IN ('proposed','approved_disabled','enabled','paused','disabled') AND deadline_ms<=? ORDER BY deadline_ms,routine_id LIMIT 32)`, ms); err != nil {
			return err
		}
		// A scheduled Discovery slot is consumed only by IngestWatchPage,
		// never by manufacturing a timer event in the runtime-event inbox.
		ids, err := selectStrings(ctx, c, `SELECT r.routine_id FROM routines r JOIN goals g ON g.goal_id=r.goal_id
		 JOIN goal_triggers t ON t.goal_id=g.goal_id AND t.source=?
		 WHERE r.state='enabled' AND r.next_ms<=? AND r.deadline_ms>? AND g.state='waiting_event' ORDER BY r.next_ms,r.routine_id LIMIT 32`, routineTimerSource, ms, ms)
		if err != nil {
			return err
		}
		for _, id := range ids {
			r, err := readRoutine(ctx, c, `WHERE r.routine_id=?`, id)
			if err != nil {
				return err
			}
			if err := advanceRoutineTimer(ctx, c, r, ms); err != nil {
				return err
			}
		}
		return nil
	})
}

func advanceRoutineTimer(ctx context.Context, c *sql.Conn, r Routine, ms int64) error {
	g, err := readGoal(ctx, c, r.GoalID)
	if err != nil {
		return err
	}
	if !isRoutineTimer(g) || !r.matches(g) || g.Desired != "active" || !g.Enabled || g.EpisodeID != "" {
		return ErrBotConflict
	}
	if err := authorizeRoutine(ctx, c, r, ms); err != nil {
		if !errors.Is(err, ErrBotAuthority) {
			return err
		}
		return updateOne(ctx, c, `UPDATE routines SET state='revoked',reason='authority_revoked',revision=revision+1 WHERE routine_id=?`, []any{r.ID})
	}
	if reason := g.Budget.Exhausted(ms); reason != "" {
		state := "budget_exhausted"
		if reason == "budget_unknown" {
			state = "blocked"
		}
		return updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,updated_ms=?,revision=revision+1 WHERE goal_id=?`, []any{state, reason, ms, g.ID})
	}
	slot, err := advanceRoutineSlot(ctx, c, r, ms)
	if err != nil {
		return err
	}
	if err := updateOne(ctx, c, `UPDATE goal_triggers SET cursor=? WHERE goal_id=? AND initialized=1 AND cursor<?`, []any{slot, g.ID, slot}); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO goal_events(goal_id,source_event_id,cursor,state) VALUES(?,?,?,'received')`, g.ID, "slot:"+strconv.FormatInt(slot, 10), slot); err != nil {
		return err
	}
	return assignWatch(ctx, c, g, ms)
}

// Consume only the latest due UTC slot, without moving the anchor or replaying
// missed slots. The caller commits the corresponding cursor in this transaction.
func advanceRoutineSlot(ctx context.Context, c *sql.Conn, r Routine, ms int64) (int64, error) {
	period := r.Spec.Trigger.IntervalSeconds * 1000
	slot := r.nextMS + (ms-r.nextMS)/period*period
	err := updateOne(ctx, c, `UPDATE routines SET next_ms=? WHERE routine_id=? AND next_ms=? AND state='enabled'`, []any{slot + period, r.ID, r.nextMS})
	return slot, err
}
