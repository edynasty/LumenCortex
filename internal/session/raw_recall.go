package session

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Admission needs only an existence bit, not another session's text. Keep the
// exclusion and fence predicates identical to those used by the actual pull.
const recallExclusion = `
WITH RECURSIVE excl(id) AS (
  SELECT ? WHERE ? != ''
  UNION
  SELECT r.child_session_id FROM session_relations r JOIN excl e ON r.parent_session_id = e.id
)`

const recallSources = `
WHERE NOT EXISTS(SELECT 1 FROM source_fences f WHERE f.scope_kind = 'session' AND f.scope_ref = s.id)
  AND (CASE WHEN json_valid(s.metadata_json) THEN COALESCE(json_extract(s.metadata_json, '$.purpose'), '') ELSE '' END) != 'maintenance'
  AND s.id NOT IN (SELECT id FROM excl)`

// HasRecallSource does not grant access. Recall rechecks authorization at read time.
func (s *Store) HasRecallSource(ctx context.Context, excludeRoot string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, recallExclusion+` SELECT EXISTS(SELECT 1 FROM sessions s `+recallSources+`)`, excludeRoot, excludeRoot).Scan(&found)
	return found, err
}

// AuthorizedContextRows returns the newest limit authorized sessions (excluding fenced sessions,
// Core maintenance sessions, and excludeRoot along with all of its transitive descendants in
// session_relations), ordered by updated_at DESC, id DESC. Authorization and exclusion filtering
// run inside SQL before LIMIT so newer fenced/maintenance/excluded sessions cannot push authorized
// sessions out of the candidate window.
func (s *Store) AuthorizedContextRows(ctx context.Context, excludeRoot string, limit, finalBytes int) ([]ContextRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	const query = recallExclusion + contextSelect + recallSources + `
ORDER BY s.updated_at DESC, s.id DESC
LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, excludeRoot, excludeRoot, finalBytes, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContextRow, 0, min(limit, 64))
	for rows.Next() {
		row, err := scanContextRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// AuthorizedContextRowsMatching returns up to limit authorized sessions older than the newest skip
// authorized sessions whose structured summary fields contain at least one of terms. Fenced,
// maintenance, and excluded-subtree sessions are filtered out before both skip and LIMIT.
func (s *Store) AuthorizedContextRowsMatching(ctx context.Context, excludeRoot string, terms []string, skip, limit, finalBytes int) ([]ContextRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(terms) > MaxMatchTerms {
		terms = terms[:MaxMatchTerms]
	}
	if len(terms) == 0 || limit <= 0 {
		return nil, nil
	}
	conds := make([]string, len(terms))
	args := []any{excludeRoot, excludeRoot, skip}
	for i, term := range terms {
		conds[i] = "instr(txt, ?) > 0"
		args = append(args, strings.ToLower(term))
	}
	args = append(args, finalBytes, limit)

	query := recallExclusion + `, auth_ids AS (
  SELECT s.id, s.updated_at FROM sessions s ` + recallSources + `
), auth_recent AS (
  SELECT id FROM auth_ids ORDER BY updated_at DESC, id DESC LIMIT ?
), old AS (
  SELECT s.id, lower(s.goal || ' ' || COALESCE(s.final, '') || ' ' || COALESCE(json_extract(t.json, '$.brief'), '') || ' ' ||
         COALESCE(json_extract(t.json, '$.resolution.state'), '') || ' ' || COALESCE(json_extract(t.json, '$.notes'), '')) AS txt
  FROM sessions s
  JOIN auth_ids a ON a.id = s.id
  LEFT JOIN task_states t ON t.session_id = s.id
       AND t.version = (SELECT MAX(version) FROM task_states WHERE session_id = s.id)
  WHERE s.id NOT IN (SELECT id FROM auth_recent)
), hit AS (SELECT id FROM old WHERE ` + strings.Join(conds, " OR ") + `)
` + contextSelect + `WHERE s.id IN (SELECT id FROM hit)
ORDER BY s.updated_at DESC, s.id DESC LIMIT ?`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContextRow
	for rows.Next() {
		row, err := scanContextRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// HasMessageBefore checks whether sessionID has at least one message row (with seq < beforeSeq when
// beforeSeq >= 0) without transferring or materializing any JSON message body (WP2-R2-SOL-03).
func (s *Store) HasMessageBefore(ctx context.Context, sessionID string, beforeSeq int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var exists int
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM session_messages WHERE session_id = ? AND (? < 0 OR seq < ?))`,
		sessionID, beforeSeq, beforeSeq).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists != 0, nil
}

