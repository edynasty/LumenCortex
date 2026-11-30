package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

const (
	waitRevokedDecoyEnv = "LCX_TEST_WAIT_REVOKED_DECOY"
	// waitRevokedDecoyExit bounds how long a released decoy may take to exit by itself.
	waitRevokedDecoyExit = 10 * time.Second
)

// TestWaitRevokedDecoyHelper is a cross-platform live OS process used to verify
// WaitRevoked treats unresponsive foreign owners as live and never signals stored PIDs.
func TestWaitRevokedDecoyHelper(t *testing.T) {
	if os.Getenv(waitRevokedDecoyEnv) != "1" {
		return
	}
	_, _ = io.ReadAll(os.Stdin)
}

// waitRevokedDecoy stands in for a live foreign owner whose PID is stored in a job row.
// Its single cmd.Wait runs from Start, so the test learns how the process actually ended
// without reaping it twice.
type waitRevokedDecoy struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  chan struct{} // closed once cmd.Wait has returned
	check sync.Once
}

func startWaitRevokedLiveDecoy(t *testing.T) *waitRevokedDecoy {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestWaitRevokedDecoyHelper$")
	cmd.Env = append(os.Environ(), waitRevokedDecoyEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		t.Fatal(err)
	}
	d := &waitRevokedDecoy{cmd: cmd, stdin: stdin, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(d.done)
	}()
	t.Cleanup(func() { d.requireUnsignalled(t) })
	return d
}

func (d *waitRevokedDecoy) pid() int { return d.cmd.Process.Pid }

// requireUnsignalled releases the decoy and requires that it then exits by itself with
// status 0. A decoy that was signalled or killed while the test ran ends with a signal or a
// non-zero status instead; unlike kill(pid, 0), an unreaped zombie cannot pass. A decoy that
// ignores its release is killed through its own os.Process, which never signals once Wait
// has reaped the PID, so a reused PID is never hit. The first call decides; the cleanup
// call after an explicit check does nothing.
func (d *waitRevokedDecoy) requireUnsignalled(t *testing.T) {
	t.Helper()
	d.check.Do(func() {
		_ = d.stdin.Close()
		select {
		case <-d.done:
		case <-time.After(waitRevokedDecoyExit):
			_ = d.cmd.Process.Kill()
			<-d.done
			t.Errorf("decoy pid %d did not exit within %v of its release", d.pid(), waitRevokedDecoyExit)
			return
		}
		if state := d.cmd.ProcessState; !state.Success() {
			t.Errorf("foreign owner decoy pid %d was terminated during the test: %v", d.pid(), state)
		}
	})
}

func setWaitRevokedTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	prev := waitRevokedTimeout
	waitRevokedTimeout = d
	t.Cleanup(func() { waitRevokedTimeout = prev })
}

func insertTerminalJob(t *testing.T, store *session.Store, workspace, id, state string, runnerPID int) {
	t.Helper()
	now := time.Now().UTC()
	exitCode := 0
	row := session.Job{
		ID: id, Kind: "shell", Source: session.JobSourceHost, Workspace: workspace, Command: "true",
		State: state, RunnerID: "runner_other", RunnerPID: runnerPID, ExitCode: &exitCode,
		CreatedAt: now, StartedAt: now, FinishedAt: now,
	}
	if state == session.JobCancelled {
		row.ExitCode = nil
	}
	if err := store.InsertJob(context.Background(), row, 0, 0); err != nil {
		t.Fatal(err)
	}
}

// WaitRevoked reconciles a running job whose owner is confirmed dead: the job is outcome_unknown, and the
// revocation reports it as unconfirmed rather than as a stopped job.
func TestWaitRevokedReportsDeadOwnerAsUnknown(t *testing.T) {
	manager, store, _ := newManager(t, defaultLimits())
	workspace := t.TempDir()
	e1InsertForeignRunning(t, store, workspace, "job_wr_dead", "runner_wr_dead", e1DeadRunnerPID(t))
	err := manager.WaitRevoked(context.Background(), []string{"job_wr_dead"})
	if err == nil || !strings.Contains(err.Error(), session.JobOutcomeUnknown) {
		t.Fatalf("WaitRevoked on a dead owner: %v, want an outcome_unknown report", err)
	}
	if row, rowErr := store.GetJob(context.Background(), "job_wr_dead"); rowErr != nil || row.State != session.JobOutcomeUnknown {
		t.Fatalf("row after WaitRevoked: %+v %v", row, rowErr)
	}
}

