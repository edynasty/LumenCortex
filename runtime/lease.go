package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/jobs"
)

// A run can already hold the lock before BeginRun changes the durable status.
// Keep that same lock through the lease stop, not just a snapshot of ownership.
func (e *Engine) lockIdleLeaseOwner(ctx context.Context, id string) func() {
	lock, err := e.acquireRun(ctx, id)
	if err != nil {
		return nil
	}
	release := func() {
		if err := lock.Release(); err != nil {
			e.log.Error("release lease owner lock", "session_id", id, "error", err)
		}
	}
	e.runsMu.Lock()
	busy := e.runs[id] != nil || e.closing
	e.runsMu.Unlock()
	if busy || ctx.Err() != nil {
		release()
		return nil
	}
	return release
}

func (e *Engine) permitWatchdog(sessionID, runID string) bool {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	owner := e.runs[sessionID]
	return owner != nil && owner.watchdogRun == runID && runID != "" && !e.closing
}

// Lease activity is local evidence, not a provider request. Neither silence
// nor a prompt proves a deadlock; only the idle-owner path may reclaim a job.
func (e *Engine) judgeLease(ctx context.Context, s jobs.LeaseSnapshot) string {
	if ctx.Err() != nil || !s.WatchdogAllowed || !s.Alive || s.Interactive || s.RecentBytes <= 0 || s.Elapsed <= 0 {
		return "escalate"
	}
	// A saved disable or lower cap can withdraw permission, never expand the
	// grant and ceiling captured at admission by the run and job manager.
	cfg, err := config.Load(e.workspace)
	if err != nil || ctx.Err() != nil {
		return "escalate"
	}
	w := cfg.Effective().Execution.Watchdog
	if !config.Enabled(w.Enabled, false) || s.Renewals >= *w.MaxRenewals {
		return "escalate"
	}
	return "renew"
}

func (g runJobGate) LeaseWarnings(sessionID string) []agent.LeaseWarning {
	var out []agent.LeaseWarning
	for _, s := range g.manager.Expiring(sessionID) {
		out = append(out, agent.LeaseWarning{JobID: s.JobID, DecisionBy: s.ExpiresAt.Unix(), Elapsed: int64(s.Elapsed.Seconds()), RecentBytes: s.RecentBytes, Interactive: s.Interactive})
	}
	return out
}
