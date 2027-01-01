package session

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// ContextMark is a physical, inclusive transcript interval, never a transcript
// message. The store assigns revisions and derives the source rows and digest.
type ContextMark struct {
	Kind                                         string
	Revision, OpenSeq, From, Through             int64
	Goal, Outcome, Finding, Anchor, AnchorDigest string
	WitnessJSON                                  json.RawMessage
	TargetSessionID                              string
}

// ContextChange appends one indivisible batch at Expected. Cause is the
// execution id or the unique owner-issued activation/settlement id.
type ContextChange struct {
	Expected int64
	Cause    string
	Marks    []ContextMark
}

// ContextState is the projection since the most recent reset. Open is a
// stack; Pending and Folds are disjoint and in transcript order.
type ContextState struct {
	Revision             int64
	Open, Pending, Folds []ContextMark
}

var ErrContextConflict = errors.New("context marks changed since they were read")

// ErrFoldFenced is a rejected certificate, not a revoked consumer. Only the
// transaction that checked consumerFence can make this distinction.
var ErrFoldFenced = fmt.Errorf("context certificate withdrawn: %w", ErrFenced)

// z is the issuing interval, including both answers that supplied prose.
// A session-only dependency has no narrower coordinates (NULL bounds).
// Local reads can have neither an execution nor a derived edge, so also
// check answered requests and physical messages directly.
const contextEvidenceFenced = `(EXISTS (SELECT 1 FROM request_envelopes r WHERE r.session_id=z.id AND r.answered_seq IS NOT NULL AND (z.lo IS NULL OR r.answered_seq BETWEEN z.lo AND z.hi) AND ` + invalidImageProof + `) OR EXISTS (SELECT 1 FROM source_fences f WHERE f.scope_kind='source' AND (
	f.scope_ref='session:'||z.id
	OR EXISTS (SELECT 1 FROM derived_origins d WHERE d.session_id=z.id AND d.origin_class NOT IN ('vision_caption','attachment_projection','tool_image')
  AND (f.scope_ref=d.source_kind||':'||d.source_ref OR (f.scope_ref=d.kind||':'||d.target_ref
		AND (z.lo IS NULL OR d.source_kind<>'request' OR EXISTS (
			SELECT 1 FROM request_envelopes r WHERE r.session_id=z.id AND r.request_id=d.source_ref
			AND r.answered_seq BETWEEN z.lo AND z.hi)))))
	OR EXISTS (SELECT 1 FROM request_envelopes r WHERE r.session_id=z.id AND f.scope_ref='request:'||r.request_id
		AND (z.lo IS NULL OR r.answered_seq BETWEEN z.lo AND z.hi))
	OR EXISTS (SELECT 1 FROM session_messages t WHERE t.session_id=z.id AND f.scope_ref='message:'||z.id||':'||t.seq
		AND (z.lo IS NULL OR t.seq BETWEEN z.lo AND z.hi)))))`

// The working snapshot can differ from both the execution and HEAD. A
// deletion may leave the HEAD blob as the only remaining file identity.
const contextResidueFenced = `EXISTS (SELECT 1 FROM json_each(m.witness_json,'$.residueAtClose.files') b
	JOIN source_fences f ON f.scope_kind='source' AND f.scope_ref IN (
		'file:'||(b.value->>'$.path')||'@'||(b.value->>'$.blob'),
		'file:'||(b.value->>'$.path')||'@'||(b.value->>'$.headBlob')))`

// i names a source session in the input closure, not the consumer.
const contextInputFenced = `EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=i.id)
	OR EXISTS (SELECT 1 FROM (SELECT i.id AS id,NULL AS lo,NULL AS hi) z WHERE ` + contextEvidenceFenced + `)
	OR EXISTS (SELECT 1 FROM session_context_marks m WHERE m.session_id=i.id AND m.kind IN ('candidate','fold')
		AND ` + contextResidueFenced + `)`

