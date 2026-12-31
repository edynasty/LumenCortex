package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// The mark's physical identity is not writable through a host edit or Task State snapshot.
// The projected mark is body-free. Its bounded observable child result is accessible only via the fenced pull.
const unsettledMarks = ` FROM task_state_inbox INDEXED BY idx_task_notification_pending
	WHERE session_id=?1 AND notification_id IS NOT NULL
	AND json_extract(json,'$.ackRequestId') IS NULL AND json_extract(json,'$.disposition') IS NULL`

// Exhausting delivery attempts does not settle a mark.
const pendingMarks = unsettledMarks + `
	AND coalesce(json_extract(json,'$.attempts'),0)<4 AND coalesce(json_extract(json,'$.lastRunId'),'')<>?2`

// Match request_id's TEXT affinity and the expression index in 0049. All callers
// bind the session at ?1, so failed IDs are collected once, not once per mark.
const noticeAckID = `CAST(json_extract(json,'$.ackRequestId') AS TEXT)`
const residualFailedNoticeAck = `notification_id IS NOT NULL AND ` + noticeAckID + ` IN (
	SELECT request_id FROM request_envelopes WHERE session_id=?1 AND state='failed')`

// clearNoticeAckForRequest unbinds runtime-notice ACKs stamped by a request that was certainly never sent
// (RequestFailed). It runs inside SettleRequest's write transaction so the envelope state and notice ACK
// commit or roll back atomically.
func clearNoticeAckForRequest(ctx context.Context, q querier, sessionID, requestID string) error {
	// Unlike envelope repair, a direct string binding must not match a numeric JSON ID.
	_, err := q.ExecContext(ctx,
		`UPDATE task_state_inbox
		 SET json = json_remove(json, '$.ackRequestId')
		 WHERE session_id = ?1 AND notification_id IS NOT NULL AND `+noticeAckID+` = ?2
		 AND json_extract(json,'$.ackRequestId') = ?2`,
		sessionID, requestID)
	return err
}

// clearResidualFailedNoticeAcks removes stale ackRequestId pointers left by pre-fix databases whose
// request_envelopes row is already durably terminal in state 'failed'. It is idempotent and leaves
// 'unknown', 'answered', and 'admitted' acknowledgements, disposition, attempts, and transcripts intact.
func clearResidualFailedNoticeAcks(ctx context.Context, q querier, sessionID string) error {
	_, err := q.ExecContext(ctx,
		`UPDATE task_state_inbox
		 SET json = json_remove(json, '$.ackRequestId')
		 WHERE session_id = ?1 AND `+residualFailedNoticeAck,
		sessionID)
	return err
}

type RuntimeRow struct {
	Seq     int64
	Message protocol.Message
}

// NoticeBasis is a precondition for one admission, not another delivery ledger.
// TerminalID identifies the owner's newest mark even when status or rowid is reused.
type NoticeBasis struct {
	Epoch      int64
	TerminalID string
	Visible    []ProjectedNotice
}

// ProjectedNotice borrows the actual outgoing content only until the admission transaction ends.
type ProjectedNotice struct {
	Seq     int64
	Content string
	ID      string // empty for context deltas and other notices without a terminal mark
}

const noticeTip = `coalesce((SELECT notification_id FROM task_state_inbox WHERE session_id=?1 AND notification_id IS NOT NULL ORDER BY seq DESC LIMIT 1),'')`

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

