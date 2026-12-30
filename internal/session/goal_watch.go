package session

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

// WatchSource proves local provenance without exposing another Home owner's
// history. A Watch episode cannot itself be a source, ruling out feedback.
func checkWatchSource(ctx context.Context, c *sql.Conn, g Goal) error {
	if err := sessionExists(ctx, c, g.Source); err != nil {
		return err
	}
	if _, fenced, err := sessionFence(ctx, c, g.Source); err != nil {
		return err
	} else if fenced {
		return ErrFenced
	}
	var ok bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_turns WHERE session_id=?1 AND binding_id IS NULL AND authority_revision=?2)
 OR EXISTS(SELECT 1 FROM bot_chats WHERE session_id=?1 AND binding_id IS NULL AND authority_revision=?2 AND title IS NOT NULL)
 OR EXISTS(SELECT 1 FROM goals WHERE control_session_id=?1 AND mode='continuous' AND binding_id IS NULL AND authority_revision=?2 AND objective!='')`, g.Source, g.AuthorityRevision).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrBotAuthority
	}
	return nil
}

// AuthorizeBoundWatch binds the exact external high-water mark observed while
// holding a reference. Events committed after that read will be resumed.
func (s *Store) AuthorizeBoundWatch(ctx context.Context, id string, revision int64, incarnation string, cursor uint64) (Goal, error) {
	if incarnation == "" || cursor > math.MaxInt64 {
		return Goal{}, ErrInvalid
	}
	return s.controlGoal(ctx, id, revision, "authorize", incarnation, int64(cursor))
}

func (s *Store) initWatch(ctx context.Context, c *sql.Conn, g Goal, incarnation string, cursor int64) error {
	if g.BindingID == "" {
		if incarnation != "" || s.DBIncarnation() != g.Incarnation {
			return ErrBotAuthority
		}
		if err := checkWatchSource(ctx, c, g); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx, `SELECT coalesce(max(cursor),0) FROM runtime_events WHERE session_id=?`, g.Source).Scan(&cursor); err != nil {
			return err
		}
	} else {
		var inc string
		if err := c.QueryRowContext(ctx, `SELECT db_incarnation FROM bot_workspace_bindings WHERE binding_id=? AND state='active'`, g.BindingID).Scan(&inc); err != nil {
			return err
		}
		if inc != incarnation || inc != g.Incarnation {
			return ErrBotAuthority
		}
	}
	return updateOne(ctx, c, `UPDATE goal_triggers SET initialized=1,cursor=? WHERE goal_id=? AND initialized=0`, []any{cursor, g.ID})
}

// WatchDeadline drives ordinary polling only. NextRoutineDue owns the wake
// and expiry of scheduled scans; neither timers nor scans need a poll loop.
func (s *Store) WatchDeadline(ctx context.Context) (time.Time, error) {
	var due sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(b.deadline_ms) FROM goal_triggers t JOIN goals g ON g.goal_id=t.goal_id
	 JOIN campaign_budgets b ON b.goal_id=t.goal_id LEFT JOIN routines r ON r.goal_id=g.goal_id
	 WHERE g.state='waiting_event' AND t.initialized=1 AND t.source<>? AND r.next_ms IS NULL`, routineTimerSource).Scan(&due)
	if err != nil || !due.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(due.Int64), nil
}

type WatchCursor struct {
	ID      string
	After   uint64
	Pending bool
	Routine bool
	Limit   int
	nextMS  int64 // A scan's CAS token even when an empty page leaves After unchanged.
}

const waitingWatchSQL = `SELECT t.goal_id,t.cursor,
 EXISTS(SELECT 1 FROM goal_events e WHERE e.goal_id=t.goal_id AND e.state='received') AS pending,
 r.goal_id IS NOT NULL,coalesce(nullif(json_extract(r.spec,'$.maxItemsPerScan'),0),32),coalesce(r.next_ms,0)
 FROM goal_triggers t JOIN goals g ON t.goal_id=g.goal_id LEFT JOIN routines r ON r.goal_id=g.goal_id
 WHERE g.state='waiting_event' AND t.initialized=1 AND t.source<>? AND (r.goal_id IS NULL OR
 (r.state='enabled' AND EXISTS(SELECT 1 FROM routine_grants a WHERE a.routine_id=r.routine_id
 AND a.state='active' AND a.revision=1 AND a.digest=r.digest))) `

func (s *Store) WaitingWatches(ctx context.Context) ([]WatchCursor, error) {
	return s.watchCursors(ctx, waitingWatchSQL+`AND r.next_ms IS NULL ORDER BY t.goal_id`, routineTimerSource)
}

// DueWatchScans returns one page opportunity per due Discovery routine. A
// pending cursor is for local inbox assignment only, even if the slot is due.
func (s *Store) DueWatchScans(ctx context.Context, at time.Time) ([]WatchCursor, error) {
	return s.watchCursors(ctx, waitingWatchSQL+`AND r.next_ms IS NOT NULL AND r.deadline_ms>?
	 AND (r.next_ms<=? OR pending) ORDER BY r.next_ms,t.goal_id LIMIT 32`, routineTimerSource, at.UnixMilli(), at.UnixMilli())
}

