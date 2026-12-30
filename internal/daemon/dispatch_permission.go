package daemon

import (
	"context"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Only the live peer owns this callback. Its nonce and choices never enter
// the durable Sentinel inbox, global receipts, or a later execution.
type dispatchPermission struct {
	view  hostapi.DispatchPermission
	ctx   context.Context
	reply chan string
}

func (w *dispatchWorker) permission(ctx context.Context, p dispatch.Permission) (string, error) {
	if p.ID == "" || p.Title == "" || len(p.Title) > 512 || !bot.SafeText(p.Title) || strings.ContainsAny(p.Title, "/\\\n") || len(p.Options) == 0 {
		return "", session.ErrBotAuthority
	}
	for _, o := range p.Options {
		if o != "allow_once" && o != "reject_once" {
			return "", session.ErrBotAuthority
		}
	}
	j, err := w.home.BotStore().Dispatch(ctx, w.job.ID)
	if err != nil || j.State != "running" || j.Target != p.Target || j.Fence != w.job.Fence || j.Owner != w.job.Owner {
		return "", session.ErrBotAuthority
	}
	pending := &dispatchPermission{ctx: ctx, reply: make(chan string, 1), view: hostapi.DispatchPermission{PermissionID: p.ID, Title: p.Title, Options: p.Options, Fence: j.Fence, Target: hostapi.DispatchRunRef(p.Target)}}
	w.mu.Lock()
	if w.live != nil {
		w.mu.Unlock()
		return "", session.ErrBotBusy
	}
	w.live = pending
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		if w.live == pending {
			w.live = nil
		}
		w.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case decision := <-pending.reply:
		if err := w.home.BotStore().CheckDispatch(ctx, j.Lease); err != nil {
			return "", err
		}
		if err := w.guard(ctx, ctx.Err); err != nil {
			return "", err
		}
		return decision, nil
	}
}

func (w *dispatchWorker) currentPermission() *hostapi.DispatchPermission {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.live == nil || w.live.ctx.Err() != nil {
		return nil
	}
	v := w.live.view
	return &v
}

func (w *dispatchWorker) answer(ctx context.Context, p hostapi.DispatchPermissionRequest) error {
	if p.BotID != w.job.Order.BotID || p.DispatchID != w.job.ID || p.Fence != w.job.Fence {
		return session.ErrBotConflict
	}
	if err := w.home.BotStore().CheckDispatch(ctx, w.job.Lease); err != nil {
		return err
	}
	return w.guard(ctx, func() error {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.live == nil || w.live.ctx.Err() != nil {
			return session.ErrNotFound
		}
		v := w.live.view
		if v.PermissionID != p.PermissionID || v.Target.SessionID != p.SessionID || v.Target.RunID != p.RunID || v.Target.Epoch != p.Epoch || !slices.Contains(v.Options, p.Decision) {
			return session.ErrBotConflict
		}
		w.live.reply <- p.Decision
		w.live = nil
		return nil
	})
}
