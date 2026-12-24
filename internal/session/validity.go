package session

import (
	"context"
	"database/sql"
	"encoding/json"
)

// The reads of the validity index (internal/validity). Each reads rows of one session through an index
// and writes nothing.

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
// service it changed is in no snapshot. Of a cell only its event is recorded, so where events were
// pruned one may have run until the oldest event left. It is EffectsPending while such work runs, 0 for
// none.
func (s *Store) UnknownEffectAt(ctx context.Context, sessionID string) (int64, error) {
	var pending bool
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(pending), 0), CAST(ROUND(MAX(unixepoch(at, 'subsec')) * 1000) AS INTEGER) FROM (
			SELECT outcome = 'admitted' AS pending, updated_at AS at FROM derived_origins
				WHERE session_id = ?1 AND kind = 'execution' AND NOT (outcome IN ('completed', 'failed') AND COALESCE(coverage, '') = 'complete'
					AND COALESCE(post_ref, '') GLOB 'files:*' AND post_ref NOT GLOB '*;cm=unknown')
			UNION ALL SELECT state IN ('queued', 'running'), COALESCE(finished_at, created_at) FROM jobs WHERE session_id = ?1
			UNION ALL SELECT 0, json_extract(event_json, '$.at') FROM runtime_events
				WHERE session_id = ?1 AND type = 'tool.end' AND json_extract(event_json, '$.data.name') = 'eval'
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
