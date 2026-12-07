package eca

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"

	_ "github.com/mattn/go-sqlite3"
)

// ErrPublicSessionFenced is returned fail-closed when a session (or any transitive derived
// ancestor in source_fences / derived_origins / session_relations) is privacy-fenced.
var ErrPublicSessionFenced = errors.New("public evidence adapter: session or ancestor is privacy-fenced")

// PublicTaskStateSnapshot is one committed task_states row read strictly read-only from Core SQLite.
type PublicTaskStateSnapshot struct {
	Version        int64
	CreatedAt      time.Time
	Reason         string
	State          taskstate.State
	CommittedAtSeq int64 // optional explicit transcript seq binding (0 = requires committed agent_steps+request_envelopes answered_seq binding; otherwise UNKNOWN)
}

// PublicStepTaskStateBinding binds a committed agent_steps.taskStateVersion strictly to the
// authoritative answered assistant message seq from Core's request_envelopes(purpose='main',
// state='answered', answered_seq) joined on agent_steps.json->$.projection.requestId, together
// with the exact tool call IDs executed in that step so mid-batch cutoffs fail closed.
type PublicStepTaskStateBinding struct {
	TaskStateVersion    int64
	ExpectedToolCallIDs []string
	ToolCallOutcomes    map[string]corpus.CallOutcome
}

// PublicCheckpointOutcome binds a committed session_checkpoints(reason='agent.safe', phase='tool_result')
// outcome strictly to its exact committed session_messages.seq (messageSeq) and toolCallId.
type PublicCheckpointOutcome struct {
	ToolCallID string
	Outcome    corpus.CallOutcome
}

// PublicExecutionRecord holds authoritative pre/post snapshot evidence loaded strictly
// read-only from Core's derived_origins(kind='execution') joined to request_envelopes.answered_seq.
type PublicExecutionRecord struct {
	ExecutionID      string
	RequestID        string
	AnsweredSeq      int64
	ToolCallID       string
	ParentToolCallID string
	ToolName         string
	PreRef           string
	PostRef          string
	PreUnavailable   bool
	Coverage         string
	Outcome          string
}

// PublicJournalOutcome preserves per-occurrence committed journal(tool.end) outcome metadata
// (including Core's executionId when present) so reused toolCallIDs across separate requests
// never overwrite or leak outcomes across MaxSeq cutoffs.
type PublicJournalOutcome struct {
	ToolCallID  string
	ExecutionID string
	Outcome     corpus.CallOutcome
}

// PublicSessionRecord bundles the read-only public records of one LumenCortex session loaded
// directly from Core's existing SQLite tables (sessions, session_messages, task_states, journal,
// agent_steps, request_envelopes, source_fences, derived_origins, session_relations). No second
// fact store is created.
type PublicSessionRecord struct {
	Session                     *corpus.Session
	TaskStates                  []PublicTaskStateSnapshot
	AssistantSeqTaskStateBounds map[int64]PublicStepTaskStateBinding // authoritative request_envelopes.answered_seq -> end-of-step binding (nil if unavailable/ambiguous)
	ExecutionsByToolCallID      map[string][]PublicExecutionRecord   // authoritative derived_origins(kind='execution') keyed by top-level tool_call_id
	JournalOutcomesByCallID     map[string][]PublicJournalOutcome    // ordered journal(tool.end) occurrences keyed by tool_call_id
	CheckpointOutcomesBySeq     map[int64]PublicCheckpointOutcome    // committed agent.safe(phase='tool_result') outcomes keyed by exact messageSeq
	SessionFenced               bool
	FenceEpoch                  uint64
	HasTaskStates               bool
	HasJournal                  bool
	HasAgentSteps               bool
	HasExecutions               bool
}

// PublicHintDeliveryBinding binds one committed OriginCognitiveHint message (by committed
// transcript seq and/or canonical locator) to trusted delivery metadata (arm + candidate identity)
// without injecting candidate metadata into the model prompt (SOL-P2-2).
type PublicHintDeliveryBinding struct {
	MessageSeq       int64          `json:"messageSeq,omitempty"`
	Locator          string         `json:"locator,omitempty"`
	Arm              ExplorationArm `json:"arm"`
	CandidateID      string         `json:"candidateId,omitempty"`
	CandidateVersion string         `json:"candidateVersion,omitempty"`
}

// PublicEvidenceOptions configures optional causal bounds for the adapter.
// Fenced sessions ALWAYS fail closed with ErrPublicSessionFenced; for anonymized
// aggregate counting of fenced sessions, use SummarizeFencedSessionMetadata.
type PublicEvidenceOptions struct {
	// MaxSeq optionally truncates extraction to committed messages with seq <= MaxSeq.
	// Zero means include all committed messages in the session sequentially batch-by-batch.
	MaxSeq int64
	// DeliveredHints optionally supplies trusted delivery metadata (e.g., from EmpiricalArmReceipt)
	// binding committed OriginCognitiveHint messages to their exact ExplorationArm and candidate
	// identity so ArmACIExplore suppresses the exact candidate and ArmTriggerMatchedPlacebo is
	// strictly excluded from candidate-failure attribution.
	DeliveredHints []PublicHintDeliveryBinding
}

// FencedSessionAggregateMetadata contains strictly anonymized aggregate counts for a fenced
// session (zero session IDs, cues, paths, locators, or error text).
type FencedSessionAggregateMetadata struct {
	MessageCount  int  `json:"messageCount"`
	ToolCallCount int  `json:"toolCallCount"`
	HasJournal    bool `json:"hasJournal"`
	HasTaskStates bool `json:"hasTaskStates"`
}

// SummarizeFencedSessionMetadata returns anonymized metadata-only counts for a fenced record
// without ever exposing session IDs, cues, tool arguments, or error details.
func SummarizeFencedSessionMetadata(rec *PublicSessionRecord) FencedSessionAggregateMetadata {
	if rec == nil || rec.Session == nil {
		return FencedSessionAggregateMetadata{}
	}
	tc := 0
	for _, m := range rec.Session.Msgs {
		if m.Role == "assistant" {
			tc += len(m.ToolCalls)
		}
	}
	return FencedSessionAggregateMetadata{
		MessageCount:  len(rec.Session.Msgs),
		ToolCallCount: tc,
		HasJournal:    rec.HasJournal,
		HasTaskStates: rec.HasTaskStates,
	}
}

