package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// WP8RootAccess verifies the timeline subject without recovering or starting it.
func (e *Engine) WP8RootAccess(ctx context.Context, id string) error {
	if _, err := e.store.Get(ctx, id); err != nil {
		return err
	}
	if err := e.HostSessionAccess(ctx, id); err != nil {
		return err
	}
	if _, err := e.store.ParentRelation(ctx, id); err == nil {
		return session.ErrNotFound
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// wp8ReadKey marks a context as belonging to a WP8 read-only projection. Marked reads
// use the narrow config read (no legacy filesystem scanning) and bounded task state
// decoding. The state pointer carries the coherent trust bit observed during the read.
type wp8ReadKey struct{}

type wp8ReadState struct{ trusted bool }

func withWP8Read(ctx context.Context) (context.Context, *wp8ReadState) {
	if st, ok := ctx.Value(wp8ReadKey{}).(*wp8ReadState); ok && st != nil {
		return ctx, st
	}
	st := &wp8ReadState{}
	return context.WithValue(ctx, wp8ReadKey{}, st), st
}

func wp8Marked(ctx context.Context) bool {
	_, ok := ctx.Value(wp8ReadKey{}).(*wp8ReadState)
	return ok
}

// WP8RequireWorktreeRoot refuses WP8 plan and conflict projections when the main checkout
// is a subdirectory repository, where unscoped paths would not be checkout-relative.
func (e *Engine) WP8RequireWorktreeRoot(ctx context.Context) error {
	if e.repo == nil {
		return ErrWP8CheckoutUnavailable
	}
	return e.repo.WP8RequireRoot(ctx)
}

// WP8SessionAccess is the session-scoped WP8 access check: the session must exist
// in this store and not be fenced. Unlike WP8RootAccess it permits child sessions.
func (e *Engine) WP8SessionAccess(ctx context.Context, id string) error {
	if _, err := e.store.Get(ctx, id); err != nil {
		return err
	}
	return e.HostSessionAccess(ctx, id)
}

// WP8SubagentTree preserves the original tree limits while marking every
// exhaustion of a bounded source, including skipped relations and fenced branches.
func (s *RunSupervisor) WP8SubagentTree(ctx context.Context, id string) ([]SubagentNode, bool, error) {
	if s == nil || s.engine == nil {
		return nil, false, ErrRunSupervisorClosed
	}
	if _, err := s.engine.store.Get(ctx, id); err != nil {
		return nil, false, err
	}
	if err := s.engine.HostSessionAccess(ctx, id); err != nil {
		return nil, false, err
	}
	ctx, _ = withWP8Read(ctx)
	remaining, incomplete := MaxSubagentTreeNodes, false
	var visit func(string, int) ([]SubagentNode, error)
	visit = func(parent string, depth int) ([]SubagentNode, error) {
		if depth >= MaxSubagentTreeDepth || remaining == 0 {
			hit, err := s.engine.store.ChildRelations(ctx, parent, 1)
			incomplete = incomplete || len(hit) > 0
			return nil, err
		}
		relations, err := s.engine.store.ChildRelations(ctx, parent, MaxSubagentTreeNodes)
		if err != nil {
			return nil, err
		}
		if len(relations) == MaxSubagentTreeNodes {
			incomplete = true
		}
		nodes := make([]SubagentNode, 0, len(relations))
		for _, rel := range relations {
			if rel.Kind != RelationSubagent && rel.Kind != RelationExecution {
				continue
			}
			if remaining == 0 {
				incomplete = true
				break
			}
			if err := s.engine.HostSessionAccess(ctx, rel.ChildSessionID); errors.Is(err, session.ErrFenced) {
				incomplete = true
				nodes = append(nodes, SubagentNode{SessionID: rel.ChildSessionID, ParentSessionID: parent, Kind: rel.Kind, Withdrawn: true})
				remaining--
				continue
			} else if err != nil {
				return nil, err
			}
			node, err := s.subagentNode(ctx, rel.ChildSessionID, parent, rel.Kind)
			if errors.Is(err, session.ErrNotFound) {
				incomplete = true
				continue
			}
			if err != nil {
				return nil, err
			}
			var meta struct{ Mode string }
			_ = json.Unmarshal(rel.Metadata, &meta)
			node.Mode = meta.Mode
			remaining--
			if !node.Withdrawn {
				node.Children, err = visit(node.SessionID, depth+1)
				if err != nil {
					return nil, err
				}
			} else {
				incomplete = true
			}
			nodes = append(nodes, node)
		}
		return nodes, nil
	}
	nodes, err := visit(id, 0)
	return nodes, incomplete, err
}

// WP8SubagentRole reuses the read-only binding classification; the caller
// projects only its symbolic role and does not serialize the owner's identity.
func (e *Engine) WP8SubagentRole(ctx context.Context, id string, binding SessionRuntime) (string, string, error) {
	if binding.Kind != RuntimeWorktree {
		return "", "", nil
	}
	role, owner, _, err := e.worktreeRole(ctx, id, binding)
	return role, owner, err
}

type WP8HubObservation struct {
	At              time.Time
	Agents          []HubAgent
	Tasks           []HubTask
	Leases          []HubTaskLease
	LeasesAvailable bool
	Incomplete      bool
}

// WP8HubView has no recovery calls. Leases come from Store.TaskLeases once;
// unavailability is explicit. Leases owned by another root are not collected.
func (s *RunSupervisor) WP8HubView(ctx context.Context, root string, includeJobs bool) (WP8HubObservation, error) {
	out := WP8HubObservation{At: time.Now().UTC(), Agents: []HubAgent{}, Tasks: []HubTask{}}
	if s == nil || s.engine == nil {
		return out, ErrRunSupervisorClosed
	}
	e := s.engine
	if err := e.WP8RootAccess(ctx, root); err != nil {
		return out, err
	}
	ctx, _ = withWP8Read(ctx)
	state, err := e.loadTaskState(ctx, root)
	if err != nil {
		return out, err
	}
	out.Tasks, err = e.hubTasks(ctx, root, state)
	if err != nil {
		return out, err
	}
	tree, incomplete, err := s.WP8SubagentTree(ctx, root)
	if err != nil {
		return out, err
	}
	out.Incomplete = incomplete
	nodes := []SubagentNode{{SessionID: root, Kind: "main"}}
	var appendTree func([]SubagentNode)
	appendTree = func(children []SubagentNode) {
		for _, n := range children {
			if n.Withdrawn {
				continue
			}
			nodes = append(nodes, n)
			appendTree(n.Children)
		}
	}
	appendTree(tree)
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.SessionID)
	}
	pauses, err := e.store.RunPauses(ctx, ids)
	if err != nil {
		return out, err
	}
	for _, n := range nodes {
		view, err := s.wp8HubAgent(ctx, n.SessionID, n.Kind, n.ParentSessionID, pauses[n.SessionID], includeJobs)
		if err == nil && includeJobs && view.Jobs == nil {
			out.Incomplete = true
		}
		if errors.Is(err, session.ErrNotFound) {
			out.Incomplete = true
			continue
		}
		if err != nil {
			return out, err
		}
		out.Agents = append(out.Agents, view)
	}
	leases, err := e.store.TaskLeases(ctx, root)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		out.Incomplete = true
		return out, nil
	}
	out.LeasesAvailable = true
	out.Leases = []HubTaskLease{}
	for _, l := range leases {
		if l.Expired {
			continue
		}
		out.Leases = append(out.Leases, l)
	}
	return out, nil
}

