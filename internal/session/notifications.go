package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/notify"
)

// Only these projections cross the Home boundary. Destination details and
// secret references are not even fields on query results or command receipts.
type Notification struct {
	ID, ChannelID, EventID, Kind, State, Reason string
	Revision, Attempts, DueMS                   int64
}

type NotificationChannel struct {
	ID, Kind, State, Reason string
	Revision                int64
}

const notificationSQL = `SELECT d.delivery_id,d.channel_id,d.event_id,e.event_type,d.state,d.reason,d.revision,d.attempts,coalesce(d.due_ms,0)
 FROM notification_deliveries d JOIN notification_events e USING(event_id) `

func scanNotification(row interface{ Scan(...any) error }) (Notification, error) {
	var n Notification
	err := row.Scan(&n.ID, &n.ChannelID, &n.EventID, &n.Kind, &n.State, &n.Reason, &n.Revision, &n.Attempts, &n.DueMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return n, err
}

func (s *Store) Notification(ctx context.Context, id string) (Notification, error) {
	return scanNotification(s.db.QueryRowContext(ctx, notificationSQL+`WHERE d.delivery_id=?`, id))
}

func (s *Store) Notifications(ctx context.Context, after string, limit int) ([]Notification, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, notificationSQL+`WHERE d.delivery_id>? ORDER BY d.delivery_id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Notification, 0)
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) NotificationChannels(ctx context.Context, after string, limit int) ([]NotificationChannel, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, `SELECT channel_id,kind,state,reason,revision FROM notification_channels WHERE channel_id>? ORDER BY channel_id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NotificationChannel, 0)
	for rows.Next() {
		var ch NotificationChannel
		if err := rows.Scan(&ch.ID, &ch.Kind, &ch.State, &ch.Reason, &ch.Revision); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// The daemon checks Owner capability and scope. Capture this exact Home grant
// in the same transaction, never inheriting a destination after re-authorization.
func notificationOwner(ctx context.Context, c *sql.Conn) (string, int64, error) {
	var bot string
	var rev int64
	err := c.QueryRowContext(ctx, `SELECT bot_id,revision FROM bot_authority WHERE singleton=1`).Scan(&bot, &rev)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrBotAuthority
	}
	if err != nil {
		return "", 0, err
	}
	return bot, rev, requireBotAuthority(ctx, c, bot, rev, "")
}

func (s *Store) PutNotificationChannel(ctx context.Context, id string, revision int64, kind, endpoint, secretEnv string) (NotificationChannel, error) {
	if !idRE.MatchString(id) || revision < 0 || !notify.ValidChannel(kind, endpoint, secretEnv) {
		return NotificationChannel{}, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		bot, rev, err := notificationOwner(ctx, c)
		if err != nil {
			return err
		}
		if revision == 0 {
			err = updateOne(ctx, c, `INSERT INTO notification_channels(channel_id,bot_id,authority_revision,revision,kind,state,endpoint,secret_env)
 SELECT ?,?,?,1,?,'enabled',?,? WHERE (SELECT count(*) FROM notification_channels)<16 ON CONFLICT(channel_id) DO NOTHING`, []any{id, bot, rev, kind, endpoint, secretEnv})
		} else {
			err = updateOne(ctx, c, `UPDATE notification_channels SET authority_revision=?,revision=revision+1,kind=?,state='enabled',reason='',endpoint=?,secret_env=? WHERE channel_id=? AND revision=? AND bot_id=?`, []any{rev, kind, endpoint, secretEnv, id, revision, bot})
		}
		if errors.Is(err, ErrNotFound) {
			return ErrBotConflict
		}
		return err
	})
	if err != nil {
		return NotificationChannel{}, err
	}
	return NotificationChannel{ID: id, Kind: kind, State: "enabled", Revision: revision + 1}, nil
}

func (s *Store) DisableNotificationChannel(ctx context.Context, id string, revision int64) (NotificationChannel, error) {
	var out NotificationChannel
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		bot, _, err := notificationOwner(ctx, c)
		if err != nil {
			return err
		}
		err = c.QueryRowContext(ctx, `UPDATE notification_channels SET state='disabled',reason='',revision=revision+1
 WHERE channel_id=? AND revision=? AND bot_id=? AND state!='disabled' RETURNING channel_id,kind,state,revision`, id, revision, bot).Scan(&out.ID, &out.Kind, &out.State, &out.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBotConflict
		}
		return err
	})
	return out, err
}

// A channel test is a durable, explicitly requested side effect. A repeated
// operation may inspect the same delivery, never fan out to another revision.
func (s *Store) TestNotificationChannel(ctx context.Context, id string, revision int64, operation string) (Notification, error) {
	if operation == "" || len(operation) > 512 || revision <= 0 || !idRE.MatchString(id) {
		return Notification{}, ErrInvalid
	}
	key := sha256SumHex(operation)
	var out Notification
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		bot, rev, err := notificationOwner(ctx, c)
		if err != nil {
			return err
		}
		ms := time.Now().UnixMilli()
		_, err = c.ExecContext(ctx, `INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,test_channel_id,occurred_ms,expires_ms)
 SELECT 'test',?,revision,'channel.test',bot_id,authority_revision,channel_id,?,? FROM notification_channels
 WHERE channel_id=? AND revision=? AND state='enabled' AND bot_id=? AND authority_revision=?
 ON CONFLICT(source_id) WHERE source_kind='test' DO NOTHING`, key, ms, ms+600000, id, revision, bot, rev)
		if err != nil {
			return err
		}
		out, err = scanNotification(c.QueryRowContext(ctx, notificationSQL+`WHERE e.source_kind='test' AND e.source_id=? AND e.test_channel_id=? AND e.source_revision=? AND e.authority_revision=?`, key, id, revision, rev))
		if errors.Is(err, ErrNotFound) {
			return ErrBotConflict
		}
		return err
	})
	return out, err
}
