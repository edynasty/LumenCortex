package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

// CognitiveHintExternalSource records provenance for an external frozen precedent artifact cited by
// an experimental cognitive hint when the precedent lives outside the isolated single-session SQLite
// database (CORE-ACI-02). If SourceSessionID is non-empty, AppendCognitiveHint also verifies that no
// local source fence matches it.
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
	ExternalSources    []CognitiveHintExternalSource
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

	extSources := make([]CognitiveHintExternalSource, 0, len(w.ExternalSources))
	for _, ext := range w.ExternalSources {
		ext.SourceRef = strings.TrimSpace(ext.SourceRef)
		ext.DerivedFrom = strings.TrimSpace(ext.DerivedFrom)
		ext.SourceSessionID = strings.TrimSpace(ext.SourceSessionID)
		if err := checkLooseRef("external source ref", ext.SourceRef, true); err != nil {
			return -1, false, err
		}
		if err := checkLooseRef("external derived_from", ext.DerivedFrom, true); err != nil {
			return -1, false, err
		}
		if ext.SourceSessionID != "" {
			if err := checkID("external source session id", ext.SourceSessionID); err != nil {
				return -1, false, err
			}
		}
		if !slices.Contains(extSources, ext) {
			extSources = append(extSources, ext)
		}
	}

	// 1 idempotency/fence edge + same-DB session sources + external precedent sources must never
	// exceed MaxEdgesPerCommit, so source closure is never silently truncated.
	if 1+len(sources)+len(extSources) > MaxEdgesPerCommit {
		return -1, false, invalid("cognitive hint source closure (%d edges) exceeds max %d", 1+len(sources)+len(extSources), MaxEdgesPerCommit)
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
		for _, ext := range extSources {
			if ext.SourceSessionID != "" {
				if _, fenced, err := sessionFence(ctx, conn, ext.SourceSessionID); err != nil {
					return err
				} else if fenced {
					return ErrFenced
				}
			}
		}

		var appendErr error
		seq, appendErr = appendMessageRow(ctx, conn, w.Owner.SessionID, w.Message.Role, rawMsg)
		if appendErr != nil {
			return appendErr
		}

		targetRef := fmt.Sprintf("message:%s:%d", w.Owner.SessionID, seq)
		edges := make([]DerivedEdge, 0, 1+len(sources)+len(extSources))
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
		for _, ext := range extSources {
			edges = append(edges, DerivedEdge{
				Kind:            "message",
				TargetRef:       targetRef,
				SourceKind:      "artifact",
				SourceRef:       ext.SourceRef,
				OriginClass:     OriginExternalData,
				DerivedFrom:     ext.DerivedFrom,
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
