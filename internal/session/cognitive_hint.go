package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

// CognitiveHintExternalSource describes a cross-store source. AppendCognitiveHint rejects it:
// a local fence cannot authorize exposure or withdraw copies on behalf of another store.
type CognitiveHintExternalSource struct {
	SourceRef       string
	DerivedFrom     string
	SourceSessionID string
}

// CognitiveHintWrite is an atomic, idempotent, fence-checked cognitive hint append (CORE-ACI-02).
// The transcript row and its derived_origins edges commit in one BEGIN IMMEDIATE transaction only
// while Owner still owns the session, the consumer and all cited sources are unfenced, and the
// global source_fences epoch still equals ExpectedFenceEpoch.
type CognitiveHintWrite struct {
	Owner              RunOwner
	HintID             string
	ExpectedFenceEpoch int64
	Message            protocol.Message
	SourceSessionIDs   []string
	ExternalSources    []CognitiveHintExternalSource // Unsupported; non-empty input is refused.
}

// AppendCognitiveHint atomically commits one OriginCognitiveHint row together with its idempotency
// edge and full source-closure derived_origins edges. Re-submitting the same HintID for the same
// session under a valid unfenced state returns the already-committed seq with alreadyDelivered=true
// without writing a duplicate row.
func (s *Store) AppendCognitiveHint(ctx context.Context, w CognitiveHintWrite) (int64, bool, error) {
	if err := checkID("hint id", w.HintID); err != nil {
		return -1, false, err
	}
	if w.ExpectedFenceEpoch < 0 {
		return -1, false, invalid("expected fence epoch must be non-negative")
	}
	if w.Message.Role != "user" {
		return -1, false, invalid("cognitive hint role must be user")
	}
	if w.Message.Origin != protocol.OriginCognitiveHint {
		return -1, false, invalid("cognitive hint origin must be %s", protocol.OriginCognitiveHint)
	}
	if strings.TrimSpace(w.Message.Content) == "" {
		return -1, false, invalid("cognitive hint content is required")
	}
	if len(w.Message.ToolCalls) > 0 || w.Message.ToolCallID != "" || w.Message.Name != "" {
		return -1, false, invalid("cognitive hint cannot carry tool call fields")
	}

	sources := make([]string, 0, len(w.SourceSessionIDs))
	for _, rawSrc := range w.SourceSessionIDs {
		src := strings.TrimSpace(rawSrc)
		if err := checkID("source session id", src); err != nil {
			return -1, false, err
		}
		if src == w.Owner.SessionID {
			return -1, false, invalid("cognitive hint cannot cite consumer session %q as a cross-session source", src)
		}
		if !slices.Contains(sources, src) {
			sources = append(sources, src)
		}
	}
	slices.Sort(sources)

	if len(w.ExternalSources) != 0 {
		return -1, false, invalid("cognitive hint sources must belong to the consumer's revocation authority")
	}
	if 1+len(sources) > MaxEdgesPerCommit {
		return -1, false, invalid("cognitive hint source closure (%d edges) exceeds max %d", 1+len(sources), MaxEdgesPerCommit)
	}

	rawMsg, err := json.Marshal(w.Message)
	if err != nil {
		return -1, false, err
	}

	hintSourceRef := "hint:" + w.HintID
	targetPrefix := "message:" + w.Owner.SessionID + ":"
	var (
		seq              int64 = -1
		alreadyDelivered bool
	)
	err = s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireNoticeOwner(ctx, conn, w.Owner); err != nil {
			return err
		}
		if _, fenced, err := consumerFence(ctx, conn, w.Owner.SessionID); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		var currentEpoch int64
		if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(epoch), 0) FROM source_fences`).Scan(&currentEpoch); err != nil {
			return err
		}
		if currentEpoch != w.ExpectedFenceEpoch {
			return ErrFenced
		}

		// Idempotency check inside the same transaction: never commit a duplicate row for the same
		// HintID in this session.
		var existingTarget string
		qErr := conn.QueryRowContext(ctx, `
			SELECT target_ref FROM derived_origins
			WHERE session_id = ? AND kind = 'message' AND source_kind = 'artifact' AND source_ref = ?
			ORDER BY id ASC LIMIT 1`,
			w.Owner.SessionID, hintSourceRef,
		).Scan(&existingTarget)
		switch {
		case qErr == nil:
			if strings.HasPrefix(existingTarget, targetPrefix) {
				parsedSeq, parseErr := strconv.ParseInt(strings.TrimPrefix(existingTarget, targetPrefix), 10, 64)
				if parseErr == nil && parsedSeq >= 0 {
					seq = parsedSeq
					alreadyDelivered = true
					return nil
				}
			}
			return invalid("existing hint target_ref %q is malformed", existingTarget)
		case !errors.Is(qErr, sql.ErrNoRows):
			return qErr
		}

		// Verify every same-DB source exists and is unfenced before appending the hint row.
		for _, src := range sources {
			if err := sessionExists(ctx, conn, src); err != nil {
				return err
			}
			if _, fenced, err := sessionFence(ctx, conn, src); err != nil {
				return err
			} else if fenced {
				return ErrFenced
			}
		}

		var appendErr error
		seq, appendErr = appendMessageRow(ctx, conn, w.Owner.SessionID, w.Message.Role, rawMsg)
		if appendErr != nil {
			return appendErr
		}

		targetRef := fmt.Sprintf("message:%s:%d", w.Owner.SessionID, seq)
		edges := make([]DerivedEdge, 0, 1+len(sources))
		edges = append(edges, DerivedEdge{
			Kind:            "message",
			TargetRef:       targetRef,
			SourceKind:      "artifact",
			SourceRef:       hintSourceRef,
			OriginClass:     OriginAgentGen,
			DerivedFrom:     fmt.Sprintf("fence_epoch:%d", w.ExpectedFenceEpoch),
			LineageComplete: true,
		})
		for _, src := range sources {
			var last int64
			if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), -1) FROM session_messages WHERE session_id = ?`, src).Scan(&last); err != nil {
				return err
			}
			edges = append(edges, DerivedEdge{
				Kind:            "message",
				TargetRef:       targetRef,
				SourceKind:      SourceSession,
				SourceRef:       src,
				OriginClass:     OriginAgentGen,
				DerivedFrom:     fmt.Sprintf("session:%s@%d", src, last),
				LineageComplete: true,
			})
		}
		return insertEdges(ctx, conn, w.Owner.SessionID, w.Owner.RunID, "", edges)
	})
	if err != nil {
		return -1, false, err
	}
	return seq, alreadyDelivered, nil
}

