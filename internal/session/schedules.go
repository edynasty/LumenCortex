package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Scheduled tasks (ADR-0019 §4, schema 0008). One row per timer; each Engine that opens the workspace
// owns a scheduler over the table. A firing is claimed by a compare-and-set on the slot and row
// revision. SQL lives here; internal/schedule decides when to claim, dispatch and settle.

// Task kinds, trigger kinds and missed policies the table accepts.
const (
	ScheduleKindShell = "shell"
	ScheduleKindAgent = "agent"

	ScheduleOnce     = "once"
	ScheduleInterval = "interval"
	ScheduleCron     = "cron"

	ScheduleSkip    = "skip"
	ScheduleRunOnce = "run_once"
)

// Last-status words the scheduler records in last_status. The column is validated in Go, not by a
// CHECK, so a later status needs no rebuild; these are the ones this build writes.
const (
	ScheduleStatusFired          = "fired"
	ScheduleStatusMissed         = "missed"
	ScheduleStatusSkippedOverlap = "skipped_overlap"
	ScheduleStatusFailed         = "failed"
	ScheduleStatusOutcomeUnknown = "outcome_unknown"
)

// Column bounds, from 0008_schedules.sql.
const (
	MaxScheduleIDBytes      = 64
	MaxScheduleCronBytes    = 200
	MaxScheduleTimezone     = 64
	MaxScheduleNameBytes    = 200
	MaxSchedulePayloadBytes = 65536
	MaxScheduleStatusBytes  = 40
	MaxScheduleRefBytes     = 128
	MaxScheduleErrorBytes   = 4096
	// MinScheduleIntervalMS is the schema floor of interval_ms: a shorter period is a busy loop, not
	// a timer.
	MinScheduleIntervalMS = 1000
)

// scheduleTimeFormat is the fixed-width UTC layout of every time column of scheduled_tasks. A fixed
// width keeps the SQL comparisons (`next_run_at <= ?`, `next_run_at IS ?`) and the due index correct;
// RFC3339Nano drops trailing zeros, so two values of the same second would not order as strings.
const scheduleTimeFormat = "2006-01-02T15:04:05.000000000Z"

func scheduleTime(t time.Time) string { return t.UTC().Format(scheduleTimeFormat) }

// Every claim or edit gets a new revision even when the wall clock repeats or moves backward.
func scheduleRevision(previous time.Time) time.Time {
	now := time.Now().UTC()
	if !now.After(previous) {
		return previous.Add(time.Nanosecond)
	}
	return now
}

func scheduleTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return scheduleTime(*t)
}

func parseScheduleTime(raw sql.NullString) *time.Time {
	if !raw.Valid || raw.String == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw.String)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

// ScheduledTask is one row of scheduled_tasks. Payload is the JSON object of the task's kind (the
// command and timeout of a shell task, the prompt and policy of an agent task); the session layer
// stores it as it is and does not interpret it.
type ScheduledTask struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	SessionID   string          `json:"sessionId,omitempty"`
	Payload     json.RawMessage `json:"payload"`
	TriggerKind string          `json:"triggerKind"`
	RunAt       *time.Time      `json:"runAt,omitempty"`
	Interval    time.Duration   `json:"interval,omitempty"`
	Cron        string          `json:"cron,omitempty"`
	// Timezone is the IANA zone the cron expression is read in; "UTC" unless the task names one.
	Timezone     string     `json:"timezone,omitempty"`
	MissedPolicy string     `json:"missedPolicy"`
	Enabled      bool       `json:"enabled"`
	NextRunAt    *time.Time `json:"nextRunAt,omitempty"`
	LastFiredAt  *time.Time `json:"lastFiredAt,omitempty"`
	LastStatus   string     `json:"lastStatus,omitempty"`
	LastRef      string     `json:"lastRef,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
	FireCount    int64      `json:"fireCount"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

