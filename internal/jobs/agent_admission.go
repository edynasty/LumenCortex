package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

const beforeStartDeadline = "job deadline elapsed before the command started"

// Only the submitting runner can claim its queue. Keep the absolute tool deadline
// and the caller's watchdog grant here, not in the durable command or output.
type agentAdmission struct {
	allowed   bool
	deadline  time.Time
	committed bool
	timer     *time.Timer
}

func prepareAgentJob(ctx context.Context, job *Job, p *shell.Foreground, allowed bool) (agentAdmission, error) {
	deadline, _ := protocol.ToolDeadline(ctx)
	start := job.CreatedAt
	if p != nil {
		// The promotion context also has a synthetic deadline for the handoff
		// itself. The caller passes any real foreground hard limit in Timeout.
		start = p.StartedAt
	} else if d, ok := ctx.Deadline(); ok && (deadline.IsZero() || d.Before(deadline)) {
		deadline = d
	}
	if !deadline.IsZero() {
		if !deadline.After(time.Now()) {
			return agentAdmission{}, context.DeadlineExceeded
		}
		if cap := deadline.Sub(start); job.Timeout == 0 || cap < job.Timeout {
			job.Timeout = cap
		}
	}
	// The durable queue stores milliseconds. Never let a positive limit
	// round down to the sentinel that opts a job into automatic renewal.
	if job.Timeout > 0 && job.Timeout < time.Millisecond {
		return agentAdmission{}, context.DeadlineExceeded
	}
	return agentAdmission{allowed: allowed && job.Timeout == 0, deadline: deadline}, nil
}

// armDeadline and claim race only over a guarded queued -> terminal update.
// Once claimed, execute enforces the same deadline at admission and at runtime.
func (m *Manager) armDeadline(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.pending[id]
	if a == nil {
		return
	}
	a.committed = true
	if a.deadline.IsZero() {
		return
	}
	m.wg.Add(1)
	a.timer = time.AfterFunc(time.Until(a.deadline), func() {
		defer m.wg.Done()
		now, reason := m.now(), beforeStartDeadline
		moved, err := m.store.UpdateJob(context.Background(), id, session.JobQueued, session.JobChange{
			State: session.JobTimedOut, ExpectedRunnerID: m.runnerID, FinishedAt: &now, Error: &reason, ExitCode: intPtr(-1),
		})
		if err != nil {
			m.logger.Warn("expire queued job", "job_id", id, "error", err)
		} else if moved {
			m.emit(id)
		}
	})
}

func (m *Manager) takeAdmission(id string) agentAdmission {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.takeAdmissionLocked(id)
}

func (m *Manager) takeAdmissionLocked(id string) agentAdmission {
	a := m.pending[id]
	if a == nil {
		return agentAdmission{}
	}
	delete(m.pending, id)
	if a.timer != nil && a.timer.Stop() {
		m.wg.Done()
	}
	return *a
}

// A different manager can cancel or purge queued rows without notifying us.
// Do not discard grants still inside InsertJob or between a claim and execute.
func (m *Manager) pruneAdmissions() {
	m.mu.Lock()
	var ids []string
	for id, a := range m.pending {
		if a.committed {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		job, err := m.store.GetJob(context.Background(), id)
		if errors.Is(err, session.ErrNotFound) || err == nil && session.JobTerminal(job.State) {
			m.takeAdmission(id)
		}
	}
}
