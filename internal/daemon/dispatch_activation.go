package daemon

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// A cold target occupies the same single-flight slot as an ordinary Open.
// No attachment or facade may observe this minimal engine. A concurrent Open
// can acquire the slot only after the current supervisor and store have joined.
type dispatchTarget struct {
	ref        *engineReference
	engine     *runtime.Engine
	supervisor *runtime.RunSupervisor
	cold       bool
}

func (m *WorkspaceManager) dispatchTarget(ctx context.Context, c *AuthenticatedClient, b session.BotBinding, id string, managed bool) (*dispatchTarget, error) {
	for {
		ref, err := m.acquireReference(c, b.WorkspaceID, b.DBIncarnation, id)
		if err == nil {
			if ref.entry.canonicalPath != b.CanonicalPath {
				ref.release()
				return nil, session.ErrBotAuthority
			}
			return &dispatchTarget{ref: ref, engine: ref.entry.engine, supervisor: ref.entry.supervisor}, nil
		}
		if !managed || id == "" || b.DBIncarnation == "" || !c.WorkspaceAllowed(b.CanonicalPath, b.WorkspaceID) ||
			runtime.WorkspaceIDForCanonical(b.CanonicalPath) != b.WorkspaceID || overlapsBotRoot(b.CanonicalPath, m.cfg.botRoot) {
			return nil, err
		}
		m.mu.Lock()
		if m.quiescing || m.stopping {
			m.mu.Unlock()
			return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
		}
		if cur := m.byID[b.WorkspaceID]; cur != nil {
			if cur.state != hostapi.WorkspaceStateOpening {
				ready := cur.state == hostapi.WorkspaceStateReady && cur.dbIncarnation == b.DBIncarnation && cur.engine != nil
				m.mu.Unlock()
				if ready {
					continue
				}
				return nil, err
			}
			wait := cur.openDone
			m.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if m.activeWorkspacesLocked() >= m.maxWorkspaces || m.overMemoryBudget() {
			m.mu.Unlock()
			return nil, hostapi.NewError(hostapi.CodeCapacityExceeded, "")
		}
		e := &managedWorkspace{state: hostapi.WorkspaceStateOpening, canonicalPath: b.CanonicalPath, workspaceID: b.WorkspaceID, dbIncarnation: b.DBIncarnation, openDone: make(chan struct{})}
		ref = &engineReference{pool: m, entry: e, owner: id, revoked: make(chan struct{})}
		e.references = map[*engineReference]struct{}{ref: {}}
		m.byID[b.WorkspaceID] = e
		m.transitions.Add(1)
		m.mu.Unlock()
		t := &dispatchTarget{ref: ref, cold: true}
		t.engine, err = runtime.OpenDispatchTarget(ctx, runtime.Options{Workspace: b.CanonicalPath, ProtectedBotRoot: m.cfg.botRoot, ProviderFactory: m.cfg.ProviderFactory}, b.DBIncarnation)
		if err == nil {
			t.supervisor, err = runtime.NewRunSupervisor(t.engine)
		}
		if err != nil {
			t.release()
			return nil, err
		}
		return t, nil
	}
}

func (t *dispatchTarget) release() error {
	if !t.cold {
		t.ref.release()
		return nil
	}
	if t.supervisor != nil {
		t.supervisor.Close()
	}
	var err error
	if t.engine != nil {
		err = t.engine.Close()
	}
	m, e := t.ref.pool, t.ref.entry
	m.mu.Lock()
	delete(e.references, t.ref)
	if err == nil {
		delete(m.byID, e.workspaceID)
	} else {
		// Never advertise a fresh writer while cleanup is unproven.
		e.state, e.faultErr = hostapi.WorkspaceStateStopping, err
	}
	close(e.openDone)
	m.mu.Unlock()
	m.transitions.Done()
	return err
}
