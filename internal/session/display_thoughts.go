package session

import (
	"context"
	"database/sql"
	"slices"
	"strings"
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
	return readDisplayThoughts(ctx, tx, p, `SELECT seq, reasoning_text FROM session_messages
		WHERE session_id = ? AND seq BETWEEN ? AND ? AND role = 'assistant' AND reasoning_text <> ''`, sessionID, firstSeq, lastSeq)
}

// HostDisplaySlot describes one projected message, newest first. Bytes is its
// page cost before display text, including the per-message overhead.
type HostDisplaySlot struct {
	Seq      int64
	Bytes    int
	Eligible bool
}

// HostDisplayThoughts selects a contiguous page by byte length before loading
// text. Read sizes, fences and selected values in the same SQLite snapshot.
func (s *Store) HostDisplayThoughts(ctx context.Context, sessionID string, slots []HostDisplaySlot, maxItem, maxPage int) (map[int64]string, int, error) {
	if err := checkID("session id", sessionID); err != nil {
		return nil, 0, err
	}
	if len(slots) == 0 || len(slots) > MaxHostMessageRefs || maxItem <= 0 || maxPage <= 0 {
		return nil, 0, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	p, err := readProjection(ctx, tx, sessionID)
	if err != nil || p.Open || p.Isolated != "" {
		return nil, len(slots), err
	}
	rows, err := tx.QueryContext(ctx, `SELECT seq, length(CAST(reasoning_text AS BLOB)) FROM session_messages
		WHERE session_id = ? AND seq BETWEEN ? AND ? AND role = 'assistant' AND reasoning_text <> ''`,
		sessionID, slots[len(slots)-1].Seq, slots[0].Seq)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	sizes := make(map[int64]int)
	for rows.Next() {
		var seq int64
		var size int
		if err := rows.Scan(&seq, &size); err != nil {
			return nil, 0, err
		}
		if size <= maxItem {
			if _, withheld := slices.BinarySearch(p.Withheld, seq); !withheld {
				sizes[seq] = size
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	keep, remaining := len(slots), maxPage
	args := []any{sessionID}
	for i, slot := range slots {
		size := 0
		if slot.Eligible {
			size = sizes[slot.Seq]
		}
		remaining -= slot.Bytes + size
		if remaining < 0 {
			// Always keep the newest message, without its detail if necessary.
			keep = max(1, i)
			break
		}
		if size != 0 {
			args = append(args, slot.Seq)
		}
	}
	if len(args) == 1 {
		return nil, keep, nil
	}
	thoughts, err := readDisplayThoughts(ctx, tx, p, `SELECT seq, reasoning_text FROM session_messages
		WHERE session_id = ? AND seq IN (?`+strings.Repeat(",?", len(args)-2)+`)`, args...)
	return thoughts, keep, err
}

func readDisplayThoughts(ctx context.Context, tx *sql.Tx, p Projection, query string, args ...any) (map[int64]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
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
