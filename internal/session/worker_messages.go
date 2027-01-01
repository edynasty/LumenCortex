package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
)

const MaxWorkerMessages = 1000

// Push delivery states of one worker message, and the bounded redelivery of an unacked one.
const (
	WorkerMessageQueued    = "queued"
	WorkerMessageDelivered = "delivered"
	WorkerMessageAcked     = "acked"
	// MaxWorkerMessageAttempts bounds how many runs write one message into a request window before it
	// stops being redelivered unacked; a host still reads it with worker_inbox.
	MaxWorkerMessageAttempts = 3
)

type WorkerMessage struct {
	fact        bool
	physical    int64
	Seq         int64      `json:"seq"`
	RootID      string     `json:"rootId"`
	SenderID    string     `json:"senderId"`
	RecipientID string     `json:"recipientId"`
	ID          string     `json:"id"`
	Body        string     `json:"body,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	ReceivedAt  *time.Time `json:"receivedAt,omitempty"`
	Withdrawn   bool       `json:"withdrawn,omitempty"`
	// Delivery is the push state (migration 0013): queued until a run wrote it into a request window,
	// then delivered, then acked by the recipient. DeliveredSeq is the transcript row it became,
	// DeliveredRun the run that wrote it (an unacked message is redelivered once per run, bounded).
	Delivery     string     `json:"delivery"`
	DeliveredSeq int64      `json:"deliveredSeq,omitempty"`
	DeliveredRun string     `json:"deliveredRun,omitempty"`
	DeliveredAt  *time.Time `json:"deliveredAt,omitempty"`
	AckedAt      *time.Time `json:"ackedAt,omitempty"`
	Attempts     int        `json:"attempts,omitempty"`
}

// DeliveryRow keeps the physical key out of the reviewer's projection.
func (m WorkerMessage) DeliveryRow() int64 {
	if m.physical != 0 {
		return m.physical
	}
	return m.Seq
}
func (m *WorkerMessage) blind(ordinal int64) {
	*m = WorkerMessage{Seq: ordinal, physical: m.Seq, fact: m.fact, RootID: m.RootID, SenderID: m.RootID, RecipientID: m.RecipientID, Body: m.Body, Withdrawn: m.Withdrawn, ID: "parent_" + strconv.FormatInt(ordinal, 10)}
}

// Keep the frozen WorkerMessage wire shape. Facts are untrusted text, not
// new permission-bearing metadata. Only the internal push path needs the flag.
func (m WorkerMessage) IsFact() bool { return m.fact }

const messageBody = `CASE WHEN msg_kind='direct' THEN body ELSE '['||msg_kind||' '||anchor_path||'@'||anchor_rev||'] '||body END`
const blindRole = `agent_id IN ('reviewer','security-reviewer') AND first_review_verdict_seq IS NULL`

func blindWorker(ctx context.Context, q rowQuerier, id string) (bool, error) {
	var b bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=? AND `+blindRole+`)`, id).Scan(&b)
	return b, err
}

type WorkerMessagePage struct {
	Messages []WorkerMessage `json:"messages"`
	Cursor   int64           `json:"cursor"`
	HasMore  bool            `json:"hasMore"`
}