// CARBON-FINAL-001: WaitRevoked waits on all revoked jobs concurrently under one shared
// deadline regardless of order. An unresponsive live owner in first position cannot skip
// settling dead-owner siblings or cause already-stopped siblings to misreport timeout.
func TestWaitRevokedConcurrentSharedDeadlineAndOrders(t *testing.T) {
	cases := []struct {
		name  string
		order []string
	}{
		{"hung_first_dead_second_stopped_third", []string{"job_hung_1", "job_dead", "job_stopped"}},
		{"dead_first_hung_second_stopped_third", []string{"job_dead", "job_hung_1", "job_stopped"}},
		{"stopped_first_dead_second_hung_third", []string{"job_stopped", "job_dead", "job_hung_1"}},
		{"two_hung_dead_and_stopped_shared_bound", []string{"job_hung_1", "job_hung_2", "job_dead", "job_stopped"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setWaitRevokedTimeout(t, 200*time.Millisecond)
			manager, store, _ := newManager(t, defaultLimits())
			workspace := t.TempDir()

			decoy1 := startWaitRevokedLiveDecoy(t)
			decoy2 := startWaitRevokedLiveDecoy(t)

			e1InsertForeignRunning(t, store, workspace, "job_hung_1", "runner_hung_1", decoy1.pid())
			e1InsertForeignRunning(t, store, workspace, "job_hung_2", "runner_hung_2", decoy2.pid())
			e1InsertForeignRunning(t, store, workspace, "job_dead", "runner_dead", e1DeadRunnerPID(t))
			insertTerminalJob(t, store, workspace, "job_stopped", session.JobCancelled, decoy1.pid())

			started := time.Now()
			err := manager.WaitRevoked(context.Background(), tc.order)
			elapsed := time.Since(started)

			// Shared deadline: even with two unresponsive jobs, total wait stays near one bound.
			if elapsed > 1500*time.Millisecond {
				t.Fatalf("WaitRevoked exceeded single shared bound: elapsed=%v", elapsed)
			}
			if err == nil {
				t.Fatalf("expected aggregated errors, got nil")
			}
			msg := err.Error()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected DeadlineExceeded in aggregated error: %v", err)
			}
			if !strings.Contains(msg, "job_hung_1") || !strings.Contains(msg, "has not stopped") {
				t.Fatalf("missing hung job timeout error: %v", err)
			}
			if !strings.Contains(msg, "job_dead") || !strings.Contains(msg, session.JobOutcomeUnknown) {
				t.Fatalf("missing dead owner outcome_unknown error: %v", err)
			}
			if strings.Contains(msg, "job_stopped") {
				t.Fatalf("already-stopped sibling misreported in error: %v", err)
			}
			rowDead, getErr := store.GetJob(context.Background(), "job_dead")
			if getErr != nil || rowDead.State != session.JobOutcomeUnknown {
				t.Fatalf("dead owner not settled to outcome_unknown: %+v %v", rowDead, getErr)
			}
			// WaitRevoked must never signal stored historical PIDs.
			decoy1.requireUnsignalled(t)
			decoy2.requireUnsignalled(t)
		})
	}
}

