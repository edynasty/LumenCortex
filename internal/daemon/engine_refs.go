package daemon

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Also reject an ancestor checkout: repository-wide readers are not all file
// tools. Both arguments are already canonical, including the daemon state root.
func overlapsBotRoot(workspace, root string) bool {
	if root == "" {
		return false
	}
	a, b := strings.ToLower(workspace), strings.ToLower(root)
	down, _ := filepath.Rel(a, b)
	up, _ := filepath.Rel(b, a)
	return filepath.IsLocal(down) || filepath.IsLocal(up)
}

func (entry *managedWorkspace) inUse() bool {
	return len(entry.attachments) != 0 || len(entry.references) != 0
}

// The pointer itself is the unique lease token. A logical binding may outlive
// many instances, but a reference never follows a workspace ID across reopen.
type engineReference struct {
	pool    *WorkspaceManager
	entry   *managedWorkspace
	owner   string
	revoked chan struct{}
}

// Caller verifies the current authority and trust separately. This only pins
// lifetime, never opens an Engine, mints an attachment or starts a scheduler.
func (m *WorkspaceManager) acquireReference(client *AuthenticatedClient, id, incarnation, owner string) (*engineReference, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.quiescing || m.stopping {
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "daemon is quiescing")
	}
	e := m.byID[id]
	if e == nil || !client.WorkspaceAllowed(e.canonicalPath, id) {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "workspace not available")
	}
	if owner == "" || incarnation == "" || e.dbIncarnation != incarnation || e.state != hostapi.WorkspaceStateReady || e.engine == nil {
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "workspace is not ready or its identity changed")
	}
	ref := &engineReference{pool: m, entry: e, owner: owner, revoked: make(chan struct{})}
	if e.references == nil {
		e.references = make(map[*engineReference]struct{})
	}
	e.references[ref] = struct{}{}
	e.idleSince = time.Time{}
	m.transitions.Add(1)
	return ref, nil
}

// revoke runs under pool.mu. A stop signal is not proof the holder has exited.
func (r *engineReference) revoke() {
	select {
	case <-r.revoked:
	default:
		close(r.revoked)
	}
}

func (r *engineReference) release() {
	m, e := r.pool, r.entry
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := e.references[r]; !ok {
		return
	}
	delete(e.references, r)
	if !e.inUse() {
		e.idleSince = m.now()
	}
	m.transitions.Done()
}
