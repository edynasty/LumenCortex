package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// ErrValidityChanged asks the loop to omit an optional observation. It must never send a previously
// read snapshot through a revocation, including one that has not yet reached the parent.
var ErrValidityChanged = errors.New("validity observation crossed a fence")

// A join cites a child even when the transcript no longer does. Put its reverse edge in the same
// writer as the envelope. The target is the request, not a transcript seq or a terminal notification.
func admitValidity(ctx context.Context, conn *sql.Conn, a RequestAdmission, env *RequestEnvelope) error {
	if a.Purpose != PurposeMain || len(a.Refs) > MaxEnvelopeRefs {
		return invalid("incomplete validity projection")
	}
	var fence int64
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM source_fences`).Scan(&fence); err != nil {
		return err
	}
	if fence != *a.ValidityFence {
		return ErrValidityChanged
	}
	if err := admitLight(ctx, conn, a); err != nil {
		return err
	}
	var edges []DerivedEdge
	for _, ref := range a.Refs {
		child, ok := strings.CutPrefix(ref, "v:session:")
		if !ok {
			continue
		}
		id, _, ok := strings.Cut(child, "@")
		if !ok || id == a.SessionID || checkID("child", id) != nil || len(edges) == MaxEdgesPerCommit {
			return invalid("invalid validity source")
		}
		if fenced, err := sourceFenced(ctx, conn, SourceSession, id); err != nil {
			return err
		} else if fenced {
			return ErrValidityChanged
		}
		edges = append(edges, DerivedEdge{Kind: "artifact", TargetRef: "view:" + a.RequestID, SourceKind: SourceSession,
			SourceRef: id, OriginClass: OriginHostCheck, DerivedFrom: "session:" + child, LineageComplete: true})
	}
	if len(edges) == 0 {
		return nil
	}
	if err := insertEdges(ctx, conn, a.SessionID, a.RunID, "", edges); err != nil {
		return err
	}
	// insertEdges inherits the source request's lineage, including missing pre-provenance history.
	var incomplete bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM derived_origins WHERE
		session_id=? AND kind='artifact' AND target_ref=? AND lineage_complete=0)`, a.SessionID, "view:"+a.RequestID).Scan(&incomplete); err != nil {
		return err
	}
	env.LineageComplete = env.LineageComplete && !incomplete
	return nil
}

// Product identifies a terminal execution child at one transcript and run frontier. Never read a
// child's final response, goal or relation metadata to produce a request observation.
type Product struct {
	ID, Status  string
	Epoch, Last int64
}

// RecentProducts bounds both memory and git fanout. Filter before LIMIT: even displacing another
// child from the page would reveal a withdrawal.
func (s *Store) RecentProducts(ctx context.Context, id string) ([]Product, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.status, s.run_epoch,
		(SELECT COALESCE(MAX(seq), -1) FROM session_messages WHERE session_id=s.id)
		FROM session_relations r JOIN sessions s ON s.id=r.child_session_id
		WHERE r.parent_session_id=? AND r.kind='execution' AND s.status IN ('completed','failed','interrupted','waiting_gate')
		AND NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=s.id)
		AND NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref='session:'||s.id)
		ORDER BY r.created_at DESC, s.id LIMIT 4`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var products []Product
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.ID, &p.Status, &p.Epoch, &p.Last); err != nil {
			return nil, err
		}
		products = append(products, p)
	}
	return products, rows.Err()
}

// EndedEvals is how many of the session's check results have ended their episode. A result still open
// decides nothing and an ended one never changes, so results decide the same while the count stands.
func (s *Store) EndedEvals(ctx context.Context, sessionID string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM eval_results
		WHERE session_id = ? AND COALESCE(episode_status, '') <> 'open'`, sessionID).Scan(&n)
	return n, err
}

// FenceCursor moves when any source is fenced. Fences are never lifted.
func (s *Store) FenceCursor(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM source_fences`).Scan(&id)
	return id, err
}

// SourceFenced reports whether an edge may no longer cite the source: SessionWithdrawn for a session,
// or a fence on the source itself.
func (s *Store) SourceFenced(ctx context.Context, kind, ref string) (bool, error) {
	return sourceFenced(ctx, s.db, kind, ref)
}

// FencedUnitNames finds withdrawn sources of work unit names, including versions before a later
// model update. Each update derives its own text from a new request but keeps the original id.
func (s *Store) FencedUnitNames(ctx context.Context, sessionID string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.target_ref FROM derived_origins d
		JOIN source_fences f ON f.scope_kind = 'source' AND f.scope_ref = d.source_kind || ':' || d.source_ref
		WHERE d.session_id = ? AND d.kind = 'message' AND d.target_ref GLOB 'ts:unit:*@sha256:*'`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[string]bool)
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, err
		}
		ids[ref[len("ts:unit:"):strings.LastIndex(ref, "@sha256:")]] = true
	}
	return ids, rows.Err()
}

