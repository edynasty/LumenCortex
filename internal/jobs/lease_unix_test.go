//go:build !windows

package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/streambuf"
	"github.com/edynasty/LumenCortex/protocol"
)

func leaseManager(t *testing.T, seconds int, w config.Watchdog, judge func(context.Context, LeaseSnapshot) string, lockIdle func(context.Context, string) func()) *Manager {
	t.Helper()
	dir := t.TempDir()
	store, err := session.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Create(t.Context(), session.Session{ID: "owner", Goal: "lease owner"}); err != nil {
		t.Fatal(err)
	}
	limits := defaultLimits()
	limits.LeaseSeconds, limits.Watchdog = seconds, &w
	m, err := New(Options{
		Store: store, StateDir: dir, Limits: func() config.Execution { return limits.Limits() },
		Watchdog: judge, LockIdleOwner: lockIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	return m
}

func submitLease(t *testing.T, m *Manager, sid string) Job {
	t.Helper()
	job, err := m.Submit(t.Context(), Spec{
		Command: `printf 'ready'; printf 'Password: ' >&2; exec sleep 30`, Workspace: t.TempDir(),
		RunID: "lease-run", SessionID: sid, Source: session.JobSourceAgent, WatchdogAllowed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Alive && s.Interactive })
	return job
}

func awaitLease(t *testing.T, m *Manager, id string, match func(LeaseSnapshot) bool) LeaseSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s, ok := m.Lease(id)
		if ok && match(s) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("lease did not reach requested state: %+v present=%t", s, ok)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Expire an actual running job's current period without making the test wait
// for the production two-minute grace. Keep the real monitor and callback path.
func expireLease(t *testing.T, m *Manager, id string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	rj := m.active[id]
	if !m.leasedLocked(rj) {
		t.Fatal("expected a live local lease")
	}
	l := rj.lease
	l.meta.ExpiresAt = time.Now()
	l.timer.Reset(0)
}

func TestLeaseRenewLimitActivityAndExpiry(t *testing.T) {
	var judgments, probes atomic.Int32
	released := make(chan struct{})
	maxRenewals := 1
	seen := make(chan LeaseSnapshot, 2)
	m := leaseManager(t, 1, config.Watchdog{MaxRenewals: &maxRenewals}, func(_ context.Context, s LeaseSnapshot) string {
		judgments.Add(1)
		seen <- s
		return "renew"
	}, func(_ context.Context, sid string) func() {
		if sid != "owner" {
			t.Errorf("wrong session: %q", sid)
		}
		if probes.Add(1) == 1 {
			return nil
		}
		return func() { close(released) }
	})
	job, err := m.Submit(t.Context(), Spec{Command: `printf 'ready'; printf 'working' >&2; exec sleep 30`, Workspace: t.TempDir(),
		RunID: "lease-run", SessionID: "owner", Source: session.JobSourceAgent, WatchdogAllowed: true})
	if err != nil {
		t.Fatal(err)
	}
	first := awaitFault(t, seen)
	if first.SessionID != "owner" || first.RunID != job.RunID || !first.WatchdogAllowed || !first.Alive || first.Interactive ||
		first.Elapsed < time.Second || first.RecentBytes != int64(len("readyworking")) || first.StdoutTail != "ready" || first.StderrTail != "working" {
		t.Fatalf("watchdog lacked process or output evidence: %+v", first)
	}
	renewed := awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Renewals == 1 })
	if renewed.Escalated || renewed.ExpiresAt.Before(first.ExpiresAt.Add(time.Second)) {
		t.Fatalf("did not renew one period: %+v", renewed)
	}
	expireLease(t, m, job.ID)
	grace := awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Escalated })
	if remaining := time.Until(grace.ExpiresAt); remaining < 115*time.Second || remaining > 120*time.Second {
		t.Fatalf("wrong grace: %v", remaining)
	}
	if got := m.Expiring("owner"); len(got) != 1 || got[0].JobID != job.ID || got[0].Interactive || got[0].RecentBytes == 0 || got[0].StderrTail != "" || got[0].StdoutTail != "" || len(m.Expiring("stranger")) != 0 || len(m.Expiring("")) != 0 {
		t.Fatalf("reminders not isolated or not metadata-only: %+v", got)
	}
	expireLease(t, m, job.ID)
	awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool {
		return probes.Load() == 1 && s.Escalated && s.Alive && time.Until(s.ExpiresAt) > time.Minute
	})
	expireLease(t, m, job.ID)
	row := waitState(t, m, job.ID, session.JobCancelled, 5*time.Second)
	awaitFault(t, released)
	if row.Error != "lease_expired" || judgments.Load() != 1 || probes.Load() != 2 || !groupGone(row.PID) {
		t.Fatalf("lease expiry: %+v judgments=%d probes=%d", row, judgments.Load(), probes.Load())
	}
	if _, ok := m.Lease(job.ID); ok || len(m.Expiring("owner")) != 0 {
		t.Fatal("terminal job still leased")
	}
}