// Missing dependencies are unsafe too. Never rely solely on consumerFence:
// projection may acknowledge the reader's fence but not restore its source.
const contextUnsafe = `m.kind='withdrawn'
	OR EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=m.session_id
		AND json_extract(tombstone_json,'$.projected') IS NULL)
	OR EXISTS (SELECT 1 FROM (SELECT m.session_id AS id,m.open_seq AS lo,
		coalesce((SELECT c.through_seq+1 FROM session_context_marks c WHERE c.session_id=m.session_id
			AND c.open_seq=m.open_seq AND c.kind='close'),m.through_seq) AS hi) z WHERE ` + contextEvidenceFenced + `)
	OR ` + contextResidueFenced + `
	OR m.source_count<>(SELECT count(*) FROM session_context_marks s
		WHERE s.kind='fold_source' AND s.session_id=m.session_id AND s.source_revision=m.revision)
	OR EXISTS (SELECT 1 FROM session_context_marks s
		WHERE s.kind='fold_source' AND s.session_id=m.session_id AND s.source_revision=m.revision
		AND NOT EXISTS (SELECT 1 FROM sessions i WHERE i.id=s.target_session_id AND NOT (` + contextInputFenced + `)))`

// ContextMarks reads the revision, source fences and frozen bytes in one
// snapshot. Neither projection nor activation consults the current workspace.
func (s *Store) ContextMarks(ctx context.Context, id string) (ContextState, error) {
	return readContextMarks(ctx, s.db, id)
}