// CARBON-FINAL-001: when the shared deadline has already elapsed on a valid context,
// waitStopped performs one bounded non-blocking durable check (never passing timeout <= 0
// into wait) and still enforces local worker cleanup completion.
func TestWaitRevokedExpiredDeadlineBoundedCheckAndLocalCleanup(t *testing.T) {
	ctx := context.Background()
	manager, store, _ := newManager(t, defaultLimits())
	workspace := t.TempDir()
	decoy := startWaitRevokedLiveDecoy(t)

	e1InsertForeignRunning(t, store, workspace, "job_exp_dead", "runner_exp_dead", e1DeadRunnerPID(t))
	e1InsertForeignRunning(t, store, workspace, "job_exp_live", "runner_exp_live", decoy.pid())
	insertTerminalJob(t, store, workspace, "job_exp_done", session.JobCompleted, decoy.pid())
	insertTerminalJob(t, store, workspace, "job_local_pending", session.JobCancelled, os.Getpid())
	insertTerminalJob(t, store, workspace, "job_local_settled", session.JobCancelled, os.Getpid())

	pendingSettled := make(chan struct{})
	closedSettled := make(chan struct{})
	close(closedSettled)
	manager.mu.Lock()
	manager.active["job_local_pending"] = &runningJob{jobID: "job_local_pending", settled: pendingSettled}
	manager.active["job_local_settled"] = &runningJob{jobID: "job_local_settled", settled: closedSettled}
	manager.mu.Unlock()
	t.Cleanup(func() {
		manager.mu.Lock()
		delete(manager.active, "job_local_pending")
		delete(manager.active, "job_local_settled")
		manager.mu.Unlock()
		close(pendingSettled)
	})

	past := time.Now().Add(-time.Second)

	// 1. Dead owner at expired deadline still settles to outcome_unknown without hanging.
	row, err := manager.waitStopped(ctx, "job_exp_dead", past)
	if err != nil || row.State != session.JobOutcomeUnknown {
		t.Fatalf("expired waitStopped on dead owner: row=%+v err=%v", row, err)
	}

	// 2. Already-completed job at expired deadline returns terminal row with nil error.
	row, err = manager.waitStopped(ctx, "job_exp_done", past)
	if err != nil || row.State != session.JobCompleted {
		t.Fatalf("expired waitStopped on completed job: row=%+v err=%v", row, err)
	}

	// 3. Live running job at expired deadline immediately reports DeadlineExceeded (no infinite wait).
	startLive := time.Now()
	_, err = manager.waitStopped(ctx, "job_exp_live", past)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(startLive) > time.Second {
		t.Fatalf("expired waitStopped on live owner: err=%v elapsed=%v", err, time.Since(startLive))
	}

	// 4. Local worker with unfinished cleanup still reports unconfirmed cleanup.
	_, err = manager.waitStopped(ctx, "job_local_pending", past)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "still cleaning up") {
		t.Fatalf("unfinished local cleanup not reported: %v", err)
	}

	// 5. Local worker whose cleanup already settled succeeds cleanly even at expired deadline.
	row, err = manager.waitStopped(ctx, "job_local_settled", past)
	if err != nil || row.State != session.JobCancelled {
		t.Fatalf("settled local worker misreported: row=%+v err=%v", row, err)
	}

	// 6. WaitRevoked aggregates local unfinished cleanup + hung job + dead owner and ignores settled/completed jobs.
	setWaitRevokedTimeout(t, 150*time.Millisecond)
	e1InsertForeignRunning(t, store, workspace, "job_wr_dead_2", "runner_wr_dead_2", e1DeadRunnerPID(t))
	err = manager.WaitRevoked(ctx, []string{"job_exp_live", "job_local_pending", "job_wr_dead_2", "job_exp_done", "job_local_settled"})
	if err == nil {
		t.Fatal("expected aggregated WaitRevoked errors")
	}
	msg := err.Error()
	for _, want := range []string{"job_exp_live", "has not stopped", "job_local_pending", "still cleaning up", "job_wr_dead_2", session.JobOutcomeUnknown} {
		if !strings.Contains(msg, want) {
			t.Fatalf("missing %q in aggregated error: %v", want, err)
		}
	}
	for _, unwanted := range []string{"job_exp_done", "job_local_settled"} {
		if strings.Contains(msg, unwanted) {
			t.Fatalf("unexpected error for settled/completed %s: %v", unwanted, err)
		}
	}
	// Neither the expired check nor WaitRevoked may signal the live foreign owner.
	decoy.requireUnsignalled(t)
}

// CARBON-FINAL-001: SQLite write refusal during dead-owner reconciliation is propagated
// and aggregated alongside other sibling errors instead of being masked or dropped.
func TestWaitRevokedSQLiteWriteRefusalAggregatesErrors(t *testing.T) {
	setWaitRevokedTimeout(t, 150*time.Millisecond)
	manager, store, _ := newManager(t, defaultLimits())
	workspace := t.TempDir()
	decoy := startWaitRevokedLiveDecoy(t)

	e1InsertForeignRunning(t, store, workspace, "job_refuse_hung", "runner_refuse_hung", decoy.pid())
	e1InsertForeignRunning(t, store, workspace, "job_refuse_dead", "runner_refuse_dead", e1DeadRunnerPID(t))
	insertTerminalJob(t, store, workspace, "job_refuse_done", session.JobCompleted, decoy.pid())

	db, err := sql.Open("sqlite3", store.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER fi_refuse_dead_settle BEFORE UPDATE ON jobs WHEN NEW.job_id = 'job_refuse_dead' AND NEW.state = 'outcome_unknown' BEGIN SELECT RAISE(ABORT, 'sqlite-refuse-dead-settle'); END`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = db.Exec(`DROP TRIGGER IF EXISTS fi_refuse_dead_settle`) }()

	err = manager.WaitRevoked(context.Background(), []string{"job_refuse_hung", "job_refuse_dead", "job_refuse_done"})
	if err == nil {
		t.Fatal("expected aggregated errors on SQLite write refusal")
	}
	msg := err.Error()
	if !strings.Contains(msg, "sqlite-refuse-dead-settle") || !strings.Contains(msg, "job_refuse_dead") {
		t.Fatalf("missing SQLite write refusal error: %v", err)
	}
	if !strings.Contains(msg, "job_refuse_hung") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("missing sibling hung timeout error: %v", err)
	}
	if strings.Contains(msg, "job_refuse_done") {
		t.Fatalf("completed sibling misreported: %v", err)
	}
	row, getErr := store.GetJob(context.Background(), "job_refuse_dead")
	if getErr != nil || row.State != session.JobRunning {
		t.Fatalf("row should remain running after refused write: %+v %v", row, getErr)
	}
	decoy.requireUnsignalled(t)
	_ = fmt.Sprint(row.ID)
}
