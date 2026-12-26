package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openJobsStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), ".lumencortex"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Create(context.Background(), Session{ID: "session_jobs", Goal: "jobs"}); err != nil {
		t.Fatal(err)
	}
	return store
}

func jobRow(id, state string, created time.Time) Job {
	return Job{
		ID: id, Kind: "shell", Source: JobSourceAgent, SessionID: "session_jobs", RunID: "run_1",
		Workspace: "/w", Command: "make", State: state, RunnerID: "runner_1", RunnerPID: 42,
		CreatedAt: created,
	}
}

func TestJobCancelClaimPreservesEarlierRequest(t *testing.T) {
	ctx := t.Context()
	store := openJobsStore(t)
	job := jobRow("job_cancel", JobRunning, time.Now())
	if err := store.InsertJob(ctx, job, 0, 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.RequestJobCancel(ctx, job.ID, "session revoked"); err != nil || !ok {
		t.Fatalf("request cancel: ok=%v err=%v", ok, err)
	}
	requested, reason := true, "lease_expired"
	won, err := store.UpdateJob(ctx, job.ID, JobRunning, JobChange{
		State: JobRunning, ExpectedRunnerID: job.RunnerID, CancelRequested: &requested, Error: &reason,
	})
	if err != nil || won {
		t.Fatalf("lease claimed an already cancelled job: won=%v err=%v", won, err)
	}
	if row, err := store.GetJob(ctx, job.ID); err != nil || !row.CancelRequested || row.Error != "session revoked" {
		t.Fatalf("original request lost: %+v err=%v", row, err)
	}
}

// The queue's reads and its guarded writes: a row is inserted queued, listed newest first under each
// filter, counted by state, and moved by exactly one compare-and-set.
func TestJobRowsRoundTripAndFilters(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	for i, spec := range []struct {
		id    string
		state string
	}{{"job_a", JobQueued}, {"job_b", JobRunning}, {"job_c", JobCompleted}, {"job_d", JobQueued}} {
		job := jobRow(spec.id, spec.state, base.Add(time.Duration(i)*time.Minute))
		if err := store.InsertJob(ctx, job, 0, 0); err != nil {
			t.Fatalf("insert %s: %v", spec.id, err)
		}
	}

	got, err := store.GetJob(ctx, "job_a")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != JobQueued || got.SessionID != "session_jobs" || got.RunID != "run_1" || got.Command != "make" {
		t.Fatalf("job=%+v", got)
	}
	if got.ExitCode != nil || !got.FinishedAt.IsZero() || !got.StartedAt.IsZero() {
		t.Fatalf("empty fields not empty: %+v", got)
	}
	if _, err := store.GetJob(ctx, "job_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown job err=%v, want ErrNotFound", err)
	}

	all, err := store.ListJobs(ctx, JobFilter{SessionID: "session_jobs"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 || all[0].ID != "job_d" || all[3].ID != "job_a" {
		t.Fatalf("newest first order: %v", jobIDs(all))
	}
	queued, err := store.ListJobs(ctx, JobFilter{SessionID: "session_jobs", States: []string{JobQueued}})
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 2 {
		t.Fatalf("queued=%v", jobIDs(queued))
	}
	byRun, err := store.ListJobs(ctx, JobFilter{RunID: "run_1", Limit: 2})
	if err != nil || len(byRun) != 2 {
		t.Fatalf("by run=%v err=%v", jobIDs(byRun), err)
	}
	active, err := store.ActiveJobsForRun(ctx, "run_1")
	if err != nil || len(active) != 3 {
		t.Fatalf("active=%v err=%v", jobIDs(active), err)
	}
	runners, err := store.JobRunners(ctx)
	if err != nil || len(runners) != 1 || runners[0].ID != "runner_1" || runners[0].PID != 42 {
		t.Fatalf("runners=%+v err=%v", runners, err)
	}
	oldest, err := store.QueuedJob(ctx, "runner_1")
	if err != nil || oldest.ID != "job_a" {
		t.Fatalf("oldest queued=%+v err=%v", oldest, err)
	}

	// One guarded transition: the second writer with the same from-state does not move the row.
	now := base.Add(time.Hour)
	moved, err := store.UpdateJob(ctx, "job_a", JobQueued, JobChange{State: JobRunning, StartedAt: &now})
	if err != nil || !moved {
		t.Fatalf("claim: moved=%v err=%v", moved, err)
	}
	moved, err = store.UpdateJob(ctx, "job_a", JobQueued, JobChange{State: JobCancelled})
	if err != nil || moved {
		t.Fatalf("second claim of a running job: moved=%v err=%v", moved, err)
	}
	exit := 3
	text := "exit status 3"
	finished := now.Add(time.Second)
	moved, err = store.UpdateJob(ctx, "job_a", JobRunning, JobChange{
		State: JobFailed, ExitCode: &exit, Error: &text, FinishedAt: &finished,
	})
	if err != nil || !moved {
		t.Fatalf("finish: moved=%v err=%v", moved, err)
	}
	got, err = store.GetJob(ctx, "job_a")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != JobFailed || got.ExitCode == nil || *got.ExitCode != 3 || got.Error != "exit status 3" {
		t.Fatalf("finished job=%+v", got)
	}
	if !got.StartedAt.Equal(now) || !got.FinishedAt.Equal(finished) {
		t.Fatalf("timestamps: started=%v finished=%v", got.StartedAt, got.FinishedAt)
	}
}

func jobIDs(jobs []Job) []string {
	out := make([]string, len(jobs))
	for i, job := range jobs {
		out[i] = job.ID
	}
	return out
}

// The insert's transaction holds the queue limit and the run's active limit: two concurrent
// submissions never both take the last slot.
func TestInsertJobEnforcesLimitsInItsTransaction(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	base := time.Now().UTC()
	if err := store.InsertJob(ctx, jobRow("job_1", JobQueued, base), 1, 8); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertJob(ctx, jobRow("job_2", JobQueued, base.Add(time.Second)), 1, 8); !errors.Is(err, ErrJobQueueFull) {
		t.Fatalf("second queued job err=%v, want ErrJobQueueFull", err)
	}
	if err := store.InsertJob(ctx, jobRow("job_3", JobQueued, base), 0, 1); !errors.Is(err, ErrJobRunLimit) {
		t.Fatalf("second active job of a run err=%v, want ErrJobRunLimit", err)
	}
	// A host job has no run: the per-run limit does not apply to it.
	host := jobRow("job_host", JobQueued, base)
	host.RunID, host.SessionID = "", ""
	if err := store.InsertJob(ctx, host, 0, 1); err != nil {
		t.Fatalf("host job: %v", err)
	}
}

// A dead runner's queued jobs are cancelled under that runner; its running jobs and other runners' jobs stay.
func TestCancelOrphanedQueuedJobsCancelsOnlyQueuedOfThatRunner(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	base := time.Now().UTC()
	for _, state := range []string{JobQueued, JobRunning, JobCompleted} {
		job := jobRow("job_"+state, state, base)
		if err := store.InsertJob(ctx, job, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	other := jobRow("job_other_queued", JobQueued, base)
	other.RunnerID = "runner_2"
	if err := store.InsertJob(ctx, other, 0, 0); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	cancelled, err := store.CancelOrphanedQueuedJobs(ctx, "runner_1", at)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled != 1 {
		t.Fatalf("cancelled=%d, want only the queued job of runner_1", cancelled)
	}
	job, err := store.GetJob(ctx, "job_"+JobQueued)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != JobCancelled || job.Error != "owner_exited_before_start" || job.RunnerID != "runner_1" ||
		job.FinishedAt.IsZero() || !job.StartedAt.IsZero() {
		t.Fatalf("cancelled queued job = %+v", job)
	}
	for id, want := range map[string]string{"job_" + JobRunning: JobRunning, "job_" + JobCompleted: JobCompleted, "job_other_queued": JobQueued} {
		got, err := store.GetJob(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != want {
			t.Fatalf("%s state=%q, want %q", id, got.State, want)
		}
	}
}

// Retention deletes only finished jobs that ended before the cutoff, and reports their ids.
func TestDeleteFinishedJobsBefore(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	oldFinished := base
	recentFinished := base.Add(72 * time.Hour)
	for _, job := range []Job{
		func() Job {
			row := jobRow("job_old", JobCompleted, base)
			row.FinishedAt = oldFinished
			return row
		}(),
		func() Job {
			row := jobRow("job_recent", JobCompleted, base.Add(48*time.Hour))
			row.FinishedAt = recentFinished
			return row
		}(),
		jobRow("job_active", JobRunning, base),
	} {
		if err := store.InsertJob(ctx, job, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := store.DeleteFinishedJobsBefore(ctx, base.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != "job_old" {
		t.Fatalf("deleted=%v", deleted)
	}
	if _, err := store.GetJob(ctx, "job_old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old job survived: err=%v", err)
	}
	if _, err := store.GetJob(ctx, "job_recent"); err != nil {
		t.Fatalf("recent job was deleted: %v", err)
	}
	if _, err := store.GetJob(ctx, "job_active"); err != nil {
		t.Fatalf("active job was deleted: %v", err)
	}
}

// A session's jobs go with it: the foreign key cascades and the purge list names the table.
func TestJobsAreDeletedWithTheirSession(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	base := time.Now().UTC()
	if err := store.InsertJob(ctx, jobRow("job_cascade", JobQueued, base), 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, "session_jobs"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetJob(ctx, "job_cascade"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job survived its session: err=%v", err)
	}
}

// A revocation refuses new jobs of the session and of every session it reaches, until that session's projection is
// acknowledged. An acknowledged reached session is admitted again; the directly revoked source stays refused.
// A running job of the revoked session is only asked to stop, and an unrelated or terminal row is untouched.
func TestJobAdmissionIsOrderedWithSessionRevocation(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	created := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	if err := store.Create(ctx, Session{ID: "session_reader", Goal: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddRelation(ctx, Relation{ParentSessionID: "session_jobs", ChildSessionID: "session_reader", Kind: "subagent"}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertJob(ctx, jobRow("job_active", JobRunning, created), 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertJob(ctx, jobRow("job_done", JobCompleted, created), 0, 0); err != nil {
		t.Fatal(err)
	}
	rev, _, err := store.RevokeSessionAndStopJobs(ctx, "session_jobs", "user_revoked")
	if err != nil {
		t.Fatal(err)
	}
	if row, err := store.GetJob(ctx, "job_active"); err != nil || row.State != JobRunning || !row.CancelRequested {
		t.Fatalf("running job after revocation: %+v %v, want still running with a cancel request", row, err)
	}
	reader := jobRow("job_reader", JobQueued, created.Add(time.Second))
	reader.SessionID = "session_reader"
	if err := store.InsertJob(ctx, reader, 0, 0); !errors.Is(err, ErrFenced) {
		t.Fatalf("job of a reached session before its projection: %v, want ErrFenced", err)
	}
	if err := store.AcknowledgeProjection(ctx, "session_reader", rev.Epoch); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertJob(ctx, reader, 0, 0); err != nil {
		t.Fatalf("job of an acknowledged reached session: %v", err)
	}
	if row, err := store.GetJob(ctx, "job_reader"); err != nil || row.State != JobQueued || row.CancelRequested {
		t.Fatalf("acknowledged reached session's job: %+v %v", row, err)
	}
	if err := store.AcknowledgeProjection(ctx, "session_jobs", rev.Epoch); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertJob(ctx, jobRow("job_direct", JobQueued, created.Add(2*time.Second)), 0, 0); !errors.Is(err, ErrFenced) {
		t.Fatalf("the directly revoked source after its own acknowledgement: %v, want ErrFenced", err)
	}
	other := jobRow("job_other", JobQueued, created.Add(3*time.Second))
	other.SessionID = "session_other"
	if err := store.Create(ctx, Session{ID: "session_other", Goal: "other"}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertJob(ctx, other, 0, 0); err != nil {
		t.Fatalf("unrelated session's job refused: %v", err)
	}
	if row, err := store.GetJob(ctx, "job_done"); err != nil || row.State != JobCompleted {
		t.Fatalf("terminal control changed: %+v %v", row, err)
	}
}

// A job write that fails inside a revocation rolls back the fence and the queued cancel with it: the session stays
// unfenced, its queued job stays queued, and its running job is not reported as stopped.
func TestRevocationJobWriteFailureRollsBackFence(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	created := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	if err := store.InsertJob(ctx, jobRow("job_run", JobRunning, created), 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertJob(ctx, jobRow("job_wait", JobQueued, created.Add(time.Second)), 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER refuse_revoke_job BEFORE UPDATE OF cancel_requested ON jobs
		WHEN NEW.cancel_requested = 1 BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RevokeSessionAndStopJobs(ctx, "session_jobs", "user_revoked"); err == nil {
		t.Fatal("revocation succeeded although its job write failed")
	}
	var fences int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM source_fences WHERE scope_kind = 'session' AND scope_ref = 'session_jobs'`).Scan(&fences); err != nil || fences != 0 {
		t.Fatalf("fence survived the failed revocation: %d %v", fences, err)
	}
	if row, err := store.GetJob(ctx, "job_wait"); err != nil || row.State != JobQueued {
		t.Fatalf("queued job after the rollback: %+v %v", row, err)
	}
	if row, err := store.GetJob(ctx, "job_run"); err != nil || row.State != JobRunning || row.CancelRequested {
		t.Fatalf("running job misreported after the rollback: %+v %v", row, err)
	}
}

// A privacy deletion of a session with a queued or running job refuses before it fences or deletes anything: the
// job is not deleted from under its process. Once the job is terminal the deletion goes through.
func TestPrivacyDeletionRefusesConcurrentActiveJob(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	created := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	if err := store.InsertJob(ctx, jobRow("job_live", JobRunning, created), 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginPrivacyDeletion(ctx, []string{"session_jobs"}); !errors.Is(err, ErrJobsStillActive) {
		t.Fatalf("privacy deletion with an active job: %v, want ErrJobsStillActive", err)
	}
	if row, err := store.GetJob(ctx, "job_live"); err != nil || row.State != JobRunning {
		t.Fatalf("active job after refused deletion: %+v %v", row, err)
	}
	if _, err := store.Revocation(ctx, 1); !errors.Is(err, ErrNoRevocation) {
		t.Fatalf("refused deletion committed a fence: %v", err)
	}
	now := time.Now().UTC()
	reason := "done"
	if _, err := store.UpdateJob(ctx, "job_live", JobRunning, JobChange{State: JobCancelled, Error: &reason, FinishedAt: &now}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginPrivacyDeletion(ctx, []string{"session_jobs"}); err != nil {
		t.Fatalf("deletion after the job is terminal: %v", err)
	}
}

func TestInsertJobScheduleOverlapAtomicInTransaction(t *testing.T) {
	ctx := context.Background()
	store := openJobsStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	// Create a real schedule row for FK / schedule_id reference consistency.
	next := now.Add(time.Minute)
	if err := store.CreateSchedule(ctx, ScheduledTask{
		ID:           "sched_atomic_tx",
		Name:         "atomic tx schedule",
		Kind:         ScheduleKindShell,
		Payload:      []byte(`{"command":"sleep 30"}`),
		TriggerKind:  ScheduleInterval,
		Interval:     time.Minute,
		MissedPolicy: ScheduleSkip,
		Enabled:      true,
		NextRunAt:    &next,
		CreatedAt:    now,
		UpdatedAt:    now,
	}); err != nil {
		t.Fatal(err)
	}

	// Concurrent InsertJob calls for the same schedule_id must serialize inside BEGIN IMMEDIATE:
	// exactly 1 succeeds and all others receive ErrJobScheduleActive.
	const contenders = 6
	gate := make(chan struct{})
	errs := make([]error, contenders)
	var wg sync.WaitGroup
	for i := range contenders {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-gate
			row := jobRow(fmt.Sprintf("job_race_%d", idx), JobQueued, now)
			row.Source = JobSourceSchedule
			row.ScheduleID = "sched_atomic_tx"
			errs[idx] = store.InsertJob(ctx, row, 0, 0)
		}(i)
	}
	close(gate)
	wg.Wait()

	wins := 0
	overlaps := 0
	var winnerID string
	for i, err := range errs {
		switch {
		case err == nil:
			wins++
			winnerID = fmt.Sprintf("job_race_%d", i)
		case errors.Is(err, ErrJobScheduleActive):
			overlaps++
		default:
			t.Fatalf("contender %d unexpected error: %v", i, err)
		}
	}
	if wins != 1 || overlaps != contenders-1 {
		t.Fatalf("concurrent InsertJob: wins=%d overlaps=%d (errs=%v), want 1 win and %d overlaps", wins, overlaps, errs, contenders-1)
	}

	// ErrJobScheduleActive takes precedence over ErrJobQueueFull (so overlapping schedules map to
	// ErrBusy / skipped_overlap rather than a queue-full failure).
	rowBusy := jobRow("job_busy_over_full", JobQueued, now)
	rowBusy.Source = JobSourceSchedule
	rowBusy.ScheduleID = "sched_atomic_tx"
	if err := store.InsertJob(ctx, rowBusy, 1, 0); !errors.Is(err, ErrJobScheduleActive) {
		t.Fatalf("InsertJob with active schedule + full queue = %v, want ErrJobScheduleActive", err)
	}

	// Transition winner to running -> still blocks new admission.
	if ok, err := store.UpdateJob(ctx, winnerID, JobQueued, JobChange{State: JobRunning}); err != nil || !ok {
		t.Fatalf("UpdateJob running = (%v, %v)", ok, err)
	}
	rowWhileRunning := jobRow("job_while_running", JobQueued, now)
	rowWhileRunning.Source = JobSourceSchedule
	rowWhileRunning.ScheduleID = "sched_atomic_tx"
	if err := store.InsertJob(ctx, rowWhileRunning, 0, 0); !errors.Is(err, ErrJobScheduleActive) {
		t.Fatalf("InsertJob while running = %v, want ErrJobScheduleActive", err)
	}

	// Transition winner to terminal -> next round is legally admitted.
	doneAt := now.Add(time.Second)
	if ok, err := store.UpdateJob(ctx, winnerID, JobRunning, JobChange{State: JobCompleted, FinishedAt: &doneAt}); err != nil || !ok {
		t.Fatalf("UpdateJob completed = (%v, %v)", ok, err)
	}
	rowNext := jobRow("job_next_round", JobQueued, now.Add(2*time.Second))
	rowNext.Source = JobSourceSchedule
	rowNext.ScheduleID = "sched_atomic_tx"
	if err := store.InsertJob(ctx, rowNext, 0, 0); err != nil {
		t.Fatalf("InsertJob after completion = %v, want nil", err)
	}
}