func readContextMarks(ctx context.Context, q rowsQuerier, id string) (ContextState, error) {
	rows, err := q.QueryContext(ctx, `SELECT (SELECT max(revision) FROM session_context_marks WHERE session_id=?1),
		m.revision,coalesce(nullif(m.withdrawn_kind,''),m.kind),m.open_seq,m.from_seq,m.through_seq,
		m.goal,m.outcome,m.anchor,m.anchor_digest,m.witness_json,(`+contextUnsafe+`)
		FROM session_context_marks m WHERE m.session_id=?1 AND m.kind<>'fold_source'
		AND m.revision>=coalesce((SELECT max(revision) FROM session_context_marks WHERE session_id=?1 AND kind='reset'),0)
		ORDER BY m.revision`, id)
	if err != nil {
		return ContextState{}, err
	}
	defer rows.Close()
	var state ContextState
	pending := make(map[int64]ContextMark)
	for rows.Next() {
		var m ContextMark
		var witness string
		var unsafe bool
		if err := rows.Scan(&state.Revision, &m.Revision, &m.Kind, &m.OpenSeq, &m.From, &m.Through,
			&m.Goal, &m.Outcome, &m.Anchor, &m.AnchorDigest, &witness, &unsafe); err != nil {
			return ContextState{}, err
		}
		switch m.Kind {
		case "open":
			// Permit settlement, but never certify a span with a lost goal.
			if unsafe {
				m.Goal = ""
			}
			state.Open = append(state.Open, m)
		case "close":
			if n := len(state.Open); n > 0 && state.Open[n-1].OpenSeq == m.OpenSeq {
				state.Open = state.Open[:n-1]
			}
		case "candidate", "fold":
			if unsafe || m.AnchorDigest != digestOrEmpty(m.Anchor) {
				if m.Kind == "candidate" {
					continue
				}
				m = ContextMark{Kind: "withdrawn", Revision: m.Revision, OpenSeq: m.OpenSeq, From: m.From, Through: m.Through}
			} else {
				m.WitnessJSON = json.RawMessage(witness)
			}
			if m.Kind == "candidate" {
				pending[m.From] = m
			} else {
				delete(pending, m.From)
				state.Folds = append(state.Folds, m)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return ContextState{}, err
	}
	for _, m := range pending {
		state.Pending = append(state.Pending, m)
	}
	byFrom := func(a, b ContextMark) int { return cmp.Compare(a.From, b.From) }
	slices.SortFunc(state.Pending, byFrom)
	slices.SortFunc(state.Folds, byFrom)
	return state, nil
}

// Admission checks precisely the visible anchors. A revision outside the
// physical window, behind a reset, duplicated or withdrawn cannot be sent.
func contextFoldsFenced(ctx context.Context, conn *sql.Conn, a RequestAdmission) (bool, error) {
	if a.FirstSeq == nil {
		return true, nil
	}
	revs, err := json.Marshal(a.FoldRevisions)
	if err != nil {
		return false, err
	}
	rows, err := conn.QueryContext(ctx, `SELECT m.from_seq,m.through_seq,m.anchor,m.anchor_digest
		FROM json_each(?2) r JOIN session_context_marks m ON m.session_id=?1 AND m.revision=r.value
		WHERE m.kind='fold' AND m.revision>coalesce((SELECT max(revision) FROM session_context_marks WHERE session_id=?1 AND kind='reset'),0)
		AND NOT (`+contextUnsafe+`) ORDER BY r.key`, a.SessionID, string(revs))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	last, n := *a.FirstSeq-1, 0
	for rows.Next() {
		var from, through int64
		var anchor, digest string
		if err := rows.Scan(&from, &through, &anchor, &digest); err != nil {
			return false, err
		}
		if from <= last || through > *a.LastSeq || digestOrEmpty(anchor) != digest {
			return true, nil
		}
		last, n = through, n+1
	}
	return n != len(a.FoldRevisions), rows.Err()
}

// A probe must be the admitted, top-level call of the current assistant
// group, not an unrelated execution of this session or a replayed old answer.
func probeAssistant(ctx context.Context, conn *sql.Conn, c ToolCommit) (int64, error) {
	var seq int64
	err := conn.QueryRowContext(ctx, `SELECT r.answered_seq FROM derived_origins d
		JOIN request_envelopes r ON r.request_id=d.source_ref AND r.session_id=d.session_id AND r.run_id=d.run_id
		JOIN session_messages m ON m.session_id=r.session_id AND m.seq=r.answered_seq
		WHERE d.session_id=?1 AND d.run_id=?2 AND d.kind='execution' AND d.execution_id=?3
		AND d.tool_name='probe' AND d.derived_from=?4 AND r.purpose='main' AND r.state='answered'
		AND m.role='assistant' AND m.seq=(SELECT max(seq) FROM session_messages WHERE session_id=?1 AND role<>'tool')
		AND EXISTS (SELECT 1 FROM json_each(m.json,'$.tool_calls') c WHERE c.value->>'$.name'='probe' AND c.value->>'$.id'=?5)
		AND NOT EXISTS (SELECT 1 FROM session_context_marks WHERE session_id=?1 AND
			((kind='open' AND open_seq=m.seq) OR (kind='close' AND through_seq=m.seq-1)))`,
		c.SessionID, c.RunID, c.Execution.ExecutionID, encodeExecutionCallRef(c.Message.ToolCallID, ""), c.Message.ToolCallID).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrInvalidTransition
	}
	return seq, err
}

// AppendContextMarks only activates frozen candidates. Model operations and
// abandonment belong to CommitToolResult and the terminal Update respectively.
func (s *Store) AppendContextMarks(ctx context.Context, owner RunOwner, change ContextChange) error {
	if len(change.Marks) == 0 || change.Marks[0].Kind != "fold" {
		return ErrInvalidTransition
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		return commitRunMarks(ctx, conn, owner, change)
	})
}

func commitRunMarks(ctx context.Context, conn *sql.Conn, owner RunOwner, change ContextChange) error {
	if _, fenced, err := consumerFence(ctx, conn, owner.SessionID); err != nil {
		return err
	} else if fenced {
		return ErrFenced
	}
	return appendContextMarks(ctx, conn, owner, change, -1)
}

