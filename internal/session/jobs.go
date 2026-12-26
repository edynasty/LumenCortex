package session

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// The job states 0007_jobs.sql constrains. A job starts queued, a worker claims it (running), and one
// terminal state follows: completed, failed, timed_out or cancelled. outcome_unknown is recorded for a
// running job whose owner process died: the command may have had effects, so it is never run again.
const (
	JobQueued         = "queued"
	JobRunning        = "running"
	JobCompleted      = "completed"
	JobFailed         = "failed"
	JobTimedOut       = "timed_out"
	JobCancelled      = "cancelled"
	JobOutcomeUnknown = "outcome_unknown"
)

// The job sources 0007_jobs.sql constrains: the run that submitted it, the host through the Engine
// API, or a scheduled task.
const (
	JobSourceAgent    = "agent"
	JobSourceHost     = "host"
	JobSourceSchedule = "schedule"
)

// JobActiveStates are the states a job can leave: a job in one of them is queued or running.
var JobActiveStates = []string{JobQueued, JobRunning}

// JobTerminalStates are the states no transition follows.
var JobTerminalStates = []string{JobCompleted, JobFailed, JobTimedOut, JobCancelled, JobOutcomeUnknown}

// Job limit errors: InsertJob returns them, and the job manager hands them to its caller unchanged.
var (
	ErrJobQueueFull      = errors.New("job queue is full")
	ErrJobRunLimit       = errors.New("run has too many active jobs")
	ErrJobScheduleActive = errors.New("schedule already has an active job")
)

// JobTerminal reports whether no transition can follow state.
func JobTerminal(state string) bool {
	switch state {
	case JobCompleted, JobFailed, JobTimedOut, JobCancelled, JobOutcomeUnknown:
		return true
	}
	return false
}

// Job is one row of the jobs table: the durable record of a background command. It is the job's source
// of truth; the output lives in files beside the database and only its byte counts are kept here.
// SessionID, RunID, ToolCallID and ScheduleID are "" when the column is NULL.
type Job struct {
	ID         string
	Kind       string
	Source     string
	SessionID  string
	RunID      string
	ToolCallID string
	ScheduleID string
	Workspace  string
	Command    string
	Timeout    time.Duration
	State      string
	ExitCode   *int
	Error      string
	// PID is the control id of a running command: on POSIX the id of its process group (the crash guard
	// leads it), not the shell's own pid. Signals to it name the group; cleanup must revalidate it.
	PID             int
	RunnerID        string
	RunnerPID       int
	StdoutBytes     int64
	StderrBytes     int64
	OutputTruncated bool
	CancelRequested bool
	CreatedAt       time.Time
	StartedAt       time.Time
	FinishedAt      time.Time
}

// JobRunner names a job manager that owns a queued or running job: its identity and the process that
// holds it, so a manager that opens can tell a live owner from a dead one.
type JobRunner struct {
	ID  string
	PID int
}

// JobFilter selects jobs for ListJobs. Every zero field is unset; States matches any of the named
// states. Limit is clamped to 1…500, 50 when unset.
type JobFilter struct {
	SessionID string
	RunID     string
	RunnerID  string
	Source    string
	States    []string
	Limit     int
	// AllActive is for lifecycle cleanup, never the paginated job-list API.
	AllActive bool
}

// JobChange is the field set of one transition. State is always written; every other field is written
// only when it is not nil, so a transition that only records the pid leaves the rest as it was. Passing
// the state the row already has updates fields without moving it: the UPDATE is guarded by that state
// either way. Setting CancelRequested to true claims the first cancellation;
// it cannot replace an earlier request or its reason.
type JobChange struct {
	ExpectedRunnerID string
	State            string
	ExitCode         *int
	Error            *string
	PID              *int
	StdoutBytes      *int64
	StderrBytes      *int64
	OutputTruncated  *bool
	CancelRequested  *bool
	StartedAt        *time.Time
	FinishedAt       *time.Time
}

// jobColumns is the read projection of a row, in the order scanJob consumes it. Nullable columns are
// coalesced so a scan needs no intermediate holders beyond the two numeric ones.
const jobColumns = `job_id, kind, source, COALESCE(session_id, ''), COALESCE(run_id, ''),
	COALESCE(tool_call_id, ''), COALESCE(schedule_id, ''), workspace, command, timeout_ms, state,
	exit_code, COALESCE(error, ''), COALESCE(pid, 0), runner_id, runner_pid, stdout_bytes, stderr_bytes,
	output_truncated, cancel_requested, created_at, COALESCE(started_at, ''), COALESCE(finished_at, '')`

