//go:build !windows

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/schedule"
	"github.com/edynasty/LumenCortex/internal/session"
)

// waitFile polls until path exists or the owned deadline passes.
func waitFile(t *testing.T, path string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Legacy Engine.Close is synchronous teardown; a running job that handles TERM is given the chance to exit
// gracefully before the owner kills it. The fixture is a temporary workspace with its own ready and marker files.
func TestConfirmedShutdownUsesGracefulOwnerStop(t *testing.T) {
	workspace := t.TempDir()
	engine := openEngineAt(t, workspace)
	ready := filepath.Join(workspace, "ready")
	marker := filepath.Join(workspace, "term-observed")
	cmd := "trap 'echo observed > term-observed; exit 0' TERM; echo ready > ready; while true; do sleep 0.1; done"
	if _, err := engine.SubmitJob(context.Background(), JobRequest{Command: cmd}); err != nil {
		t.Fatal(err)
	}
	waitFile(t, ready, 20*time.Second)
	if err := engine.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the job did not observe TERM before its owner stopped it: %v", err)
	}
}

// A job that ignores TERM is still ended: the owner escalates after its grace period, and the reopened store records
// the job terminal. The fixture is a temporary workspace; the owner signals only its own managed group.
func TestConfirmedShutdownEscalatesUnresponsiveJob(t *testing.T) {
	workspace := t.TempDir()
	engine := openEngineAt(t, workspace)
	ready := filepath.Join(workspace, "ready")
	job, err := engine.SubmitJob(context.Background(), JobRequest{Command: "trap '' TERM; echo ready > ready; while true; do sleep 0.1; done"})
	if err != nil {
		t.Fatal(err)
	}
	waitFile(t, ready, 20*time.Second)
	if err := engine.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened := openEngineAt(t, workspace)
	defer reopened.Close()
	if row, err := reopened.Job(context.Background(), job.ID); err != nil || row.State != session.JobCancelled {
		t.Fatalf("job after escalated close: %+v %v, want cancelled", row, err)
	}
}

// Shutdown asks for confirmation when this Engine owns work, names only that owned work, changes nothing until it is
// confirmed, and a confirmed shutdown ends the owned job and leaves a peer's job running.
func TestShutdownRequestsConfirmationAndScopesToOwner(t *testing.T) {
	workspace := t.TempDir()
	owner := openEngineAt(t, workspace)
	peer := openEngineAt(t, workspace)
	ctx := context.Background()
	ownedSession := newTestSession(t, owner, "owned")
	peerSession, err := peer.NewSession(ctx, SessionOptions{Goal: "peer"})
	if err != nil {
		t.Fatal(err)
	}
	ownedJob, err := owner.SubmitJob(ctx, JobRequest{SessionID: ownedSession.ID, Command: "sleep 90"})
	if err != nil {
		t.Fatal(err)
	}
	peerJob, err := peer.SubmitJob(ctx, JobRequest{SessionID: peerSession.ID, Command: "sleep 90"})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.CancelJob(ctx, peerJob.ID)
	waitJobState(t, owner, ownedJob.ID, session.JobRunning, 20*time.Second)
	waitJobState(t, peer, peerJob.ID, session.JobRunning, 20*time.Second)
	runCtx, finishRun := owner.trackRun(ctx, ownedSession.ID)
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(finishRun) }
	defer finish()

	for i := 0; i < 2; i++ {
		result, err := owner.Shutdown(ctx, ShutdownOptions{})
		if err != nil || result.State != ShutdownConfirmationRequired {
			t.Fatalf("zero-option shutdown %d: %+v %v, want confirmation_required", i, result, err)
		}
		if len(result.Inventory.Jobs) != 1 || result.Inventory.Jobs[0].ID != ownedJob.ID {
			t.Fatalf("inventory jobs = %+v, want only the owned job", result.Inventory.Jobs)
		}
		if len(result.Inventory.SessionIDs) != 1 || result.Inventory.SessionIDs[0] != ownedSession.ID {
			t.Fatalf("inventory sessions = %v, want only the owned session", result.Inventory.SessionIDs)
		}
	}
	if row, err := peer.Job(ctx, ownedJob.ID); err != nil || row.State != session.JobRunning {
		t.Fatalf("owned job after unconfirmed shutdown: %+v %v", row, err)
	}

	// The tracked run ends when the teardown cancels it: release its registration from the run's own context.
	go func() {
		<-runCtx.Done()
		finish()
	}()
	result, err := owner.Shutdown(ctx, ShutdownOptions{Confirm: true})
	if err != nil || result.State != ShutdownClosed {
		t.Fatalf("confirmed shutdown: %+v %v, want closed", result, err)
	}
	if row, err := peer.Job(ctx, ownedJob.ID); err != nil || row.State != session.JobCancelled {
		t.Fatalf("owned job after confirmed shutdown: %+v %v, want cancelled", row, err)
	}
	if row, err := peer.Job(ctx, peerJob.ID); err != nil || row.State != session.JobRunning {
		t.Fatalf("peer job touched by the owner's shutdown: %+v %v", row, err)
	}
}

