//go:build !windows

package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
)

const restartHelperEnv = "LCX_JOBS_RESTART_HELPER"

// TestHelperRunsJobsAndWaits is the child of TestRestartAfterOwnerDeath: a real manager over a real
// database starts one job that blocks and queues a second, records both ids and waits to be killed.
func TestHelperRunsJobsAndWaits(t *testing.T) {
	dir := os.Getenv(restartHelperEnv)
	if dir == "" {
		t.Skip("helper process only")
	}
	store, err := session.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	manager, err := New(Options{
		Store:    store,
		StateDir: dir,
		Limits: func() config.Execution {
			// One worker: the second job stays queued behind the blocking first one.
			return config.Execution{MaxConcurrentJobs: 1, MaxQueuedJobs: 8, JobOutputBytes: 64 << 10, JobRetentionDays: 7}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "ran.txt")
	pidFile := filepath.Join(dir, "command.pid")
	// $$ is the command's own pid: exec makes the sleep that the job runs take that pid.
	first, err := manager.Submit(context.Background(), Spec{
		Command:   fmt.Sprintf("printf '%%s\\n' $$ > %s; echo ran >> %s; exec sleep 300", pidFile, marker),
		Workspace: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Submit(context.Background(), Spec{
		Command:   fmt.Sprintf("echo adopted >> %s", marker),
		Workspace: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Ready means the first command really started and recorded its pid, not only that its job row says
	// running: bash -lc reads the user's profile first, which takes long enough under load. Ready is
	// written only when that holds; a timeout fails the helper and the parent reports it.
	ready := false
	readyDeadline := time.Now().Add(60 * time.Second)
	for !ready && time.Now().Before(readyDeadline) {
		running, err := manager.Get(context.Background(), first.ID)
		if err != nil {
			t.Fatal(err)
		}
		queued, err := manager.Get(context.Background(), second.ID)
		if err != nil {
			t.Fatal(err)
		}
		ran, _ := os.ReadFile(marker)
		pid, _ := os.ReadFile(pidFile)
		ready = running.State == session.JobRunning && queued.State == session.JobQueued &&
			strings.Contains(string(ran), "ran") && strings.TrimSpace(string(pid)) != ""
		if !ready {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !ready {
		t.Fatal("the first command never recorded its pid while running, with the second queued")
	}
	if err := os.WriteFile(filepath.Join(dir, "ids.txt"), []byte(first.ID+"\n"+second.ID+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ready"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Wait to be killed: the owner of these jobs dies without recording how they ended.
	time.Sleep(5 * time.Minute)
}

// processGone reports whether pid names no process. A zombie still counts as present until it is reaped.
func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// groupGone reports whether no process is left in the process group pgid.
func groupGone(pgid int) bool {
	return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
}

// TestRestartAfterOwnerDeath kills a real process that owns a running and a queued job, then opens a
// manager on the same database: the running job's command dies with its owner and the job becomes
// outcome_unknown, never run again; the queued job never started and is cancelled under its original
// runner; neither job's command has an effect after the restart.
func TestRestartAfterOwnerDeath(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperRunsJobsAndWaits$", "-test.timeout=120s")
	cmd.Env = append(os.Environ(), restartHelperEnv+"="+dir)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(dir, "ready")
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the helper did not start its jobs")
		}
		time.Sleep(20 * time.Millisecond)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "ids.txt"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(raw))
	if len(lines) != 2 {
		t.Fatalf("ids=%q", raw)
	}
	firstID, secondID := lines[0], lines[1]
	pidRaw, err := os.ReadFile(filepath.Join(dir, "command.pid"))
	if err != nil {
		t.Fatal(err)
	}
	commandPID, err := strconv.Atoi(strings.TrimSpace(string(pidRaw)))
	if err != nil || commandPID <= 0 {
		t.Fatalf("command pid %q: %v", pidRaw, err)
	}

	// The owner dies the way a crashed process does: no cleanup, no terminal transition.
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	store, err := session.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	before, err := store.GetJob(context.Background(), firstID)
	if err != nil {
		t.Fatal(err)
	}
	queuedBefore, err := store.GetJob(context.Background(), secondID)
	if err != nil {
		t.Fatal(err)
	}
	if before.PID <= 0 {
		t.Fatalf("running job records no process group: %+v", before)
	}
	// Cleanup only: the fixture's own command, and only while it still belongs to the recorded group.
	defer func() {
		if pgid, err := syscall.Getpgid(commandPID); err == nil && pgid == before.PID {
			_ = syscall.Kill(-before.PID, syscall.SIGKILL)
		}
	}()
	// The owner's death must take the command's process group with it: nothing it started survives.
	settle := time.Now().Add(10 * time.Second)
	for !(processGone(commandPID) && groupGone(before.PID)) {
		if time.Now().After(settle) {
			t.Fatalf("the command of the dead owner survived its owner: pid %d alive=%t, group %d alive=%t",
				commandPID, !processGone(commandPID), before.PID, !groupGone(before.PID))
		}
		time.Sleep(20 * time.Millisecond)
	}

	manager, err := New(Options{Store: store, StateDir: dir, Limits: func() config.Execution {
		return config.Execution{MaxConcurrentJobs: 2, MaxQueuedJobs: 8, JobOutputBytes: 64 << 10, JobRetentionDays: 7}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := manager.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	unknown, err := manager.Get(context.Background(), firstID)
	if err != nil {
		t.Fatal(err)
	}
	if unknown.State != session.JobOutcomeUnknown {
		t.Fatalf("running job of the dead owner: state=%q error=%q", unknown.State, unknown.Error)
	}
	if unknown.FinishedAt.IsZero() || !unknown.StartedAt.Equal(before.StartedAt) {
		t.Fatalf("outcome_unknown job = %+v, want a finish time and its original start", unknown)
	}
	cancelled, err := manager.Get(context.Background(), secondID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.State != session.JobCancelled || cancelled.RunnerID != queuedBefore.RunnerID ||
		cancelled.FinishedAt.IsZero() || !cancelled.StartedAt.IsZero() {
		t.Fatalf("queued job of the dead owner = %+v, want cancelled under %q with a finish time and no start", cancelled, queuedBefore.RunnerID)
	}
	body, err := os.ReadFile(filepath.Join(dir, "ran.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(body)); len(got) != 1 || got[0] != "ran" {
		t.Fatalf("marker=%q: the dead owner's commands had effects other than their single first run", got)
	}
}
