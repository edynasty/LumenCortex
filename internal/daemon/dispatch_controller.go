package daemon

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func executionCaps(external bool) []string {
	caps := []string{hostapi.CapDispatchExecute, hostapi.CapBotManage, hostapi.CapBotBindingManage,
		hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapGoalManage, hostapi.CapGoalAuthorize,
		hostapi.CapExecutionIntent, hostapi.CapWorkspace}
	if external {
		caps = append(caps, hostapi.CapDispatchExternal, hostapi.CapExternalHarness, hostapi.CapDaemonDetach)
	}
	return caps
}

func dispatchCapsAllowed(c *AuthenticatedClient, external bool) bool {
	for _, cap := range executionCaps(external) {
		if !c.Gate.Permitted(cap) {
			return false
		}
	}
	return true
}
func dispatchToolsFor(c *AuthenticatedClient, orders []dispatch.Order, env dispatch.Envelope) []string {
	if env.ID != "" && env.ClientID == c.ClientID && env.ExpiresMS > time.Now().UnixMilli() {
		caps := append(executionCaps(slices.Contains(env.AllowedHarnesses, dispatch.OMP)), hostapi.CapDispatchInspect, hostapi.CapGoalInspect)
		for _, cap := range caps {
			if !c.Gate.Permitted(cap) {
				return nil
			}
		}
		if c.Gate.Permitted(hostapi.CapDispatchControl) {
			caps = append(caps, hostapi.CapDispatchControl)
		}
		return caps
	}
	var granted, external bool
	for _, o := range orders {
		// Consumption changes available data, not the tool schema of this
		// authorized Goal. A second Start is still refused by the ledger.
		if o.SpecVersion != 2 && (o.State == "authorized" || o.State == "consumed") {
			granted = true
			external = external || o.Harness == dispatch.OMP
		}
	}
	if !granted {
		return nil
	}
	caps := append(executionCaps(external), hostapi.CapDispatchInspect, hostapi.CapDispatchControl)
	for _, cap := range caps {
		if !c.Gate.Permitted(cap) {
			return nil
		}
	}
	return caps
}

func dispatchPolicy(c *AuthenticatedClient, s dispatch.Spec) bool {
	// An ACP peer is not a native read-only sandbox. Empty change scope
	// still requires the authority to run the external process.
	return s.Harness == dispatch.Native && len(s.Paths) == 0 ||
		c.IntentAuthority.Policy == hostapi.PolicyWorkspace || c.IntentAuthority.Policy == hostapi.PolicyFull
}

type dispatchWorker struct {
	job             dispatch.Job
	home            *runtime.Engine
	client          *AuthenticatedClient
	binding, source session.BotBinding
	goal            session.Goal
	guard           func(context.Context, func() error) error
	cancel          context.CancelFunc
	done            chan struct{}
	control         chan struct{}
	mu              sync.Mutex // live permission only; never held for storage or process I/O
	live            *dispatchPermission
	err             error // read only after done
}

// registerDispatch keeps every live worker joinable. A timed-out publisher
// can still be unwinding when its successor takes the lease. Use the new
// fence in the retired key; the publication's job fence need not change.
// Called under b.mu for both worker kinds.
func (b *managedBot) registerDispatch(id string, fence int64, w *dispatchWorker) {
	if b.dispatches == nil {
		b.dispatches = make(map[string]*dispatchWorker)
	}
	if old := b.dispatches[id]; old != nil {
		old.cancel()
		b.dispatches[id+"#"+strconv.FormatInt(fence, 10)] = old
	}
	b.dispatches[id] = w
}

func (b *managedBot) stopDispatches(binding string) {
	for _, w := range b.dispatches {
		if binding == "" || w.binding.ID == binding || w.source.ID == binding {
			w.cancel()
		}
	}
}

func (b *managedBot) stopGoalDispatches(goalID string) {
	for _, w := range b.dispatches {
		if w.job.Order.GoalID == goalID {
			w.cancel()
		}
	}
}