// A caller deadline during a live drain reports draining with the context error, never closed, and a submission
// after the drain started is refused. A later call joins the same teardown instead of starting another.
func TestShutdownDeadlineNeverCertifiesLiveDrain(t *testing.T) {
	engine := openEngineAt(t, t.TempDir())
	ctx := context.Background()
	handle := newTestSession(t, engine, "live drain")
	runCtx, finish := engine.trackRun(ctx, handle.ID)
	released := false
	defer func() {
		if !released {
			finish()
		}
	}()
	callCtx, cancelCall := context.WithCancel(ctx)
	type outcome struct {
		result ShutdownResult
		err    error
	}
	first := make(chan outcome, 1)
	go func() {
		result, err := engine.Shutdown(callCtx, ShutdownOptions{Confirm: true})
		first <- outcome{result, err}
	}()
	select {
	case <-runCtx.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the teardown never cancelled the tracked run")
	}
	cancelCall()
	got := <-first
	if got.result.State != ShutdownDraining || !errors.Is(got.err, context.Canceled) {
		t.Fatalf("shutdown during a live drain: %+v %v, want draining with context.Canceled", got.result, got.err)
	}
	if _, err := engine.SubmitJob(ctx, JobRequest{SessionID: handle.ID, Command: "true"}); err == nil {
		t.Fatal("a job was admitted after shutdown started")
	}
	released = true
	finish()
	second, err := engine.Shutdown(ctx, ShutdownOptions{Confirm: true})
	if err != nil || second.State != ShutdownClosed {
		t.Fatalf("joined shutdown: %+v %v, want closed", second, err)
	}
}

// An idle Engine shuts down without confirmation and with an empty inventory.
func TestIdleShutdownDoesNotNeedConfirmation(t *testing.T) {
	engine := openEngineAt(t, t.TempDir())
	result, err := engine.Shutdown(context.Background(), ShutdownOptions{})
	if err != nil || result.State != ShutdownClosed || result.Inventory.AdmittingJobs != 0 || len(result.Inventory.Jobs) != 0 || len(result.Inventory.SessionIDs) != 0 {
		t.Fatalf("idle shutdown: %+v %v, want closed with an empty inventory", result, err)
	}
}

// A finished teardown reports closed to every later caller, even one whose context is already cancelled, and the
// snapshot a caller received is its own copy: mutating it does not change what the next caller sees.
func TestShutdownCompletionSnapshotIsImmutable(t *testing.T) {
	engine := openEngineAt(t, t.TempDir())
	ctx := context.Background()
	handle := newTestSession(t, engine, "snapshot")
	runCtx, finishRun := engine.trackRun(ctx, handle.ID)
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(finishRun) }
	defer finish()
	callCtx, cancelCall := context.WithCancel(ctx)
	type outcome struct {
		result ShutdownResult
		err    error
	}
	first := make(chan outcome, 1)
	go func() {
		result, err := engine.Shutdown(callCtx, ShutdownOptions{Confirm: true})
		first <- outcome{result, err}
	}()
	select {
	case <-runCtx.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the teardown never cancelled the tracked run")
	}
	cancelCall()
	got := <-first
	if got.result.State != ShutdownDraining || !errors.Is(got.err, context.Canceled) || len(got.result.Inventory.SessionIDs) != 1 {
		t.Fatalf("draining receipt: %+v %v", got.result, got.err)
	}
	got.result.Inventory.SessionIDs[0] = "tampered"
	finish()
	joined, err := engine.Shutdown(ctx, ShutdownOptions{Confirm: true})
	if err != nil || joined.State != ShutdownClosed || len(joined.Inventory.SessionIDs) != 1 || joined.Inventory.SessionIDs[0] != handle.ID {
		t.Fatalf("completed shutdown after mutation: %+v %v, want closed with the original session", joined, err)
	}
	cancelled, cancelNow := context.WithCancel(ctx)
	cancelNow()
	for i := 0; i < 16; i++ {
		result, err := engine.Shutdown(cancelled, ShutdownOptions{})
		if err != nil || result.State != ShutdownClosed {
			t.Fatalf("repeated shutdown %d after completion: %+v %v, want closed and nil", i, result, err)
		}
	}
}

