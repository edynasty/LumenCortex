package jobs

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// e1DeadRunnerPID is the pid of a test-owned child that has exited and been reaped, so no process holds it.
func e1DeadRunnerPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	return pid
}

// e1InsertForeignRunning commits a running job that a different runner owns.
func e1InsertForeignRunning(t *testing.T, store *session.Store, workspace, id, runner string, runnerPID int) {
	t.Helper()
	now := time.Now().UTC()
	row := session.Job{
		ID: id, Kind: "shell", Source: session.JobSourceHost, Workspace: workspace, Command: "sleep 30",
		State: session.JobRunning, RunnerID: runner, RunnerPID: runnerPID, CreatedAt: now, StartedAt: now,
	}
	if err := store.InsertJob(context.Background(), row, 0, 0); err != nil {
		t.Fatal(err)
	}
}

// TestE1DeadForeignOwnerCancelSettlesUnknown: a cancel of a job whose owner is confirmed dead settles it as
// outcome_unknown, which is not cleanup evidence, instead of waiting out the bound.
func TestE1DeadForeignOwnerCancelSettlesUnknown(t *testing.T) {
	manager, store, _ := newManager(t, defaultLimits())
	workspace := t.TempDir()
	e1InsertForeignRunning(t, store, workspace, "job_e1_dead_owner", "runner_e1_dead_owner", e1DeadRunnerPID(t))
	job, err := manager.Cancel(context.Background(), "job_e1_dead_owner")
	if err != nil || job.State != session.JobOutcomeUnknown {
		t.Fatalf("cancel of a dead owner's job: state=%q err=%v, want outcome_unknown", job.State, err)
	}
	row, err := store.GetJob(context.Background(), "job_e1_dead_owner")
	if err != nil || row.State != session.JobOutcomeUnknown || !row.CancelRequested {
		t.Fatalf("row after cancel of a dead owner's job: %+v %v", row, err)
	}
}

// TestE1RecoverSettlesEveryDeadRunningRow: recovery settles every running row of a dead owner, not only the
// first page of 500.
func TestE1RecoverSettlesEveryDeadRunningRow(t *testing.T) {
	manager, store, _ := newManager(t, defaultLimits())
	workspace := t.TempDir()
	dead := e1DeadRunnerPID(t)
	const rows = 501
	for i := range rows {
		e1InsertForeignRunning(t, store, workspace, fmt.Sprintf("job_e1_bulk_%03d", i), "runner_e1_bulk", dead)
	}
	if err := manager.recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	left, err := store.ListJobs(context.Background(), session.JobFilter{
		RunnerID: "runner_e1_bulk", States: []string{session.JobRunning}, AllActive: true,
	})
	if err != nil || len(left) != 0 {
		t.Fatalf("%d running rows of a dead owner survived recovery: %v", len(left), err)
	}
}
