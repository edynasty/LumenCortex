package daemon

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// A DueSource on the private Engine's existing Scheduler. It never runs a
// provider on the scheduler goroutine or owns a timer of its own.
type goalSource struct {
	bot    *managedBot
	engine *runtime.Engine
	owner  string
	retry  time.Time // scheduler goroutine only
	poll   time.Time
}

func (d *goalSource) NextDue(ctx context.Context) (time.Time, error) {
	store := d.engine.BotStore()
	_, due, err := store.NextGoal(ctx)
	if err != nil {
		return due, err
	}
	deadline, err := store.WatchDeadline(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if deadline.IsZero() {
		d.poll = time.Time{}
	} else {
		if d.poll.IsZero() {
			d.poll = time.Now()
		}
		if deadline.Before(d.poll) {
			d.poll = deadline
		}
		if due.IsZero() || d.poll.Before(due) {
			due = d.poll
		}
	}
	for _, next := range []func(context.Context) (time.Time, error){store.NextCardDue, store.NextRoutineDue, store.NextNotificationDue, store.NextDispatchDue, store.NextMergeDue, store.NextDelegationDue} {
		at, err := next(ctx)
		if err != nil {
			return time.Time{}, err
		}
		if !at.IsZero() && (due.IsZero() || at.Before(due)) {
			due = at
		}
	}
	if due.IsZero() {
		return due, nil
	}
	if due.Before(d.retry) {
		due = d.retry
	}
	return due, nil
}

func (d *goalSource) DispatchDue(ctx context.Context, at time.Time) error {
	// Close owns b.mu while joining the scheduler. Never queue behind it.
	b := d.bot
	d.retry = at.Add(250 * time.Millisecond)
	if !b.mu.TryLock() {
		return nil
	}
	defer b.mu.Unlock()
	if b.engine != d.engine || b.state != "ready" {
		return nil
	}
	pool := b.manager.daemon.workspaces
	if err := pool.beginBotWork(); err != nil {
		return nil
	}
	var ref *engineReference
	release := func() {
		if ref != nil {
			ref.release()
		}
		pool.endBotWork()
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	b.reconcile(ctx, "", !b.manager.daemon.clients.snapshotCurrent())
	if b.state != "ready" {
		return nil
	}
	store := d.engine.BotStore()
	if err := d.sentinelMaintenance(ctx, at); err != nil {
		return err
	}
	if err := d.dispatchDue(ctx); err != nil {
		return err
	}
	if b.active != nil {
		return nil
	}
	candidate, err := store.NextDirectContinuation(ctx)
	if err != nil {
		return err
	}
	if candidate.ID != "" {
		handedOff, err = d.continueTurn(ctx, candidate, &ref, release)
		return err
	}
	if err := d.scanDueWatches(ctx, at); err != nil {
		return err
	}
	if !d.poll.IsZero() && !d.poll.After(at) {
		d.poll = at.Add(2 * time.Second)
		if err := d.pollWatches(ctx, at); err != nil {
			return err
		}
	}
	id, due, err := store.NextGoal(ctx)
	if err != nil || id == "" || due.After(at) {
		return err
	}
	g, err := store.Goal(ctx, id)
	if err != nil {
		return err
	}
	issuer, ok := b.currentIssuer()
	gate := b.manager.daemon.clients.Gate(b.authority.ClientID)
	if !ok || gate == nil || !gate.Permitted(hostapi.CapBotMemoryRead) || !gate.Permitted(hostapi.CapBotInteract) || !gate.Permitted(hostapi.CapGoalManage) || !gate.Permitted(hostapi.CapGoalAuthorize) || g.AuthorityRevision != b.authority.Revision {
		return store.BlockGoal(ctx, g, "authority_revoked")
	}
	client := &AuthenticatedClient{ClientID: issuer.ClientID, WorkspaceScopes: issuer.WorkspaceScopes, IntentAuthority: issuer.IntentAuthority, Gate: gate}
	routine, err := store.GoalRoutine(ctx, g.ID)
	if err != nil && !errors.Is(err, session.ErrNotFound) {
		return err
	}
	if routine.ID != "" && (!gate.Permitted(hostapi.CapRoutineApprove) || !gate.Permitted(hostapi.CapRoutineManage)) {
		return store.BlockGoal(ctx, g, "routine_revoked")
	}
	var target session.BotBinding
	if g.BindingID != "" {
		target, err = b.binding(ctx, client, g.BindingID)
		if err != nil || target.State != "active" || target.AuthorityRevision != g.AuthorityRevision {
			return store.BlockGoal(ctx, g, "binding_revoked")
		}
		ref, err = pool.acquireReference(client, target.WorkspaceID, target.DBIncarnation, g.ID)
		if err != nil {
			if hostapi.CodeOf(err) == hostapi.CodeServerDraining {
				return nil
			}
			// Continuous control only needs the Home and binding. It must not
			// attach a facade to a privately managed dispatch engine.
			env, lookup := store.ActiveEnvelope(ctx, g.ID)
			if g.Mode != "continuous" || lookup != nil || env.Activation != "managed" || env.BindingID != target.ID {
				return store.BlockGoal(ctx, g, "workspace_unavailable")
			}
		}
	}
	a, err := store.ClaimGoal(ctx, g.ID, g.Revision, d.owner)
	if errors.Is(err, session.ErrGoalBudget) || errors.Is(err, session.ErrBotBusy) || errors.Is(err, session.ErrBotConflict) {
		return nil
	}
	if err != nil {
		return err
	}
	run := &activeBotTurn{id: a.ID, goalID: g.ID, routineID: routine.ID, binding: g.BindingID, sessionID: a.SessionID, ref: ref, done: make(chan struct{})}
	if g.Mode == "watch" && g.BindingID == "" {
		run.watchSource = g.Source
	}
	run.scopeGeneration.Store(target.ScopeGeneration)
	required := []string{hostapi.CapBotMemoryRead, hostapi.CapGoalManage, hostapi.CapGoalAuthorize}
	if g.Mode == "watch" && ref != nil {
		required = append(required, hostapi.CapEventsHistory)
	}
	if routine.ID != "" {
		required = append(required, hostapi.CapRoutineApprove, hostapi.CapRoutineManage)
		ctx = runtime.WithRoutineTools(ctx, a.ToolLimit > 0 && slices.Contains(routine.Spec.RequestedTools, "show_card") && canOfferCard(client))
	} else if a.ToolLimit > 0 {
		ctx = withSentinel(ctx, client)
	}
	if a.ToolLimit > 0 {
		orders, err := store.DispatchOrders(ctx, g.ID)
		if err != nil {
			return store.SettleGoal(context.WithoutCancel(ctx), a.Lease(), "admission_failed")
		}
		env, err := store.ActiveEnvelope(ctx, g.ID)
		if err != nil && !errors.Is(err, session.ErrNotFound) {
			return store.SettleGoal(context.WithoutCancel(ctx), a.Lease(), "delegation_unavailable")
		}
		if extra := dispatchToolsFor(client, orders, env); len(extra) != 0 {
			required = append(required, extra...)
			if env.ID != "" {
				ctx = runtime.WithDelegationTools(ctx, slices.Contains(extra, hostapi.CapDispatchControl))
			} else {
				ctx = runtime.WithDispatchTools(ctx)
			}
		}
	}
	guard := b.guardTurn(client, gate.Generation(), required, run, target, time.UnixMilli(a.LeaseMS))
	if g.Mode == "watch" && ref != nil {
		base := guard
		source := ref.entry.engine
		guard = func(ctx context.Context, commit func() error) error {
			if err := source.HostSessionAccess(ctx, g.Source); err != nil {
				return err
			}
			return base(ctx, commit)
		}
	}
	settle := func(reason string) error {
		finish, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		// Explicit pause/cancel and revocation are already durable. Late supervisor
		// callbacks cannot release a different reservation or resurrect a Goal.
		if !run.stopped.Load() && reason == "" {
			called := false
			err := guard(finish, func() error { called = true; return store.SettleGoal(finish, a.Lease(), "") })
			if called {
				return err
			}
			if !run.stopped.Load() {
				reason = "authority_revoked"
			}
		}
		return store.SettleGoal(finish, a.Lease(), reason)
	}
	admission, err := b.supervisor.StartGoalAttempt(ctx, g, a, guard, func(runtime.HostRunSettlement) {
		run.err = settle("")
		release()
		close(run.done)
		d.engine.WakeGoals()
	})
	if err != nil {
		return settle("admission_failed")
	}
	handedOff = true
	run.runID = admission.RunID
	b.active = run
	d.retry = time.Time{}
	return nil
}
