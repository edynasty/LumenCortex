package daemon

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Authorization needs the source fence and high watermark, never its past
// events. SQLite cursors are signed rowids; no record can follow MaxInt64.
func (b *managedBot) watchWatermark(ctx context.Context, c *AuthenticatedClient, g session.Goal) (uint64, error) {
	page, err := b.watchPageLimit(ctx, c, g, math.MaxInt64, 1)
	return page.HighWatermark, err
}

// Use the existing durable event log as the source. A cold workspace does
// not receive a keepalive attachment, a new Engine or a background Run.
func (b *managedBot) watchPageLimit(ctx context.Context, c *AuthenticatedClient, g session.Goal, after uint64, limit int) (session.RuntimeEventPage, error) {
	if limit < 1 || limit > 32 {
		return session.RuntimeEventPage{}, session.ErrInvalid
	}
	source := b.engine
	if g.BindingID != "" {
		if !c.Gate.Permitted(hostapi.CapEventsHistory) {
			return session.RuntimeEventPage{}, session.ErrBotAuthority
		}
		target, err := b.binding(ctx, c, g.BindingID)
		if err != nil || target.State != "active" || target.DBIncarnation != g.Incarnation {
			return session.RuntimeEventPage{}, session.ErrBotAuthority
		}
		ref, err := b.manager.daemon.workspaces.acquireReference(c, target.WorkspaceID, target.DBIncarnation, g.ID)
		if err != nil {
			return session.RuntimeEventPage{}, err
		}
		defer ref.release()
		source = ref.entry.engine
	}
	if source.StateInfo().DBIncarnation != g.Incarnation {
		return session.RuntimeEventPage{}, session.ErrBotAuthority
	}
	return source.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{SessionID: g.Source, After: after, Type: g.EventType, Limit: limit})
}

func (b *managedBot) authorizeGoal(ctx context.Context, c *AuthenticatedClient, g session.Goal, revision int64) (session.Goal, error) {
	store := b.engine.BotStore()
	if g.Mode != "watch" || g.BindingID == "" {
		return store.GoalControl(ctx, g.ID, revision, "authorize")
	}
	cursor, err := b.watchWatermark(ctx, c, g)
	if err != nil {
		return session.Goal{}, err
	}
	return store.AuthorizeBoundWatch(ctx, g.ID, revision, g.Incarnation, cursor)
}

// Poll only approved sources via Scheduler.DueSource. The source has at most
// 32 in-memory records per page. Do not fetch another page until the durable
// inbox has drained; retention gaps are surfaced rather than silently skipped.
func (d *goalSource) pollWatches(ctx context.Context, at time.Time) error {
	list, err := d.engine.BotStore().WaitingWatches(ctx)
	if err != nil {
		return err
	}
	return d.processWatches(ctx, at, list, false)
}

func (d *goalSource) scanDueWatches(ctx context.Context, at time.Time) error {
	list, err := d.engine.BotStore().DueWatchScans(ctx, at)
	if err != nil {
		return err
	}
	return d.processWatches(ctx, at, list, true)
}

func (d *goalSource) processWatches(ctx context.Context, at time.Time, list []session.WatchCursor, scheduled bool) error {
	if len(list) == 0 {
		return nil
	}
	b := d.bot
	s := d.engine.BotStore()
	issuer, ok := b.currentIssuer()
	if !ok {
		return session.ErrBotAuthority
	}
	c := &AuthenticatedClient{ClientID: issuer.ClientID, WorkspaceScopes: issuer.WorkspaceScopes, Gate: b.manager.daemon.clients.Gate(issuer.ClientID)}
	for _, w := range list {
		g, err := s.Goal(ctx, w.ID)
		if err != nil {
			return err
		}
		if w.Routine && (c.Gate == nil || !c.Gate.Permitted(hostapi.CapRoutineApprove) || !c.Gate.Permitted(hostapi.CapRoutineManage)) {
			if err := s.BlockGoal(ctx, g, "routine_revoked"); err != nil {
				return err
			}
			continue
		}
		page := session.RuntimeEventPage{Cursor: w.After, HighWatermark: w.After}
		if !w.Pending && g.Limits.DeadlineMS > at.UnixMilli() {
			page, err = b.watchPageLimit(ctx, c, g, w.After, w.Limit)
			if err != nil {
				if ctx.Err() != nil || hostapi.CodeOf(err) == hostapi.CodeServerDraining {
					return ctx.Err()
				}
				reason := "event_source_unavailable"
				if errors.Is(err, session.ErrEventCursorExpired) {
					reason = "event_cursor_expired"
				} else if errors.Is(err, session.ErrFenced) || errors.Is(err, session.ErrBotAuthority) {
					reason = "event_source_changed"
				}
				if err := s.BlockGoal(ctx, g, reason); err != nil {
					return err
				}
				continue
			}
			if !scheduled && page.Cursor == w.After && page.PrunedThrough <= w.After {
				continue
			}
		}
		if err := s.IngestWatchPage(ctx, w, g.Incarnation, page, at); err != nil {
			return err
		}
	}
	return nil
}