func resetContextMarks(ctx context.Context, q querier, id string, version int64, at string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO session_context_marks(session_id,revision,cause,kind,created_at)
		SELECT ?1,coalesce(max(revision),0)+1,?2,'reset',?3 FROM session_context_marks WHERE session_id=?1`,
		id, fmt.Sprintf("reset:%d", version), at)
	return err
}

// contextSources takes a conservative closure over the session inputs known at
// freeze time. An earlier read, task delivery or view outside the subspan may
// have informed the goal or finding. Include the open's frozen inputs even if
// a live edge is no longer present. UNION terminates parent/child cycles.
func contextSources(ctx context.Context, conn *sql.Conn, id string, openSeq, assistantSeq int64) ([]string, bool, error) {
	// The full probe, including both issuing answers, can inform prose even
	// when barriers split it into smaller eligible intervals. An unrecorded
	// answer or a cut envelope does not establish that lineage.
	var complete bool
	if err := conn.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM session_messages WHERE session_id=?1 AND role='assistant' AND seq BETWEEN ?2 AND ?3)=
		(SELECT count(*) FROM request_envelopes WHERE session_id=?1 AND purpose='main' AND state='answered'
			AND answered_seq BETWEEN ?2 AND ?3 AND lineage_complete=1)
		AND NOT EXISTS (SELECT 1 FROM (SELECT ?1 AS id,?2 AS lo,?3 AS hi) z WHERE `+contextEvidenceFenced+`)`,
		id, openSeq, assistantSeq).Scan(&complete); err != nil || !complete {
		return nil, false, err
	}
	rows, err := conn.QueryContext(ctx, `WITH RECURSIVE inputs(id) AS (
		SELECT ?1
		UNION SELECT target_session_id FROM session_context_marks WHERE session_id=?1 AND kind='fold_source'
			AND source_revision IN (SELECT revision FROM session_context_marks WHERE session_id=?1 AND kind='open' AND open_seq=?2)
		UNION SELECT d.source_ref FROM inputs i JOIN derived_origins d ON d.session_id=i.id WHERE d.source_kind='session'
		UNION SELECT r.parent_session_id FROM inputs i JOIN session_relations r ON r.child_session_id=i.id
		UNION SELECT d.session_id FROM inputs i JOIN derived_origins d ON d.target_ref='session:'||i.id WHERE d.kind='child_session'
		LIMIT ?3)
		SELECT i.id, NOT EXISTS (SELECT 1 FROM sessions WHERE id=i.id)
			OR (i.id=?1 AND EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=?1))
			OR (i.id<>?1 AND (`+contextInputFenced+`))
			OR EXISTS (SELECT 1 FROM derived_origins d WHERE d.session_id=i.id AND d.source_kind='session' AND d.lineage_complete=0)
		FROM inputs i ORDER BY i.id`, id, openSeq, MaxProjectionEdges+2)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var sources []string
	for rows.Next() {
		var source string
		var unsafe bool
		if err := rows.Scan(&source, &unsafe); err != nil {
			return nil, false, err
		}
		if unsafe || checkID("source", source) != nil {
			return nil, false, nil
		}
		if source != id {
			sources = append(sources, source)
		}
	}
	if len(sources) > MaxProjectionEdges {
		return nil, false, nil
	}
	return sources, true, rows.Err()
}

// Do not certify imported, gapped or split exchanges, even if a caller has a
// plausible anchor. A workflow pause may retain an earlier run's job. Check
// the session in this write transaction, not just the current run's job gate.
func completeContextSpan(ctx context.Context, conn *sql.Conn, id string, m ContextMark) (bool, error) {
	var ok bool
	err := conn.QueryRowContext(ctx, `SELECT
		NOT EXISTS (SELECT 1 FROM jobs WHERE session_id=?1 AND state IN ('queued','running'))
		AND (SELECT role FROM session_messages WHERE session_id=?1 AND seq=?2) IS 'assistant'
		AND (SELECT role FROM session_messages WHERE session_id=?1 AND seq=?3+1) IS NOT 'tool'
		AND (SELECT count(*) FROM session_messages WHERE session_id=?1 AND seq BETWEEN ?2 AND ?3 AND role IN ('assistant','tool'))=?3-?2+1
		AND NOT (`+contextResidueFenced+`) FROM (SELECT ?4 AS witness_json) m`,
		id, m.From, m.Through, string(m.WitnessJSON)).Scan(&ok)
	return ok, err
}