func (s *Store) watchCursors(ctx context.Context, query string, args ...any) ([]WatchCursor, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchCursor
	for rows.Next() {
		var item WatchCursor
		if err := rows.Scan(&item.ID, &item.After, &item.Pending, &item.Routine, &item.Limit, &item.nextMS); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func assignWatch(ctx context.Context, c *sql.Conn, g Goal, ms int64) error {
	var key string
	err := c.QueryRowContext(ctx, `SELECT source_event_id FROM goal_events WHERE goal_id=? AND state='received' ORDER BY cursor LIMIT 1`, g.ID).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	ep, err := newEpisode(ctx, c, g, key)
	if err != nil {
		return err
	}
	if err := updateOne(ctx, c, `UPDATE goal_events SET state='assigned',episode_id=? WHERE goal_id=? AND source_event_id=? AND state='received'`, []any{ep, g.ID, key}); err != nil {
		return err
	}
	return updateOne(ctx, c, `UPDATE goals SET state='ready',reason='',episode_id=?,due_ms=?,updated_ms=?,revision=revision+1 WHERE goal_id=? AND state='waiting_event'`, []any{ep, ms, ms, g.ID})
}

// IngestWatchPage uses the returned cursor (including filtered-out events),
// never the last matching sequence. The ID and assigned Episode are immutable.
func (s *Store) IngestWatchPage(ctx context.Context, w WatchCursor, incarnation string, page RuntimeEventPage, at time.Time) error {
	if page.Cursor > math.MaxInt64 || page.Cursor < w.After || page.Cursor > page.HighWatermark || len(page.Events) > 32 {
		return ErrInvalid
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		g, err := readGoal(ctx, c, w.ID)
		if err != nil {
			return err
		}
		if g.Mode != "watch" || isRoutineTimer(g) || g.Desired != "active" || !g.Enabled || g.State != "waiting_event" && g.State != "ready" && g.State != "running" {
			return ErrInvalidTransition
		}
		if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
			return err
		}
		var cursor uint64
		var queued bool
		if err := c.QueryRowContext(ctx, `SELECT cursor,EXISTS(SELECT 1 FROM goal_events WHERE goal_id=?1 AND state='received')
		 FROM goal_triggers WHERE goal_id=?1 AND initialized=1`, g.ID).Scan(&cursor, &queued); err != nil {
			return err
		}
		if cursor != w.After {
			if page.Cursor <= cursor && incarnation == g.Incarnation {
				return nil
			}
			return ErrBotConflict
		}
		ms := at.UnixMilli()
		stop := func(state, reason string) error {
			if g.ActiveAttempt != "" {
				return ErrBotBusy
			}
			return updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,revision=revision+1,updated_ms=?,due_ms=NULL WHERE goal_id=?`, []any{state, reason, ms, g.ID})
		}
		if g.Incarnation != incarnation {
			return stop("blocked", "event_source_changed")
		}
		if page.PrunedThrough > cursor {
			return stop("blocked", "event_cursor_expired")
		}
		if ms >= g.Limits.DeadlineMS {
			return stop("budget_exhausted", "budget_deadline")
		}
		if g.BindingID == "" {
			if err := checkWatchSource(ctx, c, g); err != nil {
				return err
			}
		}
		r, err := admittedRoutine(ctx, c, g, ms)
		if err != nil {
			return err
		}
		// Enforce the reviewed cap and slot on this writer. A caller cannot
		// enlarge a scan by changing Limit or bypass it with an empty page.
		if limit := r.Spec.MaxItemsPerScan; limit > 0 && len(page.Events) > limit {
			return ErrInvalid
		}
		if r.ID != "" && len(page.Events) > 0 && (g.State != "waiting_event" || queued) {
			return ErrInvalidTransition
		}
		if r.nextMS > 0 {
			switch {
			case w.nextMS > 0 && w.nextMS < r.nextMS && page.Cursor == cursor:
				return nil // Replay of an already committed empty scan.
			case w.nextMS != r.nextMS || g.State != "waiting_event" || w.Pending != queued:
				return ErrInvalidTransition
			case queued:
				if page.Cursor != cursor {
					return ErrInvalidTransition
				}
				return assignWatch(ctx, c, g, ms)
			case ms < r.nextMS:
				return ErrInvalidTransition
			}
			if _, err := advanceRoutineSlot(ctx, c, r, ms); err != nil {
				return err
			}
		}
		last := cursor
		for _, e := range page.Events {
			if e.SessionID != g.Source || e.Type != g.EventType || !idRE.MatchString(e.ID) || e.Cursor <= last || e.Cursor > page.Cursor {
				return ErrInvalid
			}
			last = e.Cursor
			if r.ID != "" {
				selected, err := selectRoutineEvent(ctx, c, r, e)
				if err != nil {
					return err
				}
				if !selected {
					continue
				}
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO goal_events(goal_id,source_event_id,cursor,state) VALUES(?,?,?,'received') ON CONFLICT(goal_id,source_event_id) DO NOTHING`, g.ID, e.ID, e.Cursor); err != nil {
				return err
			}
		}
		if page.Cursor != cursor {
			if err := updateOne(ctx, c, `UPDATE goal_triggers SET cursor=? WHERE goal_id=? AND cursor=?`, []any{page.Cursor, g.ID, cursor}); err != nil {
				return err
			}
		}
		if g.State != "waiting_event" {
			return nil
		}
		return assignWatch(ctx, c, g, ms)
	})
}