// Membership and source fences are checked in the same transaction as admission.
// Only this root or its direct workers participate; no foreign session is edited.
func workerMember(ctx context.Context, q rowQuerier, root, id string) error {
	for _, value := range []string{root, id} {
		if err := sessionExists(ctx, q, value); err != nil {
			return err
		}
		if _, fenced, err := sessionFence(ctx, q, value); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
	}
	if id == root {
		return nil
	}
	var found int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM session_relations WHERE parent_session_id=? AND child_session_id=? AND kind IN ('execution','subagent')`, root, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
func (s *Store) SendWorkerMessage(ctx context.Context, m WorkerMessage) (WorkerMessage, error) {
	if err := checkID("message id", m.ID); err != nil {
		return m, err
	}
	if len(m.ID) > 128 || strings.TrimSpace(m.Body) == "" || len(m.Body) > 8192 || !utf8.ValidString(m.Body) || m.SenderID == m.RecipientID {
		return m, ErrInvalid
	}
	m.Body = diag.MaskSecrets(m.Body)
	m.CreatedAt = time.Now().UTC()
	m.ReceivedAt = nil
	m.Withdrawn = false
	m.Delivery = WorkerMessageQueued
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := workerMember(ctx, conn, m.RootID, m.SenderID); err != nil {
			return err
		}
		blind, err := blindWorker(ctx, conn, m.SenderID)
		if err != nil {
			return err
		}
		if blind {
			if m.RecipientID != m.RootID {
				return ErrInvalid
			}
			defer func() { m.Seq = 0; m.CreatedAt = time.Time{}; m.ReceivedAt = nil }()
		}
		if err := workerMember(ctx, conn, m.RootID, m.RecipientID); err != nil {
			return err
		}
		var prior WorkerMessage
		var created, received string
		err = conn.QueryRowContext(ctx, `SELECT seq,recipient_id,body,created_at,received_at FROM worker_messages WHERE session_id=? AND sender_id=? AND message_id=?`, m.RootID, m.SenderID, m.ID).Scan(&prior.Seq, &prior.RecipientID, &prior.Body, &created, &received)
		if err == nil {
			if prior.RecipientID != m.RecipientID || prior.Body != m.Body {
				return ErrExists
			}
			m.Seq = prior.Seq
			m.CreatedAt = parseTime(created)
			if received != "" {
				at := parseTime(received)
				m.ReceivedAt = &at
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var count int
		if err = conn.QueryRowContext(ctx, `SELECT count(*) FROM worker_messages WHERE session_id=?`, m.RootID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxWorkerMessages {
			return errors.New("Hub message retention limit reached")
		}
		result, err := conn.ExecContext(ctx, `INSERT INTO worker_messages(session_id,sender_id,recipient_id,message_id,body,created_at) VALUES(?,?,?,?,?,?)`, m.RootID, m.SenderID, m.RecipientID, m.ID, m.Body, m.CreatedAt.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		m.Seq, err = result.LastInsertId()
		return err
	})
	return m, err
}

// ReadWorkerMessages does not delete inbox data. The cursor makes retries stable;
// received_at records an explicit recipient read, not successful downstream use.
// A host root may read the whole timeline without acknowledging another inbox.
func (s *Store) ReadWorkerMessages(ctx context.Context, root, reader string, after int64, limit int, ack bool) (WorkerMessagePage, error) {
	page := WorkerMessagePage{Messages: []WorkerMessage{}, Cursor: after}
	if after < 0 || limit < 0 {
		return page, ErrInvalid
	}
	if limit == 0 {
		limit = 50
	}
	limit = min(limit, 100)
	read := func(conn messageQuery) error {
		if err := workerMember(ctx, conn, root, reader); err != nil {
			return err
		}
		clause := "session_id=? AND seq>?"
		args := []any{root, after}
		if reader != root || ack {
			clause += " AND recipient_id=?"
			args = append(args, reader)
		}
		blind, err := blindWorker(ctx, conn, reader)
		if err != nil {
			return err
		}
		suffix := " ORDER BY seq LIMIT ?"
		args = append(args, limit+1)
		if blind {
			clause = "session_id=? AND recipient_id=? AND sender_id=session_id"
			args = []any{root, reader, limit + 1, after}
			suffix += " OFFSET ?"
		}
		rows, err := conn.QueryContext(ctx, `SELECT seq,sender_id,recipient_id,message_id,`+messageBody+`,created_at,received_at,
delivery_state,delivered_seq,delivered_run,delivered_at,acked_at,attempts,msg_kind<>'direct' FROM worker_messages WHERE `+clause+suffix, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m := WorkerMessage{RootID: root}
			var created, received, deliveredAt, ackedAt string
			if err = rows.Scan(&m.Seq, &m.SenderID, &m.RecipientID, &m.ID, &m.Body, &created, &received,
				&m.Delivery, &m.DeliveredSeq, &m.DeliveredRun, &deliveredAt, &ackedAt, &m.Attempts, &m.fact); err != nil {
				rows.Close()
				return err
			}
			m.CreatedAt = parseTime(created)
			if received != "" {
				at := parseTime(received)
				m.ReceivedAt = &at
			}
			if deliveredAt != "" {
				at := parseTime(deliveredAt)
				m.DeliveredAt = &at
			}
			if ackedAt != "" {
				at := parseTime(ackedAt)
				m.AckedAt = &at
			}
			page.Messages = append(page.Messages, m)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(page.Messages) > limit {
			page.HasMore = true
			page.Messages = page.Messages[:limit]
		}
		for i := range page.Messages {
			m := &page.Messages[i]
			page.Cursor = m.Seq

			_, fenced, err := sessionFence(ctx, conn, m.SenderID)
			if err != nil {
				return err
			}
			if fenced {
				m.Withdrawn = true
				m.Body = ""
				if blind {
					m.blind(after + int64(i) + 1)
					m.physical = 0
					page.Cursor = m.Seq
				}
				continue
			}
			if ack && (m.ReceivedAt == nil || m.AckedAt == nil) {
				at := time.Now().UTC()
				stamp := at.Format(time.RFC3339Nano)
				// An explicit inbox read is the recipient's acknowledgement, so the push state moves to
				// acked as well: a message read on purpose is not redelivered, whether or not a run already
				// wrote it into a request window. Each stamp keeps its first value.
				if _, err = conn.ExecContext(ctx, `UPDATE worker_messages
SET received_at=CASE WHEN received_at='' THEN ? ELSE received_at END,
    acked_at=CASE WHEN acked_at='' THEN ? ELSE acked_at END, delivery_state=?
WHERE seq=? AND (received_at='' OR acked_at='')`, stamp, stamp, WorkerMessageAcked, m.Seq); err != nil {
					return err
				}
				if m.ReceivedAt == nil {
					m.ReceivedAt = &at
				}
				if m.AckedAt == nil {
					m.AckedAt = &at
				}
				m.Delivery = WorkerMessageAcked
			}
			if blind {
				m.blind(after + int64(i) + 1)
				m.physical = 0
				page.Cursor = m.Seq
			}
		}
		return nil
	}
	if !ack {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return WorkerMessagePage{}, err
		}
		defer tx.Rollback()
		if err := read(tx); err != nil {
			return WorkerMessagePage{}, err
		}
		return page, nil
	}
	err := s.writeTx(ctx, func(conn *sql.Conn) error { return read(conn) })
	if err != nil {
		return WorkerMessagePage{}, err
	}
	return page, nil
}

// messageQuery is the shared surface of *sql.Conn and *sql.Tx the inbox read uses, so the same
// closure runs inside a read-only transaction or the acking write transaction.
type messageQuery interface {
	querier
	rowsQuerier
}

// The wake hint and push delivery must agree on redelivery, including the run
// that already consumed a message without explicitly acknowledging it.
const visibleWorker = `(m.sender_id=m.session_id OR NOT EXISTS (SELECT 1 FROM sessions WHERE id=m.recipient_id AND ` + blindRole + `))`
const pendingWorkerWhere = visibleWorker + ` AND session_id=? AND recipient_id=? AND (
  delivery_state='queued'
  OR (delivery_state='delivered' AND acked_at='' AND delivered_run<>? AND attempts < ?))`

// Source withdrawal is permanent, even after a new run has projected a fence.
const readableWorkerMessage = `NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy')
  AND scope_ref IN (m.session_id,m.recipient_id,m.sender_id))`

// HasPendingWorkerMessage checks for actionable input without reading a body,
// recording delivery or acknowledging the inbox. A withdrawn envelope can still
// be projected by the loop but is not a reason to interrupt a wait. Without a
// run identity an observer can identify queued input, not a new delivery run.
func (s *Store) HasPendingWorkerMessage(ctx context.Context, root, recipient, runID string) (bool, error) {
	var pending bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM worker_messages AS m WHERE `+pendingWorkerWhere+`
  AND (delivery_state='queued' OR ?<>'')
  AND `+readableWorkerMessage+`)`,
		root, recipient, runID, MaxWorkerMessageAttempts, runID).Scan(&pending)
	return pending, err
}

