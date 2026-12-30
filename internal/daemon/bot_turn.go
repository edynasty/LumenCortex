package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// The lease outlives the bounded two-minute native Turn and its cleanup.
// Expiry never grants a second worker permission to replay this intent.
const botTurnLease = 5 * time.Minute

func newBotID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

type activeBotTurn struct {
	id, binding, sessionID, runID  string
	goalID, routineID, watchSource string
	stopped, admitted              atomic.Bool
	scopeGeneration                atomic.Int64
	ref                            *engineReference
	done                           chan struct{}
	err                            error // published by closing done
}

func (r *activeBotTurn) stop() {
	r.stopped.Store(true)
	if r.ref != nil {
		r.ref.pool.mu.Lock()
		r.ref.revoke()
		r.ref.pool.mu.Unlock()
	}
}

// An empty binding revokes the Home. Always target the exact admitted Run,
// never another session on the target workspace or the next Turn.
func (b *managedBot) cancel(binding string) bool {
	r := b.active
	if r == nil || binding != "" && r.binding != binding {
		return false
	}
	r.stop()
	_, cancelled := b.supervisor.CancelRun(r.sessionID, r.runID)
	return cancelled
}

// Capture immutable source identity. The supervisor calls this under the
// BeginRun writer, at each provider admission, and around final settlement.
// Validation itself must not reacquire the lifecycle lock or query the Home DB.
func (b *managedBot) guardTurn(client *AuthenticatedClient, gen uint64, required []string, run *activeBotTurn, binding session.BotBinding, until time.Time) func(context.Context, func() error) error {
	profile, authority := b.home.Profile, b.authority
	m, d := b.manager, b.manager.daemon
	return func(ctx context.Context, commit func() error) error {
		if run.stopped.Load() || ctx.Err() != nil {
			return context.Canceled
		}
		// Do not call SyncFromDisk in the supervisor: draining a gate here
		// could wait for the disable command joining this very Run.
		if !d.clients.snapshotCurrent() {
			return session.ErrBotAuthority
		}
		d.coordMu.Lock()
		defer d.coordMu.Unlock()
		issuer, ok := m.issuer(authority.ClientID)
		if !ok || issuer.GrantGeneration != authority.Generation || !time.Now().Before(until) ||
			!authority.ExpiresAt.IsZero() && !time.Now().Before(authority.ExpiresAt) {
			return session.ErrBotAuthority
		}
		current, err := bot.Open(m.stateDir, profile.ID)
		if err != nil || current.Profile != profile {
			return session.ErrBotAuthority
		}
		if binding.ID != "" {
			target := binding
			target.ScopeGeneration = run.scopeGeneration.Load()
			if b.bindingReason(target, issuer) != "" {
				return session.ErrBotAuthority
			}
		}
		expected := gen
		if run.admitted.Load() {
			// Scope changes invalidate the transport, not unrelated work.
			// Check the original durable generation and exact binding above.
			expected = 0
		}
		release, err := client.Gate.HoldGeneration(ctx, hostapi.CapBotInteract, expected, required...)
		if err != nil {
			return err
		}
		defer release()
		pool := d.workspaces
		pool.mu.Lock()
		stopping := pool.stopping || pool.quiescing && !run.admitted.Load()
		pool.mu.Unlock()
		if stopping || run.stopped.Load() {
			return context.Canceled
		}
		if err := commit(); err != nil {
			return err
		}
		run.admitted.Store(true)
		return nil
	}
}

