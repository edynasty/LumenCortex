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

// ErrOrphanChild is a child whose marker or executed parent does not match its parent relation.
var ErrOrphanChild = fmt.Errorf("%w: child has no matching parent relation", ErrRunAdmission)

// checkChildRelation refuses a child whose durable marker or previous credential names a parent other than its relation.
func checkChildRelation(marked, related string, previous *RunAdmission) error {
	if (marked != "" && marked != related) || (previous != nil && previous.ParentID != "" && previous.ParentID != related) {
		return ErrOrphanChild
	}
	return nil
}

var ErrRunCognitionDisabled = errors.New("cognition is disabled for this Run")
var ErrChildLaunchContract = errors.New("child execution requires its original launch authority and limits")
var ErrSessionStarted = errors.New("session has already started; refusing initialization cleanup")

// RunAdmission is a body-free credential, committed before preparation can run
// checks or call a provider. BeginRun binds it to the execution start. A failed
// preparation leaves only this record, never a started/source Run.
type RunAdmission struct {
	SessionID       string        `json:"sessionId"`
	RunID           string        `json:"runId"`
	Requested       CognitionMode `json:"requested"`
	Enabled         bool          `json:"enabled"`
	ParentID        string        `json:"parentId,omitempty"`
	ParentRun       string        `json:"parentRun,omitempty"`
	RecoveryCommand string        `json:"recoveryCommand,omitempty"`
	// FirstLaunch makes this admission the exclusive claim of an unstarted native child.
	FirstLaunch bool `json:"firstLaunch,omitempty"`
}

// AdmitRun creates the Run and fixes its posture in the same BEGIN IMMEDIATE
// transaction that reads persistent activation. EnableCognition uses writeTx too:
// exactly one writer wins. No transaction survives this call. The caller holds
// the session run lock, as for BeginRun. A child may inherit only an exact,
// currently running parent's credential, never a host-supplied boolean.
func (s *Store) AdmitRun(ctx context.Context, id, runID string, mode CognitionMode, parent *RunAdmission) (RunAdmission, error) {
	return s.AdmitLaunch(ctx, id, runID, mode, parent, "")
}

// launchParent is set only by Core's child launcher, never by a host Start.
// An approved deferred proposal may first start after its parent run has ended.
func (s *Store) AdmitLaunch(ctx context.Context, id, runID string, mode CognitionMode, parent *RunAdmission, launchParent string) (RunAdmission, error) {
	return s.admitLaunch(ctx, id, runID, mode, parent, launchParent, nil)
}

// AdmitSuccessorLaunch binds the first launch claim to the original recovery command.
func (s *Store) AdmitSuccessorLaunch(ctx context.Context, id, runID string, mode CognitionMode, c ChildRecoveryCommand) (RunAdmission, error) {
	if (c.Action != ChildRestart && c.Action != ChildReexplore) || c.valid() != nil {
		return RunAdmission{}, ErrRunAdmission
	}
	if c.ConfirmWorktreeDigest != "" && !isHostRecovery(ctx, c) {
		return RunAdmission{}, ErrRunAdmission
	}
	return s.admitLaunch(ctx, id, runID, mode, nil, c.ParentID, &c)
}

func (s *Store) admitLaunch(ctx context.Context, id, runID string, mode CognitionMode, parent *RunAdmission, launchParent string, successor *ChildRecoveryCommand) (RunAdmission, error) {
	if err := checkID("run id", runID); err != nil {
		return RunAdmission{}, err
	}
	if mode != CognitionInherit && mode != CognitionEnabled && mode != CognitionDisabled {
		return RunAdmission{}, invalid("unknown cognition mode %q", mode)
	}
	a := RunAdmission{SessionID: id, RunID: runID, Requested: mode}
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if successor != nil {
			r, found, err := childCommandResult(ctx, conn, *successor)
			if err != nil {
				return err
			}
			if !found || r.SessionID != id || r.RunID != "" {
				return ErrRunAdmission
			}
			a.RecoveryCommand = successor.CommandID
		}
		if err := bindPosture(ctx, conn, &a, parent, launchParent); err != nil {
			return err
		}
		if successor != nil && !a.FirstLaunch {
			return ErrRunAdmission
		}
		if successor != nil {
			if _, _, _, err := checkRecovery(ctx, conn, *successor); err != nil {
				return err
			}
		}
		return recordRunAdmission(ctx, conn, a)
	})
	if err != nil {
		return RunAdmission{}, err
	}
	return a, nil
}

