package daemon

import (
	"context"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Refresh is a revocation backstop, not an execution scheduler. Admission also
// reads authoritative state. No model call or workspace activation occurs here.
func (m *botManager) watch() {
	defer close(m.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.refresh()
		}
	}
}

func (m *botManager) refresh() {
	pool := m.daemon.workspaces
	pool.mu.Lock()
	idle := pool.residentHomes == 0 || pool.stopping
	pool.mu.Unlock()
	if idle {
		return
	}
	// Sync may drain other callers' grant holds. Never invoke it while
	// holding a Home or pool lock, or from inside a guarded effect.
	failed := m.daemon.clients.SyncFromDisk() != nil
	m.reconcileAll("", failed)
}

func (m *botManager) refreshTrust()             { m.reconcileAll("", false) }
func (m *botManager) revokeWorkspace(id string) { m.reconcileAll(id, false) }

func (m *botManager) reconcileAll(revoked string, failed bool) {
	for _, b := range m.snapshot() {
		b.mu.Lock()
		if b.engine != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			b.reconcile(ctx, revoked, failed)
			cancel()
		}
		b.mu.Unlock()
	}
}

type botIssuer struct {
	PublicClientView
	scopeGeneration int64
}

func (m *botManager) issuer(id string) (botIssuer, bool) {
	s := m.daemon.clients
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.records[id]
	if !ok || r.Revoked || !slices.Contains(r.Grants, hostapi.CapBotManage) {
		return botIssuer{}, false
	}
	return botIssuer{r.Public(), r.ScopeGeneration}, true
}

func (b *managedBot) currentIssuer() (botIssuer, bool) {
	a := b.authority
	if a.Revoked || !a.ExpiresAt.IsZero() && !a.ExpiresAt.After(time.Now()) {
		return botIssuer{}, false
	}
	r, ok := b.manager.issuer(a.ClientID)
	return r, ok && r.GrantGeneration == a.Generation
}

// The identity check deliberately does not open a closed project to inspect
// its DB. A new incarnation must be checked again on the next exact borrow.
func (b *managedBot) bindingReason(binding session.BotBinding, issuer botIssuer) string {
	// A gap could hide a removal followed by a regrant while the daemon was
	// offline. One transition can be proven safe by checking this exact target.
	if issuer.scopeGeneration < binding.ScopeGeneration || issuer.scopeGeneration-binding.ScopeGeneration > 1 {
		return "scope_unconfirmed"
	}
	owner := AuthenticatedClient{WorkspaceScopes: issuer.WorkspaceScopes}
	if !slices.Contains(issuer.Grants, hostapi.CapBotBindingManage) || !owner.WorkspaceAllowed(binding.CanonicalPath, binding.WorkspaceID) {
		return "scope_revoked"
	}
	canonical, err := runtime.CanonicalWorkspacePath(binding.CanonicalPath)
	if err != nil || canonical != binding.CanonicalPath || runtime.WorkspaceIDForCanonical(canonical) != binding.WorkspaceID {
		return "target_changed"
	}
	pool := b.manager.daemon.workspaces
	pool.mu.Lock()
	e := pool.byID[binding.WorkspaceID]
	changed := e != nil && e.engine != nil && e.dbIncarnation != binding.DBIncarnation
	pool.mu.Unlock()
	if changed {
		return "target_changed"
	}
	_, _, trusted, err := config.ReadCheckSettings(canonical)
	if err != nil || !trusted {
		return "workspace_untrusted"
	}
	return ""
}

func (b *managedBot) sameProfile() bool {
	h, err := bot.Open(b.manager.stateDir, b.id)
	return err == nil && h.Profile == b.home.Profile && h.Profile.Enabled && h.Profile.DBIncarnation == b.engine.StateInfo().DBIncarnation
}

// The caller serializes admission and revocation under b.mu. Invalidate the
// durable source before cancelling the precise supervisor owner. If persistence
// fails the in-memory gate stays closed and refresh retries the revocation.
func (b *managedBot) block(ctx context.Context, reason string) error {
	b.state, b.reason = "blocked", reason
	b.stopDelivery()
	b.stopDispatches("")
	err := b.engine.BotStore().RevokeBot(ctx, b.id, b.authority.Revision, reason)
	if err == nil {
		b.authority.Revoked = true
	}
	b.cancel("")
	return err
}

