package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// Bounds of one host projection read. They bound the rows one query returns and the bytes the process
// materializes; a caller may ask for less, never more.
const (
	MaxHostMessageRefs = 500
	MaxHostNoticeRefs  = 500
)

// HostMessageRef is one transcript row's identity and stored size, read without its JSON.
type HostMessageRef struct {
	Seq   int64
	Role  string
	Bytes int64
}

// HostMessageRefsBefore returns up to limit row references strictly older than beforeSeq (beforeSeq
// negative: from the newest), newest first, and whether an older row exists. It selects identity and
// size only, so no row's JSON is materialized for a row the caller will not keep.
func (s *Store) HostMessageRefsBefore(ctx context.Context, sessionID string, beforeSeq int64, limit int) ([]HostMessageRef, bool, error) {
	if limit <= 0 || limit > MaxHostMessageRefs {
		limit = 100
	}
	query := `SELECT seq, role, length(CAST(json AS BLOB)) FROM session_messages WHERE session_id = ?`
	args := []any{sessionID}
	if beforeSeq >= 0 {
		query += " AND seq < ?"
		args = append(args, beforeSeq)
	}
	query += " ORDER BY seq DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]HostMessageRef, 0, limit)
	hasMore := false
	for rows.Next() {
		if len(out) == limit {
			hasMore = true
			break
		}
		var r HostMessageRef
		if err := rows.Scan(&r.Seq, &r.Role, &r.Bytes); err != nil {
			return nil, false, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, hasMore, nil
}

// HostMessageRows loads the stored JSON of exactly the named seqs of one session, ascending by seq. The
// caller chooses a set bounded by HostMessageRefsBefore, so the bytes loaded here are bounded too.
func (s *Store) HostMessageRows(ctx context.Context, sessionID string, seqs []int64) ([]Message, error) {
	if len(seqs) == 0 {
		return nil, nil
	}
	if len(seqs) > MaxHostMessageRefs {
		return nil, fmt.Errorf("session: %d message rows requested, bound %d", len(seqs), MaxHostMessageRefs)
	}
	var b strings.Builder
	b.WriteString("SELECT session_id, seq, role, json FROM session_messages WHERE session_id = ? AND seq IN (")
	for i := range seqs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
	}
	b.WriteString(") ORDER BY seq")
	args := make([]any, 0, len(seqs)+1)
	args = append(args, sessionID)
	for _, seq := range seqs {
		args = append(args, seq)
	}
	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Message, 0, len(seqs))
	for rows.Next() {
		var m Message
		var raw string
		if err := rows.Scan(&m.SessionID, &m.Seq, &m.Role, &raw); err != nil {
			return nil, err
		}
		m.JSON = []byte(raw)
		out = append(out, m)
	}
	return out, rows.Err()
}

// HostNoticeRef is one runtime mark's identity and stored size, read without its JSON.
type HostNoticeRef struct {
	Seq            int64
	NotificationID string
	Bytes          int64
}

