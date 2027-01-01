package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

const publicationLease = 15 * time.Second

// Publish on the existing single-slot scheduler. The claim and Target lifetime
// are independent of the closed Worker, its wall clock and the model ledger.
func (d *goalSource) publishDue(ctx context.Context) (bool, error) {
	s := d.engine.BotStore()
	at, err := s.NextMergeDue(ctx)
	if err != nil || at.IsZero() || at.After(time.Now()) {
		return false, err
	}
	b := d.bot
	pool := b.manager.daemon.workspaces
	if err := pool.beginBotWork(); err != nil {
		return false, err
	}
	m, err := s.ClaimMerge(ctx, d.owner, publicationLease.Milliseconds())
	if err != nil {
		pool.endBotWork()
		if errors.Is(err, session.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if b.dispatches == nil {
		b.dispatches = make(map[string]*dispatchWorker)
	}
	deadline := time.UnixMilli(m.DeadlineMS)
	// Recovery may inspect expired work. Only guardTurn with the original D can
	// authorize another side effect.
	until := deadline
	if m.State == "issuing" || !until.After(time.Now()) {
		until = time.Now().Add(30 * time.Second)
	}
	work, cancel := context.WithDeadline(context.Background(), until)
	w := &dispatchWorker{home: d.engine, job: m.Job, cancel: cancel, done: make(chan struct{})}
	b.dispatches[m.ID] = w
	authErr := w.authorize(ctx, b, deadline)
	go func() {
		defer close(w.done)
		defer d.engine.WakeGoals()
		defer pool.endBotWork()
		defer cancel()
		// A stopped source can still owe an observation, never a new authorization.
		if authErr != nil && m.State != "issuing" {
			w.err = s.FinishMerge(work, m, "cancelled", "publication_revoked")
			return
		}
		if w.client == nil || w.binding.WorkspaceID != m.Job.Order.WorkspaceID || w.binding.DBIncarnation != m.Job.Order.Incarnation {
			w.err = runtime.SettleUnavailableMerge(work, s, m)
			return
		}
		ref, err := pool.acquireReference(w.client, w.binding.WorkspaceID, w.binding.DBIncarnation, m.ID)
		if err != nil {
			w.err = runtime.SettleUnavailableMerge(work, s, m)
			return
		}
		defer ref.release()
		joined := make(chan struct{})
		go func() {
			defer close(joined)
			tick := time.NewTicker(publicationLease / 3)
			defer tick.Stop()
			for {
				select {
				case <-work.Done():
					return
				case <-ref.revoked:
					cancel()
					return
				case <-tick.C:
					if err := s.RenewMerge(work, m, publicationLease.Milliseconds()); err != nil {
						cancel()
						return
					}
				}
			}
		}()
		guard := func(step context.Context, commit func() error) error {
			if w.guard == nil || authErr != nil {
				return session.ErrBotAuthority
			}
			select {
			case <-ref.revoked:
				return session.ErrBotAuthority
			default:
			}
			return w.guard(step, commit)
		}
		w.err = ref.entry.engine.VerifyAndPublishDeliveryRef(work, s, m, guard)
		cancel()
		<-joined
	}()
	return true, nil
}
