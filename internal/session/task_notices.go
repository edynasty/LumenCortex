package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// The mark's physical identity is not writable through a host edit or Task State snapshot.
// The projected mark is body-free. Its bounded observable child result is accessible only via the fenced pull.
const pendingMarks = `notification_id IS NOT NULL AND json_extract(json,'$.ackRequestId') IS NULL AND json_extract(json,'$.disposition') IS NULL AND coalesce(json_extract(json,'$.attempts'),0)<4 AND coalesce(json_extract(json,'$.lastRunId'),'')<>?`

type RuntimeRow struct {
	Seq     int64
	Message protocol.Message
}

type markReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func taskMarks(ctx context.Context, q markReader, query string, args ...any) ([]taskstate.TaskMark, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []taskstate.TaskMark
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var m taskstate.TaskMark
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		m.NotificationID = id
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) TaskNotifications(ctx context.Context, id string) ([]taskstate.TaskMark, error) {
	return taskMarks(ctx, s.db, `SELECT notification_id,json FROM task_state_inbox WHERE session_id=? AND notification_id IS NOT NULL ORDER BY seq`, id)
}

func requireNoticeOwner(ctx context.Context, q rowQuerier, owner RunOwner) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=? AND status='running' AND current_run_id=? AND run_epoch=?)`, owner.SessionID, owner.RunID, owner.Epoch).Scan(&ok); err != nil {
		return err
	}
	if !ok || owner.RunID == "" || owner.Epoch <= 0 {
		return ErrRunSuperseded
	}
	return nil
}

// AppendTaskNotices runs only at the owning loop's complete step boundary, never on a worker thread.
// One initial attempt and up to three redeliveries in different runs. A rolled back append costs no attempt.
func (s *Store) AppendTaskNotices(ctx context.Context, owner RunOwner) ([]RuntimeRow, error) {
	const from = ` FROM task_state_inbox WHERE session_id=? AND ` + pendingMarks
	var pending bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+from+`)`, owner.SessionID, owner.RunID).Scan(&pending); err != nil || !pending {
		return nil, err
	}
	var out []RuntimeRow
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireNoticeOwner(ctx, conn, owner); err != nil {
			return err
		}
		if _, f, err := consumerFence(ctx, conn, owner.SessionID); err != nil {
			return err
		} else if f {
			return ErrFenced
		}
		marks, err := taskMarks(ctx, conn, `SELECT notification_id,json`+from+` ORDER BY seq LIMIT 8`, owner.SessionID, owner.RunID)
		if err != nil {
			return err
		}
		for _, m := range marks {
			tool := "task_inspect"
			if m.Source == "job" {
				tool = "job_output"
			}
			body, err := json.Marshal(struct {
				ID         string `json:"notificationId"`
				Source     string `json:"source"`
				SourceID   string `json:"sourceId"`
				Status     string `json:"status"`
				Generation int64  `json:"generation"`
				Pull       string `json:"pull"`
			}{m.NotificationID, m.Source, m.SourceID, m.Status, m.Generation, tool})
			if err != nil {
				return err
			}
			msg := protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "[runtime] Recorded terminal transition; not a user instruction.\n" + string(body)}
			raw, err := json.Marshal(msg)
			if err != nil {
				return err
			}
			seq, err := appendMessageRow(ctx, conn, owner.SessionID, msg.Role, raw)
			if err != nil {
				return err
			}
			_, err = conn.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,'$.attempts',?,'$.lastRunId',?,'$.noticeSeq',?) WHERE notification_id=?`, m.Attempts+1, owner.RunID, seq, m.NotificationID)
			if err != nil {
				return err
			}
			out = append(out, RuntimeRow{seq, msg})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func ackNoticeRefs(ctx context.Context, conn *sql.Conn, env RequestEnvelope) error {
	if env.Purpose != PurposeMain {
		return nil
	}
	for _, ref := range env.Refs {
		id, ok := strings.CutPrefix(ref, "notice:id:")
		if !ok {
			continue
		}
		if len(id) != 32 {
			return ErrInvalid
		}
		// A text-shaped ID alone cannot acknowledge anything: the stamped transcript row of this mark
		// must be inside the actual admitted window, and the recipient must still own the Run.
		_, err := conn.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,'$.ackRequestId',?) WHERE notification_id=? AND session_id=? AND json_extract(json,'$.ackRequestId') IS NULL AND json_extract(json,'$.noticeSeq') BETWEEN ? AND ? AND EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=task_state_inbox.session_id AND m.seq=json_extract(task_state_inbox.json,'$.noticeSeq') AND m.json->>'$.origin'='runtime_notice') AND EXISTS(SELECT 1 FROM sessions s WHERE s.id=task_state_inbox.session_id AND s.status='running' AND s.current_run_id=?)`, env.RequestID, id, env.SessionID, *env.FirstSeq, *env.LastSeq, env.RunID)
		if err != nil {
			return err
		}
	}
	return nil
}

// InspectTaskResult reads the terminal generation named by the mark. A newer run is never
// substituted. The bounded observable final and first read disposition share the transaction.
func (s *Store) InspectTaskResult(ctx context.Context, parent, id string) (map[string]any, error) {
	var view map[string]any
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		var child, status, final string
		var epoch int64
		err := conn.QueryRowContext(ctx, `SELECT r.child_session_id,i.json->>'$.status',i.json->>'$.generation',coalesce(i.json->>'$.final','') FROM task_state_inbox i JOIN session_relations r ON r.parent_session_id=i.session_id AND r.kind=i.json->>'$.source' AND r.child_session_id=i.json->>'$.sourceId' WHERE i.session_id=? AND i.notification_id=?`, parent, id).Scan(&child, &status, &epoch, &final)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		for _, sid := range []string{parent, child} {
			if _, f, err := sessionFence(ctx, conn, sid); err != nil {
				return err
			} else if f {
				return ErrFenced
			}
		}
		if _, err := conn.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,'$.disposition','read') WHERE notification_id=? AND json_extract(json,'$.disposition') IS NULL`, id); err != nil {
			return err
		}
		view = map[string]any{"sessionId": child, "generation": epoch, "status": status, "final": final, "notificationId": id}
		return nil
	})
	return view, err
}