// NewestDecidedEvalResult is DecidingEvalResult at any fingerprint and approval: the newest result of
// the check that decided it when it was recorded, or with passed the newest one that passed. It says
// what was once established, never what holds now.
func (s *Store) NewestDecidedEvalResult(ctx context.Context, sessionID, checkID string, passed bool) (*EvalRow, error) {
	query := `SELECT ` + evalColumns + ` FROM eval_results
		WHERE session_id = ? AND check_id = ? AND (provenance = 'runtime' OR provenance GLOB 'human:?*') AND episode_status = 'closed'`
	if passed {
		query += ` AND status = 'passed'`
	}
	return s.oneEvalRow(ctx, query+` ORDER BY seq DESC LIMIT 1`, sessionID, checkID)
}

// EvalResultsBySeq returns the session's results with the given seqs, in seq order. A seq it does not
// hold is left out.
func (s *Store) EvalResultsBySeq(ctx context.Context, sessionID string, seqs []int64) ([]EvalRow, error) {
	if len(seqs) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(seqs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+evalColumns+` FROM eval_results
		WHERE session_id = ? AND seq IN (SELECT value FROM json_each(?)) ORDER BY seq`, sessionID, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EvalRow
	for rows.Next() {
		row, err := scanEvalRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// EffectsPending is the UnknownEffectAt of a session with work that has not settled.
const EffectsPending = 1<<63 - 1

// UnknownEffectAt is when the session last finished something whose effect its files need not show, in
// Unix milliseconds: a tool execution, a background job or an eval cell. Only a file tool whose targets
// were read whole before and after has a known effect. A shell command never has: a mode, a process or a
// service it changed is in no snapshot. Settled local lookups, probes and working-notebook operations
// do not affect the workspace; a pending, interrupted or contradictory record stays unknown.
// Of a cell only its event is recorded, so where events were
// pruned one may have run until the oldest event left. It is EffectsPending while such work runs, 0 for
// none.
func (s *Store) UnknownEffectAt(ctx context.Context, sessionID string) (int64, error) {
	var pending bool
	var at sql.NullInt64
	// Hosts run shells and cells without an agent execution row. Count starts minus finishes
	// backwards: an unmatched finish at the retention boundary cannot cancel a later start.
	err := s.db.QueryRowContext(ctx, `WITH host_work AS (
		SELECT json_extract(event_json, '$.at') AS at,
			SUM(CASE WHEN type IN ('tool.start', 'eval.execution_started') THEN 1 ELSE -1 END)
			OVER (PARTITION BY type LIKE 'eval.%', json_extract(event_json, '$.data.sessionId'),
				json_extract(event_json, '$.data.cellId') ORDER BY cursor DESC) > 0 AS pending
		FROM runtime_events WHERE session_id = ?1 AND (
			(type IN ('tool.start', 'tool.end') AND json_extract(event_json, '$.data.name') = 'shell'
				AND json_extract(event_json, '$.data.denied') IS NULL AND json_extract(event_json, '$.correlationId') IS NULL) OR
			type IN ('eval.execution_started', 'eval.execution_completed', 'eval.execution_failed',
				'eval.execution_cancelled', 'eval.timeout', 'eval.worker_crashed')))
		SELECT COALESCE(MAX(pending), 0), CAST(ROUND(MAX(unixepoch(at, 'subsec')) * 1000) AS INTEGER) FROM (
			SELECT outcome = 'admitted' AS pending, updated_at AS at FROM derived_origins ex
				WHERE session_id = ?1 AND kind = 'execution' AND NOT (outcome IN ('completed', 'failed') AND COALESCE(coverage, '') = 'complete'
					AND ((COALESCE(post_ref, '') GLOB 'files:*' AND post_ref NOT GLOB '*;cm=unknown') OR
						(COALESCE(tool_name, '') IN ('search_text', 'find_files', 'read_file', 'list_dir', 'notebook_list', 'notebook_read', 'notebook_update', 'probe')
						 AND pre_ref IS NULL AND pre_unavailable = 0 AND post_ref IS NULL
						 AND NOT EXISTS (SELECT 1 FROM derived_origins f WHERE f.execution_id = ex.execution_id
							AND f.session_id = ex.session_id AND f.kind = 'file'))))
			UNION ALL SELECT state IN ('queued', 'running'), COALESCE(finished_at, created_at) FROM jobs WHERE session_id = ?1
			UNION ALL SELECT pending, at FROM host_work
			UNION ALL SELECT 0, json_extract(event_json, '$.at') FROM runtime_events
				WHERE session_id = ?1 AND (type = 'job.state' OR (type = 'tool.end'
					AND json_extract(event_json, '$.data.name') = 'eval' AND json_extract(event_json, '$.data.denied') IS NOT 1))
			UNION ALL SELECT 0, (SELECT json_extract(event_json, '$.at') FROM runtime_events WHERE session_id = ?1 ORDER BY cursor LIMIT 1)
				FROM runtime_event_retention WHERE session_id = ?1 AND pruned_through > 0)`, sessionID).Scan(&pending, &at)
	if err != nil {
		return 0, err
	}
	if pending {
		return EffectsPending, nil
	}
	return at.Int64, nil
}