func (t ScheduledTask) validate() error {
	if !idRE.MatchString(t.ID) || len(t.ID) > MaxScheduleIDBytes {
		return invalid("schedule id must be 1-%d characters matching %s", MaxScheduleIDBytes, idRE)
	}
	if t.Name == "" || len(t.Name) > MaxScheduleNameBytes {
		return invalid("schedule name must be 1-%d bytes", MaxScheduleNameBytes)
	}
	if t.Kind != ScheduleKindShell && t.Kind != ScheduleKindAgent {
		return invalid("schedule kind must be %s or %s", ScheduleKindShell, ScheduleKindAgent)
	}
	if err := checkOptionalID("schedule session id", t.SessionID); err != nil {
		return err
	}
	if t.Kind == ScheduleKindAgent && t.SessionID == "" {
		return invalid("an agent schedule needs a session id")
	}
	if len(t.Payload) == 0 || len(t.Payload) > MaxSchedulePayloadBytes {
		return invalid("schedule payload must be 1-%d bytes", MaxSchedulePayloadBytes)
	}
	var object map[string]any
	if err := json.Unmarshal(t.Payload, &object); err != nil || object == nil {
		return invalid("schedule payload must be a JSON object")
	}
	switch t.TriggerKind {
	case ScheduleOnce:
		if t.RunAt == nil || t.Interval != 0 {
			return invalid("a once schedule has run_at and no interval")
		}
	case ScheduleInterval:
		if t.RunAt != nil || t.Interval < time.Duration(MinScheduleIntervalMS)*time.Millisecond {
			return invalid("an interval schedule has interval_ms >= %d and no run_at", MinScheduleIntervalMS)
		}
		if t.Cron != "" {
			return invalid("an interval schedule has no cron expression")
		}
	case ScheduleCron:
		if t.RunAt != nil || t.Interval != 0 {
			return invalid("a cron schedule has no run_at and no interval_ms")
		}
		if t.Cron == "" || len(t.Cron) > MaxScheduleCronBytes {
			return invalid("a cron schedule needs an expression of 1-%d bytes", MaxScheduleCronBytes)
		}
	default:
		return invalid("schedule trigger kind must be %s or %s", ScheduleOnce, ScheduleInterval)
	}
	if len(t.Timezone) > MaxScheduleTimezone {
		return invalid("schedule timezone must be at most %d bytes", MaxScheduleTimezone)
	}
	if t.MissedPolicy != ScheduleSkip && t.MissedPolicy != ScheduleRunOnce {
		return invalid("missed policy must be %s or %s", ScheduleSkip, ScheduleRunOnce)
	}
	if err := checkScheduleStatus(t.LastStatus); err != nil {
		return err
	}
	if len(t.LastRef) > MaxScheduleRefBytes {
		return invalid("schedule last ref must be at most %d bytes", MaxScheduleRefBytes)
	}
	if len(t.LastError) > MaxScheduleErrorBytes {
		return invalid("schedule last error must be at most %d bytes", MaxScheduleErrorBytes)
	}
	return nil
}

