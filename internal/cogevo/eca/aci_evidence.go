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
	CommittedAtSeq int64 // optional explicit seq binding when known (0 = use causal timestamp boundary)
}

// PublicSessionRecord bundles the read-only public records of one LumenCortex session loaded
// directly from Core's existing SQLite tables (sessions, session_messages, task_states, journal,
// source_fences, derived_origins, session_relations). No second fact store is created.
type PublicSessionRecord struct {
	Session       *corpus.Session
	TaskStates    []PublicTaskStateSnapshot
	SessionFenced bool
	FenceEpoch    uint64
	HasTaskStates bool
	HasJournal    bool
}

// PublicEvidenceOptions configures optional causal bounds for the adapter.
// Fenced sessions ALWAYS fail closed with ErrPublicSessionFenced; for anonymized
// aggregate counting of fenced sessions, use SummarizeFencedSessionMetadata.
type PublicEvidenceOptions struct {
	// MaxSeq optionally truncates extraction to committed messages with seq <= MaxSeq.
	// Zero means include all committed messages in the session sequentially batch-by-batch.
	MaxSeq int64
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

		// 2. Committed journal(tool.end) authoritative call outcomes.
		if hasJournalTable {
			outcomes, err := loadSessionJournalOutcomes(db, sid)
			if err != nil {
				return nil, fmt.Errorf("%s: query journal(%s): %w", dbPath, sid, err)
			}
			rec.Session.Calls = outcomes
			rec.HasJournal = len(outcomes) > 0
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

func loadSessionJournalOutcomes(db *sql.DB, sessionID string) (map[string]corpus.CallOutcome, error) {
	rows, err := db.Query(`SELECT at, payload_json FROM journal WHERE event = 'tool.end' AND json_extract(payload_json, '$.sessionId') = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]corpus.CallOutcome)
	for rows.Next() {
		var at, payload string
		if err := rows.Scan(&at, &payload); err != nil {
			return nil, err
		}
		var p struct {
			Data struct {
				ToolCallID string `json:"toolCallId"`
				OK         bool   `json:"ok"`
				Denied     bool   `json:"denied"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(payload), &p) != nil || p.Data.ToolCallID == "" {
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, at)
		out[p.Data.ToolCallID] = corpus.CallOutcome{Known: true, OK: p.Data.OK, Denied: p.Data.Denied, At: t}
	}
	return out, rows.Err()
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

type causalBatch struct {
	BatchIndex      int
	AssistantSeq    int64
	MaxCommittedSeq int64
	AssistantMsg    protocol.Message
	Calls           []monitor.Call
	JournalOutcomes map[string]corpus.CallOutcome
	MatchedResults  map[string]bool
	UnmatchedCalls  int
	BatchTime       time.Time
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
	for i, m := range msgs {
		var seq int64 = int64(i)
		if i < len(seqs) {
			seq = seqs[i]
		}
		if seq > fullMaxSeq {
			fullMaxSeq = seq
		}
		if m.Role == "tool" && m.ToolCallID != "" {
			if prev, exists := toolResultSeqByCallID[m.ToolCallID]; !exists || seq > prev {
				toolResultSeqByCallID[m.ToolCallID] = seq
			}
		}
	}
	wasTruncated := false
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
			} else {
				wasTruncated = true
			}
		}
		msgs = cutMsgs
		seqs = cutSeqs
	}

	// Extract causal batches strictly by assistant request boundaries with per-batch prefix isolation.
	batches := buildCausalBatches(sess, msgs, seqs, toolResultSeqByCallID)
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
		prevCompletedUnits  int
		prevConfirmedClaims int
		priorFailureOpen    bool
		effectiveBatchTime  time.Time
		seenReadTargets     = make(map[string]bool)
		seenCallSigs        = make(map[string]bool)
		cumulativeCues      = make([]string, 0, 16)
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
		// Carry effectiveBatchTime monotonically forward across assistant-only turns so
		// previously established task_states never regress back to version 0.
		if !b.BatchTime.IsZero() && b.BatchTime.After(effectiveBatchTime) {
			effectiveBatchTime = b.BatchTime
		}
		// Select the latest causally committed TaskStateSnapshot strictly at or before this batch.
		// Never attach future task_states merely because this is the last retained batch.
		curTS, tsCausalKnown := selectCausalTaskState(taskStates, b.MaxCommittedSeq, effectiveBatchTime)
		tsVersion := int64(0)
		if tsCausalKnown && curTS != nil {
			tsVersion = curTS.Version
		}
		tsAdvanced := tsCausalKnown && curTS != nil && curTS.Version > prevTaskStateVer

		// 1-3. Request / ToolCall / EditAction deltas (directly observed from committed messages).
		modelReqDelta := 1
		toolCallDelta := len(b.AssistantMsg.ToolCalls)
		if len(b.Calls) > toolCallDelta {
			toolCallDelta = len(b.Calls)
		}
		editActionDelta := 0
		for _, c := range b.Calls {
			if c.Mutating {
				editActionDelta++
			}
		}

		// Collect target paths, read-only cues, recall reads, verification calls, and failures strictly within this batch.
		var (
			batchTargets              []string
			batchFailedCalls          []monitor.Call
			batchPolicyOrSkippedCalls int
			batchUnknownCalls         = b.UnmatchedCalls
			batchOKCalls              int
			batchVerifyCalls          []monitor.Call
			batchReadNewTarget        bool
			batchRepeatedAll          = len(b.Calls) > 0 && b.UnmatchedCalls == 0
			newlyReadIDs              []string
			newlyReadLocators         []string
			batchStrategyParts        []string
			hasObservedToolState      bool
		)

		for _, c := range b.Calls {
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
			}
			for _, loc := range rLocs {
				if !slices.Contains(newlyReadLocators, loc) {
					newlyReadLocators = append(newlyReadLocators, loc)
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
			} else if c.Outcome == monitor.Failed || (hasJournalOut && jOut.Known && !jOut.OK) {
				batchFailedCalls = append(batchFailedCalls, c)
			} else {
				batchOKCalls++
				// Read-only probe results yield public observed cues.
				if readProbeTools[c.Tool] {
					if target != "" && !seenReadTargets[target] {
						seenReadTargets[target] = true
						batchReadNewTarget = true
					}
					for _, cue := range extractPublicCuesFromProbeResult(c.Result) {
						addCue(cue)
					}
				}
			}

			if isPublicVerificationCall(c) {
				batchVerifyCalls = append(batchVerifyCalls, c)
			}

			// Update causal prefix digest strictly with committed batch call metadata + bounded result hash.
			rHash := sha256.Sum256([]byte(c.Result))
			fmt.Fprintf(prefixHasher, "seq=%d|tool=%s|sig=%s|out=%d|r=%x\n", b.MaxCommittedSeq, c.Tool, callSig, c.Outcome, rHash[:8])
		}

		// 5. Verification signals: authoritative task_states.VerificationRecord first, then public test runner calls.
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

		if verifyRanState == ObsUnknown && len(batchVerifyCalls) > 0 {
			// A recognized test-runner executable was invoked in session_messages, but without an
			// authoritative committed task_states.VerificationRecord we NEVER promote a bare shell
			// exit status to VerifyPassed=true or clear an unresolved failure streak.
			verifyRan = true
			verifyRanState = ObsTrue
			verifyPassed = false
			verifyPassedState = ObsUnknown
			verifyImproved = false
			verifyImprovedState = ObsUnknown
			verifySource = "session_messages(tool=bash/test) [no VerificationRecord]"
			verifyRule = "recognized test-runner invocation observed; VerifyPassed/Improved remain UNKNOWN without committed VerificationRecord"
			verifyStatusAudit = "UNKNOWN"
		}

		if verifyRanState == ObsUnknown && len(b.Calls) > 0 && hasObservedToolState {
			verifyRan = false
			verifyRanState = ObsFalse
			verifyPassed = false
			verifyPassedState = ObsUnknown
			verifyImproved = false
			verifyImprovedState = ObsFalse
			verifySource = "session_messages+task_states"
			verifyRule = "batch tool calls observed; no verification command or VerificationRecord committed in this batch"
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
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && batchOKCalls > 0 && (batchReadNewTarget || (editActionDelta > 0 && !batchRepeatedAll)):
			progressObserved = true
			progressState = ObsTrue
			progSource = "session_messages+journal(tool.end)"
			progRule = "new public file/probe target read or non-repeating mutating edit succeeded"
			progStatusAudit = "OBSERVED"
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && batchRepeatedAll:
			progressObserved = false
			progressState = ObsFalse
			progSource = "session_messages+journal(tool.end)"
			progRule = "repeated identical tool calls without new read target or verification improvement"
			progStatusAudit = "OBSERVED"
		case len(b.Calls) > 0 && batchUnknownCalls == 0 && batchOKCalls > 0:
			// Non-repeating read-only exploration without failure (e.g. searching new patterns).
			progressObserved = true
			progressState = ObsTrue
			progSource = "session_messages+journal(tool.end)"
			progRule = "non-repeating public tool exploration succeeded without failure"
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

		// 7. ProblemKey: deterministic structural key from public failure class + targets.
		problemKey := ""
		probStatusAudit := "UNKNOWN"
		if failureObserved && failureKind == ACIFailureDomain {
			problemKey = computePublicProblemKey(errClass, batchTargets)
			if problemKey != "" {
				probStatusAudit = "OBSERVED"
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

		// 9. EvidenceRevision & EvidenceDigest strictly from committed causal prefix.
		fmt.Fprintf(prefixHasher, "ts_ver=%d|cues=%s\n", tsVersion, strings.Join(cumulativeCues, ","))
		curDigest := hex.EncodeToString(prefixHasher.Sum(nil))[:24]
		if curDigest != prevDigest || evRevision == 0 {
			evRevision++
			prevDigest = curDigest
		}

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
					AuthoritativeSource: "monitor.Calls(Mutating)",
					ExtractionRule:      "count of mutating tool calls in batch",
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
			},
		}

		steps = append(steps, ACIStepInput{
			StepIndex:             stepNum,
			TimestampUTC:          tsUTC,
			ModelRequestDelta:     modelReqDelta,
			ToolCallDelta:         toolCallDelta,
			EditActionDelta:       editActionDelta,
			ProgressObserved:      progressObserved,
			VerifyRan:             verifyRan,
			VerifyPassed:          verifyPassed,
			VerifyImproved:        verifyImproved,
			ProgressState:         progressState,
			FailureState:          failureState,
			VerifyRanState:        verifyRanState,
			VerifyPassedState:     verifyPassedState,
			VerifyImprovedState:   verifyImprovedState,
			EvidenceAudit:         audit,
			FailureObserved:       failureObserved,
			FailureKind:           failureKind,
			ProblemKey:            problemKey,
			ErrorClass:            errClass,
			ErrorDetail:           errDetail,
			StrategyFingerprint:   strategyFP,
			BudgetKnown:           false,
			EvidenceRevision:      evRevision,
			EvidenceDigest:        curDigest,
			ObservedPublicCues:    slices.Clone(cumulativeCues),
			NewlyReadPrecedentIDs: newlyReadIDs,
			NewlyReadLocators:     newlyReadLocators,
		})
	}

	// Represent post-turn terminal task_states (e.g. Core completion-gate VerificationRecord
	// committed strictly after the final assistant batch) as a dedicated terminal observation step
	// ONLY on untruncated replays (opts.MaxSeq == 0 && !wasTruncated), never retroactively attaching
	// future task_states to an earlier retained assistant batch.
	if !wasTruncated && opts.MaxSeq == 0 && len(taskStates) > 0 {
		lastTS := &taskStates[len(taskStates)-1]
		if lastTS.Version > prevTaskStateVer && lastTS.CommittedAtSeq == 0 {
			hasNewVerify := false
			if vr := lastTS.State.Verification; vr != nil && vr.Status != "" {
				hasNewVerify = !vr.UpdatedAt.Equal(prevVerifyUpdatedAt) ||
					vr.Status != prevVerifyStatus ||
					len(vr.Attempts) != prevVerifyAttempts ||
					prevVerifyStatus == ""
			}
			completedUnits := countCompletedWorkUnits(lastTS.State.WorkUnits)
			confirmedClaims := countConfirmedClaims(lastTS.State)
			hasNewProg := completedUnits > prevCompletedUnits || confirmedClaims > prevConfirmedClaims
			if hasNewVerify || hasNewProg {
				stepNum := len(steps) + 1
				lastSeq := batches[len(batches)-1].MaxCommittedSeq
				var (
					vRan, vPassed, vImproved                bool
					vRanSt, vPassedSt, vImprovedSt          = ObsUnknown, ObsUnknown, ObsUnknown
					vSrc, vRule, vAudit, vFailDetail        = "none", "no terminal VerificationRecord", "MISSING_RECORD", ""
					fObs                                    bool
					fSt                                     = ObsUnknown
					fKind                                   = ACIFailureNone
					eClass, eDetail                         string
					fSrc, fRule, fAudit                     = "none", "no terminal failure observed", "UNKNOWN"
					pObs                                    bool
					pSt                                     = ObsUnknown
					pSrc, pRule, pAudit                     = "none", "no terminal progress delta", "UNKNOWN"
				)
				if hasNewVerify && lastTS.State.Verification != nil {
					vr := lastTS.State.Verification
					vRan = true
					vRanSt = ObsTrue
					vSrc = fmt.Sprintf("task_states[v%d].verification", lastTS.Version)
					vRule = "terminal committed Core VerificationRecord after final assistant batch"
					vAudit = "OBSERVED"
					switch strings.ToLower(strings.TrimSpace(vr.Status)) {
					case "passed":
						vPassed = true
						vPassedSt = ObsTrue
						if priorFailureOpen || strings.ToLower(prevVerifyStatus) == "failed" {
							vImproved = true
							vImprovedSt = ObsTrue
						} else {
							vImproved = false
							vImprovedSt = ObsFalse
						}
						fObs = false
						fSt = ObsFalse
						fSrc = vSrc
						fRule = "terminal VerificationRecord passed"
						fAudit = "OBSERVED"
					case "failed", "incomplete", "blocked":
						vPassed = false
						vPassedSt = ObsFalse
						vImproved = false
						vImprovedSt = ObsFalse
						vFailDetail = strings.TrimSpace(vr.Feedback)
						eClass, eDetail = extractPublicErrorSignature(vFailDetail)
						if eClass == "" {
							eClass = "VerificationFailed"
						}
						fKind = ClassifyACIFailure(ACIFailureNone, eClass, eDetail)
						if fKind == ACIFailureNone {
							fKind = ACIFailureDomain
						}
						fObs = true
						fSt = ObsTrue
						fSrc = vSrc
						fRule = "terminal VerificationRecord failed"
						fAudit = "OBSERVED"
					}
				}
				if (vRan && vPassed) || (vRan && vImproved) || hasNewProg {
					pObs = true
					pSt = ObsTrue
					pSrc = fmt.Sprintf("task_states[v%d]", lastTS.Version)
					pRule = "terminal committed VerificationRecord pass or task_state progress delta"
					pAudit = "OBSERVED"
				} else if fObs && fKind == ACIFailureDomain {
					pObs = false
					pSt = ObsFalse
					pSrc = fSrc
					pRule = "terminal VerificationRecord failed without improvement"
					pAudit = "OBSERVED"
				}
				fmt.Fprintf(prefixHasher, "terminal_ts_ver=%d|cues=%s\n", lastTS.Version, strings.Join(cumulativeCues, ","))
				curDigest := hex.EncodeToString(prefixHasher.Sum(nil))[:24]
				if curDigest != prevDigest || evRevision == 0 {
					evRevision++
					prevDigest = curDigest
				}
				tsUTC := ""
				if !lastTS.CreatedAt.IsZero() {
					tsUTC = lastTS.CreatedAt.UTC().Format(time.RFC3339Nano)
				}
				committedBoundary := fmt.Sprintf("terminal_task_states.version=%d,session_messages.seq<=%d", lastTS.Version, lastSeq)
				termAudit := &ACIStepEvidenceAudit{
					SessionID:        sess.ID,
					BatchIndex:       stepNum,
					MaxCommittedSeq:  lastSeq,
					TaskStateVersion: lastTS.Version,
					CommittedAtUTC:   tsUTC,
					Fields: []ACIFieldAudit{
						{Field: "ModelRequestDelta", AuthoritativeSource: "terminal_task_states", ExtractionRule: "0 for post-turn terminal task_state observation", Observable: true, Status: "OBSERVED", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "ToolCallDelta", AuthoritativeSource: "terminal_task_states", ExtractionRule: "0 for post-turn terminal task_state observation", Observable: true, Status: "OBSERVED", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "EditActionDelta", AuthoritativeSource: "terminal_task_states", ExtractionRule: "0 for post-turn terminal task_state observation", Observable: true, Status: "OBSERVED", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "ProgressObserved", AuthoritativeSource: pSrc, ExtractionRule: pRule, Observable: pSt != ObsUnknown, Status: pAudit, CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "VerifyRan/VerifyPassed/VerifyImproved", AuthoritativeSource: vSrc, ExtractionRule: vRule, Observable: vRanSt != ObsUnknown, Status: vAudit, CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "FailureObserved/FailureKind", AuthoritativeSource: fSrc, ExtractionRule: fRule, Observable: fSt != ObsUnknown, Status: fAudit, CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "ProblemKey", AuthoritativeSource: "terminal_task_states", ExtractionRule: "terminal verification failure class when domain failure observed", Observable: false, Status: "UNKNOWN", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "StrategyFingerprint", AuthoritativeSource: "terminal_task_states", ExtractionRule: "no tool calls in post-turn terminal observation", Observable: false, Status: "UNKNOWN", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "EvidenceRevision/EvidenceDigest", AuthoritativeSource: "causal_prefix_hasher", ExtractionRule: "monotone revision over committed causal prefix + terminal task_state", Observable: true, Status: "OBSERVED", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "ObservedPublicCues", AuthoritativeSource: "causal_prefix", ExtractionRule: "cumulative cues carried from committed prefix", Observable: true, Status: "OBSERVED", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "NewlyReadPrecedentIDs/Locators", AuthoritativeSource: "terminal_task_states", ExtractionRule: "none in post-turn terminal observation", Observable: true, Status: "OBSERVED", CommittedBoundary: committedBoundary, PrivacyScope: "public_non_fenced_session"},
						{Field: "BudgetKnown/BudgetRemainingRatio", AuthoritativeSource: "none", ExtractionRule: "explicitly marked BudgetKnown=false when unpersisted in Core SQLite", Observable: false, Status: "MISSING_RECORD", CommittedBoundary: committedBoundary, UncertaintyNote: "remaining step/token budget ratio is not persisted in Core SQLite tables", PrivacyScope: "public_non_fenced_session"},
					},
				}
				steps = append(steps, ACIStepInput{
					StepIndex:           stepNum,
					TimestampUTC:        tsUTC,
					ModelRequestDelta:   0,
					ToolCallDelta:       0,
					EditActionDelta:     0,
					ProgressObserved:    pObs,
					VerifyRan:           vRan,
					VerifyPassed:        vPassed,
					VerifyImproved:      vImproved,
					ProgressState:       pSt,
					FailureState:        fSt,
					VerifyRanState:      vRanSt,
					VerifyPassedState:   vPassedSt,
					VerifyImprovedState: vImprovedSt,
					EvidenceAudit:       termAudit,
					FailureObserved:     fObs,
					FailureKind:         fKind,
					ErrorClass:          eClass,
					ErrorDetail:         eDetail,
					BudgetKnown:         false,
					EvidenceRevision:    evRevision,
					EvidenceDigest:      curDigest,
					ObservedPublicCues:  slices.Clone(cumulativeCues),
				})
			}
		}
	}

	return steps, nil
}

