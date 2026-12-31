package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/protocol"
)

// Reconcile cause written when a row still says "running" while its run lock is free.
const (
	KindStaleRunRecovered = "stale_run_recovered"
	staleRunMessage       = "previous process ended while the agent run was active"

	// InterruptedToolResult is the content of the tool row Reconcile appends for a
	// call whose result was never saved.
	InterruptedToolResult = "run ended before the tool result was saved; re-check workspace state before repeating side effects"
)

// Reconcile repairs the crash and cancel residue of a session. The caller holds
// the session's run lock. A clean tail needs only a read snapshot. Otherwise,
// after rechecking the run and transcript tip in one write transaction, it:
//
//   - closes a tail gap: the newest assistant row with tool calls, followed only
//     by tool rows, gets a runtime tool row (origin tool_interrupted) for every
//     call that has no result;
//   - changes a session that still says "running" to interrupted/stale_run_recovered.
//     Any other status and its cause are kept.
//   - settles the provenance residue of the crash (ADR-0018): a request envelope that is still
//     'admitted' becomes 'unknown' (it may have reached the provider; it is never resent and never
//     becomes failed), and an execution that is still 'admitted', so has no post record, becomes
//     'outcome_unknown' with lineage_complete = 0. Rows already in a terminal state are not touched,
//     so a second Reconcile changes nothing, and no tool is executed again.
//
// A gap followed by any non-tool row is not repairable: a result appended after
// that row would be an orphan. It is left alone.
//
// It returns the number of tool rows appended.
func (s *Store) Reconcile(ctx context.Context, sessionID string) (int, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	plan, err := readReconcilePlan(ctx, tx, sessionID)
	if err != nil {
		return 0, err
	}
	if plan.head.status != "running" && len(plan.results) == 0 {
		needed, err := s.needsProvenanceRepair(ctx, tx, sessionID)
		if err != nil || !needed {
			return 0, err
		}
	}
	// Release the snapshot before asking for the writer, even with a one-connection pool.
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return s.commitReconcile(ctx, sessionID, plan)
}

type reconcileHead struct {
	createdAt, status, runID string
	epoch, seq               int64
}

type reconcilePlan struct {
	head    reconcileHead
	results []string // encoded interrupted results, in the assistant's call order
}

func readReconcileHead(ctx context.Context, q rowQuerier, sessionID string) (reconcileHead, error) {
	var h reconcileHead
	err := q.QueryRowContext(ctx, `SELECT created_at, status, current_run_id, run_epoch,
		COALESCE((SELECT MAX(seq) FROM session_messages WHERE session_id = s.id), -1)
		FROM sessions s WHERE id = ?`, sessionID).Scan(&h.createdAt, &h.status, &h.runID, &h.epoch, &h.seq)
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	return h, err
}

const reconcileBatchSize = 32

// Walk only the contiguous tool suffix and its first non-tool predecessor. The
// role column is authoritative, including on legacy rows with no role in JSON.
// Never fetch display thoughts or tool output into recovery. Decode the one
// assistant in Go: a valid stored argument can exceed SQLite's JSON depth.
func readReconcilePlan(ctx context.Context, q interface {
	rowQuerier
	rowsQuerier
}, sessionID string) (reconcilePlan, error) {
	head, err := readReconcileHead(ctx, q, sessionID)
	plan := reconcilePlan{head: head}
	if err != nil {
		return plan, err
	}
	answered := make(map[string]bool)
	for through := head.seq; through >= 0; {
		rows, err := q.QueryContext(ctx, `SELECT seq, role, CASE role
			WHEN 'tool' THEN json -> '$.tool_call_id'
			WHEN 'assistant' THEN json END
			FROM session_messages WHERE session_id = ? AND seq <= ? ORDER BY seq DESC LIMIT ?`,
			sessionID, through, reconcileBatchSize)
		if err != nil {
			return plan, err
		}
		n := 0
		for rows.Next() {
			var seq int64
			var role string
			var raw []byte
			if err := rows.Scan(&seq, &role, &raw); err != nil {
				rows.Close()
				return plan, err
			}
			if role != "tool" {
				if err := rows.Close(); err != nil {
					return plan, err
				}
				if role == "assistant" && raw != nil {
					plan.results, err = interruptedResults(raw, answered)
				}
				return plan, err
			}
			var id string
			if raw != nil {
				if err := json.Unmarshal(raw, &id); err != nil {
					rows.Close()
					return plan, err
				}
			}
			answered[id] = true
			through = seq - 1
			n++
		}
		if err := rows.Err(); err != nil {
			return plan, err
		}
		if n < reconcileBatchSize {
			break
		}
	}
	return plan, nil
}