func recordRunAdmission(ctx context.Context, conn *sql.Conn, a RunAdmission) error {
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO session_checkpoints(session_id,seq,at,reason,json)
		VALUES(?,(SELECT COALESCE(MAX(seq),-1)+1 FROM session_checkpoints WHERE session_id=?),?,'agent.admission',?)`, a.SessionID, a.SessionID, now(), string(raw))
	if err != nil {
		return err
	}
	return pruneCheckpoints(ctx, conn, a.SessionID)
}

func bindPosture(ctx context.Context, conn rowQuerier, a *RunAdmission, parent *RunAdmission, launchParent string) error {
	id, mode := a.SessionID, a.Requested
	previous, err := executedPosture(ctx, conn, id)
	if err != nil {
		return err
	}
	h, err := readChildLaunchState(ctx, conn, id)
	if err != nil {
		return err
	}
	if err := h.check(id, nil); err != nil {
		return err
	}
	marked, related, status := h.marked, h.parent, h.status
	if (h.replacement && h.successor == "") || h.successor != a.RecoveryCommand {
		return ErrRunAdmission
	}
	if h.first && (marked == "" || status != "created" || (parent == nil && launchParent == "")) {
		return ErrChildLaunchContract
	}
	a.FirstLaunch = h.first
	if err := checkChildRelation(marked, related, previous); err != nil {
		return err
	}
	if launchParent != "" && launchParent != related {
		return ErrRunAdmission
	}
	if related != "" {
		if err := checkParentSession(ctx, conn, related); err != nil {
			return err
		}
	}
	// Neither a relation nor a previous cognitive credential proves the original
	// denylist, deadline, remaining budget or execution grant. Do not silently
	// substitute host defaults, even when the parent is still running.
	if previous != nil && (marked != "" || previous.ParentID != "") {
		return ErrChildLaunchContract
	}
	if marked != "" && parent == nil && launchParent == "" {
		return ErrChildLaunchContract
	}
	if h.harness != "lcx" {
		if related != "" || parent != nil {
			return ErrRunAdmission
		}
		if mode == CognitionEnabled {
			return ErrRunCognitionDisabled
		}
		// External context belongs to the peer, regardless of project activation.
		// Explicit opt-out also bars later Host extraction from this source.
		a.Enabled, a.Requested = false, CognitionDisabled
		return nil
	}
	if parent != nil {
		if err := checkParentAdmission(ctx, conn, id, *parent); err != nil {
			return err
		}
		a.ParentID, a.ParentRun = parent.SessionID, parent.RunID
		if mode == CognitionInherit {
			mode = parent.Requested
		}
		a.Enabled, a.Requested, err = resumeCognition(ctx, conn, mode, *parent)
	} else if related != "" {
		// A host-approved proposal can narrow the parent's executed posture,
		// not replace it with today's global activation.
		ceiling, readErr := executedPosture(ctx, conn, related)
		if readErr != nil {
			return readErr
		}
		if ceiling == nil {
			ceiling = &RunAdmission{}
		}
		if previous != nil && !previous.Enabled {
			ceiling.Enabled = false
		}
		if previous != nil && previous.Requested == CognitionDisabled {
			ceiling.Requested = CognitionDisabled
		}
		a.Enabled, a.Requested, err = resumeCognition(ctx, conn, mode, *ceiling)
		if marked != "" {
			a.ParentID, a.ParentRun = related, ceiling.RunID
		}
	} else if previous != nil || status != "created" {
		if previous == nil {
			previous = &RunAdmission{} // pre-posture session: no evidence of an enabled ceiling
		}
		a.Enabled, a.Requested, err = resumeCognition(ctx, conn, mode, *previous)
	} else {
		// A dispatch mask may narrow persistent activation, but never turn it on.
		if mode == CognitionDisabled {
			var masked bool
			if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_tickets WHERE session_id=? AND state='preparing' AND cognition_mode='disabled')`, id).Scan(&masked); err != nil {
				return err
			}
			if masked {
				a.Enabled = false
				return nil
			}
		}
		a.Enabled, err = resolveCognition(ctx, conn, mode)
	}
	return err
}