func buildCausalBatches(sess *corpus.Session, msgs []protocol.Message, seqs []int64, toolResultSeqByCallID map[string]int64) []causalBatch {
	var batches []causalBatch
	for i := 0; i < len(msgs); {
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
				matched[msgs[j].ToolCallID] = true
			}
			j++
		}

		// Filter journal outcomes strictly to this batch's causal cutoff: if a tool call's
		// tool-result message committed strictly AFTER maxSeq (out-of-order / delayed result
		// or excluded by MaxSeq truncation), exclude its future journal outcome so this batch
		// keeps the observation UNKNOWN rather than importing future outcomes.
		batchJournal := make(map[string]corpus.CallOutcome, len(aMsg.ToolCalls))
		for _, tc := range aMsg.ToolCalls {
			if rSeq, hasRes := toolResultSeqByCallID[tc.ID]; hasRes && rSeq > maxSeq {
				continue
			}
			if out, ok := sess.Calls[tc.ID]; ok {
				batchJournal[tc.ID] = out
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
			BatchIndex:      len(batches) + 1,
			AssistantSeq:    aSeq,
			MaxCommittedSeq: maxSeq,
			AssistantMsg:    aMsg,
			Calls:           bCalls,
			JournalOutcomes: batchJournal,
			MatchedResults:  matched,
			UnmatchedCalls:  unmatched,
			BatchTime:       latestAt,
		})
		i = j
	}
	return batches
}