func appendContextMarks(ctx context.Context, conn *sql.Conn, owner RunOwner, change ContextChange, probeSeq int64) error {
	if err := requireNoticeOwner(ctx, conn, owner); err != nil {
		return err
	}
	if err := checkID("context cause", change.Cause); err != nil {
		return err
	}
	if len(change.Marks) == 0 {
		return invalid("empty context change")
	}
	id := owner.SessionID
	state, err := readContextMarks(ctx, conn, id)
	if err != nil {
		return err
	}
	if state.Revision != change.Expected {
		if probeSeq < 0 && change.Marks[0].Kind == "fold" && state.Revision > change.Expected {
			return contextReplay(ctx, conn, id, state.Revision, change)
		}
		return ErrContextConflict
	}
	var duplicate bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_context_marks WHERE session_id=? AND cause=?)`, id, change.Cause).Scan(&duplicate); err != nil {
		return err
	}
	if duplicate {
		return ErrExists
	}
	activation := probeSeq < 0 && change.Marks[0].Kind == "fold"
	var finalSeq int64
	if probeSeq < 0 && !activation {
		// Abandonment is bound to this run's terminal answer, never a
		// caller-selected (possibly future) transcript boundary.
		err := conn.QueryRowContext(ctx, `SELECT m.seq FROM session_messages m JOIN request_envelopes r
			ON r.session_id=m.session_id AND r.answered_seq=m.seq
			WHERE m.session_id=?1 AND m.seq=(SELECT max(seq) FROM session_messages WHERE session_id=?1)
			AND m.role='assistant' AND coalesce(json_array_length(m.json,'$.tool_calls'),0)=0
			AND r.run_id=?2 AND r.purpose='main' AND r.state='answered'`, id, owner.RunID).Scan(&finalSeq)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidTransition
		}
		if err != nil {
			return err
		}
	}
	var close ContextMark
	var sources []string
	var safe bool
	at := now()
	for i, m := range change.Marks {
		if m.TargetSessionID != "" || m.OpenSeq < 0 || m.From < m.OpenSeq || m.Through < m.From {
			return invalid("invalid context source or interval")
		}
		switch m.Kind {
		case "open":
			if len(change.Marks) != 1 || len(state.Open) >= 4 || m.OpenSeq != probeSeq || m.From != probeSeq || m.Through != probeSeq ||
				strings.TrimSpace(m.Goal) == "" || !utf8.ValidString(m.Goal) || strings.ContainsAny(m.Goal, "\r\n") {
				return ErrInvalidTransition
			}
			sources, safe, err = contextSources(ctx, conn, id, m.OpenSeq, probeSeq)
			if err != nil {
				return err
			}
			if !safe {
				m.Goal = ""
			}
		case "close":
			n := len(state.Open)
			if n == 0 || state.Open[n-1].OpenSeq != m.OpenSeq || m.From != m.OpenSeq || activation ||
				(probeSeq >= 0 && (i != 0 || m.Through != probeSeq-1)) ||
				(probeSeq < 0 && (m.Through != finalSeq-1 || m.Outcome != "abandoned" || m.Finding != "")) {
				return ErrInvalidTransition
			}
			sources, safe, err = contextSources(ctx, conn, id, m.OpenSeq, m.Through+1)
			if err != nil {
				return err
			}
			safe = safe && state.Open[n-1].Goal != ""
			if !safe {
				m.Finding = ""
			}
			state.Open, close = state.Open[:n-1], m
		case "fold", "candidate":
			if m.Anchor == "" || !utf8.ValidString(m.Anchor) || !json.Valid(m.WitnessJSON) {
				return invalid("uncertified context anchor")
			}
			if activation {
				var candidate ContextMark
				for _, c := range state.Pending {
					if c.From == m.From && c.Through == m.Through && c.OpenSeq == m.OpenSeq {
						candidate = c
						break
					}
				}
				if candidate.Revision == 0 {
					return ErrFoldFenced
				}
				if m.Kind != "fold" || m.Outcome != candidate.Outcome || m.Anchor != candidate.Anchor || !bytes.Equal(m.WitnessJSON, candidate.WitnessJSON) {
					return ErrInvalidTransition
				}
				// Activation inherits the exact certificate, not a new sample of live edges.
				sources, err = selectStrings(ctx, conn, `SELECT target_session_id FROM session_context_marks
					WHERE session_id=? AND kind='fold_source' AND source_revision=? ORDER BY target_session_id`, id, candidate.Revision)
				if err != nil {
					return err
				}
			} else {
				if close.Kind == "" || close.OpenSeq != m.OpenSeq || close.Through < m.Through || close.Outcome != m.Outcome ||
					(m.Kind == "candidate") != (m.Outcome == "confirmed") {
					return ErrInvalidTransition
				}
				if !safe {
					continue
				}
				if ok, err := completeContextSpan(ctx, conn, id, m); err != nil {
					return err
				} else if !ok {
					continue
				}
				for _, p := range state.Pending {
					if p.From <= m.Through && m.From <= p.Through {
						return ErrInvalidTransition
					}
				}
			}
			for _, f := range state.Folds {
				if f.From <= m.Through && m.From <= f.Through {
					return ErrInvalidTransition
				}
			}
			// Reserve every new subspan for the rest of this batch too.
			state.Folds = append(state.Folds, m)
		default:
			return invalid("invalid context operation")
		}
		if err := insertContextMark(ctx, conn, id, at, change, state.Revision+1, m, sources); err != nil {
			return err
		}
		state.Revision += 1 + int64(len(sources))
	}
	if probeSeq < 0 && !activation && len(state.Open) != 0 {
		return ErrInvalidTransition
	}
	return nil
}

// Only an exact retry of the same detached batch at the same base is
// idempotent. A cause collision, stale base or altered certificate cannot
// install another representation. Tool commits use the execution machine.
func contextReplay(ctx context.Context, conn *sql.Conn, id string, tip int64, change ContextChange) error {
	rows, err := conn.QueryContext(ctx, `SELECT revision-ordinal,revision+source_count,kind,open_seq,from_seq,through_seq,
		outcome,anchor,witness_json,(`+contextUnsafe+`) FROM session_context_marks m
		WHERE session_id=? AND cause=? AND kind<>'fold_source' ORDER BY ordinal`, id, change.Cause)
	if err != nil {
		return err
	}
	defer rows.Close()
	i := 0
	var last int64
	for rows.Next() {
		var base int64
		var m ContextMark
		var witness string
		var unsafe bool
		if err := rows.Scan(&base, &last, &m.Kind, &m.OpenSeq, &m.From, &m.Through, &m.Outcome, &m.Anchor, &witness, &unsafe); err != nil {
			return err
		}
		if unsafe || base != change.Expected+1 || i >= len(change.Marks) || m.Kind != "fold" {
			return ErrContextConflict
		}
		want := change.Marks[i]
		if m.Kind != want.Kind || m.OpenSeq != want.OpenSeq || m.From != want.From || m.Through != want.Through ||
			m.Outcome != want.Outcome || m.Anchor != want.Anchor || witness != normalizeJSON(want.WitnessJSON, "{}") ||
			want.Goal != "" || want.Finding != "" || want.TargetSessionID != "" {
			return ErrContextConflict
		}
		i++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if i != len(change.Marks) || last != tip {
		return ErrContextConflict
	}
	return nil
}

func insertContextMark(ctx context.Context, conn *sql.Conn, id, at string, change ContextChange, revision int64, m ContextMark, sources []string) error {
	witness := normalizeJSON(m.WitnessJSON, "{}")
	ordinal := revision - change.Expected - 1
	if _, err := conn.ExecContext(ctx, `INSERT INTO session_context_marks(session_id,revision,cause,ordinal,kind,open_seq,from_seq,through_seq,
		goal,outcome,finding,anchor,anchor_digest,witness_json,source_count,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, revision, change.Cause, ordinal, m.Kind, m.OpenSeq, m.From, m.Through,
		m.Goal, m.Outcome, m.Finding, m.Anchor, digestOrEmpty(m.Anchor), witness, len(sources), at); err != nil {
		return err
	}
	if len(sources) == 0 {
		return nil
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO session_context_marks(session_id,revision,cause,ordinal,kind,open_seq,from_seq,through_seq,
		source_revision,target_session_id,created_at)
		SELECT ?1,?2+1+key,?3,?4+1+key,'fold_source',?5,?6,?7,?2,value,?8 FROM json_each(?9)`,
		id, revision, change.Cause, ordinal, m.OpenSeq, m.From, m.Through, at, string(raw))
	return err
}
