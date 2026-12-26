package session

import (
	"context"
	"slices"
)

// MaxDisplayThoughtBytes matches the per-answer SQLite limit in migration 0034.
const MaxDisplayThoughtBytes = 64 << 10

// DisplayThoughts returns only display text for the inclusive transcript range.
// Read the fences and the rows in one snapshot, even when another process revokes a source.
func (s *Store) DisplayThoughts(ctx context.Context, sessionID string, firstSeq, lastSeq int64) (map[int64]string, error) {
	if err := checkID("session id", sessionID); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	p, err := readProjection(ctx, tx, sessionID)
	if err != nil || p.Open || p.Isolated != "" {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT seq, reasoning_text FROM session_messages
		WHERE session_id = ? AND seq BETWEEN ? AND ? AND role = 'assistant' AND reasoning_text <> ''`, sessionID, firstSeq, lastSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out map[int64]string
	for rows.Next() {
		var seq int64
		var text string
		if err := rows.Scan(&seq, &text); err != nil {
			return nil, err
		}
		if _, withheld := slices.BinarySearch(p.Withheld, seq); withheld {
			continue
		}
		if out == nil {
			out = make(map[int64]string)
		}
		out[seq] = text
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