func TestLeasePromotionIncludesElapsedTimeAndReapsGroup(t *testing.T) {
	seen := make(chan LeaseSnapshot, 1)
	m := leaseManager(t, 1, config.Watchdog{}, func(_ context.Context, s LeaseSnapshot) string {
		seen <- s
		return "terminate"
	}, func(context.Context, string) func() { return func() {} })
	ws := t.TempDir()
	r := shell.New(ws)
	r.Interpreter = shell.System()
	r.Interpreter.Args = []string{"-c"}
	const command = `printf 'continue? [y/N] '; sleep 30 & wait`
	var start time.Time
	_, id, err := r.RunForeground(t.Context(), command, 10*time.Second, 1100*time.Millisecond, 65536, nil, func(ctx context.Context, p *shell.Foreground) (string, error) {
		start = p.StartedAt
		job, err := m.Promote(ctx, Spec{Command: command, Workspace: ws, SessionID: "owner", Source: session.JobSourceAgent}, p)
		return job.ID, err
	})
	if err != nil {
		t.Fatal(err)
	}
	s := awaitFault(t, seen)
	if !s.ExpiresAt.Equal(start.Add(time.Second)) || !s.Interactive || !s.Alive || s.WatchdogAllowed || s.RecentBytes != int64(len("continue? [y/N] ")) {
		t.Fatalf("promotion reset the lease, authority or activity: %+v", s)
	}
	awaitLease(t, m, id, func(s LeaseSnapshot) bool { return s.Escalated && s.Alive && s.Interactive })
	expireLease(t, m, id)
	row := waitState(t, m, id, session.JobCancelled, 5*time.Second)
	if row.Error != "lease_expired" || row.PID <= 0 || processAlive(row.PID) || waitStoppedGroup(row.PID) != nil {
		t.Fatalf("idle owner did not reclaim the group after grace: %+v", row)
	}
}

func TestLeaseWatchdogDiscardsTerminateAfterProgress(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	m := leaseManager(t, 60, config.Watchdog{}, func(ctx context.Context, s LeaseSnapshot) string {
		if !s.Interactive || s.RecentBytes != 0 {
			t.Errorf("expected a stalled prompt at judgment: %+v", s)
		}
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "terminate"
	}, nil)
	ws := t.TempDir()
	job, err := m.Submit(t.Context(), Spec{
		Command:   `printf 'Password: ' >&2; while [ ! -f resume ]; do sleep 0.02; done; printf 'resumed'; exec sleep 30`,
		Workspace: ws, RunID: "lease-run", SessionID: "owner", Source: session.JobSourceAgent, WatchdogAllowed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Interactive })
	// Age the prompt out of the rolling minute without losing its retained tail.
	m.mu.Lock()
	stderr := m.active[job.ID].output.stderr
	m.mu.Unlock()
	stderr.mu.Lock()
	stderr.recent = &shell.OutputActivity{}
	stderr.mu.Unlock()
	expireLease(t, m, job.ID)
	awaitFault(t, entered)
	if err := os.WriteFile(filepath.Join(ws, "resume"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Interactive && s.StdoutTail == "resumed" })
	unblock()
	awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Alive && s.Escalated })
	if row, err := m.Get(t.Context(), job.ID); err != nil || row.State != session.JobRunning || row.CancelRequested {
		t.Fatalf("stale verdict cancelled a progressing process: %+v err=%v", row, err)
	}
}