// jobTimeLayout is the timestamp format of the jobs table: RFC 3339 in UTC with a fixed-width fraction,
// so a text comparison of two timestamps is their chronological order (RFC 3339 with a variable-width
// fraction would sort "…00.5Z" before "…00Z").
const jobTimeLayout = "2006-01-02T15:04:05.000000000Z"

func jobTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(jobTimeLayout)
}

func parseJobTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{jobTimeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func jobNullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var job Job
	var timeoutMS int64
	var exitCode sql.NullInt64
	var truncated, cancelRequested int
	var created, started, finished string
	err := row.Scan(&job.ID, &job.Kind, &job.Source, &job.SessionID, &job.RunID, &job.ToolCallID,
		&job.ScheduleID, &job.Workspace, &job.Command, &timeoutMS, &job.State, &exitCode, &job.Error,
		&job.PID, &job.RunnerID, &job.RunnerPID, &job.StdoutBytes, &job.StderrBytes, &truncated,
		&cancelRequested, &created, &started, &finished)
	if err != nil {
		return Job{}, err
	}
	if job.State != JobQueued && job.State != JobRunning && !JobTerminal(job.State) {
		return Job{}, invalidJobState{job.ID}
	}
	job.Timeout = time.Duration(timeoutMS) * time.Millisecond
	if exitCode.Valid {
		code := int(exitCode.Int64)
		job.ExitCode = &code
	}
	job.OutputTruncated = truncated == 1
	job.CancelRequested = cancelRequested == 1
	job.CreatedAt = parseJobTime(created)
	job.StartedAt = parseJobTime(started)
	job.FinishedAt = parseJobTime(finished)
	return job, nil
}

