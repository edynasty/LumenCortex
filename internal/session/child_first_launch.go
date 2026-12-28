package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrChildLaunchUnsettled is not an Abort or a started Run. Its binding and
// recovery command remain attributed to the original unstarted session.
var ErrChildLaunchUnsettled = fmt.Errorf("%w: first child launch is unsettled; inspect the retained session before disposition", ErrChildLaunchContract)

type childLaunchState struct {
	marked, parent, status, harness string
	aborted, first, replacement     bool
	successor                       string
	attempt                         sql.NullString
}

// An unresolved admission at epoch zero is a fence for native execution
// reservations and recovery successors, including admissions written before
// the FirstLaunch credential was introduced. A committed BeginRun changes the
// epoch in the same transaction as its start checkpoint and command result.
func readChildLaunchState(ctx context.Context, q rowQuerier, id string) (childLaunchState, error) {
	var h childLaunchState
	err := q.QueryRowContext(ctx, `SELECT
		COALESCE(json_extract(s.metadata_json,'$.subagent.parentSessionId'),''),
		COALESCE(r.parent_session_id,''), s.status, s.harness,
		json_type(s.metadata_json,'$.subagent.launchAbort') IS NOT NULL
			OR EXISTS(SELECT 1 FROM session_checkpoints WHERE session_id=s.id AND reason=?),
		s.run_epoch=0 AND s.contract_version>0 AND (COALESCE(json_extract(s.contract_json,'$.kind'),'')='execution'
			OR c.command_id IS NOT NULL OR json_type(s.metadata_json,'$.subagent.supersedes') IS NOT NULL),
		s.run_epoch=0 AND json_type(s.metadata_json,'$.subagent.supersedes') IS NOT NULL,
		COALESCE(c.command_id,''),
		CASE WHEN s.run_epoch=0 AND s.contract_version>0 AND (COALESCE(json_extract(s.contract_json,'$.kind'),'')='execution'
			OR c.command_id IS NOT NULL OR json_type(s.metadata_json,'$.subagent.supersedes') IS NOT NULL)
			THEN (SELECT COALESCE(json_extract(json,'$.runId'),'') FROM session_checkpoints
				WHERE session_id=s.id AND reason='agent.admission' ORDER BY seq DESC LIMIT 1)
		END
		FROM sessions s LEFT JOIN session_relations r ON r.child_session_id=s.id
		LEFT JOIN child_recovery_commands c ON c.result_session=s.id AND c.action IN ('restart','re-explore') AND c.result_run=''
		WHERE s.id=?`, CheckpointChildLaunchAborted, id).Scan(&h.marked, &h.parent, &h.status, &h.harness, &h.aborted, &h.first, &h.replacement, &h.successor, &h.attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return childLaunchState{}, ErrNotFound
	}
	return h, err
}

func (h childLaunchState) check(id string, a *RunAdmission) error {
	if h.aborted {
		return ErrChildLaunchAborted
	}
	if h.attempt.Valid && (a == nil || !a.FirstLaunch || a.SessionID != id || a.RunID != h.attempt.String || a.RecoveryCommand != h.successor) {
		return ErrChildLaunchUnsettled
	}
	return nil
}

// CheckChildLaunch denies operational use of an aborted or unsettled child.
// Only that attempt's Run owner may resolve its binding while preparing it.
func (s *Store) CheckChildLaunch(ctx context.Context, id string, a *RunAdmission) error {
	return checkChildLaunch(ctx, s.db, id, a)
}

func checkChildLaunch(ctx context.Context, q rowQuerier, id string, a *RunAdmission) error {
	h, err := readChildLaunchState(ctx, q, id)
	if err != nil {
		return err
	}
	return h.check(id, a)
}

// ReleaseFirstChildLaunch is only for a proven retryable failure before Run
// preparation can have effects. The caller still holds the child Run lock.
func (s *Store) ReleaseFirstChildLaunch(ctx context.Context, a RunAdmission) error {
	if !a.FirstLaunch {
		return ErrRunAdmission
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := checkRunAdmission(ctx, conn, a.SessionID, a.RunID, a); err != nil {
			return err
		}
		// Keep the sequence allocated even when this attempt never reached preparation.
		r, err := conn.ExecContext(ctx, `UPDATE session_checkpoints SET reason='agent.admission_released' WHERE session_id=? AND seq=(
			SELECT MAX(seq) FROM session_checkpoints WHERE session_id=? AND reason='agent.admission')`, a.SessionID, a.SessionID)
		if err != nil {
			return err
		}
		return requireOne(r, a.SessionID)
	})
}