// The newest executed start is protected by pruneCheckpoints. A later failed
// preparation is not an executed grant. Legacy start records prove no authority.
func executedPosture(ctx context.Context, q rowQuerier, id string) (*RunAdmission, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT json FROM session_checkpoints
		WHERE session_id=? AND reason='agent.start' ORDER BY seq DESC LIMIT 1`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cp struct {
		RunID     string        `json:"runId"`
		Admission *RunAdmission `json:"cognition"`
	}
	if err := json.Unmarshal([]byte(raw), &cp); err != nil {
		return nil, err
	}
	if cp.Admission == nil {
		return &RunAdmission{SessionID: id, RunID: cp.RunID}, nil
	}
	if cp.RunID == "" || cp.Admission.SessionID != id || cp.Admission.RunID != cp.RunID {
		return nil, ErrRunAdmission
	}
	return cp.Admission, nil
}

func resumeCognition(ctx context.Context, q rowQuerier, mode CognitionMode, previous RunAdmission) (bool, CognitionMode, error) {
	if mode == CognitionEnabled && !previous.Enabled {
		return false, mode, ErrRunCognitionDisabled
	}
	if mode == CognitionDisabled || previous.Requested == CognitionDisabled {
		return false, CognitionDisabled, nil
	}
	on, err := resolveCognition(ctx, q, mode)
	return on && previous.Enabled, mode, err
}

func checkParentSession(ctx context.Context, q rowQuerier, id string) error {
	var status string
	err := q.QueryRowContext(ctx, `SELECT status FROM sessions WHERE id=?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) || status == "closed" {
		return ErrRunAdmission
	}
	if err != nil {
		return err
	}
	if _, revoked, err := sessionFence(ctx, q, id); err != nil {
		return err
	} else if revoked {
		return ErrFenced
	}
	return nil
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
	h, err := readChildLaunchState(ctx, q, id)
	if err != nil {
		return err
	}
	if err := h.check(id, &a); err != nil {
		return err
	}
	if h.first != a.FirstLaunch || (a.FirstLaunch && (!h.attempt.Valid || h.status != "created")) {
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
	if a.ParentID != "" {
		var match bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_relations
			WHERE child_session_id=? AND parent_session_id=?)`, id, a.ParentID).Scan(&match); err != nil {
			return err
		}
		if !match {
			return ErrOrphanChild
		}
		return checkParentSession(ctx, q, a.ParentID)
	}
	return nil
}

// PreviewCognition reads activation and the session's and parent's executed ceilings
// in one SQLite snapshot. It describes the tool catalog, not permission to start a run.
func (s *Store) PreviewCognition(ctx context.Context, id string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	on, err := resolveCognition(ctx, tx, CognitionInherit)
	if err != nil || id == "" {
		return on, err
	}
	h, err := readChildLaunchState(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if h.harness != "lcx" || h.aborted || h.attempt.Valid {
		return false, nil
	}
	status, marked, related := h.status, h.marked, h.parent
	previous, err := executedPosture(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if err := checkChildRelation(marked, related, previous); err != nil {
		return false, err
	}
	if related != "" {
		if err := checkParentSession(ctx, tx, related); err != nil {
			return false, err
		}
		ceiling, err := executedPosture(ctx, tx, related)
		if err != nil {
			return false, err
		}
		if ceiling == nil || !ceiling.Enabled || ceiling.Requested == CognitionDisabled {
			return false, nil
		}
	}
	if !on {
		return false, nil
	}
	if previous != nil {
		return previous.Enabled && previous.Requested != CognitionDisabled, nil
	}
	return status == "created", nil
}

// runCognitionAllowed reads the newest executed Run's immutable flag, in the
// caller's transaction. Absence means legacy/host-only data and keeps the old
// behavior; an explicit false never becomes true after another process enables.
func runCognitionAllowed(ctx context.Context, q rowQuerier, id string) (bool, error) {
	var enabled bool
	err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT json_extract(json,'$.cognition.enabled')
		FROM session_checkpoints WHERE session_id=? AND reason='agent.start'
		ORDER BY seq DESC LIMIT 1),`+legacyCognitionSQL+`)`, id, id).Scan(&enabled)
	return enabled, err
}