// Dispatch work pins its own resources. No worker takes the lifecycle mutex:
// disabling a Home is allowed to wait here for every Target and finalizer.
// A frozen balance is a durable read obligation, not a retry of the worker.
// Claim one at a time; the store moves its retry timestamp before Target I/O.
func (d *goalSource) reconcileFrozen(ctx context.Context, pool *WorkspaceManager) error {
	s, b := d.engine.BotStore(), d.bot
	j, err := s.NextFrozenDispatch(ctx)
	if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrBotConflict) {
		return nil
	}
	if err != nil {
		return err
	}
	issuer, ok := b.currentIssuer()
	if !ok || issuer.ClientID != j.Order.Issuer {
		return nil
	}
	client := &AuthenticatedClient{ClientID: issuer.ClientID, WorkspaceScopes: issuer.WorkspaceScopes, Gate: b.manager.daemon.clients.Gate(issuer.ClientID)}
	ref, err := pool.acquireReference(client, j.Order.WorkspaceID, j.Order.Incarnation, j.ID)
	if err != nil {
		return nil
	}
	defer ref.release()
	target := ref.entry.engine
	if e, err := target.FrozenDispatchEvidence(ctx, j); err == nil {
		if err = s.ReconcileFrozenDispatch(ctx, j, e); err != nil {
			return err
		}
		if e.CleanupConfirmed {
			return nil
		}
	} else if !errors.Is(err, session.ErrNotFound) {
		return err
	}
	// A separate Target resolution is never a usage proof.
	clean, err := target.FrozenDispatchClean(ctx, j)
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	if err != nil || !clean {
		return err
	}
	return s.ConfirmFrozenDispatchCleanup(ctx, j)
}

func (d *goalSource) dispatchDue(ctx context.Context) error {
	b := d.bot
	for id, w := range b.dispatches {
		select {
		case <-w.done:
			delete(b.dispatches, id)
			if w.err != nil {
				return w.err
			}
		default:
		}
	}
	s := d.engine.BotStore()
	if exp, err := s.NextDelegationDue(ctx); err != nil {
		return err
	} else if !exp.IsZero() && !time.Now().Before(exp) {
		if err = s.ExpireDelegation(ctx, time.Now()); err != nil {
			return err
		}
	}
	if len(b.dispatches) >= session.MaxDispatchWorkers {
		return nil
	}
	if _, err := d.publishDue(ctx); err != nil {
		return err
	}
	if len(b.dispatches) >= session.MaxDispatchWorkers {
		return nil
	}
	due, err := s.NextDispatchDue(ctx)
	if err != nil || due.IsZero() || due.After(time.Now()) {
		return err
	}
	pool := b.manager.daemon.workspaces
	if err = d.reconcileFrozen(ctx, pool); err != nil {
		return err
	}
	if j, err := s.NextDispatchAck(ctx); err == nil {
		// A lost ACK may only borrow an already-open, exact Target. A
		// receipt delivery must not cold-open or re-execute an order.
		if j.Evidence != nil && j.Evidence.ResultID == "result_"+j.ID && j.Evidence.Target.SessionID == "" {
			return s.AckDispatch(ctx, j.ID, j.Evidence.ResultID)
		}
		if issuer, ok := b.currentIssuer(); ok && issuer.ClientID == j.Order.Issuer {
			client := &AuthenticatedClient{ClientID: issuer.ClientID, WorkspaceScopes: issuer.WorkspaceScopes, Gate: b.manager.daemon.clients.Gate(issuer.ClientID)}
			if ref, err := pool.acquireReference(client, j.Order.WorkspaceID, j.Order.Incarnation, j.ID); err == nil {
				defer ref.release()
				if j.Evidence == nil {
					e, err := ref.entry.engine.FrozenDispatchEvidence(ctx, j)
					if err != nil {
						return err
					}
					if err = s.ReconcileFrozenDispatch(ctx, j, e); err != nil {
						return err
					}
					j.Evidence = &e
				}
				if err := ref.entry.supervisor.AckDispatch(ctx, j, *j.Evidence); err != nil {
					return err
				}
				return s.AckDispatch(ctx, j.ID, j.Evidence.ResultID)
			}
		}
	} else if !errors.Is(err, session.ErrNotFound) {
		return err
	}
	if err := pool.beginBotWork(); err != nil {
		return err
	}
	job, err := s.ClaimDispatch(ctx, d.owner)
	if err != nil {
		pool.endBotWork()
		if errors.Is(err, session.ErrNotFound) {
			return nil
		}
		return err
	}
	w := &dispatchWorker{job: job, home: d.engine, done: make(chan struct{}), control: make(chan struct{}, 1)}
	b.registerDispatch(job.ID, job.Fence, w)
	// A reconciliation lease can outlive the original execution deadline,
	// but only the first claim is permitted to start a target.
	deadline := time.UnixMilli(job.DeadlineMS)
	if job.State != "admitting" {
		deadline = time.Now().Add(30 * time.Second)
	}
	work, cancel := context.WithDeadline(context.Background(), deadline)
	w.cancel = cancel
	prepareErr := w.authorize(ctx, b, deadline)
	go func() {
		defer close(w.done)
		defer d.engine.WakeGoals()
		defer pool.endBotWork()
		defer cancel()
		if job.State == "cancelling" && job.Fence == 1 {
			// Never handed off: only this first owner could send a Start.
			w.err = w.finish(nil, w.refusal(job.Reason, true))
			return
		}
		// A revoked grant is not permission to issue. An already accessible
		// Target still owes a final accounting for its previous execution.
		if prepareErr != nil && job.Order.SpecVersion == 2 && job.State != "admitting" && w.client != nil && w.binding.WorkspaceID == job.Order.WorkspaceID && w.binding.DBIncarnation == job.Order.Incarnation {
			w.err = w.execute(work, pool)
			return
		}
		if prepareErr != nil {
			w.err = w.finish(nil, w.refusal("authority_revoked", job.State == "admitting"))
			return
		}
		w.err = w.execute(work, pool)
	}()
	return nil
}