// A cleanup the store refuses is never reported as a confirmed shutdown: the owner keeps the job's row running, the
// peer reads that row unchanged, and both the shutdown and a later close report the failure.
func TestShutdownFailureNeverConfirmsCleanup(t *testing.T) {
	workspace := t.TempDir()
	owner := openEngineAt(t, workspace)
	peer := openEngineAt(t, workspace)
	ctx := context.Background()
	job, err := owner.SubmitJob(ctx, JobRequest{Command: "echo ready > ready; while true; do sleep 0.1; done"})
	if err != nil {
		t.Fatal(err)
	}
	waitFile(t, filepath.Join(workspace, "ready"), 20*time.Second)
	waitJobState(t, peer, job.ID, session.JobRunning, 20*time.Second)
	e1SQL(t, peer, `CREATE TRIGGER deny_finish BEFORE UPDATE ON jobs WHEN OLD.state='running' AND NEW.state!='running' BEGIN SELECT RAISE(FAIL,'fixture finish denied'); END`)
	result, err := owner.Shutdown(ctx, ShutdownOptions{Confirm: true})
	if result.State != ShutdownUnconfirmed || err == nil || !strings.Contains(err.Error(), "fixture finish denied") {
		t.Fatalf("shutdown with a refused finish: %+v %v, want unconfirmed with the injected error", result, err)
	}
	if row, err := peer.Job(ctx, job.ID); err != nil || row.State != session.JobRunning {
		t.Fatalf("job row after the refused finish: %+v %v, want still running", row, err)
	}
	if err := owner.Close(); err == nil || !strings.Contains(err.Error(), "fixture finish denied") {
		t.Fatalf("re-joined close: %v, want the injected error", err)
	}
}