// scheduleStatusRE keeps last_status a short machine word: an empty value means "not run yet". It
// allows the underscore the scheduler's own words use (skipped_overlap).
var scheduleStatusRE = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,39}$`)

// checkScheduleStatus keeps last_status a short machine word.
func checkScheduleStatus(v string) error {
	if v == "" {
		return nil
	}
	if !scheduleStatusRE.MatchString(v) {
		return invalid("schedule status must match %s", scheduleStatusRE)
	}
	return nil
}

const scheduleColumns = `schedule_id, name, kind, session_id, payload_json, trigger_kind, run_at,
	interval_ms, cron_expr, timezone, missed_policy, enabled, next_run_at, last_fired_at, last_status,
	last_ref, last_error, fire_count, created_at, updated_at`

type scheduleScanner interface {
	Scan(dest ...any) error
}

func scanSchedule(row scheduleScanner) (ScheduledTask, error) {
	var (
		t                       ScheduledTask
		payload                 []byte
		sessionID, lastStatus   sql.NullString
		lastRef, lastError      sql.NullString
		runAt, nextAt, lastFire sql.NullString
		cron, timezone          sql.NullString
		intervalMS              sql.NullInt64
		enabled                 int64
		createdAt, updatedAt    sql.NullString
	)
	err := row.Scan(&t.ID, &t.Name, &t.Kind, &sessionID, &payload, &t.TriggerKind, &runAt,
		&intervalMS, &cron, &timezone, &t.MissedPolicy, &enabled, &nextAt, &lastFire, &lastStatus,
		&lastRef, &lastError, &t.FireCount, &createdAt, &updatedAt)
	if err != nil {
		return ScheduledTask{}, err
	}
	t.Payload = json.RawMessage(payload)
	t.SessionID = sessionID.String
	t.Cron = cron.String
	t.Timezone = timezone.String
	t.RunAt = parseScheduleTime(runAt)
	if intervalMS.Valid {
		t.Interval = time.Duration(intervalMS.Int64) * time.Millisecond
	}
	t.Enabled = enabled != 0
	t.NextRunAt = parseScheduleTime(nextAt)
	t.LastFiredAt = parseScheduleTime(lastFire)
	t.LastStatus = lastStatus.String
	t.LastRef = lastRef.String
	t.LastError = lastError.String
	if createdAt.Valid {
		t.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt.String)
	}
	if updatedAt.Valid {
		t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt.String)
	}
	return t, nil
}

// CreateSchedule inserts one task. A task whose session is gone is refused with ErrNotFound and a
// duplicate id with ErrExists.
func (s *Store) CreateSchedule(ctx context.Context, t ScheduledTask) error {
	if err := t.validate(); err != nil {
		return err
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = t.CreatedAt
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO scheduled_tasks(`+scheduleColumns+`)
		VALUES(?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, NULLIF(?, ''),
		NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?)`,
		t.ID, t.Name, t.Kind, t.SessionID, string(t.Payload), t.TriggerKind, scheduleTimePtr(t.RunAt),
		scheduleIntervalMS(t.Interval), t.Cron, scheduleTimezone(t.Timezone), t.MissedPolicy,
		boolInt(t.Enabled), scheduleTimePtr(t.NextRunAt), scheduleTimePtr(t.LastFiredAt), t.LastStatus,
		t.LastRef, t.LastError, t.FireCount, scheduleTime(t.CreatedAt), scheduleTime(t.UpdatedAt))
	if err != nil {
		return scheduleWriteError(err, t)
	}
	return nil
}

// scheduleTimezone is the zone column: the schema defaults it to UTC, and a task that names none keeps
// that.
func scheduleTimezone(name string) string {
	if name == "" {
		return "UTC"
	}
	return name
}

func scheduleIntervalMS(d time.Duration) any {
	if d <= 0 {
		return nil
	}
	return d.Milliseconds()
}

// scheduleWriteError names the constraint a write hit, so the caller can tell a vanished session from
// a duplicate id without parsing driver text.
func scheduleWriteError(err error, t ScheduledTask) error {
	text := err.Error()
	switch {
	case strings.Contains(text, "UNIQUE constraint failed"):
		return fmt.Errorf("%w: schedule %s", ErrExists, t.ID)
	case strings.Contains(text, "FOREIGN KEY constraint failed"):
		return fmt.Errorf("%w: session %s", ErrNotFound, t.SessionID)
	}
	return err
}