// PendingWorkerMessages returns the messages a run of recipient must still write into its request
// window: queued ones, and unacked delivered ones that no run has redelivered yet (bounded attempts).
// A message the run that receives it now already wrote is not returned again for that run.
func (s *Store) PendingWorkerMessages(ctx context.Context, root, recipient, runID string, limit int) ([]WorkerMessage, error) {
	if root == "" || recipient == "" {
		return nil, ErrInvalid
	}
	if limit <= 0 {
		limit = 4
	}
	limit = min(limit, 16)
	page, err := s.pendingWorkerBatch(ctx, root, recipient, runID, limit, false)
	if err != nil || len(page) < limit {
		return page, err
	}
	for _, m := range page {
		if !m.Withdrawn {
			return page, nil
		}
	}
	// Preserve FIFO unless withdrawn envelopes would fill every slot and
	// hide the message that interrupted the wait. Defer one envelope, not its ack.
	live, err := s.pendingWorkerBatch(ctx, root, recipient, runID, 1, true)
	if err != nil {
		return nil, err
	}
	if len(live) != 0 {
		page[limit-1] = live[0]
	}
	return page, nil
}

func (s *Store) pendingWorkerBatch(ctx context.Context, root, recipient, runID string, limit int, readableOnly bool) ([]WorkerMessage, error) {
	// Check the source fence in the same snapshot as the body. Never fetch
	// a withdrawn body into the loop or confuse consumer admission with source access.
	const fields = `SELECT seq,sender_id,recipient_id,message_id,`
	const from = `,created_at,received_at,delivery_state,delivered_seq,delivered_run,delivered_at,acked_at,attempts,msg_kind<>'direct',
 CASE WHEN EXISTS(SELECT 1 FROM sessions WHERE id=m.recipient_id AND ` + blindRole + `) THEN
 (SELECT count(*) FROM worker_messages w WHERE w.session_id=m.session_id AND w.recipient_id=m.recipient_id AND w.sender_id=w.session_id AND w.seq<=m.seq) ELSE 0 END
FROM worker_messages AS m WHERE ` + pendingWorkerWhere
	const order = ` ORDER BY seq LIMIT ?`
	query := fields + `CASE WHEN ` + readableWorkerMessage + ` THEN ` + messageBody + ` END` + from + order
	if readableOnly {
		query = fields + messageBody + from + ` AND ` + readableWorkerMessage + order
	}
	rows, err := s.db.QueryContext(ctx, query, root, recipient, runID, MaxWorkerMessageAttempts, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkerMessage{}
	for rows.Next() {
		m := WorkerMessage{RootID: root}
		var body sql.NullString
		var ordinal int64
		var created, received, deliveredAt, ackedAt string
		if err := rows.Scan(&m.Seq, &m.SenderID, &m.RecipientID, &m.ID, &body, &created, &received,
			&m.Delivery, &m.DeliveredSeq, &m.DeliveredRun, &deliveredAt, &ackedAt, &m.Attempts, &m.fact, &ordinal); err != nil {
			return nil, err
		}
		m.Body, m.Withdrawn = body.String, !body.Valid
		m.CreatedAt = parseTime(created)
		if received != "" {
			at := parseTime(received)
			m.ReceivedAt = &at
		}
		if deliveredAt != "" {
			at := parseTime(deliveredAt)
			m.DeliveredAt = &at
		}
		if ackedAt != "" {
			at := parseTime(ackedAt)
			m.AckedAt = &at
		}

		if ordinal > 0 {
			m.blind(ordinal)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeliveredWorkerMessage records the transcript row one message became in one run.
type DeliveredWorkerMessage struct {
	Seq           int64
	TranscriptSeq int64
}

// MarkWorkerMessagesDelivered moves messages to delivered and records the run and transcript row that
// carried them. The mark is idempotent: a seq already delivered by the same run keeps its row. A delivery
// is not a read: received_at stays the recipient's explicit inbox read.
func (s *Store) MarkWorkerMessagesDelivered(ctx context.Context, root, recipient, runID string, messages []DeliveredWorkerMessage) error {
	if root == "" || recipient == "" || len(messages) == 0 {
		return nil
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		for _, m := range messages {
			if _, err := conn.ExecContext(ctx, `UPDATE worker_messages AS m
SET delivery_state='delivered', delivered_run=?, delivered_seq=?, delivered_at=?, attempts=attempts+1
WHERE session_id=? AND recipient_id=? AND seq=? AND acked_at='' AND (delivered_run<>? OR delivered_seq<0) AND `+visibleWorker,
				runID, m.TranscriptSeq, at, root, recipient, m.Seq, runID); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}

// AckWorkerMessages acknowledges only explicitly selected messages, so a
// redelivery stops. It returns how many rows moved to acked.
func (s *Store) AckWorkerMessages(ctx context.Context, root, recipient string, seq ...int64) (int, error) {
	if root == "" || recipient == "" || len(seq) == 0 || len(seq) > MaxWorkerMessages {
		return 0, ErrInvalid
	}
	for _, v := range seq {
		if v < 0 {
			return 0, ErrInvalid
		}
	}
	selected, _ := json.Marshal(seq)
	var changed int64
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := workerMember(ctx, conn, root, recipient); err != nil {
			return err
		}
		result, err := conn.ExecContext(ctx, `UPDATE worker_messages AS m SET delivery_state=?, acked_at=?
WHERE session_id=? AND recipient_id=? AND acked_at='' AND (msg_kind='direct' OR delivery_state='delivered') AND seq IN (SELECT value FROM json_each(?)) AND `+visibleWorker, WorkerMessageAcked, now(), root, recipient, string(selected))
		if err != nil {
			return err
		}
		changed, err = result.RowsAffected()
		return err
	})
	return int(changed), err
}
