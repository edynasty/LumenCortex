package daemon

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// A cold target occupies the same single-flight slot as an ordinary Open.
// The private managed-ready barrier wakes worker peers. Foreground Open
// continues to wait on openDone until the last cold reference has drained;
// a minimal engine is never upgraded or exposed as an attached facade.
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
			if cold := cur.managedReady; cold != nil && cur.dbIncarnation == b.DBIncarnation && cur.canonicalPath == b.CanonicalPath {
				ref = &engineReference{pool: m, entry: cur, owner: id, revoked: make(chan struct{})}
				cur.references[ref] = struct{}{}
				m.transitions.Add(1)
				t := &dispatchTarget{ref: ref, cold: true, engine: cold.engine, supervisor: cold.supervisor}
				m.mu.Unlock()
				return t, nil
			}
			wait := cur.openDone
			if cur.managedOpening != nil {
				wait = cur.managedOpening
			}
			m.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if m.activeWorkspacesLocked() >= m.maxWorkspaces-2 || m.overMemoryBudget() {
			m.mu.Unlock()
			return nil, hostapi.NewError(hostapi.CodeCapacityExceeded, "")
		}
		e := &managedWorkspace{state: hostapi.WorkspaceStateOpening, canonicalPath: b.CanonicalPath, workspaceID: b.WorkspaceID, dbIncarnation: b.DBIncarnation, openDone: make(chan struct{}), managedOpening: make(chan struct{})}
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
		m.mu.Lock()
		e.managedReady = t
		close(e.managedOpening)
		e.managedOpening = nil
		m.mu.Unlock()
		return t, nil
	}
}

func (t *dispatchTarget) release() error {
	if !t.cold {
		t.ref.release()
		return nil
	}
	m, e := t.ref.pool, t.ref.entry
	m.mu.Lock()
	if _, ok := e.references[t.ref]; !ok {
		m.mu.Unlock()
		return nil
	}
	delete(e.references, t.ref)
	defer m.transitions.Done()
	if e.inUse() {
		m.mu.Unlock()
		return nil
	}
	e.managedReady = nil
	if e.managedOpening != nil {
		close(e.managedOpening)
		e.managedOpening = nil
	}
	m.mu.Unlock()
	if t.supervisor != nil {
		t.supervisor.Close()
	}
	var err error
	if t.engine != nil {
		err = t.engine.Close()
	}
	m.mu.Lock()
	if err == nil {
		delete(m.byID, e.workspaceID)
	} else {
		e.state, e.faultErr = hostapi.WorkspaceStateStopping, err
	}
	close(e.openDone)
	m.mu.Unlock()
	return err
}