// LoadPublicSessionRecordsFromSQLite reads public execution records strictly read-only from an
// existing Core SQLite database without modifying the database or creating a second fact store.
// When immutable is true, a non-empty -wal file is refused and immutable=1 is enforced (matching
// corpus.LoadDB for frozen evidence files). When immutable is false, mode=ro&_busy_timeout=5000
// is used so live-WAL test session.Store databases can be read read-only without writes.
func LoadPublicSessionRecordsFromSQLite(dbPath string, immutable bool) ([]*PublicSessionRecord, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("public evidence adapter: empty sqlite db path")
	}
	if immutable {
		if fi, err := os.Stat(dbPath + "-wal"); err == nil && fi.Size() > 0 {
			return nil, fmt.Errorf("%s: write-ahead log of %d bytes is not read under immutable=1; load a checkpointed copy", dbPath, fi.Size())
		} else if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	escaped := (&url.URL{Path: dbPath}).EscapedPath()
	dsn := "file:" + escaped + "?mode=ro&_busy_timeout=5000"
	if immutable {
		dsn = "file:" + escaped + "?mode=ro&immutable=1"
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	fenceEpoch, directFenced, derivedFrom, err := loadSQLitePrivacyGraph(db)
	if err != nil {
		return nil, fmt.Errorf("%s: load privacy graph: %w", dbPath, err)
	}

	hasTaskStatesTable := sqliteTableExists(db, "task_states")
	hasJournalTable := sqliteTableExists(db, "journal")
	hasCheckpointsTable := sqliteTableExists(db, "session_checkpoints")
	hasAgentStepsTable := sqliteTableExists(db, "agent_steps")
	hasRequestEnvelopesTable := sqliteTableExists(db, "request_envelopes")
	hasExecutionProvenance := hasRequestEnvelopesTable && sqliteTableHasColumns(db, "derived_origins",
		"execution_id", "derived_from", "source_ref", "tool_name", "pre_ref", "post_ref", "pre_unavailable", "coverage", "outcome")

	query := `
SELECT s.id, s.created_at, s.updated_at, s.status, s.goal, substr(COALESCE(s.final, ''), 1, ?),
       CASE WHEN json_valid(s.metadata_json) THEN COALESCE(json_extract(s.metadata_json, '$.purpose'), '') ELSE '' END
FROM sessions s
ORDER BY s.created_at ASC, s.id ASC`
	rows, err := db.Query(query, threadctx.MaxFinalBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: query sessions: %w", dbPath, err)
	}
	var records []*PublicSessionRecord
	for rows.Next() {
		var (
			id, created, updated, status, goal, final, purpose string
		)
		if err := rows.Scan(&id, &created, &updated, &status, &goal, &final, &purpose); err != nil {
			rows.Close()
			return nil, err
		}
		if purpose == "maintenance" {
			continue
		}
		sess := &corpus.Session{
			ID:      id,
			Source:  dbPath,
			Harness: corpus.HarnessLC,
			Thread: threadctx.Thread{
				ID:     id,
				Status: status,
				Goal:   goal,
				Final:  final,
			},
			Calls: make(map[string]corpus.CallOutcome),
		}
		sess.Created, _ = time.Parse(time.RFC3339Nano, created)
		sess.Thread.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		records = append(records, &PublicSessionRecord{
			Session:       sess,
			SessionFenced: isTransitivelyFenced(id, directFenced, derivedFrom),
			FenceEpoch:    fenceEpoch,
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, rec := range records {
		sid := rec.Session.ID
		// 1. Committed session_messages ordered strictly by seq ASC.
		mrows, err := db.Query(`SELECT seq, role, json FROM session_messages WHERE session_id = ? ORDER BY seq ASC`, sid)
		if err != nil {
			return nil, fmt.Errorf("%s: query session_messages(%s): %w", dbPath, sid, err)
		}
		var rawRows []sessionlog.Row
		for mrows.Next() {
			var r sessionlog.Row
			if err := mrows.Scan(&r.Seq, &r.Role, &r.JSON); err != nil {
				mrows.Close()
				return nil, err
			}
			rawRows = append(rawRows, r)
		}
		mrows.Close()
		if err := mrows.Err(); err != nil {
			return nil, err
		}
		rec.Session.Msgs, rec.Session.Seqs, _ = sessionlog.DecodeRows(rawRows)

		// 2. Committed journal(tool.end) authoritative call outcomes (preserving per-occurrence order + executionId).
		if hasJournalTable {
			outcomes, orderedOutcomes, err := loadSessionJournalOutcomes(db, sid)
			if err != nil {
				return nil, fmt.Errorf("%s: query journal(%s): %w", dbPath, sid, err)
			}
			rec.Session.Calls = outcomes
			rec.JournalOutcomesByCallID = orderedOutcomes
			rec.HasJournal = len(outcomes) > 0
		}

		// 2b. Committed session_checkpoints(reason='agent.safe', phase='tool_result') outcomes keyed by exact messageSeq.
		if hasCheckpointsTable {
			cpOutcomes, err := loadSessionCheckpointToolOutcomes(db, sid)
			if err != nil {
				return nil, fmt.Errorf("%s: query session_checkpoints(%s): %w", dbPath, sid, err)
			}
			rec.CheckpointOutcomesBySeq = cpOutcomes
		}

		// 3. Committed task_states versions ordered strictly by version ASC.
		if hasTaskStatesTable {
			snaps, err := loadSessionTaskStates(db, sid)
			if err != nil {
				return nil, fmt.Errorf("%s: query task_states(%s): %w", dbPath, sid, err)
			}
			rec.TaskStates = snaps
			rec.HasTaskStates = len(snaps) > 0
			if len(snaps) > 0 {
				latest := snaps[len(snaps)-1].State
				rec.Session.Thread.Brief = latest.Brief
				rec.Session.Thread.Resolution = string(latest.Resolution.State)
				rec.Session.Thread.Notes = latest.Notes
				rec.Session.Beliefs.Claims = len(latest.Claims)
				if latest.Verification != nil {
					rec.Session.Beliefs.Verification = 1
				}
				if latest.WorkUnits != nil {
					rec.Session.Beliefs.WorkUnits = len(latest.WorkUnits.Order)
				}
			}
		}

		// 4. Committed agent_steps + request_envelopes authoritative answered_seq -> taskStateVersion
		// bindings (Core loop.go:404-429,544-545,895-905; session/requests.go:373).
		// Never binds by ordinal step index; every step MUST join to a unique answered main
		// request_envelopes.answered_seq, and versions must be monotone across answered_seq.
		if hasAgentStepsTable && hasRequestEnvelopesTable {
			bindings, hasSteps, err := loadSessionAssistantSeqTaskStateBindings(db, sid)
			if err != nil {
				return nil, fmt.Errorf("%s: query agent_steps/request_envelopes(%s): %w", dbPath, sid, err)
			}
			rec.HasAgentSteps = hasSteps
			rec.AssistantSeqTaskStateBounds = bindings
		}

		// 5. Authoritative Core execution pre/post snapshots from derived_origins(kind='execution')
		// (settled atomically with CommitToolResult) for reliable actual workspace edit detection.
		if hasExecutionProvenance {
			execs, hasExec, err := loadSessionExecutions(db, sid)
			if err != nil {
				return nil, fmt.Errorf("%s: query derived_origins execution(%s): %w", dbPath, sid, err)
			}
			rec.ExecutionsByToolCallID = execs
			rec.HasExecutions = hasExec
		}

		// Propagate transitive derived provenance sources onto corpus.Session for L1 NavIndex.
		if parents := derivedFrom[sid]; len(parents) > 0 {
			rec.Session.ProvenanceSources = slices.Clone(parents)
		}
		rec.Session.Finish()
	}

	return records, nil
}

func sqliteTableExists(db *sql.DB, table string) bool {
	var cnt int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&cnt); err != nil {
		return false
	}
	return cnt > 0
}

func sqliteTableHasColumns(db *sql.DB, table string, cols ...string) bool {
	if !sqliteTableExists(db, table) {
		return false
	}
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false
	}
	defer rows.Close()
	have := make(map[string]bool)
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		return false
	}
	for _, c := range cols {
		if !have[c] {
			return false
		}
	}
	return true
}

func decodePublicExecutionCallRef(raw string) (toolCallID, parentToolCallID string) {
	switch {
	case raw == "" || raw == "call~overflow":
		return "", ""
	case strings.HasPrefix(raw, "call:"):
		id, err := url.PathUnescape(strings.TrimPrefix(raw, "call:"))
		if err != nil {
			return "", ""
		}
		return id, ""
	case strings.HasPrefix(raw, "nested:"):
		rest := strings.TrimPrefix(raw, "nested:")
		parentEsc, callEsc, ok := strings.Cut(rest, "/")
		if !ok || parentEsc == "" || callEsc == "" {
			return "", ""
		}
		parentID, err1 := url.PathUnescape(parentEsc)
		callID, err2 := url.PathUnescape(callEsc)
		if err1 != nil || err2 != nil {
			return "", ""
		}
		return callID, parentID
	default:
		return "", ""
	}
}

func loadSessionExecutions(db *sql.DB, sessionID string) (map[string][]PublicExecutionRecord, bool, error) {
	rows, err := db.Query(`
SELECT d.execution_id, COALESCE(d.source_ref, ''), r.answered_seq,
       COALESCE(d.derived_from, ''), COALESCE(d.tool_name, ''),
       COALESCE(d.pre_ref, ''), COALESCE(d.post_ref, ''), COALESCE(d.pre_unavailable, 0),
       COALESCE(d.coverage, ''), COALESCE(d.outcome, '')
FROM derived_origins d
JOIN request_envelopes r
  ON r.session_id = d.session_id
 AND r.request_id = d.source_ref
WHERE d.session_id = ?
  AND d.kind = 'execution'
  AND r.purpose = 'main'
  AND r.state = 'answered'
  AND r.answered_seq IS NOT NULL
ORDER BY r.answered_seq ASC, d.id ASC`, sessionID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make(map[string][]PublicExecutionRecord)
	anyRow := false
	for rows.Next() {
		var (
			rec            PublicExecutionRecord
			derivedFrom    string
			preUnavailable int
		)
		if err := rows.Scan(&rec.ExecutionID, &rec.RequestID, &rec.AnsweredSeq,
			&derivedFrom, &rec.ToolName,
			&rec.PreRef, &rec.PostRef, &preUnavailable, &rec.Coverage, &rec.Outcome); err != nil {
			return nil, false, err
		}
		anyRow = true
		rec.PreUnavailable = preUnavailable != 0
		rec.ToolCallID, rec.ParentToolCallID = decodePublicExecutionCallRef(derivedFrom)
		key := rec.ToolCallID
		if rec.ParentToolCallID != "" {
			key = rec.ParentToolCallID
		}
		if key == "" || rec.AnsweredSeq <= 0 {
			continue
		}
		out[key] = append(out[key], rec)
	}
	return out, anyRow, rows.Err()
}

func loadSQLitePrivacyGraph(db *sql.DB) (uint64, map[string]bool, map[string][]string, error) {
	fenced := make(map[string]bool)
	derived := make(map[string][]string)
	var epoch uint64

	if sqliteTableExists(db, "source_fences") {
		if err := db.QueryRow(`SELECT COALESCE(MAX(epoch), 0) FROM source_fences`).Scan(&epoch); err != nil {
			return 0, nil, nil, err
		}
		rows, err := db.Query(`SELECT DISTINCT scope_ref FROM source_fences WHERE scope_kind = 'session'`)
		if err != nil {
			return 0, nil, nil, err
		}
		for rows.Next() {
			var sid string
			if err := rows.Scan(&sid); err != nil {
				rows.Close()
				return 0, nil, nil, err
			}
			if sid != "" {
				fenced[sid] = true
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return 0, nil, nil, err
		}
		rows.Close()
	}

	addDerived := func(child, parent string) {
		if child == "" || parent == "" {
			return
		}
		if !slices.Contains(derived[child], parent) {
			derived[child] = append(derived[child], parent)
		}
	}

	if sqliteTableExists(db, "derived_origins") {
		rows, err := db.Query(`
SELECT DISTINCT session_id, source_ref FROM derived_origins WHERE source_kind = 'session'
UNION
SELECT DISTINCT substr(target_ref, 9), session_id FROM derived_origins WHERE kind = 'child_session' AND target_ref LIKE 'session:%'`)
		if err != nil {
			return 0, nil, nil, err
		}
		for rows.Next() {
			var child, parent string
			if err := rows.Scan(&child, &parent); err != nil {
				rows.Close()
				return 0, nil, nil, err
			}
			addDerived(child, parent)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return 0, nil, nil, err
		}
		rows.Close()
	}

	if sqliteTableExists(db, "session_relations") {
		rows, err := db.Query(`SELECT DISTINCT child_session_id, parent_session_id FROM session_relations`)
		if err != nil {
			return 0, nil, nil, err
		}
		for rows.Next() {
			var child, parent string
			if err := rows.Scan(&child, &parent); err != nil {
				rows.Close()
				return 0, nil, nil, err
			}
			addDerived(child, parent)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return 0, nil, nil, err
		}
		rows.Close()
	}

	return epoch, fenced, derived, nil
}

func isTransitivelyFenced(sessionID string, directFenced map[string]bool, derivedFrom map[string][]string) bool {
	if sessionID == "" {
		return false
	}
	visited := map[string]bool{sessionID: true}
	queue := []string{sessionID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if directFenced[cur] {
			return true
		}
		for _, parent := range derivedFrom[cur] {
			if !visited[parent] {
				visited[parent] = true
				queue = append(queue, parent)
			}
		}
	}
	return false
}

func loadSessionJournalOutcomes(db *sql.DB, sessionID string) (map[string]corpus.CallOutcome, map[string][]PublicJournalOutcome, error) {
	rows, err := db.Query(`SELECT at, payload_json FROM journal WHERE event = 'tool.end' AND json_extract(payload_json, '$.sessionId') = ? ORDER BY rowid ASC`, sessionID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := make(map[string]corpus.CallOutcome)
	ordered := make(map[string][]PublicJournalOutcome)
	for rows.Next() {
		var at, payload string
		if err := rows.Scan(&at, &payload); err != nil {
			return nil, nil, err
		}
		var p struct {
			Data struct {
				ToolCallID  string `json:"toolCallId"`
				ExecutionID string `json:"executionId"`
				OK          bool   `json:"ok"`
				Denied      bool   `json:"denied"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(payload), &p) != nil || p.Data.ToolCallID == "" {
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, at)
		co := corpus.CallOutcome{Known: true, OK: p.Data.OK, Denied: p.Data.Denied, At: t}
		out[p.Data.ToolCallID] = co
		ordered[p.Data.ToolCallID] = append(ordered[p.Data.ToolCallID], PublicJournalOutcome{
			ToolCallID:  p.Data.ToolCallID,
			ExecutionID: p.Data.ExecutionID,
			Outcome:     co,
		})
	}
	return out, ordered, rows.Err()
}

func loadSessionCheckpointToolOutcomes(db *sql.DB, sessionID string) (map[int64]PublicCheckpointOutcome, error) {
	rows, err := db.Query(`SELECT at, json FROM session_checkpoints WHERE session_id = ? AND reason = 'agent.safe' ORDER BY seq ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]PublicCheckpointOutcome)
	ambiguous := make(map[int64]bool)
	for rows.Next() {
		var at, raw string
		if err := rows.Scan(&at, &raw); err != nil {
			return nil, err
		}
		var p struct {
			Phase      string `json:"phase"`
			ToolCallID string `json:"toolCallId"`
			MessageSeq *int64 `json:"messageSeq"`
			OK         *bool  `json:"ok"`
			Denied     *bool  `json:"denied"`
		}
		if json.Unmarshal([]byte(raw), &p) != nil {
			continue
		}
		if p.Phase != "tool_result" || p.ToolCallID == "" || p.MessageSeq == nil || *p.MessageSeq < 0 || p.OK == nil {
			continue
		}
		seq := *p.MessageSeq
		if _, dup := out[seq]; dup {
			ambiguous[seq] = true
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, at)
		denied := p.Denied != nil && *p.Denied
		out[seq] = PublicCheckpointOutcome{
			ToolCallID: p.ToolCallID,
			Outcome:    corpus.CallOutcome{Known: true, OK: *p.OK, Denied: denied, At: t},
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for seq := range ambiguous {
		delete(out, seq)
	}
	return out, nil
}

func loadSessionTaskStates(db *sql.DB, sessionID string) ([]PublicTaskStateSnapshot, error) {
	rows, err := db.Query(`SELECT version, created_at, reason, json FROM task_states WHERE session_id = ? ORDER BY version ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PublicTaskStateSnapshot
	for rows.Next() {
		var (
			ver          int64
			created, rsn string
			raw          string
		)
		if err := rows.Scan(&ver, &created, &rsn, &raw); err != nil {
			return nil, err
		}
		st, err := taskstate.Decode(ver, []byte(raw))
		if err != nil {
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, created)
		out = append(out, PublicTaskStateSnapshot{
			Version:   ver,
			CreatedAt: t,
			Reason:    rsn,
			State:     st,
		})
	}
	return out, rows.Err()
}

func loadSessionAssistantSeqTaskStateBindings(db *sql.DB, sessionID string) (map[int64]PublicStepTaskStateBinding, bool, error) {
	var totalRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM agent_steps WHERE session_id = ?`, sessionID).Scan(&totalRows); err != nil {
		return nil, false, err
	}
	if totalRows == 0 {
		return nil, false, nil
	}
	rows, err := db.Query(`
SELECT a.json, r.answered_seq
FROM agent_steps a
JOIN request_envelopes r
  ON r.session_id = a.session_id
 AND r.request_id = json_extract(a.json, '$.projection.requestId')
WHERE a.session_id = ?
  AND r.purpose = 'main'
  AND r.state = 'answered'
  AND r.answered_seq IS NOT NULL
ORDER BY r.answered_seq ASC, a.step ASC`, sessionID)
	if err != nil {
		return nil, true, err
	}
	defer rows.Close()

	out := make(map[int64]PublicStepTaskStateBinding)
	ambiguous := make(map[int64]bool)
	for rows.Next() {
		var (
			raw         string
			answeredSeq int64
		)
		if err := rows.Scan(&raw, &answeredSeq); err != nil {
			return nil, true, err
		}
		if answeredSeq < 0 {
			continue
		}
		if _, dup := out[answeredSeq]; dup {
			ambiguous[answeredSeq] = true
			continue
		}
		var rec struct {
			TaskState int64 `json:"taskStateVersion"`
			ToolCalls []struct {
				ID     string `json:"id"`
				OK     *bool  `json:"ok"`
				Denied *bool  `json:"denied"`
			} `json:"toolCalls"`
		}
		if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.TaskState < 0 {
			ambiguous[answeredSeq] = true
			continue
		}
		var tcIDs []string
		tcOutcomes := make(map[string]corpus.CallOutcome, len(rec.ToolCalls))
		seenID := make(map[string]bool, len(rec.ToolCalls))
		dupID := make(map[string]bool)
		tcValid := true
		for _, tc := range rec.ToolCalls {
			id := strings.TrimSpace(tc.ID)
			if id == "" {
				tcValid = false
				break
			}
			tcIDs = append(tcIDs, id)
			if seenID[id] {
				dupID[id] = true
				delete(tcOutcomes, id)
			} else {
				seenID[id] = true
				if tc.OK != nil {
					denied := tc.Denied != nil && *tc.Denied
					tcOutcomes[id] = corpus.CallOutcome{Known: true, OK: *tc.OK, Denied: denied}
				}
			}
		}
		if !tcValid {
			ambiguous[answeredSeq] = true
			continue
		}
		out[answeredSeq] = PublicStepTaskStateBinding{
			TaskStateVersion:    rec.TaskState,
			ExpectedToolCallIDs: tcIDs,
			ToolCallOutcomes:    tcOutcomes,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, true, err
	}
	for seq := range ambiguous {
		delete(out, seq)
	}
	if len(out) == 0 {
		return nil, true, nil
	}
	// Verify monotonicity of TaskStateVersion across increasing answered_seq; fail closed on regression.
	seqs := make([]int64, 0, len(out))
	for seq := range out {
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	prevVer := int64(0)
	for _, seq := range seqs {
		if out[seq].TaskStateVersion < prevVer {
			return nil, true, nil
		}
		prevVer = out[seq].TaskStateVersion
	}
	return out, true, nil
}

// batchReachedEndOfStep verifies that a causal assistant batch has committed a matched tool
// result within the current replay cutoff for EVERY assistant tool call (no mid-batch MaxSeq
// truncation, no duplicate tool-result rows, and no unmatched tool calls), proving that an
// end-of-step agent_steps.taskStateVersion belongs to this prefix.
//
// Core's loop.go skips appending a call to agent_steps.toolCalls ONLY when it refuses the call
// before execution (invalid JSON arguments or an output-truncated call) and commits its tool
// result with Origin == protocol.OriginToolNotStarted. Accordingly, a call present in
// AssistantMsg.ToolCalls may be absent from binding.ExpectedToolCallIDs ONLY when its matched
// committed result within the cutoff explicitly carries protocol.OriginToolNotStarted. Every
// call listed in binding.ExpectedToolCallIDs must also belong to AssistantMsg.ToolCalls and
// have a matched committed result within the cutoff.
func batchReachedEndOfStep(b causalBatch, binding PublicStepTaskStateBinding) bool {
	if b.UnmatchedCalls != 0 {
		return false
	}
	return batchCompleteForBinding(b.AssistantMsg, b.MatchedResults, b.MatchedResultOrigins, b.DuplicateToolResultIDs, binding)
}

func batchCompleteForBinding(aMsg protocol.Message, matched map[string]bool, matchedOrigins map[string]string, dupResults map[string]bool, binding PublicStepTaskStateBinding) bool {
	if len(dupResults) > 0 {
		return false
	}
	expectedSet := make(map[string]bool, len(binding.ExpectedToolCallIDs))
	for _, id := range binding.ExpectedToolCallIDs {
		if id == "" || expectedSet[id] || !matched[id] {
			return false
		}
		expectedSet[id] = true
	}
	assistantSet := make(map[string]bool, len(aMsg.ToolCalls))
	for _, tc := range aMsg.ToolCalls {
		if tc.ID == "" || assistantSet[tc.ID] || !matched[tc.ID] {
			return false
		}
		assistantSet[tc.ID] = true
		if !expectedSet[tc.ID] && matchedOrigins[tc.ID] != protocol.OriginToolNotStarted {
			return false
		}
	}
	if len(matched) != len(assistantSet) {
		return false
	}
	for id := range expectedSet {
		if !assistantSet[id] {
			return false
		}
	}
	return true
}

type publicHintEvent struct {
	Seq int64
	Msg protocol.Message
}

type causalBatch struct {
	BatchIndex              int
	AssistantSeq            int64
	MaxCommittedSeq         int64
	AssistantMsg            protocol.Message
	PrecedingCognitiveHints []publicHintEvent
	Calls                   []monitor.Call
	JournalOutcomes         map[string]corpus.CallOutcome
	MatchedResults          map[string]bool
	MatchedResultOrigins    map[string]string
	DuplicateToolResultIDs  map[string]bool
	UnmatchedCalls          int
	BatchTime               time.Time
}

// ConvertPublicSessionToACISteps converts one PublicSessionRecord into a strictly causal,
// auditable sequence of ACIStepInput values using ONLY committed public execution records up to
// each batch boundary. Future messages, future task_states, delayed out-of-order tool results,
// benchmark Reward, hidden verifiers, and hidden reasoning are structurally excluded.
func ConvertPublicSessionToACISteps(rec *PublicSessionRecord, opts PublicEvidenceOptions) ([]ACIStepInput, error) {
	if rec == nil || rec.Session == nil {
		return nil, errors.New("public evidence adapter: nil session record")
	}
	if rec.SessionFenced {
		return nil, fmt.Errorf("%w: session=%s", ErrPublicSessionFenced, rec.Session.ID)
	}

	// Scan full session sequences and tool-result positions BEFORE truncation so we detect
	// both MaxSeq truncation and delayed/out-of-order tool results whose result seq exceeds
	// the issuing batch's advertised MaxCommittedSeq.
	sess := rec.Session
	msgs := sess.Msgs
	seqs := sess.Seqs
	var fullMaxSeq int64
	toolResultSeqByCallID := make(map[string]int64)
	toolResultCountByCallID := make(map[string]int)
	for i, m := range msgs {
		var seq int64 = int64(i)
		if i < len(seqs) {
			seq = seqs[i]
		}
		if seq > fullMaxSeq {
			fullMaxSeq = seq
		}
		if m.Role == "tool" && m.ToolCallID != "" {
			toolResultCountByCallID[m.ToolCallID]++
			if prev, exists := toolResultSeqByCallID[m.ToolCallID]; !exists || seq > prev {
				toolResultSeqByCallID[m.ToolCallID] = seq
			}
		}
	}
	if opts.MaxSeq > 0 {
		var cutMsgs []protocol.Message
		var cutSeqs []int64
		for i, m := range msgs {
			var seq int64 = int64(i)
			if i < len(seqs) {
				seq = seqs[i]
			}
			if seq <= opts.MaxSeq {
				cutMsgs = append(cutMsgs, m)
				cutSeqs = append(cutSeqs, seq)
			}
		}
		msgs = cutMsgs
		seqs = cutSeqs
	}

	// Validate any caller-provided AssistantSeqTaskStateBounds defensively for monotonicity
	// before building causal batches so end-of-step toolCall outcomes can also be bound cleanly.
	var seqTaskBounds map[int64]PublicStepTaskStateBinding
	if len(rec.AssistantSeqTaskStateBounds) > 0 {
		valid := true
		bSeqs := make([]int64, 0, len(rec.AssistantSeqTaskStateBounds))
		for s := range rec.AssistantSeqTaskStateBounds {
			bSeqs = append(bSeqs, s)
		}
		sort.Slice(bSeqs, func(i, j int) bool { return bSeqs[i] < bSeqs[j] })
		prevV := int64(0)
		for _, s := range bSeqs {
			v := rec.AssistantSeqTaskStateBounds[s].TaskStateVersion
			if v < 0 || v < prevV {
				valid = false
				break
			}
			prevV = v
		}
		if valid {
			seqTaskBounds = rec.AssistantSeqTaskStateBounds
		}
	}

	// Extract causal batches strictly by assistant request boundaries with per-batch prefix isolation.
	batches := buildCausalBatches(rec, msgs, seqs, toolResultSeqByCallID, toolResultCountByCallID, seqTaskBounds)
	if len(batches) == 0 {
		return nil, nil
	}

	// Sort TaskStates ascending by version defensively (never mutating caller slice).
	taskStates := slices.Clone(rec.TaskStates)
	sort.Slice(taskStates, func(i, j int) bool { return taskStates[i].Version < taskStates[j].Version })

	var (
		steps               []ACIStepInput
		evRevision          int64
		prevDigest          string
		prevTaskStateVer    int64
		prevVerifyUpdatedAt time.Time
		prevVerifyStatus    string
		prevVerifyAttempts  int
		prevCompletedUnits    int
		prevConfirmedClaims   int
		priorFailureOpen      bool
		lastOpenProblemKey    string
		pendingHintActive     bool
		pendingHintProblemKey string
		pendingHintCandID     string
		pendingHintCandVer    string
		seenReadTargets       = make(map[string]bool)
		seenCallSigs          = make(map[string]bool)
		cumulativeReadIDs     = make([]string, 0, 8)
		cumulativeReadLocs    = make([]string, 0, 8)
		cumulativeCues        = make([]string, 0, 16)
		cumulativeCueSet    = make(map[string]bool)
		prefixHasher        = sha256.New()
	)

	addCue := func(cue string) {
		cue = strings.TrimSpace(cue)
		if cue == "" || cumulativeCueSet[cue] || !knowledge.SafeExperienceText(cue, 256) {
			return
		}
		cumulativeCueSet[cue] = true
		cumulativeCues = append(cumulativeCues, cue)
	}

	for bIdx, b := range batches {
		stepNum := bIdx + 1
		// Select the latest TaskStateSnapshot causally bound to this committed transcript prefix
		// via EITHER:
		//   (1) explicit CommittedAtSeq > 0 && CommittedAtSeq <= b.MaxCommittedSeq, OR
		//   (2) Core's authoritative request_envelopes.answered_seq == b.AssistantSeq joined to
		//       agent_steps.taskStateVersion ONLY when the batch reached its complete end-of-step
		//       boundary within the replay cutoff (all expected tool results matched, zero
		//       mid-batch truncation).
		// Unbound or mid-batch-truncated task_states stay strictly UNKNOWN.
		boundStepVer := int64(0)
		if seqTaskBounds != nil {
			if binding, ok := seqTaskBounds[b.AssistantSeq]; ok && binding.TaskStateVersion > 0 && batchReachedEndOfStep(b, binding) {
				boundStepVer = binding.TaskStateVersion
			}
		}
		curTS, tsCausalKnown := selectCausalTaskState(taskStates, b.MaxCommittedSeq, boundStepVer)
		tsVersion := int64(0)
		if tsCausalKnown && curTS != nil {
			tsVersion = curTS.Version
		}
		tsAdvanced := tsCausalKnown && curTS != nil && curTS.Version > prevTaskStateVer

		// 1-3. Request / ToolCall / EditAction deltas (directly observed from committed messages
		// and Core's authoritative derived_origins(kind='execution') pre/post workspace/file snapshots).
		modelReqDelta := 1
		toolCallDelta := len(b.AssistantMsg.ToolCalls)
		if len(b.Calls) > toolCallDelta {
			toolCallDelta = len(b.Calls)
		}
		editActionDelta := 0
		callEditedByIdx := make([]bool, len(b.Calls))
		editUsedExecProvenance := false
		for idx, c := range b.Calls {
			var execs []PublicExecutionRecord
			if rec.ExecutionsByToolCallID != nil && b.AssistantSeq > 0 {
				for _, ex := range rec.ExecutionsByToolCallID[c.ID] {
					if ex.AnsweredSeq == b.AssistantSeq && (opts.MaxSeq == 0 || (ex.AnsweredSeq <= opts.MaxSeq && c.Seq <= opts.MaxSeq)) {
						execs = append(execs, ex)
					}
				}
			}
			edited, usedExec := callActuallyEditedWorkspace(c, execs)
			callEditedByIdx[idx] = edited
			if usedExec {
				editUsedExecProvenance = true
			}
			if edited {
				editActionDelta++
			}
		}

		// Collect target paths, read-only cues, recall reads, verification calls, and failures strictly within this batch.
		var (
			batchTargets              []string
			batchFailedTargets        []string
			batchFailedCalls          []monitor.Call
			batchPolicyOrSkippedCalls int
			batchDeniedCalls          int
			batchUnknownCalls         = b.UnmatchedCalls
			batchOKCalls              int
			batchSubstantiveOKCalls   int
			batchHasShellCall         bool
			batchReadNewTarget        bool
			batchRepeatedAll          = len(b.Calls) > 0 && b.UnmatchedCalls == 0
			newlyReadIDs              []string
			newlyReadLocators         []string
			batchStrategyParts        []string
			hasObservedToolState      bool
		)

		for idx, c := range b.Calls {
			callEdited := callEditedByIdx[idx]
			target := extractPublicTargetFromCall(c)
			if target != "" && !slices.Contains(batchTargets, target) {
				batchTargets = append(batchTargets, target)
			}
			callSig := canonicalCallSignature(c)
			batchStrategyParts = append(batchStrategyParts, callSig)
			if !seenCallSigs[callSig] {
				batchRepeatedAll = false
				seenCallSigs[callSig] = true
			}

			// Recall / read_thread tracking for ACI-05 dedup (structured RawArgs only).
			rIDs, rLocs := extractRecallReadsFromCall(c)
			for _, id := range rIDs {
				if !slices.Contains(newlyReadIDs, id) {
					newlyReadIDs = append(newlyReadIDs, id)
				}
				if !slices.Contains(cumulativeReadIDs, id) {
					cumulativeReadIDs = append(cumulativeReadIDs, id)
				}
			}
			for _, loc := range rLocs {
				if !slices.Contains(newlyReadLocators, loc) {
					newlyReadLocators = append(newlyReadLocators, loc)
				}
				if !slices.Contains(cumulativeReadLocs, loc) {
					cumulativeReadLocs = append(cumulativeReadLocs, loc)
				}
			}

			// Determine authoritative outcome observability strictly from causally bounded
			// batch journal(tool.end) or explicit non-Unknown monitor.Outcome.
			// Policy/permission denials (Denied) and NotStarted are NOT domain failures.
			jOut, hasJournalOut := b.JournalOutcomes[c.ID]
			outcomeKnown := (hasJournalOut && jOut.Known) || c.Outcome != monitor.Unknown
			if outcomeKnown {
				hasObservedToolState = true
			}
			isDenied := c.Outcome == monitor.Denied || (hasJournalOut && jOut.Known && jOut.Denied)
			if !outcomeKnown {
				batchUnknownCalls++
			} else if isDenied {
				batchPolicyOrSkippedCalls++
				batchDeniedCalls++
			} else if c.Outcome == monitor.Failed || (hasJournalOut && jOut.Known && !jOut.OK) {
				batchFailedCalls = append(batchFailedCalls, c)
				if target != "" && !slices.Contains(batchFailedTargets, target) {
					batchFailedTargets = append(batchFailedTargets, target)
				}
				for _, fc := range extractPublicCodeFileCues(target, c.Result) {
					addCue(fc)
				}
			} else {
				batchOKCalls++
				// Distinguish substantive non-edit tool progress from empty/no-match searches
				// and unverified workspace edits (Opus/Astra/Carbon F2a/F2b/C10; R2 EditActionDelta fix).
				if !callEdited && !isEmptySearchToolResult(c.Tool, c.Result) {
					batchSubstantiveOKCalls++
				}
				// Read-only probe results yield public observed cues.
				if readProbeTools[c.Tool] {
					if target != "" && !seenReadTargets[target] && !isEmptySearchToolResult(c.Tool, c.Result) {
						seenReadTargets[target] = true
						batchReadNewTarget = true
					}
					for _, cue := range extractPublicCuesFromProbeResult(c.Result) {
						addCue(cue)
					}
				}
				for _, fc := range extractPublicCodeFileCues(target, c.Result) {
					addCue(fc)
				}
			}

			if isShellExecutionTool(c.Tool) {
				batchHasShellCall = true
			}

			// Update causal prefix digest strictly with committed batch call metadata + bounded result hash.
			rHash := sha256.Sum256([]byte(c.Result))
			fmt.Fprintf(prefixHasher, "seq=%d|tool=%s|sig=%s|out=%d|r=%x\n", b.MaxCommittedSeq, c.Tool, callSig, c.Outcome, rHash[:8])
		}

		// 5. Verification signals: authoritative committed task_states.VerificationRecord only;
		// shell command text is a request, not execution evidence.
		var (
			verifyRan           bool
			verifyPassed        bool
			verifyImproved      bool
			verifyRanState      = ObsUnknown
			verifyPassedState   = ObsUnknown
			verifyImprovedState = ObsUnknown
			verifySource        = "none"
			verifyRule          = "no committed VerificationRecord or public test-runner call observable"
			verifyStatusAudit   = "MISSING_RECORD"
			verifyFailedDetail  string
		)

		if tsCausalKnown && curTS != nil && curTS.State.Verification != nil {
			vr := curTS.State.Verification
			vrChanged := !vr.UpdatedAt.Equal(prevVerifyUpdatedAt) ||
				vr.Status != prevVerifyStatus ||
				len(vr.Attempts) != prevVerifyAttempts ||
				(tsAdvanced && prevVerifyStatus == "")
			if vrChanged && vr.Status != "" {
				verifyRan = true
				verifyRanState = ObsTrue
				verifySource = fmt.Sprintf("task_states[v%d].verification", curTS.Version)
				verifyRule = "committed Core VerificationRecord status change"
				verifyStatusAudit = "OBSERVED"
				switch strings.ToLower(strings.TrimSpace(vr.Status)) {
				case "passed":
					verifyPassed = true
					verifyPassedState = ObsTrue
					if priorFailureOpen || strings.ToLower(prevVerifyStatus) == "failed" {
						verifyImproved = true
						verifyImprovedState = ObsTrue
					} else {
						verifyImproved = false
						verifyImprovedState = ObsFalse
					}
				case "failed", "incomplete", "blocked":
					verifyPassed = false
					verifyPassedState = ObsFalse
					verifyImproved = false
					verifyImprovedState = ObsFalse
					verifyFailedDetail = strings.TrimSpace(vr.Feedback)
				default:
					verifyPassed = false
					verifyPassedState = ObsUnknown
					verifyImproved = false
					verifyImprovedState = ObsUnknown
				}
				prevVerifyUpdatedAt = vr.UpdatedAt
				prevVerifyStatus = vr.Status
				prevVerifyAttempts = len(vr.Attempts)
			}
		}

		if verifyRanState == ObsUnknown && batchHasShellCall {
			// Shell command text in session_messages is a request, NOT execution evidence
			// (e.g., "true || pytest" never executes pytest). Without an authoritative committed
			// task_states.VerificationRecord, VerifyRan/Passed/Improved remain strictly UNKNOWN.
			verifyRan = false
			verifyRanState = ObsUnknown
			verifyPassed = false
			verifyPassedState = ObsUnknown
			verifyImproved = false
			verifyImprovedState = ObsUnknown
			verifySource = "session_messages(tool=shell) [no VerificationRecord]"
			verifyRule = "shell command text is a request, not execution evidence; VerifyRan/Passed/Improved remain UNKNOWN without committed VerificationRecord"
			verifyStatusAudit = "UNKNOWN"
		} else if verifyRanState == ObsUnknown && len(b.Calls) > 0 && hasObservedToolState {
			verifyRan = false
			verifyRanState = ObsFalse
			verifyPassed = false
			verifyPassedState = ObsUnknown
			verifyImproved = false
			verifyImprovedState = ObsFalse
			verifySource = "session_messages+task_states"
			verifyRule = "non-shell batch tool calls observed; no committed VerificationRecord in this batch"
			verifyStatusAudit = "OBSERVED"
		}

		// 6. Failure observation & strict infra vs domain classification.
		var (
			failureObserved  bool
			failureState     = ObsUnknown
			failureKind      = ACIFailureNone
			errClass         string
			errDetail        string
			failSource       = "none"
			failRule         = "no committed tool outcome or VerificationRecord observable in this batch"
			failStatusAudit  = "UNKNOWN"
		)

		if len(batchFailedCalls) > 0 {
			lastFail := batchFailedCalls[len(batchFailedCalls)-1]
			errClass, errDetail = extractPublicErrorSignature(lastFail.Result)
			failureKind = ClassifyACIFailure(ACIFailureNone, errClass, errDetail)
			if failureKind == ACIFailureNone {
				failureKind = ACIFailureDomain
				if errClass == "" {
					errClass = "ToolFailure:" + lastFail.Tool
				}
			}
			failureObserved = true
			failureState = ObsTrue
			failSource = "journal(tool.end)+session_messages(role=tool)"
			failRule = "committed non-OK tool call classified into infra vs domain"
			failStatusAudit = "OBSERVED"
		} else if verifyRan && !verifyPassed && verifyPassedState == ObsFalse {
			errClass, errDetail = extractPublicErrorSignature(verifyFailedDetail)
			if errClass == "" {
				errClass = "VerificationFailed"
			}
			failureKind = ClassifyACIFailure(ACIFailureNone, errClass, errDetail)
			if failureKind == ACIFailureNone {
				failureKind = ACIFailureDomain
			}
			failureObserved = true
			failureState = ObsTrue
			failSource = verifySource
			failRule = "committed VerificationRecord failure"
			failStatusAudit = "OBSERVED"
		} else if len(b.Calls) > 0 && batchUnknownCalls == 0 && (batchOKCalls > 0 || batchPolicyOrSkippedCalls > 0) {
			failureObserved = false
			failureState = ObsFalse
			failureKind = ACIFailureNone
			failSource = "journal(tool.end)+session_messages(role=tool)"
			if batchPolicyOrSkippedCalls > 0 && batchOKCalls == 0 {
				failRule = "committed batch tool calls were policy-denied or not started (not a domain bug)"
			} else {
				failRule = "all committed batch tool calls succeeded (OK) or had no domain failure"
			}
			failStatusAudit = "OBSERVED"
		} else if verifyRan && verifyPassed {
			failureObserved = false
			failureState = ObsFalse
			failureKind = ACIFailureNone
			failSource = verifySource
			failRule = "committed verification passed with no failed batch tool calls"
			failStatusAudit = "OBSERVED"
		}

		// 4. Progress observation: strictly distinguish OBSERVED_TRUE, OBSERVED_FALSE, and UNKNOWN.
		var (
			progressObserved  bool
			progressState     = ObsUnknown
			progSource        = "none"
			progRule          = "no tool call or committed task_state progress delta observable"
			progStatusAudit   = "UNKNOWN"
			taskStateProgInc  bool
		)
		if tsCausalKnown && curTS != nil {
			completedUnits := countCompletedWorkUnits(curTS.State.WorkUnits)
			confirmedClaims := countConfirmedClaims(curTS.State)
			if completedUnits > prevCompletedUnits || confirmedClaims > prevConfirmedClaims {
				taskStateProgInc = true
				prevCompletedUnits = completedUnits
				prevConfirmedClaims = confirmedClaims
			}
			if curTS.Version > prevTaskStateVer {
				prevTaskStateVer = curTS.Version
			}
		}

		switch {
		case (verifyRan && verifyPassed) || (verifyRan && verifyImproved) || taskStateProgInc:
			progressObserved = true
			progressState = ObsTrue
			progSource = "task_states/verification"
			progRule = "committed verification pass/improvement or task_state progress/workUnit completion"
			progStatusAudit = "OBSERVED"
		case failureObserved && failureKind == ACIFailureDomain:
			progressObserved = false
			progressState = ObsFalse
			progSource = failSource
			progRule = "domain failure observed without verification improvement"
			progStatusAudit = "OBSERVED"
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && batchOKCalls > 0 && batchReadNewTarget:
			progressObserved = true
			progressState = ObsTrue
			progSource = "session_messages+journal(tool.end)"
			progRule = "new substantive public file/probe target read succeeded"
			progStatusAudit = "OBSERVED"
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && editActionDelta > 0 && !verifyPassed && !verifyImproved:
			// Unverified file mutations are tracked as verification debt, not confirmed progress (F2a).
			progressObserved = false
			progressState = ObsFalse
			progSource = "session_messages+journal(tool.end)"
			progRule = "mutating edit without committed verification improvement is not confirmed progress"
			progStatusAudit = "OBSERVED"
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && batchRepeatedAll:
			progressObserved = false
			progressState = ObsFalse
			progSource = "session_messages+journal(tool.end)"
			progRule = "repeated identical tool calls without new read target or verification improvement"
			progStatusAudit = "OBSERVED"
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && batchOKCalls > 0 && batchSubstantiveOKCalls == 0:
			// Empty/no-match searches are not substantive progress (F2b / C10).
			progressObserved = false
			progressState = ObsFalse
			progSource = "session_messages+journal(tool.end)"
			progRule = "read/search tool calls returned empty or no-match results"
			progStatusAudit = "OBSERVED"
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && batchSubstantiveOKCalls > 0:
			// Non-repeating substantive read-only exploration without failure.
			progressObserved = true
			progressState = ObsTrue
			progSource = "session_messages+journal(tool.end)"
			progRule = "non-repeating substantive public tool exploration succeeded without failure"
			progStatusAudit = "OBSERVED"
		default:
			progressObserved = false
			progressState = ObsUnknown
			progSource = "none"
			progRule = "assistant-only turn or missing tool outcomes; cannot distinguish progress from stall"
			progStatusAudit = "UNKNOWN"
		}

		// Track whether a domain failure is currently open for subsequent VerifyImproved detection.
		if verifyRan && verifyPassed {
			priorFailureOpen = false
		} else if failureObserved && failureKind == ACIFailureDomain {
			priorFailureOpen = true
		}

		// 7. ProblemKey: deterministic structural key scoped strictly to failing calls/targets
		// so co-batched read_file calls do not perturb the failure's ProblemKey (F2d).
		problemKey := ""
		probStatusAudit := "UNKNOWN"
		if failureObserved && failureKind == ACIFailureDomain {
			probTargets := batchFailedTargets
			if len(probTargets) == 0 && len(b.Calls) == len(batchFailedCalls) {
				probTargets = batchTargets
			}
			problemKey = computePublicProblemKey(errClass, probTargets)
			if problemKey != "" {
				probStatusAudit = "OBSERVED"
			}
		}

		// 7b. Post-intervention failure detection strictly from committed OriginCognitiveHint
		// messages preceding this batch (zero future peeking, zero prose heuristics).
		// Trusted delivery metadata and committed arm headers strictly exclude placebo/control
		// arms from candidate-failure attribution (SOL-P2-2).
		if len(b.PrecedingCognitiveHints) > 0 {
			for _, hintEv := range b.PrecedingCognitiveHints {
				_, candID, candVer, isCandInt := extractPublicHintAttribution(hintEv, opts)
				if !isCandInt {
					continue
				}
				pendingHintActive = true
				pendingHintProblemKey = lastOpenProblemKey
				pendingHintCandID = candID
				pendingHintCandVer = candVer
			}
		}
		var (
			postInterventionFailed bool
			failedCandidateID      string
			failedCandidateVer     string
			postFailAuditStatus    = "OBSERVED"
			postFailRule           = "no committed OriginCognitiveHint preceded an unresolved domain failure"
		)
		if verifyRan && verifyPassed {
			pendingHintActive = false
			pendingHintProblemKey = ""
			pendingHintCandID = ""
			pendingHintCandVer = ""
			lastOpenProblemKey = ""
		} else if failureObserved && failureKind == ACIFailureDomain {
			sameProblem := pendingHintProblemKey == "" || problemKey == "" || pendingHintProblemKey == problemKey
			if pendingHintActive && sameProblem {
				postInterventionFailed = true
				failedCandidateID = pendingHintCandID
				failedCandidateVer = pendingHintCandVer
				postFailRule = "committed OriginCognitiveHint preceded a continued domain failure on the same unresolved problem"
				pendingHintActive = false
			} else if pendingHintActive && !sameProblem {
				pendingHintActive = false
				pendingHintProblemKey = ""
				pendingHintCandID = ""
				pendingHintCandVer = ""
			}
			if problemKey != "" {
				lastOpenProblemKey = problemKey
			}
		}

		// 8. StrategyFingerprint: deterministic digest of sorted batch tool signatures.
		strategyFP := ""
		stratStatusAudit := "UNKNOWN"
		if len(batchStrategyParts) > 0 {
			sort.Strings(batchStrategyParts)
			h := sha256.Sum256([]byte(strings.Join(batchStrategyParts, "|")))
			strategyFP = "strat:" + hex.EncodeToString(h[:8])
			stratStatusAudit = "OBSERVED"
		}

		// 9. EvidenceRevision & EvidenceDigest strictly from committed causal prefix, plus
		// RelevantEvidenceDigest hashing strictly diagnostic facts (without sequence/retry churn)
		// so dedup and post-intervention suppression hold across identical failed retries (C8).
		fmt.Fprintf(prefixHasher, "ts_ver=%d|cues=%s\n", tsVersion, strings.Join(cumulativeCues, ","))
		curDigest := hex.EncodeToString(prefixHasher.Sum(nil))[:24]
		if curDigest != prevDigest || evRevision == 0 {
			evRevision++
			prevDigest = curDigest
		}
		relDigest := computeRelevantDiagnosticDigest(
			problemKey, errClass, cumulativeCues,
			verifyPassed, verifyImproved,
			cumulativeReadIDs, cumulativeReadLocs,
		)

		committedBoundary := fmt.Sprintf("session_messages.seq<=%d,task_states.version<=%d", b.MaxCommittedSeq, tsVersion)
		tsUTC := ""
		if !b.BatchTime.IsZero() {
			tsUTC = b.BatchTime.UTC().Format(time.RFC3339Nano)
		}

		audit := &ACIStepEvidenceAudit{
			SessionID:        sess.ID,
			BatchIndex:       stepNum,
			MaxCommittedSeq:  b.MaxCommittedSeq,
			TaskStateVersion: tsVersion,
			CommittedAtUTC:   tsUTC,
			Fields: []ACIFieldAudit{
				{
					Field:               "ModelRequestDelta",
					AuthoritativeSource: "session_messages(role=assistant)",
					ExtractionRule:      "1 per committed assistant request batch",
					Observable:          true,
					Status:              "OBSERVED",
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "ToolCallDelta",
					AuthoritativeSource: "session_messages(role=assistant).tool_calls",
					ExtractionRule:      "count of structured tool calls emitted in batch",
					Observable:          true,
					Status:              "OBSERVED",
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "EditActionDelta",
					AuthoritativeSource: editActionAuditSource(editUsedExecProvenance),
					ExtractionRule:      editActionAuditRule(editUsedExecProvenance),
					Observable:          true,
					Status:              "OBSERVED",
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "ProgressObserved",
					AuthoritativeSource: progSource,
					ExtractionRule:      progRule,
					Observable:          progressState != ObsUnknown,
					Status:              progStatusAudit,
					CommittedBoundary:   committedBoundary,
					UncertaintyNote:     uncertaintyNoteFor(progressState, "progress unobservable without committed tool outcomes or task_state delta"),
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "VerifyRan/VerifyPassed/VerifyImproved",
					AuthoritativeSource: verifySource,
					ExtractionRule:      verifyRule,
					Observable:          verifyRanState != ObsUnknown,
					Status:              verifyStatusAudit,
					CommittedBoundary:   committedBoundary,
					UncertaintyNote:     uncertaintyNoteFor(verifyRanState, "no causal VerificationRecord or test-runner call observable"),
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "FailureKind",
					AuthoritativeSource: failSource,
					ExtractionRule:      failRule,
					Observable:          failureState != ObsUnknown,
					Status:              failStatusAudit,
					CommittedBoundary:   committedBoundary,
					UncertaintyNote:     uncertaintyNoteFor(failureState, "missing tool.end journal and unmatched tool results"),
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "ProblemKey",
					AuthoritativeSource: "public error signature + relative targets",
					ExtractionRule:      "normalized class + sorted relative target hash on domain failure",
					Observable:          problemKey != "",
					Status:              probStatusAudit,
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "StrategyFingerprint",
					AuthoritativeSource: "session_messages(tool_calls)",
					ExtractionRule:      "sha256 prefix of sorted canonical (tool, arg-keys/target) signatures",
					Observable:          strategyFP != "",
					Status:              stratStatusAudit,
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "EvidenceRevision/EvidenceDigest",
					AuthoritativeSource: "committed causal prefix (session_messages+task_states+cues)",
					ExtractionRule:      "monotonic revision + prefix sha256 digest (strictly zero future data)",
					Observable:          true,
					Status:              "OBSERVED",
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "ObservedPublicCues",
					AuthoritativeSource: "committed OK read-only probe results",
					ExtractionRule:      "sanitized SafeExperienceText cue lines from committed read-only probes",
					Observable:          true,
					Status:              "OBSERVED",
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "NewlyReadPrecedentIDs/Locators",
					AuthoritativeSource: "committed recall/read_thread RawArgs JSON",
					ExtractionRule:      "explicit structured session_id/thread_id/id/locator fields only",
					Observable:          true,
					Status:              "OBSERVED",
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "BudgetKnown",
					AuthoritativeSource: "none (Core session_messages stores no live budget ratio)",
					ExtractionRule:      "explicitly BudgetKnown=false when unrecorded; never zero-filled",
					Observable:          false,
					Status:              "MISSING_RECORD",
					CommittedBoundary:   committedBoundary,
					UncertaintyNote:     "remaining step/token budget ratio is not persisted in Core SQLite tables",
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "PermissionDeniedObserved",
					AuthoritativeSource: "journal(tool.end).denied+monitor.Denied",
					ExtractionRule:      "true when committed batch contains a policy-denied tool call (kept separate from domain FailureObserved)",
					Observable:          true,
					Status:              "OBSERVED",
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
				{
					Field:               "PostInterventionFailed",
					AuthoritativeSource: "session_messages(origin=cognitive_hint)+subsequent domain failure",
					ExtractionRule:      postFailRule,
					Observable:          true,
					Status:              postFailAuditStatus,
					CommittedBoundary:   committedBoundary,
					PrivacyScope:        "public_non_fenced_session",
				},
			},
		}

		steps = append(steps, ACIStepInput{
			StepIndex:                stepNum,
			TimestampUTC:             tsUTC,
			ModelRequestDelta:        modelReqDelta,
			ToolCallDelta:            toolCallDelta,
			EditActionDelta:          editActionDelta,
			ProgressObserved:         progressObserved,
			VerifyRan:                verifyRan,
			VerifyPassed:             verifyPassed,
			VerifyImproved:           verifyImproved,
			ProgressState:            progressState,
			FailureState:             failureState,
			VerifyRanState:           verifyRanState,
			VerifyPassedState:        verifyPassedState,
			VerifyImprovedState:      verifyImprovedState,
			EvidenceAudit:            audit,
			FailureObserved:          failureObserved,
			FailureKind:              failureKind,
			PermissionDeniedObserved: batchDeniedCalls > 0,
			ProblemKey:               problemKey,
			ErrorClass:               errClass,
			ErrorDetail:              errDetail,
			StrategyFingerprint:      strategyFP,
			BudgetKnown:              false,
			EvidenceRevision:         evRevision,
			EvidenceDigest:           curDigest,
			RelevantEvidenceDigest:   relDigest,
			ObservedPublicCues:       slices.Clone(cumulativeCues),
			NewlyReadPrecedentIDs:    newlyReadIDs,
			NewlyReadLocators:        newlyReadLocators,
			PostInterventionFailed:   postInterventionFailed,
			FailedCandidateID:        failedCandidateID,
			FailedCandidateVersion:   failedCandidateVer,
		})
	}

	return steps, nil
}

func isEmptySearchToolResult(toolName, result string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "search_text", "grep", "ripgrep", "find_files", "glob", "list_dir":
		trimmed := strings.TrimSpace(result)
		if trimmed == "" || trimmed == "[]" || trimmed == "{}" {
			return true
		}
		low := strings.ToLower(trimmed)
		for _, marker := range []string{"no matches", "0 matches", "no files found", "no results", "nothing found", `"matches":[]`, `"files":[]`, `"entries":[]`} {
			if strings.Contains(low, marker) {
				return true
			}
		}
	}
	return false
}

func computeRelevantDiagnosticDigest(
	problemKey, errClass string,
	cumulativeCues []string,
	verifyPassed, verifyImproved bool,
	readIDs, readLocators []string,
) string {
	cues := slices.Clone(cumulativeCues)
	sort.Strings(cues)
	rIDs := slices.Clone(readIDs)
	sort.Strings(rIDs)
	rLocs := slices.Clone(readLocators)
	sort.Strings(rLocs)
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "prob=%s|err=%s|vp=%t|vi=%t|cues=%s|rids=%s|rlocs=%s",
		problemKey, errClass, verifyPassed, verifyImproved,
		strings.Join(cues, "\x1f"), strings.Join(rIDs, "\x1f"), strings.Join(rLocs, "\x1f"))
	return "diag:" + hex.EncodeToString(h.Sum(nil))[:24]
}

func buildCausalBatches(rec *PublicSessionRecord, msgs []protocol.Message, seqs []int64, toolResultSeqByCallID map[string]int64, toolResultCountByCallID map[string]int, seqTaskBounds map[int64]PublicStepTaskStateBinding) []causalBatch {
	sess := rec.Session
	// Index execution_id -> originating answered_seq so journal(tool.end) rows carrying
	// executionId bind 1-to-1 to their originating assistant request even when toolCallID is reused.
	execAnsweredSeq := make(map[string]int64)
	for _, list := range rec.ExecutionsByToolCallID {
		for _, ex := range list {
			if ex.ExecutionID != "" && ex.AnsweredSeq > 0 {
				execAnsweredSeq[ex.ExecutionID] = ex.AnsweredSeq
			}
		}
	}

	var batches []causalBatch
	var pendingHints []publicHintEvent
	for i := 0; i < len(msgs); {
		if msgs[i].Origin == OriginCognitiveHint {
			var hSeq int64 = int64(i)
			if i < len(seqs) {
				hSeq = seqs[i]
			}
			pendingHints = append(pendingHints, publicHintEvent{Seq: hSeq, Msg: msgs[i]})
			i++
			continue
		}
		if msgs[i].Role != "assistant" {
			i++
			continue
		}
		var aSeq int64 = int64(i)
		if i < len(seqs) {
			aSeq = seqs[i]
		}
		aMsg := msgs[i]
		maxSeq := aSeq
		matched := make(map[string]bool)
		matchedSeq := make(map[string]int64)
		matchedOrigins := make(map[string]string)
		dupResults := make(map[string]bool)
		j := i + 1
		for j < len(msgs) && msgs[j].Role == "tool" {
			var tSeq int64 = int64(j)
			if j < len(seqs) {
				tSeq = seqs[j]
			}
			if tSeq > maxSeq {
				maxSeq = tSeq
			}
			if msgs[j].ToolCallID != "" {
				if matched[msgs[j].ToolCallID] {
					dupResults[msgs[j].ToolCallID] = true
				}
				matched[msgs[j].ToolCallID] = true
				matchedSeq[msgs[j].ToolCallID] = tSeq
				matchedOrigins[msgs[j].ToolCallID] = msgs[j].Origin
			}
			j++
		}

		// Check whether this batch reached its complete end-of-step boundary for agent_steps outcome lookup.
		var stepOutcomeMap map[string]corpus.CallOutcome
		if seqTaskBounds != nil {
			if binding, ok := seqTaskBounds[aSeq]; ok && batchCompleteForBinding(aMsg, matched, matchedOrigins, dupResults, binding) {
				stepOutcomeMap = binding.ToolCallOutcomes
			}
		}

		// Filter and bind call outcomes strictly to this batch's committed tool results and
		// originating request (aSeq), never guessing by positional occurrence index:
		//  1. executionId -> request_envelopes.answered_seq == aSeq (exact execution provenance)
		//  2. session_checkpoints(reason='agent.safe', phase='tool_result') at exact messageSeq == tSeq
		//  3. agent_steps(answered_seq == aSeq).toolCalls when batchCompleteForBinding holds (unpruned)
		//  4. Single-occurrence legacy fallback ONLY when toolCallID is never reused across the session
		//     and the committed result is not OriginToolNotStarted; otherwise fail closed to UNKNOWN.
		batchJournal := make(map[string]corpus.CallOutcome, len(aMsg.ToolCalls))
		for _, tc := range aMsg.ToolCalls {
			if !matched[tc.ID] {
				if rSeq, hasRes := toolResultSeqByCallID[tc.ID]; hasRes && rSeq > maxSeq {
					continue
				}
				if len(rec.JournalOutcomesByCallID) > 0 {
					for _, jo := range rec.JournalOutcomesByCallID[tc.ID] {
						if jo.ExecutionID != "" && execAnsweredSeq[jo.ExecutionID] == aSeq {
							batchJournal[tc.ID] = jo.Outcome
							break
						}
					}
				} else if out, ok := sess.Calls[tc.ID]; ok {
					batchJournal[tc.ID] = out
				}
				continue
			}
			if dupResults[tc.ID] {
				continue
			}

			bound := false
			// 1. Exact executionId -> request_envelopes.answered_seq == aSeq binding.
			if list := rec.JournalOutcomesByCallID[tc.ID]; len(list) > 0 {
				for _, jo := range list {
					if jo.ExecutionID != "" && execAnsweredSeq[jo.ExecutionID] == aSeq {
						batchJournal[tc.ID] = jo.Outcome
						bound = true
						break
					}
				}
			}
			// 2. Exact committed messageSeq binding from session_checkpoints(reason='agent.safe', phase='tool_result').
			if !bound && rec.CheckpointOutcomesBySeq != nil {
				if cp, ok := rec.CheckpointOutcomesBySeq[matchedSeq[tc.ID]]; ok && cp.ToolCallID == tc.ID {
					batchJournal[tc.ID] = cp.Outcome
					bound = true
				}
			}
			// 3. Exact end-of-step agent_steps(answered_seq == aSeq).toolCalls binding (unpruned).
			if !bound && stepOutcomeMap != nil {
				if out, ok := stepOutcomeMap[tc.ID]; ok {
					batchJournal[tc.ID] = out
					bound = true
				}
			}
			// 4. Legacy/synthetic single-occurrence fallback: strictly refuses reused IDs and OriginToolNotStarted.
			if !bound && matchedOrigins[tc.ID] != protocol.OriginToolNotStarted && toolResultCountByCallID[tc.ID] == 1 && toolResultSeqByCallID[tc.ID] <= maxSeq {
				if list := rec.JournalOutcomesByCallID[tc.ID]; len(list) == 1 {
					jo := list[0]
					if jo.ExecutionID == "" || execAnsweredSeq[jo.ExecutionID] == 0 {
						batchJournal[tc.ID] = jo.Outcome
					}
				} else if len(rec.JournalOutcomesByCallID) == 0 {
					if out, ok := sess.Calls[tc.ID]; ok {
						batchJournal[tc.ID] = out
					}
				}
			}
		}

		// Run monitor.Calls strictly on this batch's slice msgs[i:j] with batchJournal (O(1) per
		// batch -> O(N) total) so out-of-order tool results appearing after the next assistant row
		// can NEVER be pulled backward into this batch.
		batchMsgs := msgs[i:j]
		var batchSeqs []int64
		if i < len(seqs) {
			batchSeqs = seqs[i:min(j, len(seqs))]
		}
		batchSess := &corpus.Session{
			ID:      sess.ID,
			Harness: sess.Harness,
			Msgs:    batchMsgs,
			Seqs:    batchSeqs,
			Calls:   batchJournal,
		}
		bCalls := monitor.Calls(batchSess)

		unmatched := 0
		for _, tc := range aMsg.ToolCalls {
			jOut, hasJ := batchJournal[tc.ID]
			if !matched[tc.ID] && !(hasJ && jOut.Known) {
				unmatched++
			}
		}
		var latestAt time.Time
		for _, c := range bCalls {
			if out, ok := batchJournal[c.ID]; ok && !out.At.IsZero() && out.At.After(latestAt) {
				latestAt = out.At
			}
		}
		batches = append(batches, causalBatch{
			BatchIndex:              len(batches) + 1,
			AssistantSeq:            aSeq,
			MaxCommittedSeq:         maxSeq,
			AssistantMsg:            aMsg,
			PrecedingCognitiveHints: pendingHints,
			Calls:                   bCalls,
			JournalOutcomes:         batchJournal,
			MatchedResults:          matched,
			MatchedResultOrigins:    matchedOrigins,
			DuplicateToolResultIDs:  dupResults,
			UnmatchedCalls:          unmatched,
			BatchTime:               latestAt,
		})
		pendingHints = nil
		i = j
	}
	return batches
}

func isNonCandidateInterventionArm(arm string) bool {
	switch strings.ToLower(strings.TrimSpace(arm)) {
	case string(ArmTriggerMatchedPlacebo), "placebo", string(ArmNoMemoryControl), "control", string(ArmAutonomousPull):
		return true
	default:
		return false
	}
}

// extractPublicHintAttribution resolves arm + candidate identity from trusted delivery metadata
// and committed OriginCognitiveHint payloads (including real BuildControlledExplorationPayload
// ArmACIExplore & ArmTriggerMatchedPlacebo formats). Placebo/control hints are strictly excluded
// from candidate-failure attribution (SOL-P2-2).
func extractPublicHintAttribution(ev publicHintEvent, opts PublicEvidenceOptions) (arm ExplorationArm, candidateID, candidateVersion string, isCandidateIntervention bool) {
	raw := strings.TrimSpace(ev.Msg.Content)
	parsedArm, parsedLocator, parsedCandID, parsedCandVer := parseCommittedCognitiveHintPayload(raw)

	// 1. Trusted delivery metadata takes precedence over raw payload parsing.
	for _, b := range opts.DeliveredHints {
		seqMatch := b.MessageSeq > 0 && b.MessageSeq == ev.Seq
		locMatch := strings.TrimSpace(b.Locator) != "" && parsedLocator != "" && strings.TrimSpace(b.Locator) == parsedLocator
		if !seqMatch && !locMatch {
			continue
		}
		if isNonCandidateInterventionArm(string(b.Arm)) {
			return b.Arm, "", "", false
		}
		cid := strings.TrimSpace(b.CandidateID)
		cver := strings.TrimSpace(b.CandidateVersion)
		if cid == "" {
			cid = strings.TrimSpace(b.Locator)
		}
		if cid == "" {
			cid = parsedCandID
		}
		if cid == "" {
			cid = parsedLocator
		}
		if cver == "" {
			cver = parsedCandVer
		}
		return b.Arm, cid, cver, true
	}

	// 2. Committed payload arm header check: strictly exclude placebo/control arms.
	if isNonCandidateInterventionArm(parsedArm) {
		return ExplorationArm(strings.TrimSpace(parsedArm)), "", "", false
	}
	if parsedCandID != "" {
		return ExplorationArm(strings.TrimSpace(parsedArm)), parsedCandID, parsedCandVer, true
	}
	if parsedLocator != "" {
		return ExplorationArm(strings.TrimSpace(parsedArm)), parsedLocator, parsedCandVer, true
	}
	if raw != "" {
		return ExplorationArm(strings.TrimSpace(parsedArm)), "", "", true
	}
	return "", "", "", false
}

func parseCommittedCognitiveHintPayload(raw string) (arm, locator, candidateID, candidateVersion string) {
	if raw == "" {
		return "", "", "", ""
	}
	if strings.HasPrefix(raw, "{") {
		var env struct {
			Arm              string        `json:"arm"`
			CandidateID      string        `json:"candidateId"`
			CandidateVersion string        `json:"candidateVersion"`
			HintID           string        `json:"hintId"`
			Locator          string        `json:"locator"`
			Locators         []HintLocator `json:"locators"`
		}
		if json.Unmarshal([]byte(raw), &env) == nil {
			arm = strings.TrimSpace(env.Arm)
			locator = strings.TrimSpace(env.Locator)
			if locator == "" && len(env.Locators) > 0 && env.Locators[0].Valid() {
				locator = env.Locators[0].Canonical()
			}
			if id := strings.TrimSpace(env.CandidateID); id != "" {
				return arm, locator, id, strings.TrimSpace(env.CandidateVersion)
			}
			if len(env.Locators) > 0 && strings.TrimSpace(env.Locators[0].SessionID) != "" {
				return arm, locator, strings.TrimSpace(env.Locators[0].SessionID), ""
			}
			if id := strings.TrimSpace(env.HintID); id != "" {
				return arm, locator, id, ""
			}
			return arm, locator, "", ""
		}
	}
	// Structured token parsing covering BuildControlledExplorationPayload:
	// "[ACI_CONTROLLED_EXPLORATION_V1 arm=aci_explore step=2 locator=sess#1-2@1[call_1] pre=...] ..."
	// "[ACI_CONTROLLED_EXPLORATION_V1 arm=trigger_matched_placebo step=2 pre=...] ..."
	// Track balanced brackets starting at depth=1 (the opening '[' of controlledExplorationPayloadMarker)
	// so canonical locators containing "[call_id]" keep their closing bracket verbatim whether
	// followed by another field ("pre=...") or immediately followed by the outer closing ']'.
	parseScope := raw
	isControlledHdr := false
	if strings.HasPrefix(raw, controlledExplorationPayloadMarker) {
		rest := strings.TrimPrefix(raw, controlledExplorationPayloadMarker)
		depth := 1
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					parseScope = rest[:i]
					isControlledHdr = true
				}
			}
			if isControlledHdr {
				break
			}
		}
	}
	for _, field := range strings.Fields(parseScope) {
		tok := strings.Trim(field, "(),;\"'")
		if !isControlledHdr {
			for strings.HasPrefix(tok, "[") && strings.Count(tok, "[") > strings.Count(tok, "]") {
				tok = strings.TrimPrefix(tok, "[")
			}
			for strings.HasSuffix(tok, "]") && strings.Count(tok, "]") > strings.Count(tok, "[") {
				tok = strings.TrimSuffix(tok, "]")
			}
		}
		switch {
		case strings.HasPrefix(tok, "arm="):
			arm = strings.TrimPrefix(tok, "arm=")
		case strings.HasPrefix(tok, "locator="):
			locator = strings.TrimPrefix(tok, "locator=")
		case strings.HasPrefix(tok, "candidate_id="):
			candidateID = strings.TrimPrefix(tok, "candidate_id=")
		case strings.HasPrefix(tok, "candidateId="):
			candidateID = strings.TrimPrefix(tok, "candidateId=")
		case strings.HasPrefix(tok, "candidate_version="):
			candidateVersion = strings.TrimPrefix(tok, "candidate_version=")
		case strings.HasPrefix(tok, "candidateVersion="):
			candidateVersion = strings.TrimPrefix(tok, "candidateVersion=")
		}
	}
	return strings.TrimSpace(arm), strings.TrimSpace(locator), strings.TrimSpace(candidateID), strings.TrimSpace(candidateVersion)
}

// selectCausalTaskState picks the latest TaskStateSnapshot causally bound to the current
// committed step/transcript prefix via EITHER:
//   - explicit transcript seq binding: CommittedAtSeq > 0 && CommittedAtSeq <= maxCommittedSeq, OR
//   - Core's authoritative agent_steps step binding: boundStepVersion > 0 && Version <= boundStepVersion.
// Unbound task_states (neither CommittedAtSeq nor agent_steps binding) NEVER borrow journal
// timestamps or sessions.updated_at and remain strictly UNKNOWN.
func selectCausalTaskState(snaps []PublicTaskStateSnapshot, maxCommittedSeq int64, boundStepVersion int64) (*PublicTaskStateSnapshot, bool) {
	if len(snaps) == 0 {
		return nil, false
	}
	var chosen *PublicTaskStateSnapshot
	for i := range snaps {
		s := &snaps[i]
		bySeq := s.CommittedAtSeq > 0 && s.CommittedAtSeq <= maxCommittedSeq
		byStep := boundStepVersion > 0 && s.Version > 0 && s.Version <= boundStepVersion
		if bySeq || byStep {
			chosen = s
		}
	}
	return chosen, chosen != nil
}

func countCompletedWorkUnits(wu *taskstate.WorkUnitState) int {
	if wu == nil {
		return 0
	}
	n := 0
	for _, u := range wu.Items {
		if u.Status == taskstate.WorkCompleted {
			n++
		}
	}
	return n
}

func countConfirmedClaims(st taskstate.State) int {
	n := 0
	for _, c := range st.Claims {
		if strings.EqualFold(string(c.Status), "confirmed") {
			n++
		}
	}
	return n
}

func uncertaintyNoteFor(st ACIObservationState, note string) string {
	if st == ObsUnknown {
		return note
	}
	return ""
}

func extractPublicTargetFromCall(c monitor.Call) string {
	if len(c.RawArgs) > 0 {
		var m map[string]any
		if json.Unmarshal(c.RawArgs, &m) == nil {
			for _, k := range []string{"path", "file", "target", "dir"} {
				if v, ok := m[k].(string); ok {
					v = strings.TrimSpace(v)
					if v != "" {
						return sanitizeRelativeTarget(v)
					}
				}
			}
		}
	}
	return ""
}

func sanitizeRelativeTarget(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || !isSafeRelativeWorkspaceProbePath(p) {
		return ""
	}
	return filepath.ToSlash(p)
}

func canonicalCallSignature(c monitor.Call) string {
	canonical := c.Tool
	if mapped, ok := readProbeToolCanonical[c.Tool]; ok {
		canonical = mapped
	}
	if len(c.RawArgs) > 0 {
		var m map[string]any
		if json.Unmarshal(c.RawArgs, &m) == nil && len(m) > 0 {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var parts []string
			for _, k := range keys {
				if k == "path" || k == "query" || k == "pattern" || k == "cmd" || k == "command" {
					valHash := sha256.Sum256([]byte(fmt.Sprint(m[k])))
					parts = append(parts, fmt.Sprintf("%s#%x", k, valHash[:4]))
				} else {
					parts = append(parts, k)
				}
			}
			return canonical + ":" + strings.Join(parts, ",")
		}
	}
	argHash := sha256.Sum256([]byte(strings.TrimSpace(c.Args)))
	return fmt.Sprintf("%s:%x", canonical, argHash[:4])
}

func extractRecallReadsFromCall(c monitor.Call) (ids []string, locators []string) {
	tool := strings.ToLower(strings.TrimSpace(c.Tool))
	switch tool {
	case "recall", "read_thread", "read_knowledge", "recall_experiences", "read_session":
	default:
		return nil, nil
	}
	if len(c.RawArgs) == 0 {
		return nil, nil
	}
	var m map[string]any
	if json.Unmarshal(c.RawArgs, &m) != nil {
		return nil, nil
	}
	for _, k := range []string{"precedent_id", "candidate_id", "session_id", "thread_id", "id"} {
		if v, ok := m[k].(string); ok && reSafeLocatorID.MatchString(strings.TrimSpace(v)) {
			ids = append(ids, strings.TrimSpace(v))
		}
	}
	if v, ok := m["locator"].(string); ok {
		v = strings.TrimSpace(v)
		if v != "" && knowledge.SafeExperienceText(v, 160) {
			locators = append(locators, v)
		}
	}
	return ids, locators
}

func isShellExecutionTool(tool string) bool {
	return tool == "bash" || tool == "run_command" || tool == "shell"
}

var explicitFileEditTools = map[string]bool{
	"write_file":         true,
	"replace_in_file":    true,
	"apply_patch":        true,
	"edit_lines":         true,
	"edit_go":            true,
	"lsp_rename":         true,
	"edit_file":          true,
	"edit":               true,
	"patch":              true,
	"create_file":        true,
	"delete_file":        true,
	"str_replace_editor": true,
}

func isExplicitFileEditTool(tool string) bool {
	return explicitFileEditTools[strings.ToLower(strings.TrimSpace(tool))]
}

func splitPublicFilesPostRef(postRef string) (baseRef, seal string) {
	idx := strings.LastIndex(postRef, ";cm=")
	if idx <= 0 {
		return postRef, ""
	}
	candidate := postRef[idx+len(";cm="):]
	switch candidate {
	case "proven", "none", "unknown":
		return postRef[:idx], candidate
	default:
		return postRef, ""
	}
}

// callActuallyEditedWorkspace determines whether a committed tool call actually modified the
// workspace using authoritative Core pre/post snapshot evidence (derived_origins kind='execution')
// when available, without treating all bash calls as edits or relying on shell command whitelists.
func callActuallyEditedWorkspace(c monitor.Call, execs []PublicExecutionRecord) (edited bool, usedExecProvenance bool) {
	if c.NotStarted || c.Outcome == monitor.Denied {
		return false, len(execs) > 0
	}
	if len(execs) > 0 {
		for _, ex := range execs {
			// Skip unsettled admissions; CommitToolResult settles outcome atomically with the tool row.
			if ex.Outcome == "" || ex.Outcome == "admitted" {
				continue
			}
			// TierFiles: inspect causal mutation seal and pre/post file-blob digests.
			if strings.HasPrefix(ex.PreRef, "files:") || strings.Contains(ex.PostRef, ";cm=") {
				basePost, seal := splitPublicFilesPostRef(ex.PostRef)
				switch seal {
				case "proven":
					return true, true
				case "none":
					continue
				default:
					if !ex.PreUnavailable && ex.PreRef != "" && basePost != "" {
						if basePost != ex.PreRef {
							return true, true
						}
						if ex.Coverage == "complete" {
							continue
						}
					}
					if ex.Outcome == "completed" && isExplicitFileEditTool(ex.ToolName) {
						return true, true
					}
				}
				continue
			}
			// TierWorkspace (bash, edit_go, lsp_rename, eval_artifact, etc.): compare authoritative
			// pre/post workspace snapshots (`ws:<head>:sha256:<digest>`).
			if !ex.PreUnavailable && ex.PreRef != "" && ex.PostRef != "" {
				if ex.PreRef != ex.PostRef {
					return true, true
				}
				continue
			}
			// Snapshot unavailable (e.g., outside a git repository): count explicit edit tools only
			// when they completed; never guess that an opaque shell command edited the workspace.
			if isExplicitFileEditTool(ex.ToolName) && ex.Outcome == "completed" {
				return true, true
			}
		}
		return false, true
	}
	// Fallback for synthetic/legacy sessions without derived_origins execution records:
	// count explicit file-edit tools when they did not fail; never treat shell calls as edits
	// without workspace-change evidence.
	if isShellExecutionTool(c.Tool) {
		return false, false
	}
	if isExplicitFileEditTool(c.Tool) {
		return c.Outcome != monitor.Failed, false
	}
	return false, false
}

func editActionAuditSource(usedExec bool) string {
	if usedExec {
		return "derived_origins(kind=execution)+session_messages(role=tool)"
	}
	return "session_messages(explicit_edit_tools)"
}

func editActionAuditRule(usedExec bool) string {
	if usedExec {
		return "count of calls with authoritative Core pre/post file or workspace snapshot mutation evidence (read-only bash excluded)"
	}
	return "count of non-failed explicit file-edit tool calls (shell calls without workspace snapshot evidence excluded)"
}

var rePublicErrorClass = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*(?:Error|Exception|Panic|Failure|Fault)|FAIL)\b`)

func extractPublicErrorSignature(result string) (errClass string, errDetail string) {
	result = strings.TrimSpace(result)
	if result == "" {
		return "", ""
	}
	// Check infra failure patterns first so transport/provider failures are classified accurately.
	lower := strings.ToLower(result)
	for _, tok := range infraFailureTokens {
		if strings.Contains(lower, tok) {
			return "InfraFailure", tok
		}
	}
	if m := rePublicErrorClass.FindStringSubmatch(result); len(m) > 1 {
		errClass = m[1]
	}
	for _, line := range strings.Split(result, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if errClass == "" || strings.Contains(line, errClass) || strings.Contains(strings.ToLower(line), "error") || strings.Contains(strings.ToLower(line), "fail") {
			if len(line) > 120 {
				line = cutUTF8Head(line, 120)
			}
			if knowledge.SafeExperienceText(line, 128) {
				errDetail = line
				break
			}
		}
	}
	return errClass, errDetail
}

func computePublicProblemKey(errClass string, targets []string) string {
	cls := normalizeStructuralClassToken(errClass)
	if cls == "" {
		cls = "domain_failure"
	}
	sorted := slices.Clone(targets)
	sort.Strings(sorted)
	raw := cls + "|" + strings.Join(sorted, ",")
	h := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("prob:%s:%x", cls, h[:6])
}

func extractPublicCuesFromProbeResult(result string) []string {
	result = strings.TrimSpace(result)
	if result == "" {
		return nil
	}
	features := deriveObservedCueFeatures(result)
	out := make([]string, 0, len(features))
	for _, f := range features {
		f = strings.TrimSpace(f)
		if f != "" && knowledge.SafeExperienceText(f, 256) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

var rePublicCodeFilePath = regexp.MustCompile(`(?:^|[\s'"(:=])([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*\.(?:py|go|ts|tsx|js|jsx|rs|java|rb|c|cc|cpp|h|hpp))\b`)

// NormalizePublicCodeCuePath normalizes a repository source/test file path into a compact,
// workspace-relative public cue (e.g., "pystac/link.py") without leaking absolute host paths.
func NormalizePublicCodeCuePath(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "a/")
	s = strings.TrimPrefix(s, "b/")
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimPrefix(s, "/")
	if s == "" || len(s) > 128 || strings.Contains(s, "..") {
		return ""
	}
	// Strip leading top-level container repo/site-packages prefixes when present.
	for _, sep := range []string{"/site-packages/", "/dist-packages/", "/testbed/"} {
		if idx := strings.LastIndex(s, sep); idx >= 0 {
			s = s[idx+len(sep):]
		}
	}
	parts := strings.Split(s, "/")
	// Keep at most the last 2 path segments (e.g., "pystac/link.py") so container workdir prefixes
	// like "/pystac/pystac/link.py" and relative "pystac/link.py" normalize identically.
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	out := strings.Join(parts, "/")
	if !knowledge.SafeExperienceText(out, 128) {
		return ""
	}
	return out
}

func extractPublicCodeFileCues(target, result string) []string {
	var out []string
	add := func(raw string) {
		if len(out) >= 8 {
			return
		}
		norm := NormalizePublicCodeCuePath(raw)
		if norm == "" || slices.Contains(out, norm) {
			return
		}
		out = append(out, norm)
	}
	for _, src := range []string{target, result} {
		if len(src) > 8192 {
			src = src[:8192]
		}
		for _, m := range rePublicCodeFilePath.FindAllStringSubmatch(src, 16) {
			if len(m) > 1 {
				add(m[1])
			}
		}
	}
	return out
}