func (s *RunSupervisor) wp8HubAgent(ctx context.Context, id, role, parent string, paused session.RunPause, includeJobs bool) (HubAgent, error) {
	e := s.engine
	if err := e.HostSessionAccess(ctx, id); err != nil {
		return HubAgent{}, err
	}
	row, err := e.store.Get(ctx, id)
	if err != nil {
		return HubAgent{}, err
	}
	state := row.Status
	if state == "created" {
		state = HubStateIdle
	}
	v := HubAgent{SessionID: id, ParentSessionID: parent, Role: role, Agent: row.AgentID, Model: row.Model, State: state, Spend: sessionUsage(row)}
	if state == HubStateRunning {
		v.RunID = row.CurrentRunID
	}
	s.mu.RLock()
	if run := s.runs[id]; run != nil && !run.terminal {
		v.Live, v.StartedAt, v.RunID = true, run.startedAt, run.runID
		if run.cancelRequested {
			v.State = HubStateCancelling
		}
	}
	s.mu.RUnlock()
	e.runsMu.Lock()
	if r := e.runs[id]; r != nil && r.debug != nil {
		snap := r.debug.Snapshot()
		if v.RunID != "" && snap.RunID == v.RunID {
			v.Revision, v.Boundary = snap.Revision, snap.Boundary
			if v.State != HubStateCancelling && (snap.State == HubStatePaused || snap.State == HubStatePauseRequested) {
				v.State = snap.State
			}
		}
	}
	e.runsMu.Unlock()
	if paused.SessionID != "" && paused.RunID == row.CurrentRunID {
		v.Paused = &paused
		if !v.Live && v.State == HubStateInterrupted {
			v.State = HubStateInterruptedStop
		}
	}
	if includeJobs && e.jobs != nil {
		if jobs, err := e.Jobs(ctx, JobQuery{SessionID: id, Limit: 20}); err == nil {
			v.Jobs = append([]JobInfo{}, jobs...)
		} else if ctx.Err() != nil {
			return HubAgent{}, ctx.Err()
		}
	}
	return v, nil
}