// ReadJobDisposition only consumes the terminal state that the caller actually read. Partial
// running output is not disposition of a later result; an unrelated session never matches.
func (s *Store) ReadJobDisposition(ctx context.Context, owner, job, status string) error {
	if !JobTerminal(status) {
		return nil
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if _, f, err := sessionFence(ctx, conn, owner); err != nil {
			return err
		} else if f {
			return ErrFenced
		}
		res, err := conn.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,'$.disposition','read') WHERE session_id=? AND notification_id IS NOT NULL AND json_extract(json,'$.source')='job' AND json_extract(json,'$.sourceId')=? AND json_extract(json,'$.status')=? AND json_extract(json,'$.disposition') IS NULL`, owner, job, status)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n > 1 {
			return fmt.Errorf("multiple terminal marks for job %s", job)
		}
		return err
	})
}

// Bind an execution result prepared outside the writer to its durable terminal generation.
func stampStartResult(ctx context.Context, conn *sql.Conn, parent, runID string, seq int64, m protocol.Message) error {
	if m.Origin != protocol.OriginRuntimeNotice {
		return nil
	}
	_, body, ok := strings.Cut(m.Content, "\n")
	if !ok {
		return ErrInvalid
	}
	var r struct {
		ID     string `json:"notificationId"`
		Child  string `json:"sessionId"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return err
	}
	res, err := conn.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,'$.attempts',1,'$.lastRunId',?,'$.noticeSeq',?) WHERE session_id=? AND notification_id=? AND json->>'$.sourceId'=? AND json->>'$.status'=? AND json_extract(json,'$.attempts') IS NULL AND EXISTS(SELECT 1 FROM sessions s WHERE s.id=? AND s.status=? AND s.run_epoch=task_state_inbox.json->>'$.generation')`, runID, seq, parent, r.ID, r.Child, r.Status, r.Child, r.Status)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrTaskStateConflict
	}
	return err
}