// A context already cancelled before the call starts nothing: no teardown, no drain, no state.
func TestShutdownCancelledBeforeStartDoesNotDrain(t *testing.T) {
	e := &Engine{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := e.Shutdown(ctx, ShutdownOptions{Confirm: true})
	if !errors.Is(err, context.Canceled) || result.State != "" || e.shutdownDone != nil {
		t.Fatalf("shutdown with a cancelled context: %+v %v, want context.Canceled and no teardown", result, err)
	}
}

// A Run that registers while the owned jobs are read is part of the inventory, and it is not stopped by a shutdown
// that has not been confirmed. The seam reads the jobs, then the test registers the Run, so the Run arrives mid-read.
func TestShutdownSeesRunArrivingDuringInventory(t *testing.T) {
	engine := openEngineAt(t, t.TempDir())
	ctx := context.Background()
	handle := newTestSession(t, engine, "arriving run")
	var runCtx context.Context
	var finishOnce sync.Once
	var finish func()
	defer func() {
		if finish != nil {
			finishOnce.Do(finish)
		}
	}()
	readJobs := func(c context.Context) ([]ShutdownJob, error) {
		var arrived context.Context
		arrived, finish = engine.trackRun(ctx, handle.ID)
		runCtx = arrived
		go func() {
			<-arrived.Done()
			finishOnce.Do(finish)
		}()
		return engine.ownedShutdownJobs(c)
	}
	result, err := engine.shutdown(ctx, ShutdownOptions{}, readJobs)
	if err != nil || result.State != ShutdownConfirmationRequired {
		t.Fatalf("shutdown with a run that arrived mid-inventory: %+v %v, want confirmation_required", result, err)
	}
	if len(result.Inventory.SessionIDs) != 1 || result.Inventory.SessionIDs[0] != handle.ID {
		t.Fatalf("inventory sessions = %v, want exactly the arriving session", result.Inventory.SessionIDs)
	}
	if runCtx.Err() != nil {
		t.Fatal("the arriving run was stopped by an unconfirmed shutdown")
	}
	if engine.shutdownDone != nil {
		t.Fatal("an unconfirmed shutdown started the teardown")
	}
}

// A job admitted while the jobs are read is seen by a later read: the shutdown reads again, and the new job is in
// the confirmation inventory rather than slipping past the empty check.
func TestShutdownRetriesJobAdmissionDuringInventory(t *testing.T) {
	engine := openEngineAt(t, t.TempDir())
	ctx := context.Background()
	handle := newTestSession(t, engine, "admission retry")
	var job JobInfo
	calls := 0
	readJobs := func(c context.Context) ([]ShutdownJob, error) {
		calls++
		if calls > 1 {
			return engine.ownedShutdownJobs(c)
		}
		old, err := engine.ownedShutdownJobs(c)
		if err != nil {
			return nil, err
		}
		job, err = engine.SubmitJob(ctx, JobRequest{SessionID: handle.ID, Command: "sleep 90"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = engine.CancelJob(context.Background(), job.ID) })
		return old, nil
	}
	result, err := engine.shutdown(ctx, ShutdownOptions{}, readJobs)
	if err != nil || result.State != ShutdownConfirmationRequired {
		t.Fatalf("shutdown during a job admission: %+v %v, want confirmation_required", result, err)
	}
	if calls < 2 {
		t.Fatalf("the job rows were read %d time(s), want a retry after the admission", calls)
	}
	if len(result.Inventory.Jobs) != 1 || result.Inventory.Jobs[0].ID != job.ID {
		t.Fatalf("inventory jobs = %+v, want exactly the admitted job %s", result.Inventory.Jobs, job.ID)
	}
}

func TestSolP3IdleShutdownKeepsAdmittedScheduleAndPendingCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	engine, err := Open(Options{Workspace: t.TempDir(), RepoDir: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := engine.schedules.Close(); err != nil {
		t.Fatal(err)
	}
	jobAdmitted, settle := make(chan struct{}), make(chan struct{})
	engine.schedules, err = schedule.New(schedule.Options{Store: engine.store, BeginEffect: engine.beginWorkspaceEffect,
		Actions: scheduleActionBoundary{scheduleActions{engine}, func(actionCtx context.Context) {
			close(jobAdmitted)
			select {
			case <-settle:
			case <-ctx.Done():
			case <-actionCtx.Done():
			}
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel() // unblock a startup if an assertion exits before settlement
	at := time.Now().UTC().Add(-5 * time.Minute)
	row := session.ScheduledTask{ID: "sched_idle", Name: "idle gate", Kind: string(schedule.KindShell),
		Payload: json.RawMessage(`{"command":"true"}`), TriggerKind: session.ScheduleOnce,
		Enabled: true, MissedPolicy: session.ScheduleRunOnce, RunAt: &at, NextRunAt: &at}
	if err := engine.store.CreateSchedule(ctx, row); err != nil {
		t.Fatal(err)
	}
	started := make(chan error, 1)
	go func() { started <- engine.StartScheduler(ctx) }()
	select {
	case <-jobAdmitted:
	case <-ctx.Done():
		t.Fatal("schedule never admitted its Job")
	}
	if res, err := engine.ShutdownIdle(ctx); err != nil || res.State != ShutdownConfirmationRequired {
		t.Fatalf("claimed schedule must keep the Engine open: %+v %v", res, err)
	}
	close(settle)
	select {
	case err := <-started:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("schedule did not settle")
	}
	if got, err := engine.Schedule(ctx, row.ID); err != nil || got.LastStatus != session.ScheduleStatusFired || got.LastRef == "" || got.FireCount != 1 {
		t.Fatalf("schedule settlement: %+v %v", got, err)
	}
	handle := newTestSession(t, engine, "pending privacy cleanup")
	if _, _, err := engine.store.BeginPrivacyDeletion(ctx, []string{handle.ID}); err != nil {
		t.Fatal(err)
	}
	if res, err := engine.ShutdownIdle(ctx); err == nil || res.State != "" {
		t.Fatalf("pending cleanup must not be treated as idle: %+v %v", res, err)
	}
	if pending, err := engine.store.PendingPrivacyDeletions(ctx); err != nil || len(pending) != 1 {
		t.Fatalf("idle decision lost durable cleanup: %+v %v", pending, err)
	}
}
