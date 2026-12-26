package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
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

// A watchdog gets a closed set of observations, not arbitrary console text:
// terminal output is untrusted and may contain credentials or instructions.
func (e *Engine) judgeLease(ctx context.Context, s jobs.LeaseSnapshot) string {
	if !s.Alive || !s.WatchdogAllowed {
		return "escalate"
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return "escalate"
	}
	eff := cfg.Effective()
	w := eff.Execution.Watchdog
	if !config.Enabled(w.Enabled, false) {
		return "escalate"
	}
	ref, err := eff.AuxiliaryModel(w.Model)
	if err != nil || ref == "" {
		return "escalate"
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(w.TimeoutSeconds)*time.Second)
	defer cancel()
	input := fmt.Sprintf("processAlive=%t elapsedSeconds=%d recentOutputBytes=%d interactivePrompt=%t renewals=%d", s.Alive, int64(s.Elapsed.Seconds()), s.RecentBytes, s.Interactive, s.Renewals)
	answer, err := e.auxiliaryCompletion(ctx, cfg, auxiliaryRequest{SessionID: s.SessionID, RunID: s.RunID, Purpose: session.PurposeWatchdog, Model: ref, Instruction: watchdogInstruction, Data: input, MaxTokens: 256})
	if err != nil {
		return "escalate"
	}
	// Accept one unambiguous field only. In particular, never let a second
	// decision key turn an escalation into a termination.
	var decision bytes.Buffer
	if json.Compact(&decision, []byte(answer)) != nil {
		return "escalate"
	}
	switch decision.String() {
	case `{"decision":"renew"}`:
		if !s.Interactive {
			return "renew"
		}
	case `{"decision":"terminate"}`:
		if s.Interactive && s.RecentBytes == 0 {
			return "terminate"
		}
	}
	return "escalate"
}

const watchdogInstruction = `Judge a running non-interactive background process. Return only {"decision":"renew"}, {"decision":"terminate"} or {"decision":"escalate"}. Renew for healthy progress. Terminate only for a confirmed blocking prompt with no progress. Silence alone is not a deadlock. If uncertain, escalate to the owning conversation.`

func (g runJobGate) LeaseWarnings(sessionID string) []agent.LeaseWarning {
	var out []agent.LeaseWarning
	for _, s := range g.manager.Expiring(sessionID) {
		out = append(out, agent.LeaseWarning{JobID: s.JobID, DecisionBy: s.ExpiresAt.Unix(), Elapsed: int64(s.Elapsed.Seconds()), RecentBytes: s.RecentBytes, Interactive: s.Interactive})
	}
	return out
}