// HostNoticeRows returns up to limit mark references after afterSeq (0: from the first), ascending, and
// whether a later mark exists. It reads identity and size only.
func (s *Store) HostNoticeRows(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]HostNoticeRef, bool, error) {
	if limit <= 0 || limit > MaxHostNoticeRefs {
		limit = 100
	}
	query := `SELECT seq, notification_id, length(CAST(json AS BLOB)) FROM task_state_inbox
		WHERE session_id = ? AND notification_id IS NOT NULL AND seq > ? ORDER BY seq LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, sessionID, afterSeq, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]HostNoticeRef, 0, limit)
	hasMore := false
	for rows.Next() {
		if len(out) == limit {
			hasMore = true
			break
		}
		var r HostNoticeRef
		if err := rows.Scan(&r.Seq, &r.NotificationID, &r.Bytes); err != nil {
			return nil, false, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, hasMore, nil
}

// HostNotice is one bounded mark. The result body is read only through the result projection.
type HostNotice struct {
	Seq  int64
	Mark taskstate.TaskMark
}

// HostNoticePage reads the marks named by refs, ascending, without materializing their result bodies.
func (s *Store) HostNoticePage(ctx context.Context, sessionID string, refs []HostNoticeRef) ([]HostNotice, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if len(refs) > MaxHostNoticeRefs {
		return nil, fmt.Errorf("session: %d notice rows requested, bound %d", len(refs), MaxHostNoticeRefs)
	}
	var b strings.Builder
	b.WriteString(`SELECT seq, notification_id,
		CASE WHEN json_type(CASE WHEN json_valid(json)=1 THEN json END)='object'
			AND length(CAST(json_remove(CASE WHEN json_valid(json)=1 THEN json END,'$.final') AS BLOB)) <= 4096
		THEN json_remove(CASE WHEN json_valid(json)=1 THEN json END,'$.final') END
		FROM task_state_inbox WHERE session_id = ? AND notification_id IS NOT NULL AND seq IN (`)
	for i := range refs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
	}
	b.WriteString(") ORDER BY seq")
	args := make([]any, 0, len(refs)+1)
	args = append(args, sessionID)
	for _, r := range refs {
		args = append(args, r.Seq)
	}
	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]HostNotice, 0, len(refs))
	for rows.Next() {
		var n HostNotice
		var id string
		var raw sql.NullString
		if err := rows.Scan(&n.Seq, &id, &raw); err != nil {
			return nil, err
		}
		if !raw.Valid || json.Unmarshal([]byte(raw.String), &n.Mark) != nil {
			// A mark that does not decode keeps its identity; its typed fields stay empty, so a host
			// reports the mark as unavailable instead of exposing the stored document.
			n.Mark = taskstate.TaskMark{}
		}
		n.Mark.NotificationID = id
		out = append(out, n)
	}
	return out, rows.Err()
}

// HostTaskResult is the read-only projection of one delivery mark and its child's recorded outcome.
type HostTaskResult struct {
	NotificationID string
	Source         string
	SourceID       string
	TaskID         string
	Status         string
	Generation     int64
	Seq            int64
	Final          string
	FinalBytes     int64
	FinalOmitted   bool
	Acknowledged   bool
	Disposition    string
	Withdrawn      bool
}

// HostTaskResultProjection reads one mark of parent and its bounded final. It only reads: unlike the
// task_inspect pull it records no disposition and no acknowledgement. A parent or child fence marks the
// content withdrawn; the final is then not returned.
func (s *Store) HostTaskResultProjection(ctx context.Context, parent, notificationID string, maxFinal int) (HostTaskResult, error) {
	if notificationID == "" {
		return HostTaskResult{}, ErrNotFound
	}
	var (
		out         HostTaskResult
		final       sql.NullString
		ackJSON     sql.NullString
		disposition sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `SELECT
		i.notification_id,
		coalesce(json_extract(i.json,'$.source'),''),
		coalesce(json_extract(i.json,'$.sourceId'),''),
		coalesce(json_extract(r.metadata_json,'$.taskId'),''),
		coalesce(json_extract(i.json,'$.status'),''),
		coalesce(json_extract(i.json,'$.generation'),0),
		coalesce(json_extract(i.json,'$.seq'),-1),
		coalesce(length(CAST(json_extract(i.json,'$.final') AS BLOB)),0),
		CASE WHEN coalesce(length(CAST(json_extract(i.json,'$.final') AS BLOB)),0) <= ? THEN coalesce(json_extract(i.json,'$.final'),'') ELSE NULL END,
		CASE WHEN json_extract(i.json,'$.ackRequestId') IS NULL THEN NULL ELSE json_extract(i.json,'$.ackRequestId') END,
		CASE WHEN json_extract(i.json,'$.disposition') IS NULL THEN NULL ELSE json_extract(i.json,'$.disposition') END
		FROM task_state_inbox i
		JOIN session_relations r ON r.parent_session_id = i.session_id
			AND r.kind = json_extract(i.json,'$.source') AND r.child_session_id = json_extract(i.json,'$.sourceId')
		WHERE i.session_id = ? AND i.notification_id = ?
			AND json_extract(i.json,'$.source') IN ('execution','subagent')`,
		maxFinal, parent, notificationID).
		Scan(&out.NotificationID, &out.Source, &out.SourceID, &out.TaskID, &out.Status, &out.Generation,
			&out.Seq, &out.FinalBytes, &final, &ackJSON, &disposition)
	if errors.Is(err, sql.ErrNoRows) {
		return HostTaskResult{}, ErrNotFound
	}
	if err != nil {
		return HostTaskResult{}, err
	}
	out.Acknowledged = ackJSON.Valid && ackJSON.String != ""
	if disposition.Valid {
		out.Disposition = disposition.String
	}
	if final.Valid {
		out.Final = final.String
	} else {
		out.FinalOmitted = true
	}
	for _, id := range []string{parent, out.SourceID} {
		if id == "" {
			continue
		}
		_, fenced, err := sessionFence(ctx, s.db, id)
		if err != nil {
			return HostTaskResult{}, err
		}
		if fenced {
			out.Withdrawn = true
			out.Final = ""
			break
		}
	}
	return out, nil
}

// TaskResultTerminal classifies a mark's status for its source without inventing an outcome: a job's
// terminal state and a session's terminal status each map to the same small classification.
func TaskResultTerminal(source, status string) string {
	switch source {
	case "job":
		switch status {
		case "completed":
			return "completed"
		case "failed", "timed_out":
			return "failed"
		case "cancelled":
			return "cancelled"
		}
		return "unknown"
	}
	switch status {
	case "completed":
		return "completed"
	case "failed":
		return "failed"
	case "interrupted":
		return "interrupted"
	case "waiting_gate":
		return "waiting_for_approval"
	}
	return "unknown"
}

// LatestTaskStateBounded reads the newest Task State version's JSON only when it fits maxBytes. tooLarge
// reports a version whose document exceeded the bound: Version, Reason and CreatedAt are still reported
// and JSON is nil, so the stored document is never materialized.
func (s *Store) LatestTaskStateBounded(ctx context.Context, sessionID string, maxBytes int) (row TaskStateRow, tooLarge bool, err error) {
	var (
		created, reason string
		size            int64
		raw             sql.NullString
	)
	err = s.db.QueryRowContext(ctx, `SELECT version, created_at, reason,
		length(CAST(json AS BLOB)),
		CASE WHEN length(CAST(json AS BLOB)) <= ? THEN json ELSE NULL END
		FROM task_states WHERE session_id = ? ORDER BY version DESC LIMIT 1`,
		maxBytes, sessionID).Scan(&row.Version, &created, &reason, &size, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskStateRow{}, false, nil
	}
	if err != nil {
		return TaskStateRow{}, false, err
	}
	row.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	row.Reason = reason
	if raw.Valid {
		row.JSON = json.RawMessage(raw.String)
		return row, false, nil
	}
	return row, true, nil
}

// HostNoticeRefsLatest returns up to limit references to the newest marks of the session, newest first,
// and whether an older mark exists. A legacy view keeps its newest marks within the bound instead of
// loading every mark a long-lived session accumulated.
func (s *Store) HostNoticeRefsLatest(ctx context.Context, sessionID string, limit int) ([]HostNoticeRef, bool, error) {
	if limit <= 0 || limit > MaxHostNoticeRefs {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq, notification_id, length(CAST(json AS BLOB)) FROM task_state_inbox
		WHERE session_id = ? AND notification_id IS NOT NULL ORDER BY seq DESC LIMIT ?`, sessionID, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]HostNoticeRef, 0, limit)
	hasMore := false
	for rows.Next() {
		if len(out) == limit {
			hasMore = true
			break
		}
		var r HostNoticeRef
		if err := rows.Scan(&r.Seq, &r.NotificationID, &r.Bytes); err != nil {
			return nil, false, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	// Oldest first within the page, like the legacy marks list.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, hasMore, nil
}

// HostInboxEdits materializes the entire edit batch only if its total JSON fits the read budget.
// A nil batch paired with a positive count is unavailable, never a partially applied view.
func (s *Store) HostInboxEdits(ctx context.Context, sessionID string, maxBytes int) ([]InboxRow, int, error) {
	rows, err := s.db.QueryContext(ctx, `WITH bounds AS (
		SELECT count(*) AS n, coalesce(sum(length(CAST(json AS BLOB))),0) AS bytes
		FROM task_state_inbox WHERE session_id=? AND notification_id IS NULL
	) SELECT bounds.n, i.seq, i.created_at, i.json FROM bounds LEFT JOIN task_state_inbox i
		ON bounds.n<=500 AND bounds.bytes<=? AND i.session_id=? AND i.notification_id IS NULL ORDER BY i.seq`, sessionID, maxBytes, sessionID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []InboxRow
	var count int
	for rows.Next() {
		var seq sql.NullInt64
		var created, raw sql.NullString
		if err := rows.Scan(&count, &seq, &created, &raw); err != nil {
			return nil, 0, err
		}
		if seq.Valid {
			at, _ := time.Parse(time.RFC3339Nano, created.String)
			out = append(out, InboxRow{Seq: seq.Int64, CreatedAt: at, JSON: json.RawMessage(raw.String)})
		}
	}
	return out, count, rows.Err()
}