// selectCausalTaskState picks the latest TaskStateSnapshot causally proven to be committed
// at or before (maxCommittedSeq, effectiveBatchTime). It NEVER imports future snapshots or
// assumes the final retained batch owns later task_states.
func selectCausalTaskState(snaps []PublicTaskStateSnapshot, maxCommittedSeq int64, effectiveBatchTime time.Time) (*PublicTaskStateSnapshot, bool) {
	if len(snaps) == 0 {
		return nil, false
	}
	var chosen *PublicTaskStateSnapshot
	for i := range snaps {
		s := &snaps[i]
		if s.CommittedAtSeq > 0 {
			if s.CommittedAtSeq <= maxCommittedSeq {
				chosen = s
			}
			continue
		}
		if !effectiveBatchTime.IsZero() && !s.CreatedAt.IsZero() {
			if !s.CreatedAt.After(effectiveBatchTime) {
				chosen = s
			}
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

func isPublicVerificationCall(c monitor.Call) bool {
	if c.Tool != "bash" && c.Tool != "run_command" && c.Tool != "shell" {
		return false
	}
	if len(c.RawArgs) > 0 {
		var m map[string]any
		if json.Unmarshal(c.RawArgs, &m) == nil {
			for _, k := range []string{"command", "cmd"} {
				if v, ok := m[k].(string); ok {
					return commandContainsVerificationInvocation(v)
				}
			}
		}
	}
	return commandContainsVerificationInvocation(c.Args)
}

// commandContainsVerificationInvocation parses top-level shell segments (respecting single and
// double quotes) and checks ONLY actual executable command heads so commands like "echo pytest"
// or "rg 'go test'" are NEVER misclassified as test invocations.
func commandContainsVerificationInvocation(cmd string) bool {
	for _, seg := range splitShellCommandSegments(cmd) {
		toks := splitShellWords(seg)
		if isVerificationCommandTokens(toks) {
			return true
		}
	}
	return false
}

func splitShellCommandSegments(cmd string) []string {
	var segs []string
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if !inSingle && !inDouble {
			if ch == ';' || ch == '\n' {
				segs = append(segs, cur.String())
				cur.Reset()
				continue
			}
			if (ch == '&' || ch == '|') && i+1 < len(cmd) && cmd[i+1] == ch {
				segs = append(segs, cur.String())
				cur.Reset()
				i++
				continue
			}
			if ch == '|' {
				segs = append(segs, cur.String())
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		segs = append(segs, cur.String())
	}
	return segs
}

func splitShellWords(seg string) []string {
	var words []string
	var cur strings.Builder
	inSingle, inDouble, escaped, hasWord := false, false, false, false
	for i := 0; i < len(seg); i++ {
		ch := seg[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			hasWord = true
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			hasWord = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			hasWord = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			hasWord = true
			continue
		}
		if !inSingle && !inDouble && (ch == ' ' || ch == '\t' || ch == '\r') {
			if hasWord {
				words = append(words, cur.String())
				cur.Reset()
				hasWord = false
			}
			continue
		}
		cur.WriteByte(ch)
		hasWord = true
	}
	if hasWord {
		words = append(words, cur.String())
	}
	return words
}

func isVerificationCommandTokens(toks []string) bool {
	// Skip leading environment variable assignments (FOO=bar) and env/time wrappers.
	idx := 0
	for idx < len(toks) {
		t := toks[idx]
		if t == "env" || t == "time" || t == "command" {
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				if (toks[idx] == "-u" || toks[idx] == "-C") && idx+1 < len(toks) {
					idx += 2
					continue
				}
				idx++
			}
			continue
		}
		if eq := strings.IndexByte(t, '='); eq > 0 && !strings.HasPrefix(t, "-") && !strings.ContainsAny(t[:eq], "/.") {
			idx++
			continue
		}
		break
	}
	if idx >= len(toks) {
		return false
	}
	head := strings.ToLower(filepath.Base(toks[idx]))
	rest := toks[idx+1:]
	switch head {
	case "pytest", "vitest", "jest", "ctest":
		return true
	case "go", "cargo", "npm", "pnpm", "yarn", "make":
		return len(rest) > 0 && strings.ToLower(rest[0]) == "test"
	case "python", "python3":
		return len(rest) >= 2 && rest[0] == "-m" && (strings.ToLower(rest[1]) == "pytest" || strings.ToLower(rest[1]) == "unittest")
	default:
		return false
	}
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
