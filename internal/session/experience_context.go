package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// ExperienceContext returns current locators owned or adopted by this reader. A thread projection
// does not need unrelated graph nodes or edges. Selection, latest revision and visibility are read
// in one snapshot; the normal scope/source/consumer fences remain authoritative.
func (s *Store) ExperienceContext(ctx context.Context, reader knowledge.Reader) ([]knowledge.Node, error) {
	nodes := []knowledge.Node{}
	err := s.readCognition(ctx, func(conn *sql.Conn) error {
		if err := cognitiveReader(ctx, conn, reader); err != nil {
			return err
		}
		ids, err := selectStrings(ctx, conn, `SELECT DISTINCT n.id FROM derived_origins d
			JOIN cognition_nodes n ON n.session_id=d.session_id AND d.target_ref='cognition:' || n.id
			WHERE d.source_kind='session' AND d.source_ref=? AND d.kind='artifact'
			AND n.kind='experience'
			AND n.version=(SELECT max(current.version) FROM cognition_nodes current WHERE current.id=n.id)
			ORDER BY n.id`, reader.SessionID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			n, err := loadCognitiveNode(ctx, conn, id, 0)
			if err != nil {
				return err
			}
			visible, err := cognitiveVisible(ctx, conn, n, reader)
			if err != nil {
				return err
			}
			if visible {
				nodes = append(nodes, n)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return nodes, nil
}

// ExperienceContextBounded supplies only a bounded page of current, authorized locators.
// Authorization filters precede the sentinel; hidden records do not consume the page or
// report partiality. The native Go visibility check remains authoritative for all emitted rows.
func (s *Store) ExperienceContextBounded(ctx context.Context, reader knowledge.Reader) (nodes []knowledge.Node, more bool, err error) {
	err = s.readCognition(ctx, func(conn *sql.Conn) error {
		if err := cognitiveReader(ctx, conn, reader); err != nil {
			return err
		}
		var active bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM maintenance_state WHERE id=1)`).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrMaintenanceOff
		}
		on, err := contextExperienceCognitionAllowed(ctx, conn, reader.SessionID)
		if err != nil {
			return err
		}
		if !on {
			return ErrRunCognitionDisabled
		}
		// The source reader produced by Engine.cognitiveReader binds exactly this one SourceID.
		// No global scope is accepted; legacy/unrecognized scopes cannot consume the sentinel.
		ids, err := selectStrings(ctx, conn, `SELECT DISTINCT n.id FROM derived_origins d
			JOIN cognition_nodes n ON n.session_id=d.session_id AND d.target_ref='cognition:' || n.id
			WHERE d.source_kind='session' AND d.source_ref=?1 AND d.kind='artifact'
			AND n.kind='experience'
			AND n.version=(SELECT max(current.version) FROM cognition_nodes current WHERE current.id=n.id)
			AND json_extract(n.json,'$.scope.ownerId')=?2 AND json_extract(n.json,'$.scope.projectId')=?3
			AND (json_extract(n.json,'$.scope.kind')='project'
			  OR (json_extract(n.json,'$.scope.workspaceId')=?4 AND (
			    json_extract(n.json,'$.scope.kind')='workspace'
			    OR (json_extract(n.json,'$.scope.sessionId')=?1 AND (
			      json_extract(n.json,'$.scope.kind')='session'
			      OR (json_extract(n.json,'$.scope.kind')='reader' AND json_extract(n.json,'$.scope.readerId')=?5)
			      OR (json_extract(n.json,'$.scope.kind')='source' AND json_extract(n.json,'$.scope.sourceId')=?1))))))
			AND NOT EXISTS (SELECT 1 FROM source_fences f WHERE f.scope_kind='session' AND f.scope_ref=n.session_id)
			AND NOT EXISTS (
			  SELECT 1 FROM json_each(n.json,'$.sources') src
			  LEFT JOIN sessions related ON related.id=json_extract(src.value,'$.sessionId')
			  WHERE related.id IS NULL
			     OR EXISTS (SELECT 1 FROM source_fences f WHERE f.scope_kind='session' AND f.scope_ref=related.id))
			AND NOT EXISTS (
			  SELECT 1 FROM json_each(n.json,'$.experience.uses') u
			  LEFT JOIN sessions related ON related.id=json_extract(u.value,'$.consumerId')
			  WHERE related.id IS NULL
			     OR EXISTS (SELECT 1 FROM source_fences f WHERE f.scope_kind='session' AND f.scope_ref=related.id))
			ORDER BY n.id LIMIT 129`, reader.SessionID, reader.OwnerID, reader.ProjectID, reader.WorkspaceID, reader.ID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			n, err := loadCognitiveNode(ctx, conn, id, 0)
			if err != nil {
				return err
			}
			ok, err := cognitiveVisible(ctx, conn, n, reader)
			if err != nil {
				return err
			}
			if !ok {
				// The source cut is not independently proved; never count this record as visible.
				return ErrCognitiveCorrupt
			}
			if len(nodes) == 128 {
				more = true
				break
			}
			nodes = append(nodes, n)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return nodes, more, nil
}

// ContextVerificationBasis pins the current task state and lifecycle epoch without reading or
// returning a transcript, provider request, or command receipt.
type ContextVerificationBasis struct {
	Task     TaskStateRow
	RunID    string
	RunEpoch int64
}

func (s *Store) ReadContextVerificationBasis(ctx context.Context, id string) (ContextVerificationBasis, error) {
	var out ContextVerificationBasis
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := sessionExists(ctx, tx, id); err != nil {
		return out, err
	}
	if _, fenced, err := sessionFence(ctx, tx, id); err != nil {
		return out, err
	} else if fenced {
		return out, ErrFenced
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(current_run_id,''),run_epoch FROM sessions WHERE id=?`, id).
		Scan(&out.RunID, &out.RunEpoch); err != nil {
		return out, err
	}
	out.Task, err = latestTaskState(ctx, tx, id)
	return out, err
}

// ContextWindowSample is private read-side evidence. In particular RequestID, RunID and
// budget JSON are never serialized by a Host view.
type ContextWindowSample struct {
	RequestID, RunID, LinkedRequestID, Mode        string
	CurrentRunID, Status                           string
	RunEpoch, StateVersion, WindowFloor            int64
	ShakeBeforeSeq                                 int64
	Step, AnsweredSeq, FirstSeq, LastSeq           sql.NullInt64
	DroppedGroups, Used                            sql.NullInt64
	ResetFloor, ResetVersion                       sql.NullInt64
	ResetAt, AnsweredAt                            time.Time
	CompactFloor                                   sql.NullInt64
	CompactAt                                      time.Time
	Budget                                         string
	AssistantExists, AnswerRetained, StepRowExists bool
}

// ReadContextWindowSample binds the latest answered main request to its retained assistant row,
// exact step, current floor and retained reset transition in one read-only SQLite snapshot.
func (s *Store) ReadContextWindowSample(ctx context.Context, id string) (ContextWindowSample, error) {
	var out ContextWindowSample
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := sessionExists(ctx, tx, id); err != nil {
		return out, err
	}
	if _, fenced, err := sessionFence(ctx, tx, id); err != nil {
		return out, err
	} else if fenced {
		return out, ErrFenced
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(current_run_id,''),run_epoch,status
		FROM sessions WHERE id=?`, id).Scan(&out.CurrentRunID, &out.RunEpoch, &out.Status); err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, `SELECT version,
		CASE WHEN j IS NULL THEN -1
			WHEN json_type(j,'$.windowStartSeq')='integer' THEN json_extract(j,'$.windowStartSeq')
			WHEN json_type(j,'$.windowStartSeq') IS NULL THEN 0 ELSE -1 END,
		CASE WHEN j IS NULL THEN -1
			WHEN json_type(j,'$.shakeBeforeSeq')='integer' THEN json_extract(j,'$.shakeBeforeSeq')
			WHEN json_type(j,'$.shakeBeforeSeq') IS NULL THEN 0 ELSE -1 END
		FROM (SELECT version, CASE WHEN json_valid(json)=1 THEN CASE WHEN json_type(json)='object' THEN json END END AS j
			FROM task_states WHERE session_id=? ORDER BY version DESC LIMIT 1)`, id).
		Scan(&out.StateVersion, &out.WindowFloor, &out.ShakeBeforeSeq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	for _, t := range []struct {
		reason string
		floor  *sql.NullInt64
		at     *time.Time
	}{{"context_reset", &out.ResetFloor, &out.ResetAt}, {"context_compact", &out.CompactFloor, &out.CompactAt}} {
		var version sql.NullInt64
		var at string
		err = tx.QueryRowContext(ctx, `SELECT version, CASE
			WHEN json_valid(json)=1 THEN CASE
				WHEN json_type(json)='object' AND json_type(json,'$.windowStartSeq')='integer' THEN json_extract(json,'$.windowStartSeq') END
			END, created_at
			FROM task_states WHERE session_id=? AND reason=? ORDER BY version DESC LIMIT 1`,
			id, t.reason).Scan(&version, t.floor, &at)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		if t.reason == "context_reset" {
			out.ResetVersion = version
		}
		*t.at, _ = time.Parse(time.RFC3339Nano, at)
	}
	var answeredAt string
	err = tx.QueryRowContext(ctx, `SELECT request_id,COALESCE(run_id,''),step,answered_seq,first_seq,last_seq,updated_at,
		EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=e.session_id AND m.seq=e.answered_seq AND m.role='assistant')
		FROM request_envelopes e WHERE session_id=? AND purpose='main' AND state='answered' AND answered_seq IS NOT NULL
		ORDER BY answered_seq DESC,request_id LIMIT 1`, id).
		Scan(&out.RequestID, &out.RunID, &out.Step, &out.AnsweredSeq, &out.FirstSeq, &out.LastSeq, &answeredAt, &out.AnswerRetained)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_messages WHERE session_id=? AND role='assistant')`, id).
			Scan(&out.AssistantExists)
		return out, err
	}
	if err != nil {
		return out, err
	}
	out.AnsweredAt, _ = time.Parse(time.RFC3339Nano, answeredAt)
	if !out.Step.Valid || !out.AnswerRetained {
		return out, nil
	}
	err = tx.QueryRowContext(ctx, `SELECT
		CASE WHEN j IS NOT NULL AND json_type(j,'$.projection.requestId')='text' AND length(json_extract(j,'$.projection.requestId'))<=128 THEN json_extract(j,'$.projection.requestId') ELSE '' END,
		CASE WHEN j IS NOT NULL AND json_extract(j,'$.projection.mode') IN ('full','compact') THEN json_extract(j,'$.projection.mode') ELSE '' END,
		CASE WHEN j IS NOT NULL AND json_type(j,'$.window.dropped')='integer' THEN json_extract(j,'$.window.dropped') END,
		CASE WHEN j IS NOT NULL AND json_type(j,'$.window.tokens')='integer' THEN json_extract(j,'$.window.tokens') END,
		CASE WHEN j IS NOT NULL AND json_type(j,'$.contextBudget')='object' AND length(json_extract(j,'$.contextBudget'))<=4096
		  THEN json_extract(j,'$.contextBudget') ELSE '' END
		FROM (SELECT CASE WHEN json_valid(json)=1 THEN CASE WHEN json_type(json)='object' THEN json END END AS j
			FROM agent_steps WHERE session_id=? AND step=?)`, id, out.Step.Int64).
		Scan(&out.LinkedRequestID, &out.Mode, &out.DroppedGroups, &out.Used, &out.Budget)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	out.StepRowExists = err == nil
	return out, err
}