func TestLeaseHonorsEarlierDurableCancellation(t *testing.T) {
	for _, reason := range []string{"cancelled", "session revoked"} {
		t.Run(reason, func(t *testing.T) {
			released := make(chan struct{})
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			pause := func(ctx context.Context) {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			m := leaseManager(t, 60, config.Watchdog{}, func(ctx context.Context, _ LeaseSnapshot) string {
				if reason == "session revoked" {
					return "escalate"
				}
				pause(ctx)
				return "terminate"
			}, func(ctx context.Context, _ string) func() {
				pause(ctx)
				return func() { close(released) }
			})
			job := submitLease(t, m, "owner")
			expireLease(t, m, job.ID)
			if reason == "session revoked" {
				awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Escalated })
				expireLease(t, m, job.ID)
			}
			awaitFault(t, entered)
			if ok, err := m.store.RequestJobCancel(t.Context(), job.ID, reason); err != nil || !ok {
				t.Fatalf("record cancellation: ok=%v err=%v", ok, err)
			}
			unblock()
			if reason == "session revoked" {
				awaitFault(t, released)
			}
			row := waitState(t, m, job.ID, session.JobCancelled, 5*time.Second)
			if row.Error != reason || !row.CancelRequested || !groupGone(row.PID) {
				t.Fatalf("lease replaced an earlier cancellation: %+v", row)
			}
		})
	}
}

func TestLeaseExtendSupersedesWatchdogAndEnforcesOwnership(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	m := leaseManager(t, 60, config.Watchdog{}, func(ctx context.Context, _ LeaseSnapshot) string {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "terminate"
	}, nil)
	defer unblock()
	job := submitLease(t, m, "owner")
	for _, sid := range []string{"", "stranger"} {
		if _, err := m.Extend(t.Context(), sid, job.ID, 0); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("extension leaked to %q: %v", sid, err)
		}
	}
	if _, err := m.Extend(t.Context(), "owner", job.ID, -1); err == nil {
		t.Fatal("accepted negative extension")
	}
	before, _ := m.Lease(job.ID)
	added, err := m.Extend(t.Context(), "owner", job.ID, 3*time.Second)
	if err != nil || !added.ExpiresAt.Equal(before.ExpiresAt.Add(3*time.Second)) {
		t.Fatalf("manual extension: %+v err=%v", added, err)
	}
	expireLease(t, m, job.ID)
	awaitFault(t, entered)
	extended, err := m.Extend(t.Context(), "owner", job.ID, 0)
	unblock()
	if err != nil || time.Until(extended.ExpiresAt) < 55*time.Second || extended.Escalated || extended.Renewals != 0 {
		t.Fatalf("extension during judgment: %+v err=%v", extended, err)
	}
	awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return s.Alive && s.ExpiresAt.Equal(extended.ExpiresAt) && m.leasedLocked(m.active[job.ID]) && !m.active[job.ID].lease.busy
	})
	row, err := m.Cancel(t.Context(), job.ID)
	if err != nil || row.State != session.JobCancelled || row.Error != "cancelled" {
		t.Fatalf("cancel lost to stale verdict: %+v err=%v", row, err)
	}
	if _, err := m.Extend(t.Context(), "owner", job.ID, 0); err == nil {
		t.Fatal("extended a terminal job")
	}
}

