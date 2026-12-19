package mcp

import (
	"context"
	"errors"
	"regexp"
	"sort"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

var (
	ErrLiveNotFound = errors.New("unknown mcp server")
	ErrLiveStale    = errors.New("mcp server generation changed")
	ErrLiveBusy     = errors.New("mcp catalog fetch capacity exhausted")
)

// LiveSnapshot is one checkout's observed server and catalog at the same
// instant. Zero denotes no installed client or no observed catalog.
type LiveSnapshot struct {
	ID, Scope          string
	Enabled, Running   bool
	BlockedByTrust     bool
	InstanceGeneration uint64
	CatalogGeneration  uint64
	Tools              []LiveTool
	PID                int
}

type LiveTool struct {
	Name      string
	ReadOnly  bool
	Available bool
}

// LiveFinish completes an admitted transition. Run exactly once, after
// releasing the caller's authorization hold, including on cancellation.
type LiveFinish func() (LiveSnapshot, error)

var liveToolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// LiveSnapshots observes the existing table only. In particular, serverLocked
// can reconfigure and detach a client, and managed disk fallback can persist
// a trust/scope fence. Neither belongs in an observer.
func (r *Registry) LiveSnapshots(ctx context.Context, workspace, id string) ([]LiveSnapshot, error) {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	seq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrRegistryClosed
	}
	trusted = r.acceptTrustObservationLocked(seq, trusted)
	out := []LiveSnapshot{}
	for _, cfg := range r.effectiveConfigsLocked(trusted) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if id != "" && cfg.ID != id {
			continue
		}
		v := LiveSnapshot{ID: cfg.ID, Scope: cfg.Scope, Enabled: !cfg.Disabled, BlockedByTrust: cfg.BlockedByTrust}
		if s := r.servers[instanceKey(workspace, cfg.ID)]; s != nil {
			s.mu.Lock()
			if !s.removed && s.scope == cfg.Scope {
				v = s.liveSnapshotLocked(trusted)
			}
			s.mu.Unlock()
		}
		out = append(out, v)
	}
	if id != "" && len(out) == 0 {
		return nil, ErrLiveNotFound
	}
	return out, nil
}

// Caller holds r.mu -> s.mu. Never touch the idle timer or substitute a
// startup/disk catalog for an invalidated running generation.
func (s *server) liveSnapshotLocked(trusted bool) LiveSnapshot {
	v := LiveSnapshot{
		ID: s.cfg.ID, Scope: s.scope, Enabled: !s.cfg.Disabled,
		BlockedByTrust:     s.scope == ScopeProject && !trusted,
		InstanceGeneration: s.liveGeneration, CatalogGeneration: s.catalogGen,
	}
	var tools []Tool
	if s.current != nil {
		status := s.current.Status()
		v.Running, v.PID = status.Running, status.PID
		if v.Running {
			tools, _ = s.liveToolsLocked()
		}
	} else if s.catalogSet && !s.registry.isCatalogMemorySuppressed(s.registry.catalogPath(s.key, s.cfg), s.scope, s.catalogContentRev) {
		tools = s.catalog
	}
	if v.BlockedByTrust || !v.Enabled || s.cfg.HostOnly || s.cfg.bindingError() != nil {
		return v
	}
	for _, tool := range tools {
		if !s.cfg.included(tool.Name) || !liveToolName.MatchString(tool.Name) {
			continue
		}
		permission, _ := effectivePermission(s.cfg, s.scope, trusted, tool)
		v.Tools = append(v.Tools, LiveTool{Name: tool.Name, ReadOnly: permission == PermissionRead, Available: v.Running})
	}
	sort.Slice(v.Tools, func(i, j int) bool { return v.Tools[i].Name < v.Tools[j].Name })
	return v
}

// BeginLiveStart shares the normal registry start, including an existing
// client's generation and the same in-flight claim as a concurrent run.
func (r *Registry) BeginLiveStart(ctx context.Context, id, workspace string) (LiveFinish, error) {
	ctx = safefs.WithCatalogRetry(ctx)
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	seq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s, err := r.configuredServerLocked(id, workspace, seq, trusted)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	instance, gen := s.instanceID, s.gen
	start, err := s.beginEnsureLocked(ctx)
	if err != nil {
		return nil, err
	}
	return func() (LiveSnapshot, error) {
		r.managedTrigger(ctx)
		client, err := start()
		if err != nil {
			return LiveSnapshot{}, err
		}
		return s.liveResult(instance, gen, client, nil)
	}, nil
}

