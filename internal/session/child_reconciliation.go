package session

import (
	"context"
	"database/sql"
)

// ChildReconciliation reports what reconciling one native child found and did. Every decision is advisory at commit:
// reconciled means the database residue is classified, never that the child may execute again.
type ChildReconciliation struct {
	SessionID         string `json:"sessionId"`
	RunID             string `json:"runId"`
	RunEpoch          int64  `json:"runEpoch"`
	Status            string `json:"status"`
	Decision          string `json:"decision"`
	AppendedToolRows  int    `json:"appendedToolRows"`
	UnknownRequests   int    `json:"unknownRequests"`
	UnknownExecutions int    `json:"unknownExecutions"`
}

const (
	ChildReconciled      = "reconciled"
	ChildNeedsInspection = "needs_inspection"
	ChildNeedsRepair     = "needs_repair"
	ChildNotInterrupted  = "not_interrupted"
)

// ReconcileNativeChild classifies the database residue of one native child of parentID and settles it in one write
// transaction. It is advisory: reconciled classifies residue only and is not permission to start another Run. It executes
// nothing, sends nothing and cancels no job; a child with a queued, running or unknown job needs repair.
func (s *Store) ReconcileNativeChild(ctx context.Context, parentID, id string) (ChildReconciliation, error) {
	if err := checkID("parent session id", parentID); err != nil {
		return ChildReconciliation{}, err
	}
	if err := checkID("child session id", id); err != nil {
		return ChildReconciliation{}, err
	}
	var out ChildReconciliation
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		state, err := nativeChildState(ctx, conn, parentID, id)
		if err != nil {
			return err
		}
		out = state
		if (out.Status != "interrupted" && out.Status != "running") || out.RunEpoch <= 0 || out.RunID == "" {
			out.Decision = ChildNotInterrupted
			return nil
		}
		unresolved, err := hasUnsettledChildJobs(ctx, conn, id)
		if err != nil {
			return err
		}
		if unresolved {
			out.Decision = ChildNeedsRepair
			return nil
		}
		n, err := reconcileIn(ctx, conn, id)
		if err != nil {
			return err
		}
		out.AppendedToolRows = n
		if err := conn.QueryRowContext(ctx, `
			SELECT s.status,
			       (SELECT count(*) FROM request_envelopes WHERE session_id = s.id AND state = 'unknown'),
			       (SELECT count(*) FROM derived_origins WHERE session_id = s.id AND kind = 'execution' AND outcome = 'outcome_unknown')
			FROM sessions s WHERE s.id = ?`, id).
			Scan(&out.Status, &out.UnknownRequests, &out.UnknownExecutions); err != nil {
			return err
		}
		out.Decision = ChildReconciled
		if out.UnknownExecutions > 0 {
			out.Decision = ChildNeedsInspection
		}
		return nil
	})
	if err != nil {
		return ChildReconciliation{}, err
	}
	return out, nil
}

// nativeChildState reads one native child of parentID on q: its parent, fence, launch contract, marker and durable phase.
// It changes nothing and returns a zero value on any refusal.
func nativeChildState(ctx context.Context, q rowQuerier, parentID, id string) (ChildReconciliation, error) {
	if err := checkID("parent session id", parentID); err != nil {
		return ChildReconciliation{}, err
	}
	if err := checkID("child session id", id); err != nil {
		return ChildReconciliation{}, err
	}
	if err := checkParentSession(ctx, q, parentID); err != nil {
		return ChildReconciliation{}, err
	}
	if _, fenced, err := sessionFence(ctx, q, id); err != nil {
		return ChildReconciliation{}, err
	} else if fenced {
		return ChildReconciliation{}, ErrFenced
	}
	c, err := childLaunch(ctx, q, id)
	if err != nil {
		return ChildReconciliation{}, err
	}
	if c == nil || c.ParentID != parentID || c.RouteDigest == "" {
		return ChildReconciliation{}, ErrChildLaunchContract
	}
	var out ChildReconciliation
	var marker string
	if err := q.QueryRowContext(ctx, `SELECT status, current_run_id, run_epoch, COALESCE(json_extract(metadata_json, '$.subagent.parentSessionId'), '') FROM sessions WHERE id = ?`, id).
		Scan(&out.Status, &out.RunID, &out.RunEpoch, &marker); err != nil {
		return ChildReconciliation{}, err
	}
	if marker != parentID || parentID == id {
		return ChildReconciliation{}, ErrChildLaunchContract
	}
	out.SessionID = id
	return out, nil
}

// hasUnsettledChildJobs reports whether a child still owns a queued, running or unknown job.
func hasUnsettledChildJobs(ctx context.Context, q rowQuerier, id string) (bool, error) {
	if err := checkSessionJobStates(ctx, q, id); err != nil {
		return false, err
	}
	var found bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE session_id = ? AND state IN ('queued','running','outcome_unknown'))`, id).Scan(&found)
	return found, err
}