func TestLeaseEscalationAndShutdown(t *testing.T) {
	no := false
	for _, tc := range []struct {
		name string
		cfg  config.Watchdog
	}{
		{"disabled", config.Watchdog{Enabled: &no}},
		{"uncertain", config.Watchdog{}},
		{"timeout", config.Watchdog{TimeoutSeconds: 1}},
		{"close", config.Watchdog{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called, returned := make(chan struct{}), make(chan struct{})
			m := leaseManager(t, 60, tc.cfg, func(ctx context.Context, _ LeaseSnapshot) string {
				close(called)
				defer close(returned)
				if tc.name == "uncertain" {
					return "terminate or renew"
				}
				<-ctx.Done()
				return "terminate"
			}, nil)
			job := submitLease(t, m, "owner")
			expireLease(t, m, job.ID)
			if tc.name != "disabled" {
				awaitFault(t, called)
			}
			if tc.name != "close" {
				awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Escalated && s.Alive })
				if tc.name == "disabled" {
					select {
					case <-called:
						t.Fatal("disabled watchdog called")
					default:
					}
				}
				s, err := m.Extend(t.Context(), "owner", job.ID, 5*time.Second)
				if err != nil || s.Escalated || time.Until(s.ExpiresAt) > 5*time.Second || len(m.Expiring("owner")) != 0 {
					t.Fatalf("manual renewal after escalation: %+v err=%v", s, err)
				}
			}
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
			if tc.name != "disabled" {
				awaitFault(t, returned)
			}
			row, err := m.Get(t.Context(), job.ID)
			if err != nil || row.State != session.JobCancelled || row.Error != "engine closed" || !groupGone(row.PID) {
				t.Fatalf("shutdown: %+v err=%v", row, err)
			}
		})
	}
}

func TestLeaseLateIdleProofCannotReclaimNewGeneration(t *testing.T) {
	entered, resume, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	m := leaseManager(t, 60, config.Watchdog{}, nil, func(context.Context, string) func() {
		close(entered)
		<-resume // the owner lock was acquired just as the agent extended
		return func() { close(released) }
	})
	job := submitLease(t, m, "owner")
	expireLease(t, m, job.ID)
	awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Escalated })
	expireLease(t, m, job.ID)
	awaitFault(t, entered)
	extended, err := m.Extend(t.Context(), "owner", job.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	unblock()
	awaitFault(t, released)
	s, ok := m.Lease(job.ID)
	if !ok || !s.Alive || s.Escalated || !s.ExpiresAt.Equal(extended.ExpiresAt) {
		t.Fatalf("stale owner probe changed a newer lease: %+v", s)
	}
	if row, err := m.Get(t.Context(), job.ID); err != nil || row.State != session.JobRunning || row.CancelRequested {
		t.Fatalf("stale owner probe requested cancellation: %+v %v", row, err)
	}
}

func TestLeaseCannotReuseProgressOrOverrideNewerDecision(t *testing.T) {
	for _, manual := range []bool{false, true} {
		name := "automatic"
		if manual {
			name = "manual"
		}
		t.Run(name, func(t *testing.T) {
			entered, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			var calls atomic.Int32
			m := leaseManager(t, 60, config.Watchdog{}, func(context.Context, LeaseSnapshot) string {
				if calls.Add(1) == 1 && manual {
					close(entered)
					<-resume // deliberately return a late renewal despite cancellation
				}
				return "renew"
			}, nil)
			job, err := m.Submit(t.Context(), Spec{Command: "printf ready; exec sleep 30", Workspace: t.TempDir(),
				RunID: "run", SessionID: "owner", Source: session.JobSourceAgent, WatchdogAllowed: true})
			if err != nil {
				t.Fatal(err)
			}
			awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Alive && s.RecentBytes == 5 })
			expireLease(t, m, job.ID)
			want := 1
			if manual {
				awaitFault(t, entered)
				extended, err := m.Extend(t.Context(), "owner", job.ID, 0)
				if err != nil {
					t.Fatal(err)
				}
				release()
				want = 0
				awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool {
					m.mu.Lock()
					defer m.mu.Unlock()
					return s.ExpiresAt.Equal(extended.ExpiresAt) && !m.active[job.ID].lease.busy
				})
			} else {
				awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Renewals == 1 })
			}
			expireLease(t, m, job.ID)
			grace := awaitLease(t, m, job.ID, func(s LeaseSnapshot) bool { return s.Escalated })
			if grace.Renewals != want || !grace.Alive || grace.RecentBytes != 5 {
				t.Fatalf("spent the same progress twice: %+v", grace)
			}
			if row, ended, err := m.WaitForDecision(t.Context(), []string{job.ID}, time.Second); err != nil || ended || row.ID != job.ID || row.State != session.JobRunning {
				t.Fatalf("missed pre-existing escalation: %+v %t %v", row, ended, err)
			}
			if row, ended, err := m.Wait(t.Context(), []string{job.ID}, time.Millisecond); err != nil || ended || row.ID != "" {
				t.Fatalf("ordinary terminal wait consumed escalation: %+v %t %v", row, ended, err)
			}
		})
	}
}

