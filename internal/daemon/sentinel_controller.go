package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func canOfferCard(c *AuthenticatedClient) bool {
	return c.Gate.Permitted(hostapi.CapCardRead) && c.Gate.Permitted(hostapi.CapCardAnswer)
}
func withSentinel(ctx context.Context, c *AuthenticatedClient) context.Context {
	return runtime.WithSentinelTools(ctx, canOfferCard(c), c.Gate.Permitted(hostapi.CapRoutineRead))
}

type deliveryWorker struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// The worker never takes the Home lock. Close joins it before closing SQLite;
// a send is neither a model Run nor a workspace attachment.
func (b *managedBot) stopDelivery() {
	if w := b.delivery; w != nil {
		w.cancel()
		<-w.done
		b.delivery = nil
	}
}

func (d *goalSource) sentinelMaintenance(ctx context.Context, at time.Time) error {
	b, s := d.bot, d.engine.BotStore()
	if due, err := s.NextCardDue(ctx); err != nil {
		return err
	} else if !due.IsZero() && !due.After(at) {
		if err := s.ExpireCards(ctx, at); err != nil {
			return err
		}
	}
	if due, err := s.NextRoutineDue(ctx); err != nil {
		return err
	} else if !due.IsZero() && !due.After(at) {
		if err := s.AdvanceRoutines(ctx, at); err != nil {
			return err
		}
		if active := b.active; active != nil && active.goalID != "" {
			g, err := s.Goal(ctx, active.goalID)
			if err != nil {
				return err
			}
			if g.ActiveAttempt == active.id && (g.Desired != "active" || g.Reason != "") {
				b.cancel("")
			}
		}
	}
	if w := b.delivery; w != nil {
		select {
		case <-w.done:
			b.delivery = nil
			if w.err != nil {
				return w.err
			}
		default:
			return nil
		}
	}
	due, err := s.NextNotificationDue(ctx)
	if err != nil || due.IsZero() || due.After(at) {
		return err
	}
	gate := b.manager.daemon.clients.Gate(b.authority.ClientID)
	if gate == nil || !gate.Permitted(hostapi.CapNotificationManage) {
		return s.PruneNotifications(ctx, at)
	}
	pool := b.manager.daemon.workspaces
	if err := pool.beginBotWork(); err != nil {
		return nil
	}
	send, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	w := &deliveryWorker{cancel: cancel, done: make(chan struct{})}
	b.delivery = w
	gen := gate.Generation()
	go func() {
		defer func() { cancel(); pool.endBotWork(); close(w.done); d.engine.WakeGoals() }()
		release, err := gate.HoldGeneration(send, hostapi.CapNotificationManage, gen, hostapi.CapBotManage)
		if err != nil {
			return
		}
		defer release()
		if !b.manager.daemon.clients.snapshotCurrent() {
			return
		}
		// Delivery status, including uncertain transmission, belongs to the outbox.
		// Failure to persist it leaves a leased claim for bounded reconciliation.
		if err := s.DeliverNotification(send, at); err != nil && send.Err() == nil {
			w.err = errors.New("notification delivery requires reconciliation")
		}
	}()
	return nil
}

// Start a single, explicitly answered direct conversation. It never creates a
// Goal, reissues the historical user input, or borrows another Turn's budget.
func (d *goalSource) continueTurn(ctx context.Context, next session.DirectContinuation, ref **engineReference, release func()) (bool, error) {
	b := d.bot
	pool := b.manager.daemon.workspaces
	issuer, ok := b.currentIssuer()
	gate := b.manager.daemon.clients.Gate(b.authority.ClientID)
	client := &AuthenticatedClient{ClientID: issuer.ClientID, WorkspaceScopes: issuer.WorkspaceScopes, Gate: gate}
	allowed := ok && gate != nil && canOfferCard(client) && gate.Permitted(hostapi.CapBotMemoryRead) && gate.Permitted(hostapi.CapBotInteract)
	var target session.BotBinding
	var err error
	if allowed && next.BindingID != "" {
		target, err = b.binding(ctx, client, next.BindingID)
		if err != nil && !errors.Is(err, session.ErrNotFound) {
			return false, err
		}
		allowed = err == nil && target.State == "active" && target.AuthorityRevision == b.authority.Revision
		if allowed {
			*ref, err = pool.acquireReference(client, target.WorkspaceID, target.DBIncarnation, next.ID)
			if hostapi.CodeOf(err) == hostapi.CodeServerDraining {
				return false, nil
			}
			allowed = err == nil
		}
	}
	s := d.engine.BotStore()
	t, remaining, err := s.ClaimDirectContinuation(ctx, next, allowed)
	if err != nil || t.ID == "" {
		return false, err
	}
	run := &activeBotTurn{id: t.ID, binding: t.BindingID, sessionID: next.SessionID, ref: *ref, done: make(chan struct{})}
	run.scopeGeneration.Store(target.ScopeGeneration)
	guard := b.guardTurn(client, gate.Generation(), []string{hostapi.CapBotMemoryRead, hostapi.CapCardRead, hostapi.CapCardAnswer}, run, target, t.LeaseUntil)
	settle := func(reason string) error {
		finish, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if reason == "" {
			called := false
			err := guard(finish, func() error { called = true; return s.SettleBotTurn(finish, t.ID, t.Fence, "") })
			if called {
				return err
			}
			reason = "authority_lost"
		}
		return s.SettleBotTurn(finish, t.ID, t.Fence, reason)
	}
	admission, err := b.supervisor.StartBotContinuation(withSentinel(ctx, client), t, next.SessionID, next.Deadline, remaining, guard, func(runtime.HostRunSettlement) {
		run.err = settle("")
		release()
		close(run.done)
		d.engine.WakeGoals()
	})
	if err != nil {
		return false, settle("admission_failed")
	}
	run.runID = admission.RunID
	b.active = run
	return true, nil
}
