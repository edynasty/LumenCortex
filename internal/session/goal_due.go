package session

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// GoalEpisodeEvent returns only a controlled reference, never an external
// payload or a notification ID from another delivery protocol.
func (s *Store) GoalEpisodeEvent(ctx context.Context, episodeID string) (string, int64, error) {
	var id string
	var cursor int64
	err := s.db.QueryRowContext(ctx, `SELECT source_event_id,cursor FROM goal_events WHERE episode_id=? AND state='assigned'`, episodeID).Scan(&id, &cursor)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return id, cursor, err
}

func (s *Store) NextGoal(ctx context.Context) (string, time.Time, error) {
	var id string
	var due int64
	err := s.db.QueryRowContext(ctx, `SELECT goal_id,due_ms FROM goals WHERE state='ready' ORDER BY due_ms,goal_id LIMIT 1`).Scan(&id, &due)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, nil
	}
	return id, time.UnixMilli(due), err
}

// Fail closed before a claim if an explicit dependency is unavailable. Never
// turn a transient capacity or quiesce refusal into a permanent grant change.
func (s *Store) BlockGoal(ctx context.Context, g Goal, reason string) error {
	if err := checkReason(reason); err != nil {
		return err
	}
	return updateOne(ctx, s.db, `UPDATE goals SET state='blocked',reason=?,revision=revision+1,due_ms=NULL,updated_ms=? WHERE goal_id=? AND revision=? AND state IN ('ready','waiting_event')`, []any{reason, time.Now().UnixMilli(), g.ID, g.Revision})
}

func invalidateGoals(ctx context.Context, c *sql.Conn, botID, bindingID, reason string) error {
	_, err := c.ExecContext(ctx, `UPDATE goals SET state=CASE WHEN active_attempt IS NULL THEN 'blocked' ELSE state END,
 reason=?1,revision=revision+1,updated_ms=?2,due_ms=NULL WHERE (bot_id=?3 OR binding_id=?4)
 AND state NOT IN ('failed','completed','cancelled','blocked') AND reason<>?1`, reason, time.Now().UnixMilli(), nullString(botID), nullString(bindingID))
	return err
}
