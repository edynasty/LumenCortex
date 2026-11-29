package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// waitTerminal polls the shared row until the job is terminal, so a cancellation made by another
// manager is observable through the store alone.
func waitTerminal(t *testing.T, store *session.Store, id string, timeout time.Duration) session.Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		job, err := store.GetJob(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if session.JobTerminal(job.State) {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still %q after %s", id, job.State, timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// blockFirstClaim parks the first worker that claims a job between the claim and the start of its
// command, until the returned release runs. Later claims pass straight through. Callers defer release
// before any manager is created, so the parked worker is freed before the manager closes.
func blockFirstClaim(t *testing.T) (entered <-chan struct{}, release func()) {
	t.Helper()
	enteredCh, releaseCh := make(chan struct{}), make(chan struct{})
	var enter, free sync.Once
	prev := testHookAfterClaim
	testHookAfterClaim = func() {
		enter.Do(func() {
			close(enteredCh)
			<-releaseCh
		})
	}
	t.Cleanup(func() { testHookAfterClaim = prev })
	return enteredCh, func() { free.Do(func() { close(releaseCh) }) }
}

// assertNoLocalState fails if the manager still tracks a registration for the job.
func assertNoLocalState(t *testing.T, m *Manager, id string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[id] != nil {
		t.Fatalf("job %s left a registration behind", id)
	}
}

// A cancellation that lands between a worker's claim and its start must stop the job before its command
// starts, whichever manager asked for it: the owner's worker reads the request before it launches.
func TestClaimedCancellationWaitsForOwnerAndDoesNotStart(t *testing.T) {
	for _, peer := range []bool{false, true} {
		name := "local"
		if peer {
			name = "peer"
		}
		t.Run(name, func(t *testing.T) {
			entered, release := blockFirstClaim(t)
			defer release()
			owner, store, dir := newManager(t, defaultLimits())
			canceller := owner
			if peer {
				other, err := New(Options{Store: store, StateDir: dir})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = other.Close() })
				canceller = other
			}
			workspace := t.TempDir()
			job, err := owner.Submit(context.Background(), Spec{Command: "printf launched > launched.txt", Workspace: workspace})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatal("the worker never claimed the job")
			}
			claimed, err := owner.Get(context.Background(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			requested, err := canceller.cancelRunning(context.Background(), claimed, stopReason{kind: stopCancel, message: "test stop"})
			if err != nil || !requested {
				t.Fatalf("cancel request: requested=%t err=%v", requested, err)
			}
			before, err := store.GetJob(context.Background(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if before.State != session.JobRunning || before.PID != 0 || !before.CancelRequested {
				t.Errorf("before release: state=%q pid=%d cancel_requested=%t, want the claimed job running with no process and the request recorded",
					before.State, before.PID, before.CancelRequested)
			}
			release()
			done := waitTerminal(t, store, job.ID, 10*time.Second)
			if done.State != session.JobCancelled || done.Error != "test stop" || done.PID != 0 {
				t.Fatalf("terminal job: state=%q error=%q pid=%d, want cancelled with reason and no process", done.State, done.Error, done.PID)
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			assertNoLocalState(t, owner, job.ID)
			if _, err := os.Stat(filepath.Join(workspace, "launched.txt")); !os.IsNotExist(err) {
				t.Fatalf("the cancelled command ran: %v", err)
			}
		})
	}

	t.Run("control", func(t *testing.T) {
		manager, store, _ := newManager(t, defaultLimits())
		workspace := t.TempDir()
		job, err := manager.Submit(context.Background(), Spec{Command: "printf control > control.txt", Workspace: workspace})
		if err != nil {
			t.Fatal(err)
		}
		done := waitTerminal(t, store, job.ID, 10*time.Second)
		if done.State != session.JobCompleted || done.PID == 0 {
			t.Fatalf("control job: state=%q pid=%d, want completed with a recorded process", done.State, done.PID)
		}
		raw, err := os.ReadFile(filepath.Join(workspace, "control.txt"))
		if err != nil || string(raw) != "control" {
			t.Fatalf("control output=%q err=%v, want the command's own output", raw, err)
		}
	})
}

// A worker that claimed a job whose row has already reached a terminal state must not start its command,
// and must leave that row and its exit fields as they were.
func TestClaimedTerminalRowDoesNotStart(t *testing.T) {
	entered, release := blockFirstClaim(t)
	defer release()
	limits := defaultLimits()
	limits.MaxConcurrentJobs = 1
	manager, store, _ := newManager(t, limits)
	workspace := t.TempDir()
	job, err := manager.Submit(context.Background(), Spec{Command: "printf launched > launched.txt", Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker never claimed the job")
	}
	now := time.Now().UTC()
	reason := "ended elsewhere"
	moved, err := store.UpdateJob(context.Background(), job.ID, session.JobRunning, session.JobChange{
		State: session.JobCancelled, Error: &reason, FinishedAt: &now,
	})
	if err != nil || !moved {
		t.Fatalf("external terminal transition: moved=%t err=%v", moved, err)
	}
	release()
	// One worker: the second job is handled only after the claimed one, so its completion proves the first
	// was handled too.
	second, err := manager.Submit(context.Background(), Spec{Command: "true", Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, store, second.ID, 10*time.Second)
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	assertNoLocalState(t, manager, job.ID)
	row, err := store.GetJob(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.State != session.JobCancelled || row.Error != reason || row.ExitCode != nil || row.PID != 0 || !row.FinishedAt.Equal(now) {
		t.Fatalf("terminal row changed: %+v", row)
	}
	if _, err := os.Stat(filepath.Join(workspace, "launched.txt")); !os.IsNotExist(err) {
		t.Fatalf("a job already terminal ran: %v", err)
	}
}

// A job whose recorded owner has no worker to act on a request is not cancelled by a peer, which cannot
// prove the process is gone: each bounded cancel fails with the deadline and the row keeps its request.
func TestPeerCancelOfUnownedRunningJobIsBounded(t *testing.T) {
	for _, kind := range []string{"job", "run", "session"} {
		t.Run(kind, func(t *testing.T) {
			_, store, dir := newManager(t, defaultLimits())
			legacy, err := New(Options{Store: store, StateDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = legacy.Close() })
			ctx := context.Background()
			sid, runID := "session_unowned_"+kind, "run_unowned_"+kind
			if err := store.Create(ctx, session.Session{ID: sid, Goal: "unowned"}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			row := session.Job{
				ID: "job_unowned_" + kind, Kind: "shell", Source: session.JobSourceAgent, SessionID: sid, RunID: runID,
				Workspace: t.TempDir(), Command: "sleep 30", State: session.JobRunning, RunnerID: "runner_no_worker",
				RunnerPID: os.Getpid(), CreatedAt: now, StartedAt: now,
			}
			if err := store.InsertJob(ctx, row, 0, 0); err != nil {
				t.Fatal(err)
			}
			bounded, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			var cerr error
			switch kind {
			case "job":
				_, cerr = legacy.Cancel(bounded, row.ID)
			case "run":
				_, cerr = legacy.CancelRun(bounded, runID, "run ended")
			case "session":
				_, cerr = legacy.CancelSession(bounded, sid)
			}
			if !errors.Is(cerr, context.DeadlineExceeded) {
				t.Fatalf("%s cancel of an unowned running job: err=%v, want context.DeadlineExceeded", kind, cerr)
			}
			after, err := store.GetJob(ctx, row.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.State != session.JobRunning || !after.CancelRequested {
				t.Fatalf("%s: unowned job after a failed cancel: state=%q cancel_requested=%t, want running with the request kept", kind, after.State, after.CancelRequested)
			}
		})
	}
}

// A repeated request keeps the first reason; the later request still waits, and the owner's outcome is the
// reason that was recorded first.
func TestRepeatedCancelRequestKeepsTheFirstReason(t *testing.T) {
	_, store, dir := newManager(t, defaultLimits())
	legacy, err := New(Options{Store: store, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = legacy.Close() })
	ctx := context.Background()
	now := time.Now().UTC()
	row := session.Job{
		ID: "job_reasons", Kind: "shell", Source: session.JobSourceAgent, SessionID: "", RunID: "run_reasons",
		Workspace: t.TempDir(), Command: "sleep 30", State: session.JobRunning, RunnerID: "runner_no_worker",
		RunnerPID: os.Getpid(), CreatedAt: now, StartedAt: now,
	}
	if err := store.InsertJob(ctx, row, 0, 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.RequestJobCancel(ctx, row.ID, "first reason"); err != nil || !ok {
		t.Fatalf("first request: ok=%t err=%v", ok, err)
	}
	if ok, err := store.RequestJobCancel(ctx, row.ID, "second reason"); err != nil || !ok {
		t.Fatalf("second request: ok=%t err=%v", ok, err)
	}
	after, err := store.GetJob(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Error != "first reason" || !after.CancelRequested || after.State != session.JobRunning {
		t.Fatalf("after two requests: error=%q cancel_requested=%t state=%q, want the first reason kept", after.Error, after.CancelRequested, after.State)
	}
}

// A stale running copy of a job that already completed on its owner is not cancelled: the request finds no
// running row, reports false, and the final row is unchanged.
func TestStaleRunningCopyOfCompletedJobIsNotCancelled(t *testing.T) {
	manager, store, _ := newManager(t, defaultLimits())
	job, err := manager.Submit(context.Background(), Spec{Command: "true", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	final := waitTerminal(t, store, job.ID, 10*time.Second)
	if final.State != session.JobCompleted {
		t.Fatalf("setup: state=%q, want completed", final.State)
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	assertNoLocalState(t, manager, job.ID)
	stale := final
	stale.State = session.JobRunning
	requested, err := manager.cancelRunning(context.Background(), stale, stopReason{kind: stopCancel, message: "late stop"})
	if requested || err != nil {
		t.Fatalf("cancelRunning on a stale copy: requested=%t err=%v, want false and nil", requested, err)
	}
	after, err := store.GetJob(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != session.JobCompleted || after.CancelRequested || after.Error != final.Error || !after.FinishedAt.Equal(final.FinishedAt) {
		t.Fatalf("final row changed after a stale cancel: %+v, want %+v", after, final)
	}
}

// unknownBeforeCancel is a real store whose active-job snapshot still lists a job as running after its row
// has already been moved to outcome_unknown by another writer.
type unknownBeforeCancel struct {
	*session.Store
	snapshot session.Job
}

func (s unknownBeforeCancel) ListJobs(ctx context.Context, filter session.JobFilter) ([]session.Job, error) {
	return []session.Job{s.snapshot}, nil
}

// A session cancel whose snapshot raced an owner's transition to outcome_unknown fails: the unknown outcome
// is reported, and the session is not treated as cleaned up.
func TestSessionCancelFailsWhenSnapshotLosesToUnknownOutcome(t *testing.T) {
	_, store, dir := newManager(t, defaultLimits())
	ctx := context.Background()
	if err := store.Create(ctx, session.Session{ID: "session_race", Goal: "race"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	row := session.Job{
		ID: "job_race", Kind: "shell", Source: session.JobSourceAgent, SessionID: "session_race", RunID: "run_race",
		Workspace: t.TempDir(), Command: "sleep 30", State: session.JobRunning, RunnerID: "runner_no_worker",
		RunnerPID: os.Getpid(), CreatedAt: now, StartedAt: now,
	}
	if err := store.InsertJob(ctx, row, 0, 0); err != nil {
		t.Fatal(err)
	}
	reason := "owner could not confirm"
	moved, err := store.UpdateJob(ctx, row.ID, session.JobRunning, session.JobChange{
		State: session.JobOutcomeUnknown, Error: &reason, FinishedAt: &now,
	})
	if err != nil || !moved {
		t.Fatalf("setup transition: moved=%t err=%v", moved, err)
	}
	stale := row
	stale.State = session.JobRunning
	legacy, err := New(Options{Store: unknownBeforeCancel{Store: store, snapshot: stale}, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = legacy.Close() })
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := legacy.CancelSession(bounded, "session_race"); err == nil {
		t.Fatal("CancelSession reported success for a job whose owner outcome is unknown")
	}
}