func (b *managedBot) startTurn(ctx context.Context, client *AuthenticatedClient, input, bindingID string, chat *session.BotChat, effect *GlobalEffect, required []string) (hostapi.BotTurnResult, error) {
	var result hostapi.BotTurnResult
	pool := b.manager.daemon.workspaces
	if err := pool.beginBotWork(); err != nil {
		return result, err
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
	gen := ctx.Value(botGenerationKey{}).(uint64)
	// A model can repeat its input. Interacting with a private Home may
	// never substitute for authorization to read its Memory.
	required = append(slices.Clone(required), hostapi.CapBotMemoryRead)
	unlock, err := client.Gate.HoldGeneration(ctx, hostapi.CapBotInteract, gen, required...)
	if err != nil {
		return result, err
	}
	// A read never creates a Home session. Materialize the main conversation
	// only for the first authorized send, under the captured grant.
	if chat != nil && chat.SessionID == "" {
		*chat, err = b.engine.BotStore().CreateBotChat(ctx, *chat)
	}
	unlock()
	if err != nil {
		return result, err
	}
	t := session.BotTurn{ID: newBotID(), BotID: b.id, BindingID: bindingID, AuthorityRevision: b.authority.Revision,
		OperationID: session.NativeCommandID(effect.base, b.home.Profile.DBIncarnation), IntentDigest: effect.base.IntentDigest, LeaseUntil: time.Now().Add(botTurnLease)}
	if chat != nil {
		t.ChatID = chat.ID
	}
	var target session.BotBinding
	if t.BindingID != "" {
		target, err = b.binding(ctx, client, t.BindingID)
		if err != nil {
			return result, err
		}
		if target.State != "active" || target.AuthorityRevision != t.AuthorityRevision {
			return result, session.ErrBotAuthority
		}
		ref, err = pool.acquireReference(client, target.WorkspaceID, target.DBIncarnation, t.ID)
		if err != nil {
			return result, err
		}
	}
	store := b.engine.BotStore()
	claimed, err := store.ClaimBotTurn(ctx, t)
	if err != nil {
		return result, err
	}
	if claimed.ID != t.ID {
		if claimed.RunID == "" {
			return result, bot.ErrUnknown
		}
		return hostapi.BotTurnResult{TurnID: claimed.ID, State: "admitted"}, nil
	}
	run := &activeBotTurn{id: t.ID, binding: t.BindingID, ref: ref, done: make(chan struct{})}
	run.scopeGeneration.Store(target.ScopeGeneration)
	guard := b.guardTurn(client, gen, required, run, target, claimed.LeaseUntil)
	settle := func(reason string) error {
		finish, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if reason == "" {
			// A provider can finish between an out-of-process trust change
			// and the next watch tick. Guard completion, not just disclosure.
			attempted := false
			err := guard(finish, func() error {
				attempted = true
				return store.SettleBotTurn(finish, claimed.ID, claimed.Fence, "")
			})
			if attempted {
				return err // never retry an ambiguous SQLite commit
			}
			reason = "authority_lost"
			if target.ID != "" && errors.Is(err, session.ErrBotAuthority) {
				if err := store.BlockBotBinding(finish, target.ID, target.AuthorityRevision, reason); err != nil {
					return err
				}
				run.stop()
			}
		}
		return store.SettleBotTurn(finish, claimed.ID, claimed.Fence, reason)
	}
	engine := b.engine
	settled := func(runtime.HostRunSettlement) {
		run.err = settle("")
		release()
		close(run.done)
		engine.WakeGoals()
	}
	var sid string
	var admission runtime.HostRunAdmission
	if chat != nil {
		sid, admission, err = b.supervisor.StartBotChatTurn(withSentinel(ctx, client), claimed, *chat, input, guard, settled)
	} else {
		sid, admission, err = b.supervisor.StartBotTurn(withSentinel(ctx, client), claimed, input, guard, settled)
	}
	if err != nil {
		reason := "admission_failed"
		if errors.Is(err, context.Canceled) {
			reason = "cancelled"
		}
		if settle(reason) != nil {
			return result, bot.ErrUnknown
		}
		if errors.Is(err, session.ErrBotAuthority) {
			return result, err
		}
		return result, markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, "native turn could not be admitted"))
	}
	handedOff = true
	run.sessionID, run.runID = sid, admission.RunID
	b.active = run
	return hostapi.BotTurnResult{TurnID: t.ID, State: "admitted"}, nil
}

func (b *managedBot) getTurn(ctx context.Context, client *AuthenticatedClient, id string) (hostapi.BotTurnView, error) {
	var view hostapi.BotTurnView
	t, err := b.engine.BotStore().BotTurn(ctx, id)
	if err != nil {
		return view, err
	}
	if t.BotID != b.id || t.AuthorityRevision != b.authority.Revision {
		return view, session.ErrNotFound
	}
	view = hostapi.BotTurnView{TurnID: t.ID, BotID: b.id, BindingID: t.BindingID, SessionID: t.SessionID, RunID: t.RunID, Epoch: t.Epoch, State: t.State, Reason: t.Reason}
	if t.BindingID != "" {
		binding, err := b.binding(ctx, client, t.BindingID)
		if err != nil {
			return hostapi.BotTurnView{}, err
		}
		if binding.State != "active" && t.State == "completed" {
			return hostapi.BotTurnView{}, session.ErrBotAuthority
		}
	}
	if t.State != "completed" || b.state != "ready" {
		return view, nil
	}
	identity, err := b.engine.RunIdentity(ctx, t.SessionID)
	if err != nil || identity.RunID != t.RunID || identity.Epoch != t.Epoch || identity.Status != "completed" {
		return view, session.ErrBotConflict
	}
	_, info, err := b.engine.Session(ctx, t.SessionID)
	if err != nil {
		return view, err
	}
	if err := b.engine.HostSessionAccess(ctx, t.SessionID); err != nil {
		return view, session.ErrBotAuthority
	}
	if info.Final != nil {
		view.Text = *info.Final
	}
	return view, nil
}
