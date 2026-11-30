//go:build !windows

package jobs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// Hold the worker's return from the PID update (after the command was launched,
// before waitCommand). Observe the kernel reporting a zombie before requesting
// cancellation, without reaping the process on the worker's behalf.
func TestObservedJobExitPrecedesLateCancellation(t *testing.T) {
	for _, test := range []struct {
		name, command, state string
		code                 int
	}{
		{"exit_zero", `echo $$ > ready; exit 0`, session.JobCompleted, 0},
		{"exit_nonzero", `echo $$ > ready; exit 7`, session.JobFailed, 7},
		{"cancel_first", `echo $$ > ready; exec sleep 15`, session.JobCancelled, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			published, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			m, store := faultOwner(t, func(s *faultJobStore) {
				s.onUpdate = func(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
					ok, err := s.Store.UpdateJob(ctx, id, from, c)
					if c.PID != nil {
						close(published)
						<-resume
					}
					return ok, err
				}
			})
			j, err := m.Submit(ctx, Spec{Command: test.command, Workspace: dir})
			if err != nil {
				t.Fatal(err)
			}
			awaitFault(t, published)
			m.mu.Lock()
			cmd := m.active[j.ID].cmd
			m.mu.Unlock()
			// ps distinguishes the kernel's zombie from a runnable process even
			// before the job worker has begun Wait. Do not reap on its behalf.
			deadline := time.Now().Add(5 * time.Second)
			for {
				data, err := os.ReadFile(filepath.Join(dir, "ready"))
				if err == nil && strings.TrimSpace(string(data)) == strconv.Itoa(cmd.cmd.Process.Pid) {
					if test.name == "cancel_first" {
						break
					}
					state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(cmd.cmd.Process.Pid)).Output()
					if err == nil && strings.HasPrefix(strings.TrimSpace(string(state)), "Z") {
						break
					}
				}
				if time.Now().After(deadline) {
					t.Fatal("real process did not reach ordered barrier")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if ok, err := m.cancelRunning(ctx, j, stopReason{kind: stopCancel, message: "ordered stop"}); !ok || err != nil {
				t.Fatalf("cancel request: %v %v", ok, err)
			}
			release()
			row := waitTerminal(t, store, j.ID, 5*time.Second)
			if row.State != test.state || row.ExitCode == nil || *row.ExitCode != test.code {
				t.Fatalf("got %s exit %v (%s), want %s/%d", row.State, row.ExitCode, row.Error, test.state, test.code)
			}
			if err := syscall.Kill(cmd.cmd.Process.Pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("owned shell was not reaped: %v", err)
			}
		})
	}
}

// The active snapshot precedes a real, joined owner exit. Its ordinary nonzero
// exit or timeout does not turn a deletion into a failed cleanup. An ambiguous
// legacy failure is still not enough to certify deletion.
func TestCleanupAfterSnapshotClassifiesTerminalEvidence(t *testing.T) {
	ctx := context.Background()
	m, s, _ := newManager(t, defaultLimits())
	for _, test := range []struct {
		name, command string
		timeout       time.Duration
		state         string
	}{
		{"nonzero", "exit 12", 0, session.JobFailed}, {"timeout", "exec sleep 15", 200 * time.Millisecond, session.JobTimedOut},
		{"unconfirmed", "exit 12", 0, session.JobFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			j, err := m.Submit(ctx, Spec{Workspace: t.TempDir(), Command: test.command, Timeout: test.timeout})
			if err != nil {
				t.Fatal(err)
			}
			snapshot := j
			snapshot.State = session.JobRunning
			final := waitTerminal(t, s, j.ID, 6*time.Second)
			if final.State != test.state {
				t.Fatalf("state %s want %s", final.State, test.state)
			}
			if test.name == "unconfirmed" {
				setFixtureRow(t, s, `UPDATE jobs SET exit_code=-1, error='failed to confirm process teardown' WHERE job_id=?`, j.ID)
			}
			n, err := m.cancelJobs(ctx, []Job{snapshot}, "session deleted")
			if n != 0 || (err != nil) != (test.name == "unconfirmed") {
				t.Errorf("cleanup count %d err=%v", n, err)
			}
			if err = m.WaitRevoked(ctx, []string{j.ID}); (err != nil) != (test.name == "unconfirmed") {
				t.Errorf("WaitRevoked: %v", err)
			}
		})
	}
}
