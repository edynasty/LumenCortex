package runtime

import (
	"context"
	"sort"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
)

// HostStopTarget names an exact generation of a session, never just the session.
type HostStopTarget struct {
	SessionID string
	RunID     string
	Epoch     int64
}

type HostStopView struct {
	HostStopTarget
	State string
}

const (
	HostStopRequested = "requested"
	HostStopStale     = "stale"
	HostStopPreparing = "not_admitted"
	HostStopForeign   = "foreign_or_unobserved"
	HostStopEnded     = "ended"
	HostStopLocal     = "active_here"
	HostStopUnlisted  = "not_selected"
)

// StopHostRun stops the named local Run and only its Run-owned children. A session-scoped
// child has no ownerRun and is not included, even if today's parent created it.
func (s *RunSupervisor) StopHostRun(target HostStopTarget) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[target.SessionID]
	if run == nil {
		return HostStopEnded
	}
	if run.runID == "" {
		return HostStopPreparing
	}
	if run.runID != target.RunID || (target.Epoch != 0 && run.epoch != target.Epoch) {
		return HostStopStale
	}
	if run.terminal {
		return HostStopEnded
	}
	stop := func(r *managedRun) {
		s.requestCancelLocked(r)
		r.hostCancelled = true
		r.stop(agent.ErrUserStopped)
	}
	stop(run)
	for _, child := range s.runs {
		if child.terminal {
			continue
		}
		for owner := child.ownerRun; owner != nil; owner = owner.ownerRun {
			if owner == run {
				stop(child)
				break
			}
		}
	}
	return HostStopRequested
}

// PreviewHostSubtree uses the durable child graph, independent of whether the parent is running.
// The result is not a lock or a promise; apply compares every generation again under the supervisor lock.
func (s *RunSupervisor) PreviewHostSubtree(ctx context.Context, root string, limit int) ([]HostStopView, bool, error) {
	if _, err := s.engine.store.Get(ctx, root); err != nil {
		return nil, false, err
	}
	rows, truncated, err := s.engine.store.ActiveSubtreeRuns(ctx, root, limit)
	if err != nil {
		return nil, false, err
	}
	out := make([]HostStopView, 0, len(rows))
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, row := range rows {
		state := HostStopForeign
		if r := s.runs[row.SessionID]; r != nil {
			switch {
			case r.runID == "":
				state = HostStopPreparing
			case r.runID != row.RunID || r.epoch != row.Epoch:
				state = HostStopStale
			case r.terminal:
				state = HostStopEnded
			default:
				state = HostStopLocal
			}
		}
		out = append(out, HostStopView{HostStopTarget{row.SessionID, row.RunID, row.Epoch}, state})
	}
	return out, truncated, nil
}

// ApplyHostSubtree never follows an unlisted child, including a new generation or a child
// admitted since preview. This deliberately differs from direct Core Cancel's implicit traversal.
func (s *RunSupervisor) ApplyHostSubtree(preview []HostStopView, selected []HostStopTarget) []HostStopView {
	byID := make(map[string]HostStopView, len(preview))
	for _, v := range preview {
		byID[v.SessionID] = v
	}
	out := make([]HostStopView, 0, len(preview)+len(selected))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, target := range selected {
		v, ok := byID[target.SessionID]
		delete(byID, target.SessionID)
		state := HostStopStale
		if ok && v.HostStopTarget == target {
			state = v.State
			if state == HostStopLocal {
				run := s.runs[target.SessionID]
				switch {
				case run == nil || run.terminal:
					state = HostStopEnded
				case run.runID != target.RunID || run.epoch != target.Epoch:
					state = HostStopStale
				default:
					s.requestCancelLocked(run)
					run.hostCancelled = true
					run.stop(agent.ErrUserStopped)
					state = HostStopRequested
				}
			}
		}
		out = append(out, HostStopView{target, state})
	}
	for _, v := range byID {
		if v.State == HostStopLocal {
			v.State = HostStopUnlisted
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out
}

// HostExactRunStatus distinguishes an absent local owner from a non-admitted or stale target.
func (e *Engine) HostExactRunStatus(ctx context.Context, target HostStopTarget) (string, error) {
	row, err := e.store.Get(ctx, target.SessionID)
	if err != nil {
		return "", err
	}
	if row.CurrentRunID != target.RunID || (target.Epoch != 0 && target.Epoch != row.RunEpoch) {
		return HostStopStale, nil
	}
	if row.Status == agent.StatusRunning {
		return HostStopForeign, nil
	}
	return HostStopEnded, nil
}

// HostSessionAccess applies the existing consumer privacy fence to Host control reads and writes.
func (e *Engine) HostSessionAccess(ctx context.Context, sessionID string) error {
	fenced, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return err
	}
	if fenced {
		return session.ErrFenced
	}
	return nil
}

type HostActiveRun struct {
	HostStopTarget
	CancelRequested bool
}

// HostActiveRuns is a bounded observation of admitted runs owned by this supervisor. As in ObserveRun, a
// run is active until it has released its run lock, also when it can no longer be stopped.
func (s *RunSupervisor) HostActiveRuns(limit int) ([]HostActiveRun, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]HostActiveRun, 0, min(limit, len(s.runs)))
	for id, run := range s.runs {
		if run.runID == "" {
			continue
		}
		if len(out) == limit {
			return out, true
		}
		out = append(out, HostActiveRun{HostStopTarget{id, run.runID, run.epoch}, run.cancelRequested})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out, false
}

// HostReady exposes the actual owner/read-store lifetime to capability negotiation.
func (s *RunSupervisor) HostReady() (engine, supervisor, jobs bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.engine.runsMu.Lock()
	defer s.engine.runsMu.Unlock()
	engine = !s.engine.closing
	return engine, engine && !s.closed, engine && s.engine.jobs != nil
}