// GetSchedule returns one task; ErrNotFound when it is gone (a deleted session takes its tasks with it).
func (s *Store) GetSchedule(ctx context.Context, id string) (ScheduledTask, error) {
	if err := checkID("schedule id", id); err != nil {
		return ScheduledTask{}, err
	}
	t, err := scanSchedule(s.db.QueryRowContext(ctx, `SELECT `+scheduleColumns+` FROM scheduled_tasks WHERE schedule_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ScheduledTask{}, ErrNotFound
	}
	if err != nil {
		return ScheduledTask{}, err
	}
	return t, nil
}

// ListSchedules returns every task, oldest first.
func (s *Store) ListSchedules(ctx context.Context) ([]ScheduledTask, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM scheduled_tasks ORDER BY created_at, schedule_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduledTask{}
	for rows.Next() {
		t, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateSchedule writes the editable columns of a task: its name, kind and session, payload, trigger,
// missed policy, enablement and next_run_at. The CAS binds the snapshot the patch was applied to;
// a firing or an edit invalidates it even when the next slot did not change.
// The last-firing columns and fire_count are written only by the firing paths below, so an update
// cannot erase what a concurrent firing recorded.
func (s *Store) UpdateSchedule(ctx context.Context, t, previous ScheduledTask) (updated bool, err error) {
	if err := t.validate(); err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE scheduled_tasks SET
		name = ?, kind = ?, session_id = NULLIF(?, ''), payload_json = ?, trigger_kind = ?, run_at = ?,
		interval_ms = ?, cron_expr = NULLIF(?, ''), timezone = ?, missed_policy = ?, enabled = ?,
		next_run_at = ?, updated_at = ?
		WHERE schedule_id = ? AND next_run_at IS ? AND updated_at = ?`,
		t.Name, t.Kind, t.SessionID, string(t.Payload), t.TriggerKind, scheduleTimePtr(t.RunAt),
		scheduleIntervalMS(t.Interval), t.Cron, scheduleTimezone(t.Timezone), t.MissedPolicy,
		boolInt(t.Enabled), scheduleTimePtr(t.NextRunAt), scheduleTime(scheduleRevision(previous.UpdatedAt)), t.ID,
		scheduleTimePtr(previous.NextRunAt), scheduleTime(previous.UpdatedAt))
	if err != nil {
		return false, scheduleWriteError(err, t)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 1 {
		return true, nil
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks WHERE schedule_id = ?`, t.ID).Scan(&exists); err != nil {
		return false, err
	}
	if exists == 0 {
		return false, ErrNotFound
	}
	return false, nil
}

// DeleteSchedule removes one task; ErrNotFound when it was already gone.
func (s *Store) DeleteSchedule(ctx context.Context, id string) error {
	if err := checkID("schedule id", id); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE schedule_id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// The timer and the due scan must agree without loading ineligible agent payloads.
const runnableSchedule = `enabled = 1 AND next_run_at IS NOT NULL AND (? OR kind = 'shell')`

// DueSchedules returns eligible tasks due at or before at, earliest first.
func (s *Store) DueSchedules(ctx context.Context, at time.Time, includeAgents bool) ([]ScheduledTask, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM scheduled_tasks
		WHERE `+runnableSchedule+` AND next_run_at <= ?
		ORDER BY next_run_at, schedule_id`, includeAgents, scheduleTime(at))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduledTask{}
	for rows.Next() {
		t, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// EarliestScheduleDue returns the first eligible slot or nil if none is scheduled.
func (s *Store) EarliestScheduleDue(ctx context.Context, includeAgents bool) (*time.Time, error) {
	var raw sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(next_run_at) FROM scheduled_tasks
		WHERE `+runnableSchedule, includeAgents).Scan(&raw); err != nil {
		return nil, err
	}
	return parseScheduleTime(raw), nil
}

// ScheduleClaim is the authority to settle one claimed occurrence, not a Job or Run receipt.
// Settlement binds occurrence identity (schedule_id, fire_count, last_fired_at, unsettled
// outcome_unknown state) rather than next_run_at/updated_at so a concurrent UpdateSchedule cannot
// drop the admitted action reference; RevertScheduleClaim still fences on next_run_at and updated_at
// so a rollback never clobbers a concurrent edit.
type ScheduleClaim struct {
	id             string
	next           *time.Time
	revision       time.Time
	fireCount      int64
	firedAt        time.Time
	previousFired  *time.Time
	previousStatus string
	previousError  string
}

// ClaimSchedule advances the slot and records an uncertain outcome in the same statement. If the
// caller dies, loses the acknowledgment or cannot persist a result, the consumed slot is not
// silently reported as unfired or replayed. last_ref still names the previous known action for overlap.
func (s *Store) ClaimSchedule(ctx context.Context, row ScheduledTask, next *time.Time, firedAt time.Time) (ScheduleClaim, bool, error) {
	if err := checkID("schedule id", row.ID); err != nil {
		return ScheduleClaim{}, false, err
	}
	firedAtUTC := firedAt.UTC()
	revision := scheduleRevision(row.UpdatedAt)
	res, err := s.db.ExecContext(ctx, `UPDATE scheduled_tasks SET
		next_run_at = ?, last_fired_at = ?, fire_count = fire_count + 1, updated_at = ?,
		last_status = ?, last_error = NULL
		WHERE schedule_id = ? AND next_run_at IS ? AND next_run_at IS NOT NULL AND updated_at = ? AND enabled = 1
		AND last_status IS NULLIF(?, '') AND last_error IS NULLIF(?, '')`,
		scheduleTimePtr(next), scheduleTime(firedAtUTC), scheduleTime(revision), ScheduleStatusOutcomeUnknown,
		row.ID, scheduleTimePtr(row.NextRunAt), scheduleTime(row.UpdatedAt), row.LastStatus, row.LastError)
	if err != nil {
		return ScheduleClaim{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return ScheduleClaim{}, false, err
	}
	return ScheduleClaim{
		id:             row.ID,
		next:           next,
		revision:       revision,
		fireCount:      row.FireCount + 1,
		firedAt:        firedAtUTC,
		previousFired:  row.LastFiredAt,
		previousStatus: row.LastStatus,
		previousError:  row.LastError,
	}, true, nil
}

// RevertScheduleClaim gives a slot back only after the caller has proved non-admission. The exact
// claim slot, revision, and occurrence identity fence a concurrent edit, re-claim, or settlement,
// including a one-shot's NULL slot.
func (s *Store) RevertScheduleClaim(ctx context.Context, claim ScheduleClaim, restoreNext *time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE scheduled_tasks SET
		next_run_at = ?, last_fired_at = ?, fire_count = fire_count - 1,
		last_status = NULLIF(?, ''), last_error = NULLIF(?, ''), updated_at = ?
		WHERE schedule_id = ? AND next_run_at IS ? AND updated_at = ? AND fire_count = ? AND last_fired_at = ?
		AND last_status = ? AND last_error IS NULL`,
		scheduleTimePtr(restoreNext), scheduleTimePtr(claim.previousFired), claim.previousStatus, claim.previousError,
		scheduleTime(scheduleRevision(claim.revision)),
		claim.id, scheduleTimePtr(claim.next), scheduleTime(claim.revision), claim.fireCount, scheduleTime(claim.firedAt),
		ScheduleStatusOutcomeUnknown)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// MarkScheduleMissed advances a due task past an occurrence no scheduler ran, without firing it:
// next_run_at becomes next (nil for a one-shot, which is disabled too) and last_status becomes
// "missed". A concurrent claim or edit invalidates the snapshot.
func (s *Store) MarkScheduleMissed(ctx context.Context, row ScheduledTask, next *time.Time, disable bool) (bool, error) {
	if err := checkID("schedule id", row.ID); err != nil {
		return false, err
	}
	set := `next_run_at = ?, last_status = ?, last_error = NULL, updated_at = ?`
	args := []any{scheduleTimePtr(next), ScheduleStatusMissed, scheduleTime(scheduleRevision(row.UpdatedAt))}
	if disable {
		set = `enabled = 0, ` + set
	}
	args = append(args, row.ID, scheduleTimePtr(row.NextRunAt), scheduleTime(row.UpdatedAt))
	res, err := s.db.ExecContext(ctx, `UPDATE scheduled_tasks SET `+set+
		` WHERE schedule_id = ? AND next_run_at IS ? AND updated_at = ? AND enabled = 1`, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// DisableSchedule stops a task whose stored trigger yields no next occurrence: it clears next_run_at,
// disables the row and records the reason, guarded by the slot the scheduler read. claimed is false when
// the row moved on.
func (s *Store) DisableSchedule(ctx context.Context, row ScheduledTask, status, errText string) (bool, error) {
	if err := checkID("schedule id", row.ID); err != nil {
		return false, err
	}
	if err := checkScheduleStatus(status); err != nil {
		return false, err
	}
	if len(errText) > MaxScheduleErrorBytes {
		errText = errText[:MaxScheduleErrorBytes]
	}
	res, err := s.db.ExecContext(ctx, `UPDATE scheduled_tasks SET
		enabled = 0, next_run_at = NULL, last_status = ?, last_error = NULLIF(?, ''), updated_at = ?
		WHERE schedule_id = ? AND next_run_at IS ? AND updated_at = ? AND enabled = 1`,
		status, errText, scheduleTime(scheduleRevision(row.UpdatedAt)), row.ID,
		scheduleTimePtr(row.NextRunAt), scheduleTime(row.UpdatedAt))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RecordScheduleResult settles only the current claimed occurrence. It fences on occurrence
// identity (fire_count, last_fired_at, and unsettled outcome_unknown state) rather than editable
// columns (next_run_at, updated_at), so a concurrent UpdateSchedule preserves both the user edit
// and the admitted action ref while advancing updated_at monotonically. A deleted, reverted, already
// settled, or superseded occurrence is not an error, and its stale result is never published.
func (s *Store) RecordScheduleResult(ctx context.Context, claim ScheduleClaim, status, ref, errText string) (bool, error) {
	if err := checkScheduleStatus(status); err != nil {
		return false, err
	}
	if len(ref) > MaxScheduleRefBytes {
		return false, invalid("schedule ref must be at most %d bytes", MaxScheduleRefBytes)
	}
	if len(errText) > MaxScheduleErrorBytes {
		errText = errText[:MaxScheduleErrorBytes]
	}
	if claim.id == "" || claim.fireCount <= 0 || claim.firedAt.IsZero() {
		return false, nil
	}
	firedAtStr := scheduleTime(claim.firedAt)
	var settled bool
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		var rawUpdated sql.NullString
		err := conn.QueryRowContext(ctx, `SELECT updated_at FROM scheduled_tasks
			WHERE schedule_id = ? AND fire_count = ? AND last_fired_at = ? AND last_status = ? AND last_error IS NULL`,
			claim.id, claim.fireCount, firedAtStr, ScheduleStatusOutcomeUnknown).Scan(&rawUpdated)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		base := claim.revision
		if currentUpdated := parseScheduleTime(rawUpdated); currentUpdated != nil && currentUpdated.After(base) {
			base = *currentUpdated
		}
		res, err := conn.ExecContext(ctx, `UPDATE scheduled_tasks SET
			last_status = ?, last_ref = NULLIF(?, ''), last_error = NULLIF(?, ''), updated_at = ?
			WHERE schedule_id = ? AND fire_count = ? AND last_fired_at = ? AND last_status = ? AND last_error IS NULL`,
			status, ref, errText, scheduleTime(scheduleRevision(base)),
			claim.id, claim.fireCount, firedAtStr, ScheduleStatusOutcomeUnknown)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		settled = n == 1
		return nil
	})
	return settled, err
}

// ScheduleHasActiveJob reports whether any queued or running job in the jobs table belongs to
// scheduleID. This authoritative check guards against overlapping shell admissions even when
// scheduled_tasks.last_ref is empty or stale after an unconfirmed outcome_unknown firing.
func (s *Store) ScheduleHasActiveJob(ctx context.Context, scheduleID string) (bool, error) {
	if err := checkID("schedule id", scheduleID); err != nil {
		return false, err
	}
	var active int
	if err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM jobs WHERE schedule_id = ? AND state IN (?, ?))`,
		scheduleID, JobQueued, JobRunning).Scan(&active); err != nil {
		return false, err
	}
	return active != 0, nil
}

// RecordScheduleObserved records the terminal status of the job or run a firing started, when ref is
// still the task's last firing: a later firing's ref is never overwritten by an older observation.
// observed is false when the task moved on or is gone.
func (s *Store) RecordScheduleObserved(ctx context.Context, id, ref, status string) (bool, error) {
	if err := checkID("schedule id", id); err != nil {
		return false, err
	}
	if err := checkScheduleStatus(status); err != nil {
		return false, err
	}
	if ref == "" || len(ref) > MaxScheduleRefBytes {
		return false, invalid("schedule ref must be 1-%d bytes", MaxScheduleRefBytes)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE scheduled_tasks SET last_status = ?, last_error = NULL,
		updated_at = MAX(updated_at, ?) WHERE schedule_id = ? AND last_ref = ? AND last_status IS NOT ?`,
		status, scheduleTime(time.Now().UTC()), id, ref, ScheduleStatusOutcomeUnknown)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