// InsertJob commits a queued job. The queue limit and the run's active-job limit are counted in the
// same transaction as the insert, so two concurrent submissions never both take the last free slot.
// maxQueued and maxRunActive of 0 disable that check.
func (s *Store) InsertJob(ctx context.Context, job Job, maxQueued, maxRunActive int) error {
	if job.Kind == "" {
		job.Kind = "shell"
	}
	if job.State == "" {
		job.State = JobQueued
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if job.SessionID != "" {
			if _, blocked, err := consumerFence(ctx, conn, job.SessionID); err != nil {
				return err
			} else if blocked {
				return ErrFenced
			}
		}
		if job.ScheduleID != "" && !JobTerminal(job.State) {
			var active int
			if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE schedule_id = ? AND state IN (?, ?))`,
				job.ScheduleID, JobQueued, JobRunning).Scan(&active); err != nil {
				return err
			}
			if active != 0 {
				return ErrJobScheduleActive
			}
		}
		if maxQueued > 0 {
			var queued int
			if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM jobs WHERE state = ?`, JobQueued).Scan(&queued); err != nil {
				return err
			}
			if queued >= maxQueued {
				return ErrJobQueueFull
			}
		}
		if maxRunActive > 0 && job.RunID != "" {
			var active int
			if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM jobs WHERE run_id = ? AND state IN (?, ?)`,
				job.RunID, JobQueued, JobRunning).Scan(&active); err != nil {
				return err
			}
			if active >= maxRunActive {
				return ErrJobRunLimit
			}
		}
		var exitCode any
		if job.ExitCode != nil {
			exitCode = *job.ExitCode
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO jobs(
			job_id, kind, source, session_id, run_id, tool_call_id, schedule_id, workspace, command,
			timeout_ms, state, exit_code, error, pid, runner_id, runner_pid, stdout_bytes, stderr_bytes,
			output_truncated, cancel_requested, created_at, started_at, finished_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			job.ID, job.Kind, job.Source, jobNullable(job.SessionID), jobNullable(job.RunID),
			jobNullable(job.ToolCallID), jobNullable(job.ScheduleID), job.Workspace, job.Command,
			job.Timeout.Milliseconds(), job.State, exitCode, jobNullable(job.Error), jobNullableInt(job.PID),
			job.RunnerID, job.RunnerPID, job.StdoutBytes, job.StderrBytes, job.OutputTruncated,
			job.CancelRequested, jobTime(job.CreatedAt), jobTime(job.StartedAt), jobTime(job.FinishedAt))
		return err
	})
}

func jobNullableInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}

// GetJob reads one job; an unknown id is ErrNotFound.
func (s *Store) GetJob(ctx context.Context, id string) (Job, error) {
	job, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE job_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

// ListJobs reads jobs newest first under the filter.
func (s *Store) ListJobs(ctx context.Context, filter JobFilter) ([]Job, error) {
	query := `SELECT ` + jobColumns + ` FROM jobs WHERE 1 = 1`
	args := make([]any, 0, 8)
	if filter.SessionID != "" {
		query += ` AND session_id = ?`
		args = append(args, filter.SessionID)
	}
	if filter.RunID != "" {
		query += ` AND run_id = ?`
		args = append(args, filter.RunID)
	}
	if filter.RunnerID != "" {
		query += ` AND runner_id = ?`
		args = append(args, filter.RunnerID)
	}
	if filter.Source != "" {
		query += ` AND source = ?`
		args = append(args, filter.Source)
	}
	if len(filter.States) > 0 {
		query += ` AND (state IN (` + jobPlaceholders(len(filter.States)) + `)`
		if filter.SessionID != "" || filter.RunID != "" {
			query += ` OR ` + invalidJobStateSQL
		}
		query += `)`
		for _, state := range filter.States {
			args = append(args, state)
		}
	}
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query += ` ORDER BY `
	if len(filter.States) > 0 && (filter.SessionID != "" || filter.RunID != "") {
		// Even a bounded index preview must surface an older damaged row.
		query += `(` + invalidJobStateSQL + `) DESC, `
	}
	query += `created_at DESC, job_id DESC`
	if filter.AllActive {
		if filter.SessionID == "" && filter.RunID == "" && filter.RunnerID == "" {
			return nil, errors.New("unscoped job cleanup")
		}
		if len(filter.States) == 0 {
			return nil, errors.New("missing active job states")
		}
		for _, state := range filter.States {
			if state != JobQueued && state != JobRunning {
				return nil, errors.New("cleanup selection includes inactive jobs")
			}
		}
	} else {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

func jobPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// QueuedJob returns the oldest queued job of a runner, ErrNotFound when it has none. Two workers may
// read the same row; the compare-and-set of the claim decides which one moves it.
func (s *Store) QueuedJob(ctx context.Context, runnerID string) (Job, error) {
	job, err := scanJob(s.db.QueryRowContext(ctx,
		`SELECT `+jobColumns+` FROM jobs WHERE state = ? AND runner_id = ? ORDER BY created_at, job_id LIMIT 1`,
		JobQueued, runnerID))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

// UpdateJob is one guarded transition: the row moves only while it is still in state from, and it
// reports whether this caller moved it. Two writers never both move a job.
func (s *Store) UpdateJob(ctx context.Context, id, from string, change JobChange) (bool, error) {
	if change.State == "" {
		return false, errors.New("job state is required")
	}
	sets := []string{"state = ?"}
	args := []any{change.State}
	add := func(column string, value any) {
		sets = append(sets, column+" = ?")
		args = append(args, value)
	}
	if change.ExitCode != nil {
		add("exit_code", *change.ExitCode)
	}
	if change.Error != nil {
		add("error", jobNullable(*change.Error))
	}
	if change.PID != nil {
		add("pid", jobNullableInt(*change.PID))
	}
	if change.StdoutBytes != nil {
		add("stdout_bytes", *change.StdoutBytes)
	}
	if change.StderrBytes != nil {
		add("stderr_bytes", *change.StderrBytes)
	}
	if change.OutputTruncated != nil {
		add("output_truncated", *change.OutputTruncated)
	}
	if change.CancelRequested != nil {
		add("cancel_requested", *change.CancelRequested)
	}
	if change.StartedAt != nil {
		add("started_at", jobTime(*change.StartedAt))
	}
	if change.FinishedAt != nil {
		add("finished_at", jobTime(*change.FinishedAt))
	}
	args = append(args, id, from)
	where := ` WHERE job_id = ? AND state = ?`
	if change.ExpectedRunnerID != "" {
		where += ` AND runner_id = ?`
		args = append(args, change.ExpectedRunnerID)
	}
	if change.CancelRequested != nil && *change.CancelRequested {
		where += ` AND cancel_requested = 0`
	}
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET `+strings.Join(sets, ", ")+where, args...)
	if err != nil {
		return false, err
	}
	moved, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return moved == 1, nil
}

// ActiveJobsForRun reads a run's queued and running jobs, newest first.
func (s *Store) ActiveJobsForRun(ctx context.Context, runID string) ([]Job, error) {
	return s.ListJobs(ctx, JobFilter{RunID: runID, States: JobActiveStates, Limit: 500})
}