func interruptedResults(raw []byte, answered map[string]bool) ([]string, error) {
	var answer struct {
		Calls []struct{ ID, Name string } `json:"tool_calls"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, err
	}
	var results []string
	for _, call := range answer.Calls {
		if answered[call.ID] {
			continue
		}
		body, err := json.Marshal(protocol.Message{
			Role: "tool", ToolCallID: call.ID, Name: call.Name,
			Content: InterruptedToolResult, Origin: protocol.OriginToolInterrupted,
		})
		if err != nil {
			return nil, err
		}
		results = append(results, string(body))
	}
	return results, nil
}

// An admitted title can outlive its run. Recheck its lock in reconcileProvenance
// if another repair is needed or the admission looked abandoned in the snapshot.
func (s *Store) needsProvenanceRepair(ctx context.Context, q rowQuerier, sessionID string) (bool, error) {
	var pending, title bool
	err := q.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM request_envelopes WHERE session_id = ?1 AND state = 'admitted' AND purpose <> ?2)
		OR EXISTS(SELECT 1 FROM derived_origins INDEXED BY idx_execution_unsettled
			WHERE session_id = ?1 AND kind = 'execution' AND outcome = 'admitted')
		OR EXISTS(SELECT 1 FROM task_state_inbox WHERE session_id = ?1 AND `+residualFailedNoticeAck+`),
		EXISTS(SELECT 1 FROM request_envelopes WHERE session_id = ?1 AND state = 'admitted' AND purpose = ?2)`,
		sessionID, PurposeTitle).Scan(&pending, &title)
	if err != nil || pending || !title {
		return pending, err
	}
	live, err := runlock.ExclusiveHeld(s.titleLockDir(), sessionID)
	return !live, err
}

func (s *Store) commitReconcile(ctx context.Context, sessionID string, plan reconcilePlan) (int, error) {
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		head, err := readReconcileHead(ctx, conn, sessionID)
		if err != nil {
			return err
		}
		// Never re-plan against a successor under the old caller's authority.
		if head != plan.head {
			return ErrRunSuperseded
		}
		return s.applyReconcile(ctx, conn, sessionID, plan)
	})
	if err != nil {
		return 0, err
	}
	return len(plan.results), nil
}

// Open and native child reconciliation already hold the writer while checking jobs.
func (s *Store) reconcileIn(ctx context.Context, conn *sql.Conn, sessionID string) (int, error) {
	plan, err := readReconcilePlan(ctx, conn, sessionID)
	if err != nil {
		return 0, err
	}
	if err := s.applyReconcile(ctx, conn, sessionID, plan); err != nil {
		return 0, err
	}
	return len(plan.results), nil
}

func (s *Store) applyReconcile(ctx context.Context, conn *sql.Conn, sessionID string, plan reconcilePlan) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i, body := range plan.results {
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, 'tool', ?)`,
			sessionID, plan.head.seq+1+int64(i), body); err != nil {
			return err
		}
	}
	if err := s.reconcileProvenance(ctx, conn, sessionID, now); err != nil {
		return err
	}
	if plan.head.status == "running" {
		cause, err := json.Marshal(map[string]any{"kind": KindStaleRunRecovered, "message": staleRunMessage, "at": now})
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx,
			`UPDATE sessions SET status = 'interrupted', error_json = ?, updated_at = ? WHERE id = ?`,
			string(cause), now, sessionID)
		return err
	}
	if len(plan.results) > 0 {
		_, err := conn.ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE id = ?`, now, sessionID)
		return err
	}
	return nil
}

