package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// ReviewRecords is an ephemeral projection for a running owner's final gate. No
// tool arguments, result bodies, assistant text or display columns are read.
type ReviewRecords struct {
	Inputs     []ReviewInput
	Executions []ExecutionRecord
	Files      []ReviewFile
	Delivery   []ReviewRequirement
	Partial    bool
}

type ReviewInput struct {
	Seq   int64
	Steer bool
	Text  string
}

type ReviewFile struct {
	ExecutionID, TargetRef string
	ContentDigest          string
	Changed, Complete      bool
}

// FileContentRef binds a file edge's observed effect and raw post-image in
// derived_from without changing its canonical Git target or lineage status.
func FileContentRef(digest string, changed bool) string {
	if digest == "" {
		return ""
	}
	if changed {
		return "delta:" + digest
	}
	return "same:" + digest
}

type ReviewRequirement struct {
	Path            string
	Absent, Changed bool
	Baseline        *taskstate.DeliverySnapshot
}

const (
	reviewMaxRecords = 64
	// A larger source is withheld whole, never cut through a credential before
	// masking. The runtime applies the much smaller review transport budget.
	reviewMaxMessageBytes = 64 << 10
)

// ReadReviewRecords pins visibility, owner, accepted inputs and mutation edges
// to one read snapshot. Workspace inspection happens only after releasing it.
func (s *Store) ReadReviewRecords(ctx context.Context, owner RunOwner) (ReviewRecords, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ReviewRecords{}, err
	}
	defer tx.Rollback()
	if err := requireNoticeOwner(ctx, tx, owner); err != nil {
		return ReviewRecords{}, err
	}
	projection, err := readProjection(ctx, tx, owner.SessionID)
	if err != nil {
		return ReviewRecords{}, err
	}
	if projection.Open || projection.Isolated != "" {
		return ReviewRecords{}, ErrFenced
	}
	var out ReviewRecords
	if err := out.readInputs(ctx, tx, owner, projection.Withheld); err != nil {
		return ReviewRecords{}, err
	}
	if err := out.readExecutions(ctx, tx, owner); err != nil {
		return ReviewRecords{}, err
	}
	if err := out.readFiles(ctx, tx, owner); err != nil {
		return ReviewRecords{}, err
	}
	if err := out.readDelivery(ctx, tx, owner.SessionID); err != nil {
		return ReviewRecords{}, err
	}
	return out, nil
}