// PendingRunJobNotice names the first job of this run eligible for the next
// notice batch. Do not consume output, claim an ACK or force redelivery of a
// notice already attempted in this run (including one trimmed from a window).
func (s *Store) PendingRunJobNotice(ctx context.Context, owner RunOwner) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(json,'$.sourceId')`+pendingMarks+`
		AND json_extract(json,'$.source')='job' AND json_extract(json,'$.sourceRunId')=?2
		ORDER BY seq LIMIT 1`, owner.SessionID, owner.RunID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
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
func (s *Store) AppendTaskNotices(ctx context.Context, owner RunOwner) ([]RuntimeRow, NoticeBasis, error) {
	const probe = `SELECT EXISTS(SELECT 1` + pendingMarks + `),
		EXISTS(SELECT 1 FROM task_state_inbox WHERE session_id=?1 AND ` + residualFailedNoticeAck + `),` + noticeTip
	basis := NoticeBasis{Epoch: owner.Epoch}
	var pending, stale bool
	if err := s.db.QueryRowContext(ctx, probe, owner.SessionID, owner.RunID).Scan(&pending, &stale, &basis.TerminalID); err != nil || (!pending && !stale) {
		return nil, basis, err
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
		if err := clearResidualFailedNoticeAcks(ctx, conn, owner.SessionID); err != nil {
			return err
		}
		// The terminal set may have changed since the read-only fast path.
		if err := conn.QueryRowContext(ctx, `SELECT `+noticeTip, owner.SessionID).Scan(&basis.TerminalID); err != nil {
			return err
		}
		marks, err := taskMarks(ctx, conn, `SELECT notification_id,json`+pendingMarks+` ORDER BY seq LIMIT 8`, owner.SessionID, owner.RunID)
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
			seq, err := appendMessageRow(ctx, conn, owner.SessionID, msg.Role, raw, "")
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
		return nil, NoticeBasis{}, err
	}
	return out, basis, nil
}

// TerminalNoticeAdvanceError reports that request admission failed solely because newer terminal
// notice(s) were appended to task_state_inbox after NoticeBasis was formed, while run ownership,
// epoch, all projected runtime_notice rows, and the prior terminal tip (if any) remained intact.
type TerminalNoticeAdvanceError struct {
	PrevTerminalID string
	PrevSeq        int64
	CurrTerminalID string
	CurrSeq        int64
}

func (e *TerminalNoticeAdvanceError) Error() string {
	return fmt.Sprintf("%s: terminal notice set advanced (%s@%d -> %s@%d)",
		ErrTaskStateConflict.Error(), e.PrevTerminalID, e.PrevSeq, e.CurrTerminalID, e.CurrSeq)
}

func (e *TerminalNoticeAdvanceError) Unwrap() error {
	return ErrTaskStateConflict
}

// Compare inside the envelope writer. A peer can retire the run, publish a terminal
// or redact a notice after window construction but before request admission.
func admitNoticeBasis(ctx context.Context, conn *sql.Conn, a RequestAdmission, refs []string) error {
	b := a.Notices
	if b.Epoch == 0 {
		for _, ref := range a.Refs {
			if strings.HasPrefix(ref, "notice:id:") {
				return invalid("notice acknowledgement without a projection")
			}
		}
		return nil
	}
	if a.Purpose != PurposeMain {
		return invalid("notice projection outside main request")
	}
	// Check the owner and tip on this writer, without yielding the transaction.
	if err := requireNoticeOwner(ctx, conn, RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: b.Epoch}); err != nil {
		return err
	}
	var tipSeq int64
	var tipID string
	err := conn.QueryRowContext(ctx, `SELECT seq, notification_id FROM task_state_inbox WHERE session_id=? AND notification_id IS NOT NULL ORDER BY seq DESC LIMIT 1`, a.SessionID).Scan(&tipSeq, &tipID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	// Changed content takes precedence over even a genuine concurrent append.
	for _, row := range b.Visible {
		if row.Seq < *a.FirstSeq || row.Seq > *a.LastSeq {
			return invalid("notice outside transcript window")
		}
		var same bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_messages WHERE session_id=? AND seq=? AND role='user' AND json->>'$.origin'='runtime_notice' AND json->>'$.content'=?)`, a.SessionID, row.Seq, row.Content).Scan(&same); err != nil {
			return err
		}
		if !same {
			return fmt.Errorf("%w: runtime notice at seq %d changed", ErrTaskStateConflict, row.Seq)
		}
	}
	if tipID != b.TerminalID {
		if tipID != "" && tipSeq > 0 {
			var prevSeq int64
			if b.TerminalID != "" {
				err := conn.QueryRowContext(ctx, `SELECT seq FROM task_state_inbox WHERE session_id=? AND notification_id=?`, a.SessionID, b.TerminalID).Scan(&prevSeq)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if b.TerminalID == "" || (prevSeq > 0 && prevSeq < tipSeq) {
				return &TerminalNoticeAdvanceError{PrevTerminalID: b.TerminalID, PrevSeq: prevSeq, CurrTerminalID: tipID, CurrSeq: tipSeq}
			}
		}
		return fmt.Errorf("%w: terminal notice set changed", ErrTaskStateConflict)
	}

	// Only the exact admitted projection can acknowledge marks.
	for _, row := range b.Visible {
		if row.ID == "" || !slices.Contains(refs, "notice:id:"+row.ID) {
			continue
		}
		// A historical copy may be visible more than once. Only the mark's stamped row can ACK it.
		if _, err := conn.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,'$.ackRequestId',?) WHERE session_id=? AND notification_id=? AND json->>'$.noticeSeq'=? AND json->>'$.ackRequestId' IS NULL`, a.RequestID, a.SessionID, row.ID, row.Seq); err != nil {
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
	res, err := conn.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,'$.attempts',1,'$.lastRunId',?,'$.noticeSeq',?) WHERE session_id=? AND notification_id=? AND json->>'$.sourceId'=? AND json->>'$.status'=? AND json_extract(json,'$.attempts') IS NULL AND json_extract(json,'$.disposition') IS NULL AND EXISTS(SELECT 1 FROM sessions s WHERE s.id=? AND s.status=? AND s.run_epoch=task_state_inbox.json->>'$.generation')`, runID, seq, parent, r.ID, r.Child, r.Status, r.Child, r.Status)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrTaskStateConflict
	}
	return err
}
