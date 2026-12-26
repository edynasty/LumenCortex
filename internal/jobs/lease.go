package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
)

// LeaseSnapshot describes only a live local agent lease. The tails are
// untrusted process output; they are neither persisted nor included in reminders.
type LeaseSnapshot struct {
	JobID, SessionID, RunID string
	WatchdogAllowed         bool
	ExpiresAt               time.Time
	Elapsed                 time.Duration
	Escalated               bool
	Renewals                int
	Alive, Interactive      bool
	RecentBytes             int64
	StdoutTail, StderrTail  string
	outputBytes             int64 // monotonic, unlike the rolling recent window
}

// Mutable lease state is protected by Manager.mu. The job's waitCommand owns
// the timer, so no lease timer goroutine survives command cleanup. At most one
// watchdog or session probe can be outstanding, even if it is slow to cancel.
type jobLease struct {
	meta         LeaseSnapshot
	started      time.Time
	period       time.Duration
	maxRenewals  int
	probeTimeout time.Duration
	foreground   *shell.OutputActivity
	timer        *time.Timer
	busy         bool
	cancel       context.CancelFunc
	generation   uint64
}

func newLease(job Job, limits config.Execution, allowed bool) *jobLease {
	if job.Source != session.JobSourceAgent {
		return nil
	}
	if limits.LeaseSeconds <= 0 || limits.Watchdog == nil || limits.Watchdog.MaxRenewals == nil || limits.Watchdog.TimeoutSeconds <= 0 {
		limits = limits.Limits()
	}
	w := limits.Watchdog
	maxRenewals := *w.MaxRenewals
	if w.Enabled != nil && !*w.Enabled {
		maxRenewals = 0
	}
	period := time.Duration(limits.LeaseSeconds) * time.Second
	expires := job.StartedAt.Add(period)
	return &jobLease{
		meta: LeaseSnapshot{
			JobID: job.ID, SessionID: job.SessionID, RunID: job.RunID,
			WatchdogAllowed: allowed, ExpiresAt: expires,
		},
		started: job.StartedAt, period: period, maxRenewals: maxRenewals,
		probeTimeout: time.Duration(w.TimeoutSeconds) * time.Second,
		timer:        time.NewTimer(time.Until(expires)),
	}
}

func (l *jobLease) stop() {
	if l == nil {
		return
	}
	l.timer.Stop()
	l.generation++
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
}

func (l *jobLease) schedule(at time.Time, escalated bool) {
	l.stop()
	l.meta.ExpiresAt, l.meta.Escalated = at, escalated
	l.timer.Reset(time.Until(at))
}

func (m *Manager) leasedLocked(rj *runningJob) bool {
	return !m.closed && rj != nil && rj.lease != nil && !rj.done && rj.stop == nil
}

// Lease reads the local owner's lease, never a process inferred from a stored
// PID. A caller exposing this snapshot must first authorize the job's session.
func (m *Manager) Lease(id string) (LeaseSnapshot, bool) {
	m.mu.Lock()
	rj := m.active[id]
	if !m.leasedLocked(rj) {
		m.mu.Unlock()
		return LeaseSnapshot{}, false
	}
	meta, generation := rj.lease.meta, rj.lease.generation
	m.mu.Unlock()
	observed := rj.observe(meta)
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.leasedLocked(rj) || rj.lease.generation != generation {
		return LeaseSnapshot{}, false
	}
	return observed, true
}

// Expiring returns only escalated jobs awaiting this session's decision.
// Do not probe processes or copy output on every turn of the main agent.
func (m *Manager) Expiring(sessionID string) []LeaseSnapshot {
	if sessionID == "" {
		return nil
	}
	m.mu.Lock()
	var out []LeaseSnapshot
	for _, rj := range m.active {
		if m.leasedLocked(rj) && rj.lease.meta.SessionID == sessionID && rj.lease.meta.Escalated {
			out = append(out, rj.lease.meta)
		}
	}
	m.mu.Unlock()
	// Read activity outside the manager lock, and only on escalation. Never
	// copy untrusted terminal content into a model-visible reminder.
	n := 0
	for _, item := range out {
		if s, ok := m.Lease(item.JobID); ok && s.Escalated && s.SessionID == sessionID {
			s.StdoutTail, s.StderrTail = "", ""
			out[n] = s
			n++
		}
	}
	out = out[:n]
	slices.SortFunc(out, func(a, b LeaseSnapshot) int {
		if n := a.ExpiresAt.Compare(b.ExpiresAt); n != 0 {
			return n
		}
		return strings.Compare(a.JobID, b.JobID)
	})
	return out
}