func (w *dispatchWorker) authorize(ctx context.Context, b *managedBot, deadline time.Time) error {
	o, j := w.job.Order, w.job
	issuer, ok := b.currentIssuer()
	if !ok || o.BotID != b.id || o.Issuer != issuer.ClientID || o.AuthorityRevision != b.authority.Revision || o.ScopeGeneration != issuer.scopeGeneration || j.Home != w.home.BotStore().DBIncarnation() || o.Digest == "" || (j.State == "admitting" || o.SpecVersion != 2 || o.Objective != "") && o.Digest != dispatch.OrderDigest(o) {
		return session.ErrBotAuthority
	}
	gate := b.manager.daemon.clients.Gate(issuer.ClientID)
	w.client = &AuthenticatedClient{ClientID: issuer.ClientID, WorkspaceScopes: issuer.WorkspaceScopes, IntentAuthority: issuer.IntentAuthority, Gate: gate}
	if gate == nil || !dispatchPolicy(w.client, o.Spec) {
		return session.ErrBotAuthority
	}
	var err error
	w.binding, err = b.binding(ctx, w.client, o.BindingID)
	if err != nil || w.binding.State != "active" || w.binding.WorkspaceID != o.WorkspaceID || w.binding.DBIncarnation != o.Incarnation || w.binding.ScopeGeneration != o.ScopeGeneration || w.binding.AuthorityRevision != o.AuthorityRevision {
		return session.ErrBotAuthority
	}
	if j.State == "cancelling" && o.SpecVersion == 2 && o.Objective == "" {
		return nil
	}
	w.goal, err = b.visibleGoal(ctx, w.client, o.GoalID)
	if err != nil {
		return err
	}
	required := executionCaps(o.Harness == dispatch.OMP)
	if o.SpecVersion == 2 {
		required = append(required, hostapi.CapGoalInspect, hostapi.CapDispatchInspect)
	}
	if o.RoutineID != "" {
		required = append(required, hostapi.CapRoutineApprove, hostapi.CapRoutineManage)
	}
	if w.goal.BindingID != "" {
		w.source, err = b.binding(ctx, w.client, w.goal.BindingID)
		if err != nil || w.source.State != "active" {
			return session.ErrBotAuthority
		}
		if w.goal.Mode == "watch" {
			required = append(required, hostapi.CapEventsHistory)
		}
	}
	for _, cap := range required {
		if !slices.Contains(issuer.Grants, cap) || !gate.Permitted(cap) {
			return session.ErrBotAuthority
		}
	}
	run := &activeBotTurn{id: j.ID, binding: o.BindingID}
	run.scopeGeneration.Store(o.ScopeGeneration)
	w.guard = b.guardTurn(w.client, gate.Generation(), required, run, w.binding, deadline)
	return nil
}