func (b *managedBot) blockBinding(ctx context.Context, binding session.BotBinding, reason string) error {
	err := b.engine.BotStore().BlockBotBinding(ctx, binding.ID, binding.AuthorityRevision, reason)
	if err != nil {
		_ = b.block(ctx, "binding_unconfirmed")
		return err
	}
	b.stopDispatches(binding.ID)
	b.cancel(binding.ID)
	return nil
}

func (b *managedBot) reconcile(ctx context.Context, revoked string, failed bool) {
	if b.state == "blocked" {
		if !b.authority.Revoked {
			_ = b.block(ctx, b.reason)
		}
		return
	}
	issuer, ok := b.currentIssuer()
	if failed || !ok {
		_ = b.block(ctx, "authority_revoked")
		return
	}
	if !b.sameProfile() {
		_ = b.block(ctx, "home_changed")
		return
	}
	if b.active != nil {
		select {
		case <-b.active.done:
			if b.active.err != nil {
				_ = b.block(ctx, "settlement_unconfirmed")
				return
			}
			b.active = nil
		default:
			if !slices.Contains(issuer.Grants, hostapi.CapBotInteract) || !slices.Contains(issuer.Grants, hostapi.CapBotMemoryRead) {
				_ = b.block(ctx, "authority_revoked")
				return
			}
		}
	}
	bindings, err := b.engine.BotStore().BotBindings(ctx, b.id)
	if err != nil {
		_ = b.block(ctx, "bindings_unavailable")
		return
	}
	for _, binding := range bindings {
		if binding.State != "active" {
			continue
		}
		reason := b.bindingReason(binding, issuer)
		if revoked == binding.WorkspaceID {
			reason = "workspace_untrusted"
		}
		if reason != "" {
			_ = b.blockBinding(ctx, binding, reason)
		} else if issuer.scopeGeneration != binding.ScopeGeneration {
			b.stopDispatches(binding.ID)
			if err := b.engine.BotStore().AdvanceBotScope(ctx, binding); err != nil {
				_ = b.blockBinding(ctx, binding, "scope_unconfirmed")
			} else if b.active != nil && b.active.binding == binding.ID {
				// A Routine pins its reviewed generation. AdvanceBotScope has
				// already revoked this grant, even if the target remains visible.
				if b.active.routineID != "" {
					b.cancel(binding.ID)
				} else {
					b.active.scopeGeneration.Store(issuer.scopeGeneration)
				}
			}
		}
	}
}

func (b *managedBot) bindings(ctx context.Context, client *AuthenticatedClient) ([]session.BotBinding, error) {
	if b.engine == nil || b.authority.ClientID != client.ClientID {
		return nil, session.ErrBotAuthority
	}
	bindings, err := b.engine.BotStore().BotBindings(ctx, b.id)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(bindings, func(v session.BotBinding) bool {
		return !client.WorkspaceAllowed(v.CanonicalPath, v.WorkspaceID)
	}), nil
}

func (b *managedBot) binding(ctx context.Context, client *AuthenticatedClient, id string) (session.BotBinding, error) {
	bindings, err := b.bindings(ctx, client)
	if err != nil {
		return session.BotBinding{}, err
	}
	for _, v := range bindings {
		if v.ID == id {
			return v, nil
		}
	}
	return session.BotBinding{}, session.ErrNotFound
}

func (b *managedBot) putBinding(ctx context.Context, client *AuthenticatedClient, id string) (session.BotBinding, error) {
	pool := b.manager.daemon.workspaces
	path, engine, err := pool.AuthorizeWorkspace(client, id)
	if err != nil || engine == nil {
		return session.BotBinding{}, session.ErrNotFound
	}
	v := session.BotBinding{ID: newBotID(), BotID: b.id, WorkspaceID: id, CanonicalPath: path, DBIncarnation: engine.StateInfo().DBIncarnation, AuthorityRevision: b.authority.Revision, State: "active"}
	ref, err := pool.acquireReference(client, id, v.DBIncarnation, v.ID)
	if err != nil {
		return session.BotBinding{}, err
	}
	defer ref.release()
	issuer, ok := b.currentIssuer()
	if !ok {
		return session.BotBinding{}, session.ErrBotAuthority
	}
	v.ScopeGeneration = issuer.scopeGeneration
	if reason := b.bindingReason(v, issuer); reason != "" {
		return session.BotBinding{}, hostapi.NewError(hostapi.CodeWorkspaceUntrusted, reason)
	}
	return v, b.engine.BotStore().PutBotBinding(ctx, v)
}