// ReconcileOnOpen settles an abandoned running session when an Engine opens. A native child with an unresolved job is
// left untouched: a live owner may still hold it, and the explicit path reports it for repair instead.
func (s *Store) ReconcileOnOpen(ctx context.Context, id string) error {
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		var status string
		var native bool
		err := conn.QueryRowContext(ctx, `SELECT status, contract_version <> 0 OR COALESCE(json_extract(metadata_json, '$.subagent.parentSessionId'), '') <> '' FROM sessions WHERE id = ?`, id).Scan(&status, &native)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "running" {
			return nil
		}
		if native {
			blocked, err := hasUnsettledChildJobs(ctx, conn, id)
			// Leave this child alone, as for an unresolved live job. An explicit
			// reconciliation or Start reports its damaged row, without preventing
			// the Engine from opening unrelated sessions.
			var corrupt invalidJobState
			if errors.As(err, &corrupt) {
				return nil
			}
			if err != nil || blocked {
				return err
			}
		}
		_, err = s.reconcileIn(ctx, conn, id)
		return err
	})
}

// RunningSessionInfo is one session whose durable status is "running".
type RunningSessionInfo struct {
	ID           string
	CurrentRunID string
	RunEpoch     int64
}

// RunningSessionIDs lists the sessions whose durable status is "running".
func (s *Store) RunningSessionIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM sessions WHERE status = 'running' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RunningSessions returns up to limit sessions whose durable status is "running", ordered newest
// first, and whether more running sessions exist beyond limit.
func (s *Store) RunningSessions(ctx context.Context, limit int) ([]RunningSessionInfo, bool, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, COALESCE(current_run_id, ''), run_epoch
FROM sessions
WHERE status = 'running'
ORDER BY updated_at DESC, id DESC
LIMIT ?
`, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]RunningSessionInfo, 0, limit)
	hasMore := false
	for rows.Next() {
		if len(out) == limit {
			hasMore = true
			break
		}
		var r RunningSessionInfo
		if err := rows.Scan(&r.ID, &r.CurrentRunID, &r.RunEpoch); err != nil {
			return nil, false, err
		}
		out = append(out, r)
	}
	return out, hasMore, rows.Err()
}

// CreateWithMessage inserts the session and its first transcript row in one
// transaction.
func (s *Store) CreateWithMessage(ctx context.Context, v Session, first protocol.Message) error {
	return s.createWithMessage(ctx, v, first, nil)
}

// CreateChildWithMessage is CreateWithMessage for a child session and its relation to its parent, in one write
// transaction: the child row, its first row and the edge commit together or not at all. The parent must exist and not be
// fenced at write time; otherwise ErrNotFound or ErrFenced is returned and nothing is written.
func (s *Store) CreateChildWithMessage(ctx context.Context, v Session, first protocol.Message, relation Relation) error {
	if err := checkID("parent session id", relation.ParentSessionID); err != nil {
		return err
	}
	if err := checkID("child session id", relation.ChildSessionID); err != nil {
		return err
	}
	if relation.ChildSessionID != v.ID {
		return invalid("the relation's child %s is not the created session %s", relation.ChildSessionID, v.ID)
	}
	if relation.ParentSessionID == relation.ChildSessionID {
		return invalid("session cannot be related to itself")
	}
	return s.createWithMessage(ctx, v, first, &relation)
}

// createWithMessage is the shared creation: the row, its first message and, when relation is non-nil, its edge.
func (s *Store) createWithMessage(ctx context.Context, v Session, first protocol.Message, relation *Relation) error {
	raw, err := json.Marshal(first)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if relation != nil {
			if err := sessionExists(ctx, conn, relation.ParentSessionID); err != nil {
				return err
			}
			if _, fenced, err := sessionFence(ctx, conn, relation.ParentSessionID); err != nil {
				return err
			} else if fenced {
				return fmt.Errorf("%w: parent %s", ErrFenced, relation.ParentSessionID)
			}
			if relation.SpawnRef != nil {
				bound, err := bindSpawnRef(ctx, conn, *relation)
				if err != nil {
					return err
				}
				relation = &bound
			}
		}
		if err := insertSession(ctx, conn, v); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, ?, ?)`,
			v.ID, first.Role, string(raw)); err != nil {
			return err
		}
		if relation != nil {
			if err := addRelation(ctx, conn, *relation); err != nil {
				return err
			}
			if relation.Launch != nil {
				return saveChildLaunch(ctx, conn, v.ID, *relation)
			}
		}
		return nil
	})
}