// Extend adds time to a live lease, or starts a new period now if already due.
// A manual extension does not replenish the automatic renewal budget. startMu
// orders the commit against stopping the process, including a late verdict.
func (m *Manager) Extend(ctx context.Context, sessionID, id string, by time.Duration) (LeaseSnapshot, error) {
	if by < 0 {
		return LeaseSnapshot{}, errors.New("lease extension must not be negative")
	}
	m.mu.Lock()
	rj := m.active[id]
	ok := m.leasedLocked(rj) && sessionID != "" && rj.lease.meta.SessionID == sessionID
	m.mu.Unlock()
	if !ok {
		return LeaseSnapshot{}, session.ErrNotFound
	}
	row, err := m.store.GetJob(ctx, id)
	if err != nil {
		return LeaseSnapshot{}, err
	}
	if row.SessionID != sessionID || row.RunnerID != m.runnerID || row.State != session.JobRunning || row.CancelRequested || !commandAlive(rj.cmd) {
		return LeaseSnapshot{}, session.ErrNotFound
	}
	rj.startMu.Lock()
	stdout, stderr, _ := rj.output.Totals()
	m.mu.Lock()
	if err = ctx.Err(); err == nil && !m.leasedLocked(rj) {
		err = session.ErrNotFound
	}
	if err != nil {
		m.mu.Unlock()
		rj.startMu.Unlock()
		return LeaseSnapshot{}, err
	}
	l := rj.lease
	if by == 0 {
		by = l.period
	}
	base := time.Now()
	if !l.meta.Escalated && l.meta.ExpiresAt.After(base) {
		base = l.meta.ExpiresAt
	}
	l.meta.outputBytes = stdout + stderr
	l.schedule(base.Add(by), false)
	meta := l.meta
	m.mu.Unlock()
	rj.startMu.Unlock()
	return rj.observe(meta), nil
}

// Start a grace period once, then move its deadline while the owner stays
// busy. Wake waiters even when there is no external subscriber. The notice
// carries no console data and must not outlive a superseding lease generation.
func (m *Manager) graceLocked(rj *runningJob) {
	l := rj.lease
	first := !l.meta.Escalated
	l.schedule(time.Now().Add(m.leaseGrace), true)
	if !first {
		return
	}
	m.wakeLocked(rj.jobID)
	if m.leaseExpiring == nil {
		return
	}
	meta, generation := l.meta, l.generation
	m.wg.Go(func() {
		m.leaseExpiring(meta, func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.leasedLocked(rj) && l.generation == generation
		})
	})
}

// checkLease is called by the process monitor. The same timer bounds a probe:
// a missing or late answer can only escalate, never earn a renewal or a kill.
func (m *Manager) checkLease(rj *runningJob) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := rj.lease
	if !m.leasedLocked(rj) || time.Now().Before(l.meta.ExpiresAt) {
		return // stopped, or Extend won the race with delivery of an old tick
	}
	if l.busy || !l.meta.Escalated && (m.watchdog == nil || l.meta.Renewals >= l.maxRenewals) {
		m.graceLocked(rj)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), l.probeTimeout)
	l.busy, l.cancel = true, cancel
	l.timer.Reset(l.probeTimeout)
	meta, generation := l.meta, l.generation
	m.wg.Go(func() {
		defer cancel()
		decision := "escalate"
		if meta.Escalated {
			if m.lockIdleOwner != nil {
				if release := m.lockIdleOwner(ctx, meta.SessionID); release != nil {
					defer release()
					decision = "lease_expired"
				}
			}
		} else {
			meta = rj.observe(meta)
			if meta.Alive && ctx.Err() == nil {
				decision = m.watchdog(ctx, meta)
			}
		}
		m.applyDecision(ctx, rj, generation, meta, decision)
	})
}

func (m *Manager) applyDecision(ctx context.Context, rj *runningJob, generation uint64, sample LeaseSnapshot, decision string) {
	rj.startMu.Lock()
	defer rj.startMu.Unlock()
	if decision == "renew" {
		// Output may have stalled or turned into a prompt during assessment.
		fresh := rj.observe(sample)
		if !fresh.Alive || fresh.Interactive || fresh.RecentBytes == 0 {
			decision = "escalate"
		}
	}
	m.mu.Lock()
	l := rj.lease
	l.busy = false
	if !m.leasedLocked(rj) || l.generation != generation {
		m.mu.Unlock()
		return
	}
	deadline, _ := ctx.Deadline()
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		decision = "escalate"
	}
	switch {
	case !l.meta.Escalated && decision == "renew" && sample.WatchdogAllowed && !sample.Interactive && sample.RecentBytes > 0 && sample.outputBytes > l.meta.outputBytes:
		// A rolling minute can span several short leases. Never spend the
		// same bytes twice, even when the earlier extension was manual.
		l.meta.outputBytes = sample.outputBytes
		l.meta.Renewals++
		l.schedule(time.Now().Add(l.period), false)
	case l.meta.Escalated && decision == "lease_expired":
		l.timer.Stop() // keep the probe context alive for the guarded write
		m.mu.Unlock()
		if m.commitLeaseStop(ctx, rj) {
			return
		}
		m.mu.Lock()
		if m.leasedLocked(rj) && l.generation == generation {
			m.graceLocked(rj)
		}
	default:
		m.graceLocked(rj)
	}
	m.mu.Unlock()
}

// startMu orders the stop against local cancellation and extension. The row
// CAS orders it against another Engine's cancellation or session revocation.
func (m *Manager) commitLeaseStop(ctx context.Context, rj *runningJob) bool {
	requested, reason := true, "lease_expired"
	won, err := m.store.UpdateJob(ctx, rj.jobID, session.JobRunning, session.JobChange{
		ExpectedRunnerID: m.runnerID, State: session.JobRunning, CancelRequested: &requested, Error: &reason,
	})
	if err != nil {
		return false
	}
	stop := stopReason{kind: stopLease, message: reason}
	if !won {
		row, err := m.store.GetJob(ctx, rj.jobID)
		if err != nil || row.RunnerID != m.runnerID || row.State != session.JobRunning || !row.CancelRequested {
			return false
		}
		stop = stopReason{kind: stopCancel, message: cancelMessage(row.Error)}
	}
	m.stopLocked(rj, stop)
	return true
}
