package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/notify"
)

const (
	notificationLease     = 30 * time.Second
	notificationRetention = 7 * 24 * time.Hour
)

// An outstanding lease only delays the same channel. In particular a due
// sibling must not spin the scheduler while another request awaits recovery.
const nextNotificationSQL = `SELECT d.delivery_id,d.due_ms FROM notification_deliveries d
 WHERE d.due_ms IS NOT NULL AND (d.state='delivering' OR NOT EXISTS(
 SELECT 1 FROM notification_deliveries busy WHERE busy.channel_id=d.channel_id AND busy.state='delivering'))
 ORDER BY d.due_ms,d.delivery_id LIMIT 1`

func (s *Store) NextNotificationDue(ctx context.Context) (time.Time, error) {
	var due sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(wake) FROM (
 SELECT due_ms AS wake FROM (`+nextNotificationSQL+`)
 UNION ALL SELECT min(expires_ms)+? FROM notification_events)`, notificationRetention.Milliseconds()).Scan(&due)
	if err != nil || !due.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(due.Int64), nil
}

type notificationWork struct {
	notify.Request
	channelID, state                    string
	revision, channelRevision, attempts int64
}

func readNotificationWork(ctx context.Context, c *sql.Conn, id string) (notificationWork, error) {
	var w notificationWork
	err := c.QueryRowContext(ctx, `SELECT d.delivery_id,d.event_id,d.channel_id,d.channel_revision,d.revision,d.attempts,d.state,
 e.event_type,e.occurred_ms,e.expires_ms,ch.kind,ch.endpoint,ch.secret_env FROM notification_deliveries d
 JOIN notification_events e USING(event_id) JOIN notification_channels ch USING(channel_id) WHERE d.delivery_id=?`, id).Scan(
		&w.DeliveryID, &w.EventID, &w.channelID, &w.channelRevision, &w.revision, &w.attempts, &w.state, &w.EventType, &w.OccurredMS, &w.ExpiresMS, &w.Kind, &w.Endpoint, &w.SecretEnv)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return w, err
}

// Current-state checks are independent of eager invalidation by triggers. Check
// the exact generation, not merely that a similar source still exists. This
// query reads no display text, history, objective, arguments or model output.
func (w notificationWork) eligible(ctx context.Context, c *sql.Conn, ms int64) (bool, error) {
	var bot, binding string
	var authority int64
	err := c.QueryRowContext(ctx, `SELECT e.bot_id,coalesce(e.binding_id,''),e.authority_revision
 FROM notification_events e JOIN notification_channels ch ON ch.channel_id=?1 AND ch.revision=?2
 WHERE e.event_id=?3 AND ch.state='enabled' AND ch.bot_id=e.bot_id AND ch.authority_revision=e.authority_revision
 AND NOT EXISTS(SELECT 1 FROM source_fences f WHERE (f.scope_kind IN ('privacy','session') AND f.scope_ref=e.session_id)
  OR (f.scope_kind='source' AND f.scope_ref='session:'||e.session_id))
 AND (e.goal_id IS NULL OR EXISTS(SELECT 1 FROM goals g WHERE g.goal_id=e.goal_id AND g.reason!='session_fenced'
  AND NOT EXISTS(SELECT 1 FROM source_fences f WHERE f.scope_kind IN ('privacy','session') AND
   (f.scope_ref=g.control_session_id OR f.scope_ref IN (SELECT session_id FROM goal_episodes WHERE goal_id=g.goal_id)
   OR (g.binding_id IS NULL AND f.scope_ref IN (SELECT source FROM goal_triggers WHERE goal_id=g.goal_id))))
  AND (e.source_kind='routine' OR (g.desired!='cancelled' AND NOT EXISTS(SELECT 1 FROM routines r
    WHERE r.goal_id=g.goal_id AND r.state NOT IN ('enabled','blocked','completed'))))))
 AND CASE e.source_kind
 WHEN 'test' THEN e.test_channel_id=ch.channel_id AND e.source_revision=ch.revision
 WHEN 'goal' THEN EXISTS(SELECT 1 FROM goals WHERE goal_id=e.source_id AND CASE
  WHEN acceptance_version=2 AND e.event_type='goal.reconciliation_required' THEN reconcile_event_revision=e.source_revision
  ELSE revision=e.source_revision AND state IN ('completed','blocked','budget_exhausted') END)
 WHEN 'routine' THEN EXISTS(SELECT 1 FROM routines WHERE routine_id=e.source_id AND revision=e.source_revision AND reason!='session_fenced'
  AND 'routine.'||state=e.event_type AND (state NOT IN ('enabled','proposed') OR deadline_ms>?4))
 WHEN 'card' THEN EXISTS(SELECT 1 FROM sentinel_cards s WHERE s.card_id=e.source_id AND s.revision=e.source_revision
  AND 'card.'||s.state=e.event_type AND s.presentation_json IS NOT NULL AND (s.state='expired' OR (s.expires_ms>?4 AND
   (EXISTS(SELECT 1 FROM bot_turns t WHERE t.turn_id=s.turn_id AND t.session_id=s.session_id AND t.epoch=s.run_epoch AND t.state='awaiting_card')
    OR EXISTS(SELECT 1 FROM goals g JOIN session_goal_policy p ON p.session_id=g.control_session_id
     WHERE g.goal_id=s.goal_id AND g.episode_id=s.episode_id AND g.state='paused' AND g.reason='awaiting_card'
     AND g.desired='active' AND p.enabled AND p.revision=s.policy_revision))))) END`, w.channelID, w.channelRevision, w.EventID, ms).Scan(&bot, &binding, &authority)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = requireBotAuthority(ctx, c, bot, authority, binding)
	if errors.Is(err, ErrBotAuthority) {
		return false, nil
	}
	return err == nil, err
}

func (w notificationWork) transition(ctx context.Context, c *sql.Conn, state, reason string, due any) error {
	return updateOne(ctx, c, `UPDATE notification_deliveries SET state=?,reason=?,due_ms=?,revision=revision+1,
 attempts=attempts+CASE WHEN ?='delivering' THEN 1 ELSE 0 END WHERE delivery_id=? AND revision=?`, []any{state, reason, due, state, w.DeliveryID, w.revision})
}

// Once the bounded automatic attempts are exhausted an Owner can explicitly
// authorize one last send. Never bypass an active lease, a Retry-After, or TTL.
func (s *Store) RetryNotification(ctx context.Context, id string, revision int64) (Notification, error) {
	var out Notification
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		w, err := readNotificationWork(ctx, c, id)
		if err != nil {
			return err
		}
		if w.revision != revision {
			return ErrBotConflict
		}
		if w.attempts >= notify.MaxAttempts+1 || (w.state != "unavailable" && w.state != "permanent_failure" && w.state != "exhausted") {
			return ErrInvalidTransition
		}
		ms := time.Now().UnixMilli()
		if w.ExpiresMS <= ms {
			return ErrInvalidTransition
		}
		ok, err := w.eligible(ctx, c, ms)
		if err != nil {
			return err
		}
		if !ok {
			return ErrBotAuthority
		}
		if err := w.transition(ctx, c, "queued", "manual_retry", ms); err != nil {
			return err
		}
		out, err = scanNotification(c.QueryRowContext(ctx, notificationSQL+`WHERE d.delivery_id=?`, id))
		return err
	})
	return out, err
}

func (w notificationWork) settle(ctx context.Context, c *sql.Conn, now time.Time, result notify.Result) error {
	var due any
	if result.State == "retry_wait" || result.State == "delivery_unknown" {
		ok, err := w.eligible(ctx, c, now.UnixMilli())
		if err != nil {
			return err
		}
		switch {
		case !ok:
			result.State = "suppressed"
		case now.Add(result.RetryAfter).UnixMilli() >= w.ExpiresMS:
			result.State = "expired"
		case w.attempts >= notify.MaxAttempts:
			result.State = "exhausted"
		default:
			next := notify.NextRetry(now, w.attempts, result.RetryAfter, w.ExpiresMS)
			if next.IsZero() {
				result.State = "expired"
			} else {
				due = next.UnixMilli()
			}
		}
	}
	if err := w.transition(ctx, c, result.State, result.Reason, due); err != nil {
		return err
	}
	if result.BlockChannel {
		// A response from an old endpoint must never block a replacement.
		_, err := c.ExecContext(ctx, `UPDATE notification_channels SET state='blocked',reason=?,revision=revision+1
 WHERE channel_id=? AND revision=? AND state='enabled'`, result.Reason, w.channelID, w.channelRevision)
		return err
	}
	return nil
}

// Bounded retention shares the scheduler but never requires permission to send.
// Cascades also cover events that never had an enabled channel.
func pruneNotifications(ctx context.Context, c *sql.Conn, at time.Time) error {
	_, err := c.ExecContext(ctx, `DELETE FROM notification_events WHERE event_id IN (
 SELECT event_id FROM notification_events WHERE expires_ms<=? ORDER BY expires_ms LIMIT 64)`, at.Add(-notificationRetention).UnixMilli())
	return err
}

func (s *Store) PruneNotifications(ctx context.Context, at time.Time) error {
	return s.writeTx(ctx, func(c *sql.Conn) error { return pruneNotifications(ctx, c, at) })
}

func (s *Store) claimNotification(ctx context.Context, at time.Time) (notificationWork, error) {
	var claimed notificationWork
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		if err := pruneNotifications(ctx, c, at); err != nil {
			return err
		}
		var id string
		var due int64
		err := c.QueryRowContext(ctx, nextNotificationSQL).Scan(&id, &due)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil || due > at.UnixMilli() {
			return err
		}
		w, err := readNotificationWork(ctx, c, id)
		if err != nil {
			return err
		}
		if w.state == "delivering" {
			// A previous process may have reached the receiver. Never produce a
			// fresh identity or replay the business transaction.
			return w.settle(ctx, c, at, notify.Result{State: "delivery_unknown", Reason: "possibly_sent"})
		}
		if w.ExpiresMS <= at.UnixMilli() {
			return w.transition(ctx, c, "expired", "ttl", nil)
		}
		ok, err := w.eligible(ctx, c, at.UnixMilli())
		if err != nil {
			return err
		}
		if !ok {
			return w.transition(ctx, c, "suppressed", "source_changed", nil)
		}
		if err := w.transition(ctx, c, "delivering", "", at.Add(notificationLease).UnixMilli()); err != nil {
			return err
		}
		w.revision++
		w.attempts++
		claimed = w
		return nil
	})
	return claimed, err
}

// DeliverNotification is called by the daemon's bounded worker, not an Agent
// Run. No connection or transaction survives across the external side effect.
func (s *Store) DeliverNotification(ctx context.Context, at time.Time) error {
	return s.deliverNotification(ctx, at, notify.Deliver)
}

func (s *Store) deliverNotification(ctx context.Context, at time.Time, send func(context.Context, notify.Request) notify.Result) error {
	w, err := s.claimNotification(ctx, at)
	if err != nil || w.DeliveryID == "" {
		return err
	}
	// The last short transaction is the send admission linearization point.
	// Subsequent revocation prevents retries but preserves this attempt's truth.
	admitted := false
	err = s.writeTx(ctx, func(c *sql.Conn) error {
		var live bool
		ms := max(at.UnixMilli(), time.Now().UnixMilli())
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notification_deliveries
 WHERE delivery_id=? AND revision=? AND state='delivering' AND due_ms>?)`, w.DeliveryID, w.revision, ms).Scan(&live); err != nil || !live {
			return err
		}
		if w.ExpiresMS <= ms {
			return w.transition(ctx, c, "expired", "ttl", nil)
		}
		ok, err := w.eligible(ctx, c, ms)
		if err != nil {
			return err
		}
		if !ok {
			return w.transition(ctx, c, "suppressed", "source_changed", nil)
		}
		admitted = true
		return nil
	})
	if err != nil || !admitted {
		return err
	}
	result := send(ctx, w.Request)
	// Cancellation after a send must not erase an accepted/uncertain outcome.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	now := time.Now()
	if now.Before(at) {
		now = at
	}
	return s.writeTx(finish, func(c *sql.Conn) error { return w.settle(finish, c, now, result) })
}