func (w *dispatchWorker) execute(ctx context.Context, pool *WorkspaceManager) (retErr error) {
	j, s := w.job, w.home.BotStore()
	when := j.State == "admitting"
	if when {
		if err := s.CheckDispatch(ctx, j.Lease); err != nil {
			return w.finish(nil, w.refusal("admission_refused", true))
		}
		if err := w.guard(ctx, ctx.Err); err != nil {
			return w.finish(nil, w.refusal("authority_revoked", true))
		}
	}
	t, err := pool.dispatchTarget(ctx, w.client, w.binding, j.ID, w.guard != nil && j.Order.Activation == "managed")
	if err != nil {
		if !when {
			return nil
		} // wait for a ready target, never infer an outcome
		return w.finish(nil, w.refusal("workspace_unavailable", true))
	}
	defer func() { retErr = errors.Join(retErr, t.release()) }()
	sup := t.supervisor
	var source *runtime.Engine
	if when && w.goal.Mode == "watch" && w.source.ID != "" {
		if w.source.ID == w.binding.ID {
			source = t.engine
		} else {
			ref, err := pool.acquireReference(w.client, w.source.WorkspaceID, w.source.DBIncarnation, j.ID)
			if err != nil {
				return w.finish(nil, w.refusal("source_unavailable", true))
			}
			defer ref.release()
			source = ref.entry.engine
		}
	}
	// Never query Home SQLite under the daemon configuration lock. A Home
	// BeginRun can acquire that lock while it already holds its own writer.
	guard := func(step context.Context, commit func() error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-t.ref.revoked:
			return session.ErrBotAuthority
		default:
		}
		if w.guard == nil {
			return session.ErrBotAuthority
		}
		check := s.CheckDispatch
		if !when {
			check = s.CheckCandidateRecovery
		}
		if err := check(step, j.Lease); err != nil {
			return err
		}
		if source != nil {
			if err := source.HostSessionAccess(step, w.goal.Source); err != nil {
				return err
			}
		}
		return w.guard(step, func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			a, err := t.engine.DispatchAssessment(step, j.Order.Spec)
			if err != nil || !a.Registered || a.ConfigDigest == "" || a.ConfigDigest != j.Order.ConfigDigest {
				return session.ErrBotAuthority
			}
			return commit()
		})
	}
	if !when {
		if j.State == "cancelling" {
			if err := sup.CancelDispatch(ctx, j); err != nil {
				return w.finish(nil, w.refusal("effect_unknown", false))
			}
		}
		e, err := sup.ReconcileDispatch(ctx, j, guard)
		if err != nil {
			if errors.Is(err, runtime.ErrCandidateSettlementPending) {
				return err
			}
			return w.finish(nil, w.refusal("effect_unknown", false))
		}
		return w.finish(t, e)
	}
	if err := guard(ctx, ctx.Err); err != nil {
		return w.finish(nil, w.refusal("admission_refused", true))
	}
	watch, stop := context.WithCancel(ctx)
	joined := make(chan struct{})
	go func() { defer close(joined); w.monitor(watch, t, guard) }()
	e, err := sup.ExecuteDispatch(ctx, j, dispatch.Hooks{Guard: guard, Started: func(step context.Context, r dispatch.RunRef) error { return s.DispatchStarted(step, j.Lease, r) }, Permission: w.permission})
	stop()
	<-joined
	if err != nil || e.ResultID == "" {
		check, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// An ambiguous return is an inspection point, never a Start retry.
		e, err = sup.ReconcileDispatch(check, j, guard)
		if errors.Is(err, runtime.ErrCandidateSettlementPending) {
			return err
		}
		if err != nil {
			return w.finish(nil, w.refusal("effect_unknown", false))
		}
	}
	return w.finish(t, e)
}

