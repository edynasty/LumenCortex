package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Keep Home engines out of byID entirely: no workspace facade, attachment,
// public event source, or project-wide plugin/MCP reload can reach one.
type botManager struct {
	daemon       *Daemon
	stateDir     string
	mu           sync.Mutex // registry only; never held for file I/O or engine transitions
	homes        map[string]*managedBot
	stop, done   chan struct{}
	discoveryErr error
}

// mu serializes lifecycle and admission for one identity. Supervisor settlement
// needs neither this lock nor a second registry lookup (including during Close).
type managedBot struct {
	mu            sync.Mutex
	manager       *botManager
	id            string
	home          *bot.Home
	engine        *runtime.Engine
	supervisor    *runtime.RunSupervisor
	authority     session.BotAuthority
	state, reason string
	active        *activeBotTurn
	dispatches    map[string]*dispatchWorker
	delivery      *deliveryWorker
}

func newBotManager(d *Daemon) *botManager {
	return &botManager{daemon: d, stateDir: filepath.Dir(d.workspaces.cfg.botRoot), homes: make(map[string]*managedBot), stop: make(chan struct{}), done: make(chan struct{})}
}

func (m *botManager) restore() {
	ids, err := bot.IDs(m.stateDir)
	m.discoveryErr = err
	for _, id := range ids {
		b := &managedBot{manager: m, id: id, state: "disabled"}
		m.homes[id] = b
		b.home, err = bot.Open(m.stateDir, id)
		if err != nil {
			b.state, b.reason = "faulted", "invalid_home"
			continue
		}
		if b.home.Profile.Enabled {
			// Recovery never fabricates a grant, restores a past prompt or opens a target.
			if err := b.enable(context.Background(), nil); err != nil {
				b.state, b.reason = "faulted", "open_failed"
				if hostapi.CodeOf(err) == hostapi.CodeCapacityExceeded {
					b.reason = "capacity_exceeded"
				}
			}
		}
	}
	go m.watch()
}

func (m *botManager) snapshot() []*managedBot {
	m.mu.Lock()
	out := make([]*managedBot, 0, len(m.homes))
	for _, b := range m.homes {
		out = append(out, b)
	}
	m.mu.Unlock()
	return out
}

func (m *botManager) lookup(id string) (*managedBot, error) {
	if !bot.ValidID(id) {
		return nil, bot.ErrInvalid
	}
	m.mu.Lock()
	b := m.homes[id]
	m.mu.Unlock()
	if b == nil {
		return nil, session.ErrNotFound
	}
	return b, nil
}

func (m *botManager) create(id, name string) (hostapi.BotView, error) {
	h, err := bot.Create(m.stateDir, id, name)
	if err != nil {
		return hostapi.BotView{}, err
	}
	b := &managedBot{manager: m, id: id, home: h, state: "disabled"}
	view := b.view()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.homes[id]; exists {
		// An externally removed Home is still pinned by its original owner.
		return hostapi.BotView{}, bot.ErrUnknown
	}
	m.homes[id] = b
	return view, nil
}

func (b *managedBot) view() hostapi.BotView {
	v := hostapi.BotView{BotID: b.id, State: b.state, Reason: b.reason}
	if b.home != nil {
		p := b.home.Profile
		v.DisplayName, v.Agent, v.Enabled, v.Revision = p.DisplayName, p.Agent, p.Enabled, p.Revision
	}
	return v
}

func (m *botManager) list() (hostapi.BotListView, error) {
	if m.discoveryErr != nil {
		return hostapi.BotListView{}, m.discoveryErr
	}
	list := m.snapshot()
	out := hostapi.BotListView{Bots: make([]hostapi.BotView, 0, len(list))}
	for _, b := range list {
		b.mu.Lock()
		out.Bots = append(out.Bots, b.view())
		b.mu.Unlock()
	}
	slices.SortFunc(out.Bots, func(a, b hostapi.BotView) int { return strings.Compare(a.BotID, b.BotID) })
	return out, nil
}

func (m *WorkspaceManager) reserveHome() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.quiescing {
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if m.activeWorkspacesLocked() >= m.maxWorkspaces || m.overMemoryBudget() {
		return markPreEffect(hostapi.NewError(hostapi.CodeCapacityExceeded, "daemon engine capacity reached"))
	}
	m.residentHomes++
	return nil
}

func (m *WorkspaceManager) releaseHome() {
	m.mu.Lock()
	m.residentHomes--
	m.mu.Unlock()
}

func (m *WorkspaceManager) beginBotWork() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.quiescing {
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	m.botWork++
	return nil
}

func (m *WorkspaceManager) endBotWork() {
	m.mu.Lock()
	m.botWork--
	m.mu.Unlock()
}