// BeginLiveStop takes only the client whose generation was checked. Joining
// bound sessions, pending starts and catalog writers is outside both locks.
func (r *Registry) BeginLiveStop(ctx context.Context, id, workspace string, expected uint64) (LiveFinish, error) {
	return r.withLiveClient(ctx, id, workspace, expected, true, func(s *server) (LiveFinish, error) {
		v := LiveSnapshot{ID: id, Scope: s.scope, InstanceGeneration: s.liveGeneration}
		rel := s.takeLocked()
		link := r.linkLocked(rel.scope, []release{rel})
		path := r.catalogPath(s.key, rel.cfg)
		return func() (LiveSnapshot, error) {
			return v, r.finishStop(link, path)
		}, nil
	})
}

// BeginLiveRefresh never calls ensure. Only the installed client can claim
// the registry's bounded tools/list flight; cancellation drops just this wait.
func (r *Registry) BeginLiveRefresh(ctx context.Context, id, workspace string, expected uint64) (LiveFinish, error) {
	return r.withLiveClient(ctx, id, workspace, expected, false, func(s *server) (LiveFinish, error) {
		client := s.current
		if !client.Status().Running {
			return nil, ErrNotConnected
		}
		op := s.tryFetchLocked(safefs.WithCatalogRetry(ctx), 0)
		if op == nil {
			return nil, ErrLiveBusy
		}
		return func() (LiveSnapshot, error) {
			select {
			case <-ctx.Done():
				return LiveSnapshot{}, ctx.Err()
			case <-op.done:
				return s.liveResult(op.instanceID, op.gen, client, op)
			}
		}, nil
	})
}

// The effective binding, generation check and actual take/fetch are one
// transition. A different checkout must not be an oracle for a live epoch.
func (r *Registry) withLiveClient(ctx context.Context, id, workspace string, expected uint64, stopping bool, begin func(*server) (LiveFinish, error)) (LiveFinish, error) {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	seq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrRegistryClosed
	}
	trusted = r.acceptTrustObservationLocked(seq, trusted)
	s := r.servers[instanceKey(workspace, id)]
	if s == nil {
		if _, _, known := r.resolveLocked(id, trusted); known && expected == 0 {
			return nil, ErrNotConnected
		}
		return nil, ErrLiveNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.removed {
		return nil, ErrLiveNotFound
	}
	_, scope, ok := r.resolveLocked(id, trusted)
	if ok && scope != s.scope {
		return nil, ErrLiveNotFound
	}
	if !ok {
		// A project-only entry remains visible as blocked after withdrawal;
		// explicit cleanup is allowed, but it must never contact tools/list.
		if _, exists := r.projectConfigs[id]; !exists || s.scope != ScopeProject {
			return nil, ErrLiveNotFound
		}
		if !stopping {
			return nil, ErrUntrustedProject
		}
	}
	if expected != 0 && expected != s.liveGeneration {
		return nil, ErrLiveStale
	}
	if s.current == nil {
		return nil, ErrNotConnected
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return begin(s)
}

// runSharedFetch guards publication. Also fence the reply: while a successful
// fetch was persisting, a later start or refresh could already have won.
func (s *server) liveResult(instance, gen uint64, client session, op *catalogRefreshOp) (LiveSnapshot, error) {
	r := s.registry
	seq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	defer r.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	trusted = r.acceptTrustObservationLocked(seq, trusted)
	if r.closed || r.servers[s.key] == nil {
		return LiveSnapshot{}, ErrLiveNotFound
	}
	if r.servers[s.key] != s || s.removed || s.instanceID != instance || s.gen != gen || s.current != client {
		return LiveSnapshot{}, ErrLiveStale
	}
	if s.scope == ScopeProject && !trusted {
		return LiveSnapshot{}, ErrUntrustedProject
	}
	if _, scope, ok := r.resolveLocked(s.cfg.ID, trusted); !ok || scope != s.scope {
		return LiveSnapshot{}, ErrLiveNotFound
	}
	if op != nil {
		if op.superseded || op.startSeq != s.notifySeq || op.fetchSeq != s.publishedFetchSeq {
			return LiveSnapshot{}, ErrLiveStale
		}
		if op.err != nil {
			return LiveSnapshot{}, op.err
		}
		if op.persistErr != nil {
			return LiveSnapshot{}, op.persistErr
		}
	}
	return s.liveSnapshotLocked(trusted), nil
}
