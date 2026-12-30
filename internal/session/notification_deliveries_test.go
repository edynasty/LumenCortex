package session

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/notify"
)

func notificationChannel(t *testing.T, s *Store, kind string) NotificationChannel {
	t.Helper()
	endpoint, env := "", ""
	if kind == "webhook" {
		endpoint, env = "https://alerts.example/notify", "LCX_NOTIFY_ALERTS"
	}
	ch, err := s.PutNotificationChannel(t.Context(), kind, 0, kind, endpoint, env)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func notificationTest(t *testing.T, s *Store, ch NotificationChannel, op string) Notification {
	t.Helper()
	n, err := s.TestNotificationChannel(t.Context(), ch.ID, ch.Revision, op)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func notificationState(t *testing.T, s *Store, id, state string) Notification {
	t.Helper()
	n, err := s.Notification(t.Context(), id)
	if err != nil || n.State != state {
		t.Fatalf("want %s, got %+v: %v", state, n, err)
	}
	return n
}

func TestNotificationOutboxAtomicFanoutRecovery(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	notificationChannel(t, s, "system")
	notificationChannel(t, s, "webhook")
	g := readyGoal(t, s, p)
	// Trigger writes must disappear with the parent business transaction.
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, `UPDATE goals SET state='blocked',reason='plan',due_ms=NULL,revision=revision+1 WHERE goal_id=?`, g.ID); err != nil {
			return err
		}
		return ErrInvalidTransition
	})
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	if rows, err := s.Notifications(ctx, "", 100); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err := s.BlockGoal(ctx, g, "source_changed"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE goals SET state=state WHERE goal_id=?`, g.ID); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Notifications(ctx, "", 100)
	if err != nil || len(rows) != 2 || rows[0].EventID != rows[1].EventID || rows[0].ID == rows[1].ID || rows[0].ChannelID == rows[1].ChannelID {
		t.Fatal(rows, err)
	}
	at := time.Now().Add(time.Second)
	var first notify.Request
	var osID string
	send := func(_ context.Context, r notify.Request) notify.Result {
		if r.EventType != "goal.blocked" {
			t.Fatal(r.EventType)
		}
		if r.Kind == "system" {
			osID = r.DeliveryID
			return notify.Result{State: "accepted", Reason: "accepted_by_os"}
		}
		first = r
		return notify.Result{State: "retry_wait", Reason: "rate_limited", RetryAfter: time.Minute}
	}
	for range 2 {
		if err := s.deliverNotification(ctx, at, send); err != nil {
			t.Fatal(err)
		}
	}
	notificationState(t, s, osID, "accepted")
	retry := notificationState(t, s, first.DeliveryID, "retry_wait")
	if retry.DueMS != at.Add(time.Minute).UnixMilli() || retry.Attempts != 1 {
		t.Fatal(retry)
	}
	if _, err := s.RetryNotification(ctx, retry.ID, retry.Revision); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	wake, err := reopened.NextNotificationDue(ctx)
	if err != nil || wake.UnixMilli() != retry.DueMS {
		t.Fatal(wake, err)
	}
	if err := reopened.deliverNotification(ctx, wake, func(_ context.Context, r notify.Request) notify.Result {
		if r != first {
			t.Fatal("changed retry identity")
		}
		return notify.Result{State: "accepted", Reason: "accepted_by_webhook"}
	}); err != nil {
		t.Fatal(err)
	}
	if n := notificationState(t, s, retry.ID, "accepted"); n.Attempts != 2 {
		t.Fatal(n)
	}
	if n := notificationState(t, s, osID, "accepted"); n.Attempts != 1 {
		t.Fatal(n)
	}
	if after, err := s.Goal(ctx, g.ID); err != nil || after.State != "blocked" || after.Revision != g.Revision+1 || after.Budget != g.Budget {
		t.Fatal(after, err)
	}
}

func TestNotificationLeasesUnknownRetryAndFencing(t *testing.T) {
	ctx := t.Context()
	s, _ := goalFixture(t)
	ch := notificationChannel(t, s, "webhook")
	n := notificationTest(t, s, ch, "one")
	if replay := notificationTest(t, s, ch, "one"); replay != n {
		t.Fatal(replay)
	}
	at := time.Now().Add(time.Second)
	w, err := s.claimNotification(ctx, at)
	if err != nil || w.DeliveryID != n.ID {
		t.Fatal(err)
	}
	// Simulate a lost process after the receiver accepted the attempt.
	if err := s.deliverNotification(ctx, at.Add(notificationLease), nil); err != nil {
		t.Fatal(err)
	}
	unknown := notificationState(t, s, n.ID, "delivery_unknown")
	if unknown.Reason != "possibly_sent" || unknown.Attempts != 1 {
		t.Fatal(unknown)
	}
	err = s.writeTx(ctx, func(c *sql.Conn) error { return w.settle(ctx, c, at, notify.Result{State: "accepted"}) })
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("late worker superseded recovery", err)
	}
	if err := s.deliverNotification(ctx, time.UnixMilli(unknown.DueMS), func(_ context.Context, r notify.Request) notify.Result {
		if r != w.Request {
			t.Fatal("recovery changed destination or identity")
		}
		return notify.Result{State: "unavailable", Reason: "credential_unavailable"}
	}); err != nil {
		t.Fatal(err)
	}
	failed := notificationState(t, s, n.ID, "unavailable")
	queued, err := s.RetryNotification(ctx, n.ID, failed.Revision)
	if err != nil || queued.ID != n.ID || queued.EventID != n.EventID || queued.Attempts != 2 || queued.State != "queued" {
		t.Fatal(queued, err)
	}
	if _, err := s.RetryNotification(ctx, n.ID, failed.Revision); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	if _, err := s.PutNotificationChannel(ctx, ch.ID, ch.Revision, ch.Kind, "https://replacement.example/notify", "LCX_NOTIFY_REPLACEMENT"); err != nil {
		t.Fatal(err)
	}
	notificationState(t, s, n.ID, "suppressed")
	if err := s.deliverNotification(ctx, at, nil); err != nil {
		t.Fatal(err)
	}
}

func TestNotificationConcurrentSendDisableAndAuthority(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	ch := notificationChannel(t, s, "system")
	n := notificationTest(t, s, ch, "test")
	at := time.Now().Add(time.Second)
	var calls atomic.Int32
	var workers sync.WaitGroup
	for range 5 {
		workers.Go(func() {
			err := s.deliverNotification(ctx, at, func(_ context.Context, r notify.Request) notify.Result {
				calls.Add(1)
				// A write from inside the transport would deadlock if a claim held
				// the Home connection over the external side effect.
				if _, err := s.DisableNotificationChannel(ctx, ch.ID, ch.Revision); err != nil {
					t.Error(err)
				}
				return notify.Result{State: "accepted", Reason: "accepted_by_os"}
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	notificationState(t, s, n.ID, "accepted")
	if _, err := s.TestNotificationChannel(ctx, ch.ID, ch.Revision, "other"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	web := notificationChannel(t, s, "webhook")
	pending := notificationTest(t, s, web, "pending")
	if err := s.RevokeBot(ctx, p.BotID, p.AuthorityRevision, "revoked"); err != nil {
		t.Fatal(err)
	}
	notificationState(t, s, pending.ID, "suppressed")
	if _, err := s.EnableBot(ctx, p.BotID, "owner", 2, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TestNotificationChannel(ctx, web.ID, web.Revision, "old"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	if err := s.deliverNotification(ctx, at, nil); err != nil {
		t.Fatal(err)
	}
}

func TestNotificationTTLRetentionRetryAndChannelFailure(t *testing.T) {
	ctx := t.Context()
	s, _ := goalFixture(t)
	ch := notificationChannel(t, s, "webhook")
	n := notificationTest(t, s, ch, "ttl")
	at := time.Now().Add(time.Second)
	if err := s.deliverNotification(ctx, at, func(context.Context, notify.Request) notify.Result {
		return notify.Result{State: "retry_wait", Reason: "rate_limited", RetryAfter: time.Hour}
	}); err != nil {
		t.Fatal(err)
	}
	notificationState(t, s, n.ID, "expired")
	late := notificationTest(t, s, ch, "never sent")
	if err := s.deliverNotification(ctx, at.Add(time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if got := notificationState(t, s, late.ID, "expired"); got.Attempts != 0 {
		t.Fatal(got)
	}
	for _, op := range []string{"blocked", "backlog"} {
		notificationTest(t, s, ch, op)
	}
	if err := s.deliverNotification(ctx, at, func(context.Context, notify.Request) notify.Result {
		return notify.Result{State: "permanent_failure", Reason: "credential_refused", BlockChannel: true}
	}); err != nil {
		t.Fatal(err)
	}
	channels, err := s.NotificationChannels(ctx, "", 100)
	if err != nil || len(channels) != 1 || channels[0].State != "blocked" || channels[0].Revision <= ch.Revision {
		t.Fatal(channels, err)
	}
	rows, err := s.Notifications(ctx, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]int{}
	for _, r := range rows {
		states[r.State]++
	}
	if states["suppressed"] != 1 || states["permanent_failure"] != 1 || states["expired"] != 2 {
		t.Fatal(states)
	}
	if err := s.deliverNotification(ctx, at.Add(notificationRetention+time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Notification(ctx, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if due, err := s.NextNotificationDue(ctx); err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
}

func TestNotificationRoutineProposalDeadlineAndRetraction(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	notificationChannel(t, s, "system")
	deadline := time.Now().Add(time.Minute)
	for _, id := range []string{"proposal", "stale"} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO routines(routine_id,bot_id,authority_revision,scope_generation,incarnation,session_id,run_id,epoch,execution_id,spec,digest,deadline_ms)
 VALUES(?,?,?,1,'home','origin','run',1,?,'{"title":"PRIVATE"}','digest',?)`, id, p.BotID, p.AuthorityRevision, id, deadline.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE routines SET state='rejected',revision=revision+1 WHERE routine_id='stale'`); err != nil {
		t.Fatal(err)
	}
	if err := s.deliverNotification(ctx, deadline.Add(time.Second), nil); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Notifications(ctx, "", 100)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	states := map[string]int{}
	for _, row := range rows {
		if row.Kind != "routine.proposed" || row.Attempts != 0 {
			t.Fatal(row)
		}
		states[row.State]++
	}
	if states["expired"] != 1 || states["suppressed"] != 1 {
		t.Fatal(rows)
	}
}

func TestNotificationAutomaticExhaustionAndManualCeiling(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	notificationChannel(t, s, "webhook")
	g := readyGoal(t, s, p)
	if err := s.BlockGoal(ctx, g, "unavailable"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Notifications(ctx, "", 100)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	n := rows[0]
	fail := func(_ context.Context, r notify.Request) notify.Result {
		if r.DeliveryID != n.ID || r.EventID != n.EventID {
			t.Fatal("identity changed")
		}
		return notify.Result{State: "retry_wait", Reason: "remote_unavailable"}
	}
	for attempt := int64(1); attempt <= 6; attempt++ {
		if err := s.deliverNotification(ctx, time.UnixMilli(n.DueMS), fail); err != nil {
			t.Fatal(err)
		}
		state := "retry_wait"
		if attempt == 6 {
			state = "exhausted"
		}
		n = notificationState(t, s, n.ID, state)
		if n.Attempts != attempt {
			t.Fatal(n)
		}
	}
	n, err = s.RetryNotification(ctx, n.ID, n.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.deliverNotification(ctx, time.UnixMilli(n.DueMS), fail); err != nil {
		t.Fatal(err)
	}
	n = notificationState(t, s, n.ID, "exhausted")
	if _, err := s.RetryNotification(ctx, n.ID, n.Revision); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
}
func TestNotificationPrivacyAndStaleCard(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	notificationChannel(t, s, "system")
	g := readyGoal(t, s, p)
	if err := s.BlockGoal(ctx, g, "source_changed"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at) VALUES('privacy',?,1,'delete','active','now','now')`, g.ControlSessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sentinel_cards(card_id,bot_id,authority_revision,session_id,run_id,run_epoch,execution_id,source_fence,turn_id,policy_revision,spec_digest,high_water,state,presentation_json,decision_digest,created_ms,expires_ms)
 VALUES('question',?,?,'conversation','run',1,'execution',1,'turn',1,'digest',0,'staged','{"message":"SECRET"}','digest',0,?)`, p.BotID, p.AuthorityRevision, time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sentinel_cards SET state='pending',revision=revision+1 WHERE card_id='question'`); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Notifications(ctx, "", 100)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, row := range rows {
		if row.Kind == "card.pending" && row.State != "queued" || row.Kind == "goal.blocked" && row.State != "suppressed" {
			t.Fatal(row)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sentinel_cards SET state='answered',revision=revision+1 WHERE card_id='question'`); err != nil {
		t.Fatal(err)
	}
	if err := s.deliverNotification(ctx, time.Now().Add(time.Second), nil); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		notificationState(t, s, row.ID, "suppressed")
	}
}