// SeedFrozenPrecedent creates an independently pinned diagnostic fixture, not a copy of a session
// from another store. This local source owns the original row and its withdrawal.
func (s *Store) SeedFrozenPrecedent(ctx context.Context, id, summary, body, digest string) error {
	if err := checkID("frozen precedent id", id); err != nil {
		return err
	}
	if summary == "" || body == "" || fmt.Sprintf("%x", sha256.Sum256([]byte(summary+"\n"+body))) != digest {
		return invalid("missing or mismatched frozen precedent content")
	}
	raw, err := json.Marshal(protocol.Message{Role: "user", Content: body})
	if err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if _, fenced, err := sessionFence(ctx, conn, id); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		if err := insertSession(ctx, conn, Session{ID: id, Goal: summary, Status: "completed"}); err != nil {
			return err
		}
		seq, err := appendMessageRow(ctx, conn, id, "user", raw)
		if err != nil {
			return err
		}
		return insertEdges(ctx, conn, id, "", "", []DerivedEdge{{
			Kind: "message", TargetRef: fmt.Sprintf("message:%s:%d", id, seq),
			SourceKind: "artifact", SourceRef: "frozen-precedent:" + digest,
			OriginClass: OriginExternalData, LineageComplete: true,
		}})
	})
}

const frozenPrecedentRow = `FROM sessions s JOIN session_messages m ON m.session_id = s.id
	JOIN derived_origins d ON d.session_id = s.id AND d.target_ref = 'message:' || s.id || ':0'
	WHERE s.id = ? AND s.run_epoch = 0 AND s.status = 'completed'
	AND m.seq = 0 AND m.role = 'user'
	AND d.kind = 'message' AND d.source_kind = 'artifact' AND d.origin_class = 'external_data'
	AND d.source_ref LIKE 'frozen-precedent:%' AND d.lineage_complete = 1
	AND (SELECT COUNT(*) FROM session_messages WHERE session_id = s.id) = 1
	AND (SELECT COUNT(*) FROM derived_origins WHERE session_id = s.id) = 1`

func frozenPrecedentRoot(ctx context.Context, q rowQuerier, id string) (bool, error) {
	var rooted bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 `+frozenPrecedentRow+`)`, id).Scan(&rooted)
	return rooted, err
}

// ReadFrozenPrecedent reads precisely row zero under a single snapshot of the local store. The
// tool result must cite id so Core rechecks the source fence at result commit.
func (s *Store) ReadFrozenPrecedent(ctx context.Context, consumer, id string) (string, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, fenced, err := consumerFence(ctx, tx, consumer); err != nil || fenced {
		if err == nil {
			err = ErrFenced
		}
		return "", err
	}
	if fenced, err := sourceFenced(ctx, tx, SourceSession, id); err != nil || fenced {
		if err == nil {
			err = ErrFenced
		}
		return "", err
	}
	var title, body, artifact string
	err = tx.QueryRowContext(ctx, `SELECT s.goal, json_extract(m.json, '$.content'), d.source_ref `+frozenPrecedentRow, id).Scan(&title, &body, &artifact)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if artifact != fmt.Sprintf("frozen-precedent:%x", sha256.Sum256([]byte(title+"\n"+body))) {
		return "", ErrInvalid
	}
	return body, nil
}