// ReadMessagesWithinBudget reads up to maxMsgs newest messages of sessionID (with seq < beforeSeq
// when beforeSeq >= 0) whose cumulative raw JSON byte size does not exceed maxBytes, returning them
// in ascending seq order.
//
// The cumulative byte check runs in SQL over row lengths before joining/materializing JSON bodies,
// so transferred raw JSON bytes never exceed maxBytes. rawBytes reports the exact sum of len(m.JSON)
// for the returned rows; budgetHit is true when at least one eligible row in the window was omitted
// because it would exceed maxBytes (including when maxBytes <= 0 and a matching row exists).
func (s *Store) ReadMessagesWithinBudget(ctx context.Context, sessionID string, beforeSeq int64, maxMsgs, maxBytes int) (out []Message, rawBytes int, budgetHit bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, false, err
	}
	if maxMsgs <= 0 {
		return nil, 0, false, nil
	}
	if maxBytes <= 0 {
		hasOlder, err := s.HasMessageBefore(ctx, sessionID, beforeSeq)
		return nil, 0, hasOlder, err
	}
	if maxMsgs > 500 {
		maxMsgs = 500
	}

	const query = `
WITH recent AS (
  SELECT rowid, seq, length(CAST(json AS BLOB)) AS row_bytes
  FROM session_messages
  WHERE session_id = ? AND (? < 0 OR seq < ?)
  ORDER BY seq DESC
  LIMIT ?
), bounded AS (
  SELECT rowid, seq, row_bytes,
         SUM(row_bytes) OVER (ORDER BY seq DESC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS cum_bytes
  FROM recent
)
SELECT m.session_id, m.seq, m.role, m.json, (SELECT COUNT(*) FROM recent) AS recent_count
FROM bounded b
JOIN session_messages m ON m.rowid = b.rowid
WHERE b.cum_bytes <= ?
ORDER BY m.seq ASC`

	rows, err := s.db.QueryContext(ctx, query, sessionID, beforeSeq, beforeSeq, maxMsgs, maxBytes)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()

	recentCount := 0
	for rows.Next() {
		var m Message
		var raw string
		if err := rows.Scan(&m.SessionID, &m.Seq, &m.Role, &raw, &recentCount); err != nil {
			return nil, 0, false, err
		}
		m.JSON = jsonRawCopy(raw)
		rawBytes += len(m.JSON)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	if len(out) == 0 {
		// Check whether a row existed in the window that alone exceeded maxBytes.
		var exists int
		if err := s.db.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM session_messages WHERE session_id = ? AND (? < 0 OR seq < ?))`,
			sessionID, beforeSeq, beforeSeq).Scan(&exists); err != nil {
			return nil, 0, false, err
		}
		return nil, 0, exists != 0, nil
	}
	return out, rawBytes, recentCount > len(out), nil
}

func jsonRawCopy(s string) []byte {
	b := make([]byte, len(s))
	copy(b, s)
	return b
}

func jsonRawCopyBytes(in []byte) []byte {
	b := make([]byte, len(in))
	copy(b, in)
	return b
}

// ReadToolSuffixWithinBudget inspects consecutive SQL role='tool' rows of sessionID starting at
// seq >= fromSeq within a single read-only SQLite transaction, checking session fencing, the
// non-'tool' stop boundary, row count (<= maxRows, capped at 500), and SQLite-side JSON byte
// length (<= maxBytes) BEFORE selecting and transferring full JSON bodies into Go (SOL02-04).
//
// Guarantee boundary: this bounds SQLite-to-Go transferred raw JSON payload bytes to <= maxBytes
// (transferring exactly 0 JSON bytes for non-'tool' stop rows and for suffixes that would exceed
// maxRows or maxBytes). It does not bound SQLite's own internal page/record reading needed to
// inspect examined metadata rows or evaluate octet_length(json) on SQL role='tool' candidates.
//
// Returns:
//   - out: ascending-seq contiguous tool suffix rows iff complete == true (nil if empty or !complete)
//   - rawBytes: exact sum of len(m.JSON) transferred from SQLite to Go (always <= maxBytes when maxBytes >= 0)
//   - complete: true when the contiguous SQL role='tool' suffix terminated (end of session or a
//     non-'tool' row) within both maxRows and maxBytes; false when another 'tool' row exists past
//     maxRows or maxBytes (caller must fail closed)
//   - err: context cancellation, DB error, or ErrFenced if sessionID is fenced in this snapshot.
func (s *Store) ReadToolSuffixWithinBudget(
	ctx context.Context,
	sessionID string,
	fromSeq int64,
	maxRows int,
	maxBytes int,
) (out []Message, rawBytes int, complete bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, false, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, false, err
	}
	defer func() { _ = tx.Rollback() }()

	// Coherent read-only revocation check before touching message rows.
	var fenced int
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind = 'session' AND scope_ref = ?)`,
		sessionID).Scan(&fenced); err != nil {
		return nil, 0, false, err
	}
	if fenced != 0 {
		return nil, 0, false, ErrFenced
	}
	if maxRows < 0 || maxBytes < 0 {
		return nil, 0, false, nil
	}
	if maxRows > 500 {
		maxRows = 500
	}

	// Step 1: metadata-only boundary, row-count, and SQLite byte-length probe (0 JSON bytes
	// transferred). CASE avoids even evaluating octet_length(json) on a non-'tool' stop row.
	probeLimit := maxRows + 1
	metaRows, err := tx.QueryContext(ctx, `
SELECT seq, role, CASE WHEN role = 'tool' THEN COALESCE(octet_length(json), 0) ELSE 0 END
FROM session_messages
WHERE session_id = ? AND seq >= ?
ORDER BY seq ASC
LIMIT ?`, sessionID, fromSeq, probeLimit)
	if err != nil {
		return nil, 0, false, err
	}

	var eligibleCount int
	var plannedBytes int
	var lastEligibleSeq int64
	exceeded := false
	for metaRows.Next() {
		if err := ctx.Err(); err != nil {
			_ = metaRows.Close()
			return nil, 0, false, err
		}
		var seq int64
		var role string
		var rowBytes int
		if err := metaRows.Scan(&seq, &role, &rowBytes); err != nil {
			_ = metaRows.Close()
			return nil, 0, false, err
		}
		if role != "tool" {
			break
		}
		if eligibleCount >= maxRows || rowBytes < 0 || plannedBytes > maxBytes-rowBytes {
			exceeded = true
			break
		}
		eligibleCount++
		plannedBytes += rowBytes
		lastEligibleSeq = seq
	}
	metaErr := metaRows.Err()
	_ = metaRows.Close()
	if metaErr != nil {
		return nil, 0, false, metaErr
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, false, err
	}
	if exceeded {
		return nil, 0, false, nil
	}
	if eligibleCount == 0 {
		return nil, 0, true, nil
	}

	// Step 2: fetch ONLY the proven-eligible contiguous range in the same read-only snapshot.
	// CAST(json AS BLOB) preserves exact raw bytes (including embedded NULs and invalid UTF-8).
	bodyRows, err := tx.QueryContext(ctx, `
SELECT session_id, seq, role, COALESCE(CAST(json AS BLOB), X'')
FROM session_messages
WHERE session_id = ? AND seq >= ? AND seq <= ?
ORDER BY seq ASC`, sessionID, fromSeq, lastEligibleSeq)
	if err != nil {
		return nil, 0, false, err
	}
	defer bodyRows.Close()

	out = make([]Message, 0, eligibleCount)
	for bodyRows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, 0, false, err
		}
		var m Message
		var raw []byte
		if err := bodyRows.Scan(&m.SessionID, &m.Seq, &m.Role, &raw); err != nil {
			return nil, 0, false, err
		}
		if m.Role != "tool" || len(out) >= eligibleCount || rawBytes > maxBytes-len(raw) {
			return nil, 0, false, nil
		}
		m.JSON = jsonRawCopyBytes(raw)
		rawBytes += len(m.JSON)
		out = append(out, m)
	}
	if err := bodyRows.Err(); err != nil {
		return nil, 0, false, err
	}
	if len(out) != eligibleCount {
		return nil, 0, false, nil
	}
	return out, rawBytes, true, nil
}

// AnySessionWithdrawn checks within a single coherent read-only SQLite snapshot whether ANY of the
// given session IDs has a source fence in source_fences. It also validates ctx cancellation and DB
// availability even when ids is empty.
func (s *Store) AnySessionWithdrawn(ctx context.Context, ids []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	if len(ids) == 0 {
		// Verify table readability and context even on empty candidate sets.
		var dummy int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM source_fences LIMIT 1`).Scan(&dummy)
		if errors.Is(err, sql.ErrNoRows) {
			return false, ctx.Err()
		}
		return false, err
	}

	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		end := min(start+chunkSize, len(ids))
		chunk := ids[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		var hit int
		err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind = 'session' AND scope_ref IN (`+placeholders+`))`,
			args...).Scan(&hit)
		if err != nil {
			return false, err
		}
		if hit != 0 {
			return true, nil
		}
	}
	return false, ctx.Err()
}