// A missing checkpoint preserves legacy authority only for native sessions.
// In particular, the first user message of a draft external session is not a source.
const legacyCognitionSQL = `NOT EXISTS (SELECT 1 FROM sessions WHERE id=? AND harness <> 'lcx')`

// contextExperienceCognitionAllowed is specific to the explicit Host 16b
// observation. Unlike legacy terminal recovery, a missing executed posture
// proves no authority. The caller pins this check and the page in one snapshot.
func contextExperienceCognitionAllowed(ctx context.Context, q rowQuerier, id string) (bool, error) {
	h, err := readChildLaunchState(ctx, q, id)
	if err != nil {
		return false, err
	}
	own, err := executedPosture(ctx, q, id)
	if err != nil {
		return false, err
	}
	if err := checkChildRelation(h.marked, h.parent, own); err != nil {
		return false, err
	}
	if h.aborted || h.attempt.Valid || !enabledContextExperiencePosture(own) {
		return false, nil
	}
	if h.parent == "" {
		return true, nil
	}
	if err := checkParentSession(ctx, q, h.parent); err != nil {
		return false, err
	}
	parent, err := executedPosture(ctx, q, h.parent)
	return enabledContextExperiencePosture(parent), err
}

func enabledContextExperiencePosture(a *RunAdmission) bool {
	return a != nil && a.RunID != "" && a.Enabled &&
		(a.Requested == CognitionEnabled || a.Requested == CognitionInherit)
}

// RunCognitionAllowed is also used by terminal recovery, which has no in-memory
// credential after a restart. It does not activate cognition or mutate a Run.
func (s *Store) RunCognitionAllowed(ctx context.Context, id string) (bool, error) {
	return runCognitionAllowed(ctx, s.db, id)
}

// ChildCognitionCeiling requires an executed parent admission. The compatibility
// default for reading legacy records is not a grant to a new child.
func (s *Store) ChildCognitionCeiling(ctx context.Context, parent string) (bool, error) {
	a, err := executedPosture(ctx, s.db, parent)
	return a != nil && a.Enabled && a.Requested != CognitionDisabled, err
}

func requireRunCognition(ctx context.Context, q rowQuerier, id string) error {
	// Host APIs deliberately create cognition from ordinary historical records,
	// including Runs that predate persistent activation. Only explicit opt-out
	// forbids using the Run's data as an origin; automatic source recording uses
	// the resolved flag for both explicit disabled and inherit-off.
	var on bool
	err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT json_extract(json,'$.cognition.requested')!='disabled'
		FROM session_checkpoints WHERE session_id=? AND reason='agent.start'
		ORDER BY seq DESC LIMIT 1),`+legacyCognitionSQL+`)`, id, id).Scan(&on)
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