// Caller holds b.mu (or is the sole startup owner). A nil client means
// restore, never a request to recreate authority based on bot.json.
func (b *managedBot) enable(ctx context.Context, client *AuthenticatedClient) error {
	m := b.manager
	pool := m.daemon.workspaces
	if b.state == "ready" {
		if client != nil && client.ClientID != b.authority.ClientID {
			return session.ErrBotAuthority
		}
		return nil
	}
	if b.engine != nil {
		if err := b.closeEngine(); err != nil {
			return err
		}
	}
	h, err := bot.Open(m.stateDir, b.id)
	if err != nil {
		return err
	}
	if err := pool.reserveHome(); err != nil {
		return err
	}
	eng, err := runtime.OpenBotHome(ctx, h, runtime.Options{ProviderFactory: pool.cfg.ProviderFactory, DeferScheduler: true})
	if err != nil {
		pool.releaseHome()
		return err
	}
	resident := false
	var sup *runtime.RunSupervisor
	defer func() {
		if !resident {
			if sup != nil {
				sup.Close()
			}
			_ = eng.Close()
			pool.releaseHome()
		}
	}()
	sup, err = runtime.NewRunSupervisor(eng)
	if err != nil {
		return err
	}
	store := eng.BotStore()
	var a session.BotAuthority
	if client == nil {
		a, err = store.BotAuthority(ctx, b.id)
	} else {
		issuer, ok := m.issuer(client.ClientID)
		if !ok {
			return session.ErrBotAuthority
		}
		a, err = store.EnableBot(ctx, b.id, issuer.ClientID, issuer.GrantGeneration, time.Time{})
		if err == nil {
			err = h.SetEnabled(true, eng.StateInfo().DBIncarnation)
			if err != nil {
				// No activation after a torn two-store publish. Revoke even if
				// the file became visible, then require explicit reconciliation.
				_ = store.RevokeBot(context.WithoutCancel(ctx), b.id, a.Revision, "enable_unconfirmed")
				return bot.ErrUnknown
			}
		}
	}
	if err != nil {
		return err
	}
	b.home, b.engine, b.supervisor, b.authority = h, eng, sup, a
	b.state, b.reason = "ready", ""
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// Native recovery has established the Run facts, but those facts alone
	// cannot promote an orphan to completed after an offline revocation.
	b.reconcile(check, "", !m.daemon.clients.snapshotCurrent())
	if b.state == "blocked" && !b.authority.Revoked {
		err = session.ErrBotAuthority
	} else {
		err = store.RecoverBotTurns(check, b.id)
	}
	if err == nil {
		err = store.RecoverGoals(check, b.id)
	}
	if err == nil && b.state == "ready" {
		err = store.ExpireCards(check, time.Now())
	}
	if err == nil && b.state == "ready" {
		err = eng.StartGoalScheduler(check, &goalSource{bot: b, engine: eng, owner: newBotID()})
	}
	if err != nil {
		b.engine, b.supervisor = nil, nil
		b.state, b.reason = "faulted", "recovery_unconfirmed"
		if client != nil {
			return bot.ErrUnknown
		}
		return err
	}
	resident = true
	if client != nil && b.state != "ready" {
		return bot.ErrUnknown
	}
	return nil
}

func (b *managedBot) disable(ctx context.Context) error {
	if b.home == nil {
		return bot.ErrInvalid
	}
	if b.engine != nil {
		if err := b.block(ctx, "disabled"); err != nil {
			return err
		}
	}
	if b.home.Profile.Enabled {
		if err := b.home.SetEnabled(false, b.home.Profile.DBIncarnation); err != nil {
			return bot.ErrUnknown
		}
	}
	if err := b.closeEngine(); err != nil {
		return bot.ErrUnknown
	}
	b.state, b.reason = "disabled", ""
	return nil
}

func (b *managedBot) closeEngine() error {
	if b.engine == nil {
		return nil
	}
	b.stopDelivery()
	b.stopDispatches("")
	for _, worker := range b.dispatches {
		<-worker.done
	}
	b.dispatches = nil
	b.supervisor.Close()
	err := b.engine.Close()
	if b.active != nil {
		err = errors.Join(err, b.active.err)
	}
	b.manager.daemon.workspaces.releaseHome()
	b.engine, b.supervisor, b.active = nil, nil, nil
	return err
}

func (m *botManager) close() bool {
	close(m.stop)
	<-m.done
	unconfirmed := false
	for _, b := range m.snapshot() {
		b.mu.Lock()
		if err := b.closeEngine(); err != nil {
			unconfirmed = true
		}
		b.mu.Unlock()
	}
	return unconfirmed
}