func (w *dispatchWorker) monitor(ctx context.Context, t *dispatchTarget, guard func(context.Context, func() error) error) {
	s, j := w.home.BotStore(), w.job
	renew := time.NewTicker(15 * time.Second)
	defer renew.Stop()
	check := time.NewTicker(time.Second)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.ref.revoked:
			w.cancel()
			return
		case <-renew.C:
			if s.RenewDispatch(ctx, j.Lease) != nil {
				w.cancel()
				return
			}
			fresh, err := s.Dispatch(ctx, j.ID)
			if err != nil || fresh.Owner != j.Owner || fresh.Fence != j.Fence || t.supervisor.RenewDispatchTarget(ctx, fresh.Lease) != nil {
				w.cancel()
				return
			}
		case <-check.C:
		case <-w.control:
		}
		if ctx.Err() != nil {
			return
		}
		if guard(ctx, ctx.Err) != nil {
			w.cancel()
			return
		}
		id, text, err := s.DispatchInstruction(ctx, j.Lease)
		if errors.Is(err, session.ErrNotFound) || err == nil && id == "" {
			continue
		}
		if err != nil {
			w.cancel()
			return
		}
		fresh, err := s.Dispatch(ctx, j.ID)
		if err != nil || fresh.Fence != j.Fence || fresh.Owner != j.Owner {
			w.cancel()
			return
		}
		state, err := t.supervisor.SteerDispatch(ctx, fresh, id, text)
		if err != nil {
			state = "rejected"
		}
		if s.DispatchSteered(ctx, j.Lease, id, state) != nil {
			w.cancel()
			return
		}
	}
}

func (w *dispatchWorker) refusal(reason string, clean bool) dispatch.Evidence {
	j := w.job
	e := dispatch.Evidence{ResultID: "result_" + j.ID, DispatchID: j.ID, OrderDigest: j.Order.Digest, Harness: j.Order.Harness,
		Target: j.Target, State: "blocked", Reason: reason, CleanupConfirmed: clean, UsageKnown: clean, WallMS: max(0, time.Now().UnixMilli()-j.StartedMS)}
	if j.Order.SpecVersion == 2 && clean {
		e.WallMS = 0
	}
	if clean && j.State == "cancelling" {
		e.State = "cancelled"
	}
	e.Digest = dispatch.EvidenceDigest(e)
	return e
}

func (w *dispatchWorker) finish(t *dispatchTarget, e dispatch.Evidence) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	s := w.home.BotStore()
	allowSuccess := false
	if t == nil {
		// A lost Started acknowledgement must not erase the exact owner.
		j, err := s.Dispatch(ctx, w.job.ID)
		if err != nil {
			return err
		}
		if j.Target.RunID != "" {
			e.Target = j.Target
			e.UsageKnown = false
			e.CleanupConfirmed = false
			e.Digest = dispatch.EvidenceDigest(e)
		}
	} else if e.State == "succeeded" && w.guard != nil && w.guard(ctx, ctx.Err) == nil {
		a, err := t.engine.DispatchAssessment(ctx, w.job.Order.Spec)
		allowSuccess = err == nil && a.Registered && a.ConfigDigest == w.job.Order.ConfigDigest
	}
	var err error
	if t == nil && !e.UsageKnown {
		err = s.FinishDisconnectedDispatch(ctx, w.job.Lease, e)
	} else {
		err = s.FinishDispatch(ctx, w.job.Lease, e, allowSuccess)
	}
	if err != nil {
		return err
	}
	if t != nil {
		if err := t.supervisor.AckDispatch(ctx, w.job, e); err != nil {
			return err
		}
	}
	return s.AckDispatch(ctx, w.job.ID, e.ResultID)
}