// JobRunners lists the managers that own a queued or running job. A manager that opens compares each
// with its own identity and the liveness of the process that holds it.
func (s *Store) JobRunners(ctx context.Context) ([]JobRunner, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT runner_id, runner_pid FROM jobs WHERE state IN (?, ?) ORDER BY runner_id`,
		JobQueued, JobRunning)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobRunner
	for rows.Next() {
		var runner JobRunner
		if err := rows.Scan(&runner.ID, &runner.PID); err != nil {
			return nil, err
		}
		out = append(out, runner)
	}
	return out, rows.Err()
}

// CancelOrphanedQueuedJobs cancels the queued jobs of a dead runner. A job that never started has had no
// effect, and no other manager runs it: its row keeps the runner that queued it.
func (s *Store) CancelOrphanedQueuedJobs(ctx context.Context, runnerID string, at time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET state = ?, error = ?, finished_at = ? WHERE state = ? AND runner_id = ?`,
		JobCancelled, "owner_exited_before_start", jobTime(at), JobQueued, runnerID)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// DeleteFinishedJobsBefore deletes the finished jobs that ended before cutoff and returns their ids, so
// the caller can remove their output directories. Timestamps are compared after parsing, not in SQL:
// the text form is not fixed-width.
func (s *Store) DeleteFinishedJobsBefore(ctx context.Context, cutoff time.Time) ([]string, error) {
	var deleted []string
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx,
			`SELECT job_id, COALESCE(finished_at, '') FROM jobs WHERE state IN (`+
				jobPlaceholders(len(JobTerminalStates))+`) AND NOT EXISTS(SELECT 1 FROM task_state_inbox i WHERE i.session_id=jobs.session_id AND i.notification_id IS NOT NULL AND json_extract(i.json,'$.source')='job' AND json_extract(i.json,'$.sourceId')=jobs.job_id AND json_extract(i.json,'$.disposition') IS NULL)`, jobStrings(JobTerminalStates)...)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id, finished string
			if err := rows.Scan(&id, &finished); err != nil {
				rows.Close()
				return err
			}
			at := parseJobTime(finished)
			if at.IsZero() || !at.Before(cutoff) {
				continue
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, id := range ids {
			if _, err := conn.ExecContext(ctx, `DELETE FROM jobs WHERE job_id = ?`, id); err != nil {
				return err
			}
			deleted = append(deleted, id)
		}
		return nil
	})
	return deleted, err
}

func jobStrings(values []string) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

// RequestJobCancel records a cancel request on a running job, for the worker that owns it to act on. The
// first request's reason stays; a repeated request still reports success while the job is running.
func (s *Store) RequestJobCancel(ctx context.Context, id, reason string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET cancel_requested = 1, error = CASE WHEN cancel_requested = 0 THEN ? ELSE error END
		 WHERE job_id = ? AND state = ?`,
		reason, id, JobRunning)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// stopJobsIn settles the jobs of the session fences committed with epoch, on the revocation's transaction. The
// queued ones are cancelled at once; a running one is only asked to stop, and its owner records the outcome. The
// running ids are returned for the caller to wait on.
func stopJobsIn(ctx context.Context, conn *sql.Conn, epoch int64) ([]string, error) {
	const scoped = "session_id IN (SELECT scope_ref FROM source_fences WHERE scope_kind = 'session' AND epoch = ?)"
	running, err := selectStrings(ctx, conn, "SELECT job_id FROM jobs WHERE state = 'running' AND "+scoped+" ORDER BY job_id", epoch)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "UPDATE jobs SET state = 'cancelled', error = 'session revoked', finished_at = ? WHERE state = 'queued' AND "+scoped,
		jobTime(time.Now().UTC()), epoch); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "UPDATE jobs SET cancel_requested = 1, error = CASE WHEN cancel_requested = 0 THEN 'session revoked' ELSE error END WHERE state = 'running' AND "+scoped,
		epoch); err != nil {
		return nil, err
	}
	return running, nil
}

// WorkspaceHasActiveJob looks for jobs that can still use a checkout. The caller compares
// workspace identities because older rows can spell one directory through different aliases.
func (s *Store) WorkspaceHasActiveJob(ctx context.Context, matches func(string) bool) (bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace,job_id,state FROM jobs WHERE state IN ('queued','running') OR `+invalidJobStateSQL)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var active bool
	for rows.Next() {
		var workspace, id, state string
		if err := rows.Scan(&workspace, &id, &state); err != nil {
			return false, err
		}
		if !matches(workspace) {
			continue
		}
		if state != JobQueued && state != JobRunning {
			return false, invalidJobState{id}
		}
		active = true
	}
	return active, rows.Err()
}
