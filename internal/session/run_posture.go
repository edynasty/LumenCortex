package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// CognitionMode is the host's request at Run admission. Its zero value preserves
// the existing API: inherit the persistent state at the admission transaction.
type CognitionMode string

const (
	CognitionInherit  CognitionMode = ""
	CognitionEnabled  CognitionMode = "enabled"
	CognitionDisabled CognitionMode = "disabled"
)

var ErrCognitionPostureConflict = errors.New("explicitly disabled Run refused: persistent cognition is already enabled")
var ErrRunAdmission = errors.New("Run admission does not match")
var ErrRunCognitionDisabled = errors.New("cognition is disabled for this Run")
var ErrSessionStarted = errors.New("session has already started; refusing initialization cleanup")

// RunAdmission is a body-free credential, committed before preparation can run
// checks or call a provider. BeginRun binds it to the execution start. A failed
// preparation leaves only this record, never a started/source Run.
type RunAdmission struct {
	SessionID string        `json:"sessionId"`
	RunID     string        `json:"runId"`
	Requested CognitionMode `json:"requested"`
	Enabled   bool          `json:"enabled"`
	ParentID  string        `json:"parentId,omitempty"`
	ParentRun string        `json:"parentRun,omitempty"`
}

// AdmitRun creates the Run and fixes its posture in the same BEGIN IMMEDIATE
// transaction that reads persistent activation. EnableCognition uses writeTx too:
// exactly one writer wins. No transaction survives this call. The caller holds
// the session run lock, as for BeginRun. A child may inherit only an exact,
// currently running parent's credential, never a host-supplied boolean.
func (s *Store) AdmitRun(ctx context.Context, id, runID string, mode CognitionMode, parent *RunAdmission) (RunAdmission, error) {
	if err := checkID("run id", runID); err != nil {
		return RunAdmission{}, err
	}
	if mode != CognitionInherit && mode != CognitionEnabled && mode != CognitionDisabled {
		return RunAdmission{}, invalid("unknown cognition mode %q", mode)
	}
	a := RunAdmission{SessionID: id, RunID: runID, Requested: mode}
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := sessionExists(ctx, conn, id); err != nil {
			return err
		}
		if parent != nil {
			if err := checkParentAdmission(ctx, conn, id, *parent); err != nil {
				return err
			}
			a.Enabled, a.ParentID, a.ParentRun = parent.Enabled, parent.SessionID, parent.RunID
			a.Requested = parent.Requested
		} else {
			var err error
			a.Enabled, err = resolveCognition(ctx, conn, mode)
			if err != nil {
				return err
			}
		}
		raw, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO session_checkpoints(session_id,seq,at,reason,json)
			VALUES(?,(SELECT COALESCE(MAX(seq),-1)+1 FROM session_checkpoints WHERE session_id=?),?,'agent.admission',?)`, id, id, now(), string(raw))
		if err != nil {
			return err
		}
		return pruneCheckpoints(ctx, conn, id)
	})
	if err != nil {
		return RunAdmission{}, err
	}
	return a, nil
}

func resolveCognition(ctx context.Context, q rowQuerier, mode CognitionMode) (bool, error) {
	var enabled bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM maintenance_state WHERE id=1)`).Scan(&enabled); err != nil {
		return false, err
	}
	switch mode {
	case CognitionInherit:
	case CognitionDisabled:
		if enabled {
			return false, ErrCognitionPostureConflict
		}
	case CognitionEnabled:
		if !enabled {
			return false, ErrMaintenanceOff
		}
	default:
		return false, invalid("unknown cognition mode %q", mode)
	}
	return enabled, nil
}

func checkParentAdmission(ctx context.Context, q rowQuerier, child string, parent RunAdmission) error {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT c.json FROM sessions s JOIN session_checkpoints c ON c.session_id=s.id
		WHERE s.id=? AND s.status='running' AND c.reason='agent.start'
		AND EXISTS(SELECT 1 FROM session_relations WHERE parent_session_id=s.id AND child_session_id=?)
		ORDER BY c.seq DESC LIMIT 1`, parent.SessionID, child).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRunAdmission
	}
	if err != nil {
		return err
	}
	var recorded struct {
		RunID     string        `json:"runId"`
		Admission *RunAdmission `json:"cognition"`
	}
	if err := json.Unmarshal([]byte(raw), &recorded); err != nil {
		return err
	}
	if recorded.RunID != parent.RunID || recorded.Admission == nil || *recorded.Admission != parent {
		return ErrRunAdmission
	}
	return nil
}

func checkRunAdmission(ctx context.Context, q rowQuerier, id, runID string, a RunAdmission) error {
	if a.SessionID != id || a.RunID != runID {
		return ErrRunAdmission
	}
	var raw string
	if err := q.QueryRowContext(ctx, `SELECT json FROM session_checkpoints WHERE session_id=? AND reason='agent.admission' ORDER BY seq DESC LIMIT 1`, id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRunAdmission
		}
		return err
	}
	var saved RunAdmission
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		return err
	}
	if saved != a {
		return ErrRunAdmission
	}
	return nil
}

// runCognitionAllowed reads the newest executed Run's immutable flag, in the
// caller's transaction. Absence means legacy/host-only data and keeps the old
// behavior; an explicit false never becomes true after another process enables.
func runCognitionAllowed(ctx context.Context, q rowQuerier, id string) (bool, error) {
	var enabled bool
	err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT json_extract(json,'$.cognition.enabled')
		FROM session_checkpoints WHERE session_id=? AND reason='agent.start'
		ORDER BY seq DESC LIMIT 1),1)`, id).Scan(&enabled)
	return enabled, err
}

// RunCognitionAllowed is also used by terminal recovery, which has no in-memory
// credential after a restart. It does not activate cognition or mutate a Run.
func (s *Store) RunCognitionAllowed(ctx context.Context, id string) (bool, error) {
	return runCognitionAllowed(ctx, s.db, id)
}

func requireRunCognition(ctx context.Context, q rowQuerier, id string) error {
	// Host APIs deliberately create cognition from ordinary historical records,
	// including Runs that predate persistent activation. Only explicit opt-out
	// forbids using the Run's data as an origin; automatic source recording uses
	// the resolved flag for both explicit disabled and inherit-off.
	var on bool
	err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT json_extract(json,'$.cognition.requested')!='disabled'
		FROM session_checkpoints WHERE session_id=? AND reason='agent.start'
		ORDER BY seq DESC LIMIT 1),1)`, id).Scan(&on)
	if err != nil {
		return err
	}
	if !on {
		return ErrRunCognitionDisabled
	}
	return nil
}

// CheckUnstartedSession runs while the caller holds the session's run lock.
// A body-free admission with no execution start is still safe to discard; a
// provider request (including a preparation judge) is not.
func (s *Store) CheckUnstartedSession(ctx context.Context, id string) error {
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		var safe bool
		err := conn.QueryRowContext(ctx, `SELECT status='created'
			AND NOT EXISTS(SELECT 1 FROM session_checkpoints WHERE session_id=s.id AND reason='agent.start')
			AND NOT EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=s.id)
			AND NOT EXISTS(SELECT 1 FROM session_relations WHERE parent_session_id=s.id)
			FROM sessions s WHERE id=?`, id).Scan(&safe)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !safe {
			return fmt.Errorf("%w: %s", ErrSessionStarted, id)
		}
		return nil
	})
}