func (out *ReviewRecords) readInputs(ctx context.Context, tx *sql.Tx, owner RunOwner, withheld []int64) error {
	// Anchor the turn before applying visibility checks: a withdrawn prompt
	// must not cause an older instruction to be selected in its place. A
	// resume starts a new turn but is not itself a human instruction.
	var input ReviewInput
	var text sql.NullString
	var resume, images bool
	err := tx.QueryRowContext(ctx, `WITH first_answer AS (
		SELECT first_seq,last_seq,request_id FROM request_envelopes
		WHERE session_id=?1 AND run_id=?2 AND purpose='main' AND state='answered' AND answered_seq IS NOT NULL
		ORDER BY answered_seq LIMIT 1)
		SELECT m.seq, CASE WHEN length(CAST(m.json AS BLOB))<=?3 AND NOT EXISTS (
			SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN
			('message:'||?1||':'||m.seq,'request:'||a.request_id)) THEN json_extract(m.json,'$.content') END,
		coalesce(json_extract(m.json,'$.origin'),'')='resume', coalesce(json_array_length(m.json,'$.images'),0)>0
		FROM first_answer a CROSS JOIN session_messages m
		WHERE m.session_id=?1 AND m.role='user' AND m.seq BETWEEN a.first_seq AND a.last_seq
		AND m.seq>coalesce((SELECT max(seq) FROM session_messages WHERE session_id=?1 AND role='assistant'
			AND seq BETWEEN a.first_seq AND a.last_seq),-1)
		AND coalesce(json_extract(m.json,'$.origin'),'') IN ('','resume')
		ORDER BY m.seq DESC LIMIT 1`, owner.SessionID, owner.RunID, reviewMaxMessageBytes).Scan(&input.Seq, &text, &resume, &images)
	if errors.Is(err, sql.ErrNoRows) {
		// An owner alone is not proof that a request was ever answered.
		if err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM request_envelopes
			WHERE session_id=? AND run_id=? AND purpose='main' AND state='answered' AND answered_seq IS NOT NULL)`,
			owner.SessionID, owner.RunID).Scan(&out.Partial); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !resume {
		// Review projects text only; even a small omitted image can carry
		// the essential instruction. Never select the image bytes themselves.
		out.Partial = images
		if _, hidden := slices.BinarySearch(withheld, input.Seq); text.Valid && !hidden {
			input.Text = text.String
			out.Inputs = append(out.Inputs, input)
		} else {
			out.Partial = true
		}
	}
	// The queue's run_id is the addressee, not proof of observation. A steer
	// left unobserved on interruption may first be seen by this successor.
	rows, err := tx.QueryContext(ctx, `SELECT s.applied_seq, CASE WHEN NOT EXISTS (
		SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN
		('message:'||?1||':'||s.applied_seq,'request:'||a.request_id)) THEN s.body END
		FROM steer_messages s JOIN request_envelopes a ON a.session_id=s.session_id AND a.answered_seq=s.observed_seq
		JOIN session_messages m ON m.session_id=s.session_id AND m.seq=s.applied_seq
		WHERE s.session_id=?1 AND a.run_id=?2 AND a.state='answered' AND a.purpose='main'
		AND (`+steerExposureSQL+`) AND m.role='user' AND json_extract(m.json,'$.origin')='steer'
		ORDER BY s.applied_seq LIMIT ?3`, owner.SessionID, owner.RunID, reviewMaxRecords+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for n := len(out.Inputs); rows.Next(); n++ {
		if n == reviewMaxRecords {
			out.Partial = true
			break
		}
		var seq int64
		if err := rows.Scan(&seq, &text); err != nil {
			return err
		}
		if _, hidden := slices.BinarySearch(withheld, seq); !text.Valid || hidden {
			out.Partial = true
			continue
		}
		out.Inputs = append(out.Inputs, ReviewInput{Seq: seq, Steer: true, Text: text.String})
	}
	return rows.Err()
}

func (out *ReviewRecords) readExecutions(ctx context.Context, tx *sql.Tx, owner RunOwner) error {
	// Nested admissions have their own execution_id and the same answered
	// request as their parent. Do not join on model-supplied tool call IDs.
	rows, err := tx.QueryContext(ctx, `SELECT x.execution_id,x.tool_name,x.outcome,coalesce(x.coverage,'unavailable'),
		x.lineage_complete,x.pre_unavailable,coalesce(x.pre_ref,''),coalesce(x.post_ref,''),
		a.answered_seq IS NULL OR EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN
		('request:'||x.source_ref,'execution:'||x.execution_id,'message:'||?1||':'||a.answered_seq))
		FROM derived_origins x LEFT JOIN request_envelopes a ON a.request_id=x.source_ref AND x.source_kind='request'
		AND a.session_id=x.session_id AND a.run_id=x.run_id AND a.purpose='main' AND a.state='answered'
		WHERE x.session_id=?1 AND x.run_id=?2 AND x.kind='execution' ORDER BY x.id DESC LIMIT ?3`,
		owner.SessionID, owner.RunID, reviewMaxRecords+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for n := 0; rows.Next(); n++ {
		if n == reviewMaxRecords {
			out.Partial = true
			break
		}
		var x ExecutionRecord
		var withheld bool
		if err := rows.Scan(&x.ExecutionID, &x.ToolName, &x.Outcome, &x.Coverage, &x.LineageComplete, &x.PreUnavailable, &x.PreRef, &x.PostRef, &withheld); err != nil {
			return err
		}
		if withheld {
			out.Partial = true
			continue
		}
		out.Executions = append(out.Executions, x)
	}
	return rows.Err()
}

func (out *ReviewRecords) readFiles(ctx context.Context, tx *sql.Tx, owner RunOwner) error {
	// Newest first by edge commit, not dispatch order. An incomplete or
	// unavailable latest image must never fall back to a prior successful one.
	rows, err := tx.QueryContext(ctx, `SELECT f.execution_id,f.target_ref,f.lineage_complete,coalesce(f.derived_from,''),
		EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN
		('file:'||f.target_ref,'execution:'||x.execution_id,'request:'||f.source_ref,'message:'||?1||':'||a.answered_seq))
		FROM derived_origins f JOIN derived_origins x ON x.kind='execution' AND x.execution_id=f.execution_id
		AND x.session_id=f.session_id AND x.run_id=f.run_id AND x.source_ref=f.source_ref
		JOIN request_envelopes a ON a.request_id=x.source_ref AND a.session_id=x.session_id AND a.run_id=x.run_id
		AND a.purpose='main' AND a.state='answered' AND a.answered_seq IS NOT NULL
		WHERE f.session_id=?1 AND f.run_id=?2 AND f.kind='file' AND f.source_kind='request'
		AND f.origin_class='agent_generated' ORDER BY f.id DESC LIMIT ?3`, owner.SessionID, owner.RunID, reviewMaxRecords+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Files) == reviewMaxRecords {
			out.Partial = true
			break
		}
		var f ReviewFile
		var fenced bool
		var content string
		if err := rows.Scan(&f.ExecutionID, &f.TargetRef, &f.Complete, &content, &fenced); err != nil {
			return err
		}
		if fenced {
			return ErrFenced
		}
		if digest, ok := strings.CutPrefix(content, "delta:"); ok {
			f.ContentDigest, f.Changed = digest, true
		} else if digest, ok := strings.CutPrefix(content, "same:"); ok {
			f.ContentDigest = digest
		}
		out.Files = append(out.Files, f)
	}
	return rows.Err()
}

// Only host declarations and their saved native baselines cross this boundary,
// never a Task State document or issue description. They cannot create edges.
func (out *ReviewRecords) readDelivery(ctx context.Context, tx *sql.Tx, id string) error {
	rows, err := tx.QueryContext(ctx, `SELECT value->>'$.path',coalesce(value->>'$.absent',0),coalesce(value->>'$.changed',0),
		CASE WHEN value->>'$.changed' THEN value->>'$.baseline' END
		FROM json_each((SELECT json FROM task_states WHERE session_id=? ORDER BY version DESC LIMIT 1),'$.delivery.files') LIMIT 33`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Delivery) == 32 {
			out.Partial = true
			break
		}
		var r ReviewRequirement
		var baseline []byte
		if err := rows.Scan(&r.Path, &r.Absent, &r.Changed, &baseline); err != nil {
			return err
		}
		if baseline != nil {
			if err := json.Unmarshal(baseline, &r.Baseline); err != nil {
				return err
			}
		}
		out.Delivery = append(out.Delivery, r)
	}
	return rows.Err()
}