// CreateDerivedSession is CreateWithMessage for a first row Core composed from other sessions'
// content: in the same write transaction it records that row as derived from each of sources (one
// message edge per source, as of the source's newest seq), so a revocation of a source reaches the new
// session (revocationReach) and fences its copy. A source fenced or deleted since the caller read it
// refuses the creation with ErrFenced or ErrNotFound; nothing is written.
func (s *Store) CreateDerivedSession(ctx context.Context, v Session, first protocol.Message, sources []string) error {
	if len(sources) > MaxEdgesPerCommit {
		return invalid("a derived session cites at most %d sources", MaxEdgesPerCommit)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		edges := make([]DerivedEdge, 0, len(sources))
		for _, id := range sources {
			if err := sessionExists(ctx, conn, id); err != nil {
				return err
			}
			if _, fenced, err := sessionFence(ctx, conn, id); err != nil {
				return err
			} else if fenced {
				return fmt.Errorf("%w: source %s", ErrFenced, id)
			}
			var seq int64
			if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM session_messages WHERE session_id = ?`, id).Scan(&seq); err != nil {
				return err
			}
			edges = append(edges, DerivedEdge{
				Kind: "message", TargetRef: fmt.Sprintf("message:%s:0", v.ID), SourceKind: SourceSession, SourceRef: id,
				OriginClass: OriginAgentGen, DerivedFrom: fmt.Sprintf("session:%s@%d", id, seq), LineageComplete: true,
			})
		}
		for _, e := range edges {
			if err := e.validate(); err != nil {
				return err
			}
		}
		if err := insertSession(ctx, conn, v); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, ?, ?)`,
			v.ID, first.Role, string(raw)); err != nil {
			return err
		}
		return insertEdges(ctx, conn, v.ID, "", "", edges)
	})
}

// Delete removes the sessions in one transaction; their messages, steps, relations
// and checkpoints follow by cascade. The first id is the session being deleted: it
// must exist (else ErrNotFound); the rest are descendants deleted with it. The caller
// holds the run lock of every id.
func (s *Store) Delete(ctx context.Context, sessionIDs ...string) error {
	if len(sessionIDs) == 0 {
		return ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range sessionIDs {
		result, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 && i == 0 {
			return ErrNotFound
		}
	}
	return s.commitWrite(tx)
}

func (s *Store) titleLockDir() string { return filepath.Join(filepath.Dir(s.path), "titles") }

// AcquireTitle marks a detached request as live independently of the main run
// lock. A successor may start immediately, even from another Engine.
func (s *Store) AcquireTitle(id string) (*runlock.Lock, error) {
	return runlock.TryAcquire(s.titleLockDir(), id)
}

// RemoveTitleLock drops the diagnostic lock file after session deletion.
func (s *Store) RemoveTitleLock(id string) { _ = runlock.Remove(s.titleLockDir(), id) }

// A crashed title provider loses its lock, so Reconcile settles its envelope
// as unknown just like an abandoned main request. Never wait on a live title.
func (s *Store) reconcileProvenance(ctx context.Context, conn *sql.Conn, sessionID, at string) error {
	var live bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes WHERE session_id = ? AND state = 'admitted' AND purpose = ?)`, sessionID, PurposeTitle).Scan(&live); err != nil {
		return err
	}
	if live {
		var err error
		live, err = runlock.ExclusiveHeld(s.titleLockDir(), sessionID)
		if err != nil {
			return err
		}
	}
	if _, err := conn.ExecContext(ctx,
		`UPDATE request_envelopes SET state = 'unknown', reason = ?, updated_at = ? WHERE session_id = ? AND state = 'admitted' AND NOT (? AND purpose = ?)`,
		ReasonRestartNoAnswer, at, sessionID, live, PurposeTitle); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx,
		`UPDATE derived_origins INDEXED BY idx_execution_unsettled SET outcome = 'outcome_unknown', lineage_complete = 0, updated_at = ?
		 WHERE session_id = ? AND kind = 'execution' AND outcome = 'admitted'`, at, sessionID); err != nil {
		return err
	}
	return clearResidualFailedNoticeAcks(ctx, conn, sessionID)
}