func TestLeaseHardLimitsAndQueuedDeadline(t *testing.T) {
	m, store, _ := newManager(t, defaultLimits())
	if err := store.Create(t.Context(), session.Session{ID: "owner", Goal: "lease owner"}); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	for _, spec := range []Spec{
		{Source: session.JobSourceHost},
		{Source: session.JobSourceAgent, Timeout: 10 * time.Second},
	} {
		spec.Command, spec.Workspace, spec.SessionID = "exec sleep 30", ws, "owner"
		job, err := m.Submit(t.Context(), spec)
		if err != nil {
			t.Fatal(err)
		}
		waitState(t, m, job.ID, session.JobRunning, 3*time.Second)
		if _, ok := m.Lease(job.ID); ok {
			t.Fatal("non-agent or hard-bound job got an automatic lease")
		}
		if _, err := m.Extend(t.Context(), "owner", job.ID, time.Hour); err == nil {
			t.Fatal("extended non-agent or hard-bound job")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	job, err := m.Submit(protocol.WithToolDeadline(ctx, time.Now().Add(400*time.Millisecond)), Spec{
		Command: "touch should-not-run", Workspace: ws, SessionID: "owner", Source: session.JobSourceAgent,
	})
	if err != nil {
		t.Fatal(err)
	}
	row := waitState(t, m, job.ID, session.JobTimedOut, 3*time.Second)
	if !row.StartedAt.IsZero() || row.PID != 0 || !strings.Contains(row.Error, "before") || row.Timeout == 0 || row.Timeout > 400*time.Millisecond {
		t.Fatalf("queued job outlived hard deadline: %+v", row)
	}
	if _, err := os.Stat(filepath.Join(ws, "should-not-run")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired command ran: %v", err)
	}
}

func TestLeaseOutputTailAndPrompts(t *testing.T) {
	for _, prompt := range []string{"Password: ", "Continue [y/N]", "Proceed? (yes/no) ", "Username:", "确认："} {
		if !looksInteractive(prompt) {
			t.Errorf("missed prompt %q", prompt)
		}
	}
	if looksInteractive("Password: \ncompleted\n") || looksInteractive("job: executing") {
		t.Fatal("historical prompt or ordinary log classified as blocked")
	}
	s := &outStream{tail: streambuf.NewTail(2000, []byte(strings.Repeat("x", 2000))), recent: &shell.OutputActivity{}}
	s.tail.Append([]byte("end"))
	now := time.Now()
	s.recent.Add(now.Add(-2*time.Minute), 9000)
	s.recent.Add(now, 3)
	tail, recent, _ := s.activity(now)
	if len(tail) != leaseTailBytes || !strings.HasSuffix(tail, "end") || recent != 3 {
		t.Fatalf("unbounded output or stale activity: %d/%d", len(tail), recent)
	}
}
