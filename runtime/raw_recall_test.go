package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/rawrecall"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/protocol"
)

// appendPairedBashResult appends a realistic paired assistant bash tool call and matching tool
// result so synthetic tests satisfy strict positive identification (WP2-R2-SOL-02).
func appendPairedBashResult(t *testing.T, engine *Engine, sessionID, callID, content string) int64 {
	t.Helper()
	ctx := context.Background()
	if _, err := engine.store.AppendMessage(ctx, sessionID, "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{
			{ID: callID, Name: "bash", Arguments: json.RawMessage(`{"cmd":"run"}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	seq, err := engine.store.AppendMessage(ctx, sessionID, "tool", protocol.Message{
		Role:       "tool",
		Name:       "bash",
		ToolCallID: callID,
		Content:    content,
	})
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// TestWP2RawRecallFindsRawOnlyErrorAndDeliversEndToEnd proves the full 4-stage delivery chain
// (Available -> Retrieved -> Returned -> IncludedInProviderRequest) with a Fake Provider when the
// historical fact exists ONLY in raw tool output and is absent from all structured summary fields.
func TestWP2RawRecallFindsRawOnlyErrorAndDeliversEndToEnd(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	// Historical thread with generic goal and empty brief/final/notes (hollow overview -> CR-1B "unknown").
	src := newTestSession(t, engine, "investigate cache warmup job")
	const errFact = "ECONNREFUSED 10.42.0.19:6379 in redis_pool.go:88"
	if _, err := engine.store.AppendMessage(ctx, src.ID, "user", protocol.Message{
		Role:    "user",
		Content: "run the warmup check",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.store.AppendMessage(ctx, src.ID, "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{
			{ID: "call_bash_1", Name: "bash", Arguments: json.RawMessage(`{"command":"go test ./internal/cache/..."}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	errSeq, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role:       "tool",
		ToolCallID: "call_bash_1",
		Content:    `{"exitCode":1,"stderr":"` + errFact + `"}`,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Confirm summary-only recall misses the raw error completely.
	threads, _, err := engine.authorizedRecallThreads(ctx, "ECONNREFUSED redis_pool.go:88", "")
	if err != nil {
		t.Fatal(err)
	}
	if summaryOnly := threadctx.Recall("ECONNREFUSED redis_pool.go:88", threads, time.Now().UTC(), 8); len(summaryOnly) != 0 {
		t.Fatalf("expected summary-only recall to miss raw error, got %+v", summaryOnly)
	}

	// Confirm WP-2 Recall retrieves the raw-only hit with exact source locator + ReadBefore cursor.
	hits, err := engine.Recall(ctx, "ECONNREFUSED redis_pool.go:88", 5, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != src.ID || hits[0].MatchSource != RecallMatchRaw {
		t.Fatalf("WP-2 Recall = %+v, want 1 raw hit for %s", hits, src.ID)
	}
	if len(hits[0].Evidence) < 1 {
		t.Fatalf("expected at least 1 evidence item, got %+v", hits[0].Evidence)
	}
	ev := hits[0].Evidence[0]
	if ev.SessionID != src.ID || ev.FirstSeq != errSeq || ev.LastSeq != errSeq || ev.ReadBefore != errSeq+1 {
		t.Fatalf("unexpected evidence locator: %+v (want seq=%d readBefore=%d)", ev, errSeq, errSeq+1)
	}
	if ev.Kind != "result" || ev.Tool != "bash" || !strings.Contains(ev.Snippet, "redis_pool.go:88") || ev.Coverage <= 0 {
		t.Fatalf("unexpected evidence content: %+v", ev)
	}

	// Fake Provider E2E proof:
	// Turn 1: calls recall -> Turn 2: reads returned ReadBefore cursor and calls read_thread(transcript=true, before=...)
	// Turn 3: inspects outbound ProviderRequest.Messages to verify raw fact reached the model.
	var capturedRecallJSON, capturedReadThreadJSON string
	var readThreadBefore int64
	provider := &dynamicWP2Provider{
		step: func(turn int, req protocol.ProviderRequest) protocol.ProviderResponse {
			switch turn {
			case 0:
				return toolCalls(tc("rc1", "recall", `{"query":"ECONNREFUSED redis_pool.go:88","limit":5}`))
			case 1:
				capturedRecallJSON = lastToolResult(req, "rc1")
				var parsed struct {
					Hits []RecallHit `json:"hits"`
				}
				if err := json.Unmarshal([]byte(capturedRecallJSON), &parsed); err != nil || len(parsed.Hits) == 0 || len(parsed.Hits[0].Evidence) == 0 {
					t.Fatalf("turn 1 recall payload missing raw evidence: %s (%v)", capturedRecallJSON, err)
				}
				h := parsed.Hits[0]
				readThreadBefore = h.Evidence[0].ReadBefore
				args := fmt.Sprintf(`{"id":%q,"transcript":true,"before":%d}`, h.ID, readThreadBefore)
				return toolCalls(tc("rt1", "read_thread", args))
			case 2:
				capturedReadThreadJSON = lastToolResult(req, "rt1")
				return protocol.ProviderResponse{
					Message:      protocol.Message{Role: "assistant", Content: "Confirmed error from " + src.ID},
					FinishReason: "stop",
				}
			default:
				t.Fatalf("unexpected turn %d", turn)
				return protocol.ProviderResponse{}
			}
		},
	}
	bindRef(engine, "a", provider)
	consumer := newTestSession(t, engine, "diagnose cache failure")
	if res := run(t, engine, consumer.ID, AgentOptions{MaxSteps: 5}); res.Status != "completed" {
		t.Fatalf("consumer run failed: %+v", res)
	}

	// Verify Returned stage: read_thread returned substantive transcript page containing exact seq.
	var view ThreadView
	if err := json.Unmarshal([]byte(capturedReadThreadJSON), &view); err != nil {
		t.Fatalf("decode read_thread payload: %v", err)
	}
	if view.ID != src.ID || view.OverviewStatus != OverviewUnknown || view.NextHint != "" {
		t.Fatalf("unexpected read_thread overview fields with transcript=true: id=%q status=%q hint=%q", view.ID, view.OverviewStatus, view.NextHint)
	}
	if view.Transcript == nil || len(view.Transcript.Messages) == 0 {
		t.Fatalf("expected non-empty transcript page, got %+v", view.Transcript)
	}
	foundSeq := false
	for _, m := range view.Transcript.Messages {
		if m.Seq == errSeq && strings.Contains(m.Content, errFact) {
			foundSeq = true
		}
	}
	if !foundSeq {
		t.Fatalf("transcript page for before=%d did not include seq=%d with %q: %+v", readThreadBefore, errSeq, errFact, view.Transcript.Messages)
	}

	// Verify IncludedInProviderRequest stage: target fact is in turn-2 outbound tool message and NEVER in system prompt.
	if len(provider.requests) != 3 {
		t.Fatalf("expected 3 provider requests, got %d", len(provider.requests))
	}
	includedInToolMsg := false
	for _, m := range provider.requests[2].Messages {
		if m.Role == "system" && strings.Contains(m.Content, errFact) {
			t.Fatal("raw historical fact leaked into system prompt")
		}
		if m.Role == "tool" && m.ToolCallID == "rt1" && strings.Contains(m.Content, errFact) {
			includedInToolMsg = true
		}
	}
	if !includedInToolMsg {
		t.Fatal("expected read_thread tool payload carrying raw fact inside ProviderRequest.Messages[turn 2]")
	}
}

// TestWP2TwoLanePreservesSummaryRankOneAndDeduplicatesOverlap verifies that natural-language topic
// queries preserve summary rank-1 while enriching overlaps and surfacing raw-only hits, and
// technical queries surface raw matches at rank-1 without losing summary Notes on overlapping sessions.
func TestWP2TwoLanePreservesSummaryRankOneAndDeduplicatesOverlap(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	// Session 1: strong summary match for topic "billing invoice architecture" + persisted Note + raw overlap.
	sTopic := newTestSession(t, engine, "billing invoice architecture design")
	if _, err := engine.EditTaskState(ctx, sTopic.ID, TaskStateEdit{
		Note: &ThreadNoteEdit{Text: "Billing invoice architecture uses append-only ledger rows."},
	}); err != nil {
		t.Fatal(err)
	}
	bindRef(engine, "a", &threadProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{Role: "assistant", Content: "review billing invoice architecture constraints"}, FinishReason: "stop"},
	}})
	if r := run(t, engine, sTopic.ID, AgentOptions{MaxSteps: 2}); r.Status != "completed" {
		t.Fatalf("sTopic run failed: %+v", r)
	}

	// Session 2: raw-only match for topic words inside a tool log (generic goal).
	sRawTopic := newTestSession(t, engine, "misc cleanup")
	appendPairedBashResult(t, engine, sRawTopic.ID, "t1", "stdout: billing invoice architecture diagram exported to /tmp/inv.svg")

	// Topic query: sTopic stays rank-1 with summary+raw deduplicated (Notes + Evidence both present),
	// and sRawTopic surfaces cleanly in secondary budget without duplicates.
	topicHits, err := engine.Recall(ctx, "billing invoice architecture", 5, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(topicHits) != 2 || topicHits[0].ID != sTopic.ID || topicHits[0].MatchSource != RecallMatchSummaryRaw {
		t.Fatalf("topic recall = %+v, want sTopic rank-1 summary+raw + sRawTopic raw", topicHits)
	}
	if len(topicHits[0].Notes) == 0 || len(topicHits[0].Evidence) == 0 {
		t.Fatalf("expected overlapping hit to retain BOTH Notes and Evidence: %+v", topicHits[0])
	}
	if topicHits[1].ID != sRawTopic.ID || topicHits[1].MatchSource != RecallMatchRaw || len(topicHits[1].Evidence) == 0 {
		t.Fatalf("expected raw-only hit in secondary slot: %+v", topicHits[1])
	}

	// Technical query: raw-only stack trace beats summary-only generic match at rank-1.
	sTechRaw := newTestSession(t, engine, "worker run")
	appendPairedBashResult(t, engine, sTechRaw.ID, "t2", "panic: nil pointer dereference at pkg/ledger/reconciler.go:219")
	techHits, err := engine.Recall(ctx, "pkg/ledger/reconciler.go:219 nil pointer", 5, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(techHits) == 0 || techHits[0].ID != sTechRaw.ID || techHits[0].MatchSource != RecallMatchRaw {
		t.Fatalf("technical recall = %+v, want sTechRaw at rank-1", techHits)
	}
}

// TestWP2PrivacyNonInterferenceAndConcurrentRevocation verifies:
//  1. A fenced session causes ZERO observable difference in Recall output (hits, ranks, snippets,
//     counts, and BM25 Coverage values are byte-identical with or without the fenced session).
//  2. Concurrent revocation during Recall (via deterministic hook before exit fence check) drops
//     the withdrawn hit cleanly before returning (fail-closed, zero leakage).
//  3. Maintenance sessions and hidden reasoning/echo fields never leak into raw recall.
func TestWP2PrivacyNonInterferenceAndConcurrentRevocation(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))

	runWorld := func(includeFenced bool) []byte {
		engine, _ := gitEngine(t)
		ctx := context.Background()
		base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

		if err := engine.store.Create(ctx, session.Session{
			ID: "s_pub", Goal: "public task", Status: "completed", CreatedAt: base, UpdatedAt: base,
		}); err != nil {
			t.Fatal(err)
		}
		appendPairedBashResult(t, engine, "s_pub", "c1", "stderr: ETIMEDOUT upstream_gateway.go:51 retry")
		// Add a raw JSON row with hidden reasoning/echo fields directly via SQL to verify non-exposure.
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 9, 'assistant', ?)`,
			"s_pub",
			`{"role":"assistant","content":"done checking","reasoning":"SECRET_REASONING_TOKEN_777","echo":"SECRET_ECHO_TOKEN_888"}`,
		)

		// Maintenance session with matching raw text must never be indexed.
		if err := engine.store.Create(ctx, session.Session{
			ID: "s_maint", Goal: "maintenance", Status: "completed", CreatedAt: base, UpdatedAt: base,
			Metadata: json.RawMessage(`{"purpose":"maintenance"}`),
		}); err != nil {
			t.Fatal(err)
		}
		appendPairedBashResult(t, engine, "s_maint", "cm1", "ETIMEDOUT upstream_gateway.go:51 MAINTENANCE_RAW_SECRET")

		if includeFenced {
			if err := engine.store.Create(ctx, session.Session{
				ID: "s_fenced", Goal: "fenced secret", Status: "completed", CreatedAt: base.Add(time.Minute), UpdatedAt: base.Add(time.Minute),
			}); err != nil {
				t.Fatal(err)
			}
			appendPairedBashResult(t, engine, "s_fenced", "cf1", "ETIMEDOUT upstream_gateway.go:51 FENCED_ONLY_SECRET_999")
			fenceSession(t, engine, "s_fenced")
		}

		// Verify hidden reasoning/echo and maintenance secrets return 0 hits.
		for _, secretQuery := range []string{"SECRET_REASONING_TOKEN_777", "SECRET_ECHO_TOKEN_888", "MAINTENANCE_RAW_SECRET", "FENCED_ONLY_SECRET_999"} {
			shits, err := engine.Recall(ctx, secretQuery, 8, "")
			if err != nil || len(shits) != 0 {
				t.Fatalf("secret query %q leaked hits=%+v err=%v", secretQuery, shits, err)
			}
		}

		// Query with one matched term + one unseen term so BM25 Coverage strictly depends on
		// corpus size N and document frequency df — any unit leaking from a fenced session would
		// change Coverage mathematically!
		hits, err := engine.Recall(ctx, "ETIMEDOUT unseen_probe_token_xyz", 8, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != 1 || len(hits[0].Evidence) != 1 || hits[0].Evidence[0].Coverage <= 0 || hits[0].Evidence[0].Coverage >= 1 {
			t.Fatalf("expected 1 partial-coverage hit (0 < cov < 1), got %+v", hits)
		}
		for i := range hits {
			hits[i].UpdatedAt = time.Time{} // normalize wall-clock AppendMessage timestamp across separate DBs
		}
		b, err := json.Marshal(hits)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	withoutFenced := runWorld(false)
	withFenced := runWorld(true)
	if string(withoutFenced) != string(withFenced) {
		t.Fatalf("fenced session perturbed Recall output (IDF/rank/snippet leak):\nwithout=%s\nwith   =%s", withoutFenced, withFenced)
	}

	// Deterministic concurrent mid-recall revocation test under -race.
	engine, _ := gitEngine(t)
	ctx := context.Background()
	src := newTestSession(t, engine, "transient secret thread")
	appendPairedBashResult(t, engine, src.ID, "c1", "ERR_CONCURRENT_REVOKE_42 in auth_token.go:17")

	hook := func() {
		if _, err := engine.store.RevokeSession(ctx, src.ID, "mid_recall_revoked"); err != nil {
			t.Errorf("mid-recall RevokeSession failed: %v", err)
		}
	}
	wp2BeforeRecallExitFenceCheck.Store(&hook)
	t.Cleanup(func() { wp2BeforeRecallExitFenceCheck.Store(nil) })

	hits, err := engine.Recall(ctx, "ERR_CONCURRENT_REVOKE_42 auth_token.go:17", 5, "")
	if err != nil {
		t.Fatalf("Recall returned unexpected error on mid-recall revocation: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("mid-recall revoked session leaked through exit fence: %+v", hits)
	}
}

// TestWP2RawRecallProvenanceAutomaticDownstreamFence verifies that untouched
// internal/agent/provenance.go automatically records derived_origins edges for raw-only recall
// hits, so RevokeSession/DeleteSession on the raw source fences the consumer with zero provenance
// code changes.
func TestWP2RawRecallProvenanceAutomaticDownstreamFence(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	const rawSecret = "PRIVACY_RAW_ONLY_TOKEN_98765 in vault_client.go:33"
	src := newTestSession(t, engine, "generic ops task")
	appendPairedBashResult(t, engine, src.ID, "v1", "stderr: "+rawSecret)

	// Consumer calls ONLY recall (not read_thread!) and gets raw-only hit for src.
	p := &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("rc1", "recall", `{"query":"PRIVACY_RAW_ONLY_TOKEN_98765 vault_client.go:33","limit":5}`)),
		{Message: protocol.Message{Role: "assistant", Content: "saw raw recall hit"}, FinishReason: "stop"},
	}}
	bindRef(engine, "a", p)
	consumer := newTestSession(t, engine, "check vault logs")
	if res := run(t, engine, consumer.ID, AgentOptions{MaxSteps: 3}); res.Status != "completed" {
		t.Fatalf("consumer run failed: %+v", res)
	}
	if !strings.Contains(lastToolResult(p.requests[1], "rc1"), rawSecret) {
		t.Fatalf("expected raw recall hit in consumer tool result: %s", lastToolResult(p.requests[1], "rc1"))
	}

	// Revoking src must automatically fence consumer via untouched provenance.go derived_origins!
	rev, err := engine.store.RevokeSession(ctx, src.ID, "privacy_test")
	if err != nil {
		t.Fatal(err)
	}
	fencedConsumer := false
	for _, sid := range rev.Sessions {
		if sid == consumer.ID {
			fencedConsumer = true
		}
	}
	if !fencedConsumer {
		t.Fatalf("RevokeSession(%s) did not fence raw-recall consumer %s: reached=%v", src.ID, consumer.ID, rev.Sessions)
	}
	cont := &countingProvider{}
	bindRef(engine, "a", cont)
	if _, err := engine.RunAgent(ctx, consumer.ID, AgentOptions{Input: "continue", Policy: "workspace", MaxSteps: 2}); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("expected ErrFenced continuing raw-recall consumer, got %v", err)
	}
	if cont.calls.Load() != 0 {
		t.Fatalf("fenced consumer reached provider %d times", cont.calls.Load())
	}
}

// TestWP2WithdrawnAndMissingNoteCannotBypassViaRawRecall verifies that skipping note_write in
// rawrecall prevents a withdrawn (request-fenced) or source_missing note from leaking through raw
// Evidence snippets when threadctx.Apply withholds the note text.
func TestWP2WithdrawnAndMissingNoteCannotBypassViaRawRecall(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(root, "gone.go"), []byte("package gone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const missingNoteSentinel = "MISSING_CITE_NOTE_SENTINEL_441"
	const fencedNoteSentinel = "REQUEST_FENCED_NOTE_SENTINEL_552"

	a := &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(
			tc("n1", "note_write", `{"text":"`+missingNoteSentinel+`","cites":["gone.go"]}`),
			tc("n2", "note_write", `{"text":"`+fencedNoteSentinel+`"}`),
		),
		{Message: protocol.Message{Role: "assistant", Content: "saved notes"}, FinishReason: "stop"},
	}}
	bindRef(engine, "a", a)
	src := newTestSession(t, engine, "note governance check")
	if res := run(t, engine, src.ID, AgentOptions{MaxSteps: 3}); res.Status != "completed" {
		t.Fatalf("src run failed: %+v", res)
	}

	// Remove cited file (making n1 source_missing -> withheld for agent) and fence n2's request.
	if err := os.Remove(filepath.Join(root, "gone.go")); err != nil {
		t.Fatal(err)
	}
	info, err := engine.TaskState(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range info.State.Notes {
		if strings.Contains(n.Text, fencedNoteSentinel) {
			st, err := engine.SourceStatus(ctx, src.ID, taskstate.EntryRef(taskstate.EntryNote, n.ID, n))
			if err != nil || st.RootRef == "" {
				t.Fatalf("SourceStatus for n2 failed: %+v %v", st, err)
			}
			engineSQL(t, engine, `INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, created_at, updated_at)
				VALUES('source', ?, 1, 'revoked', 'active', 't', 't')`, session.SourceScopeRef(st.RootKind, st.RootRef))
		}
	}

	// Agent recall must NOT leak either withheld note via Notes OR via raw Evidence!
	reader := threadReader{engine: engine, sessionID: "other_agent", workspace: root}
	for _, q := range []string{missingNoteSentinel, fencedNoteSentinel} {
		res, err := reader.Recall(ctx, q, 5)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), q) {
			t.Fatalf("withheld note sentinel %q leaked via agent recall: %s", q, raw)
		}
	}
}

// TestWP2RecallRespectsCancellationAndBounds verifies cancelled context fails closed immediately
// and loadSessionRawRows stays within per-session message and byte scan budgets.
func TestWP2RecallRespectsCancellationAndBounds(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	src := newTestSession(t, engine, "bounds check")
	if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role: "tool", Name: "bash", ToolCallID: "old0", Content: "XYZZY_ANCIENT_UNSCANNED_9999",
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxRawRecallMessagesPerSession; i++ {
		if _, err := engine.store.AppendMessage(ctx, src.ID, "user", protocol.Message{
			Role: "user", Content: fmt.Sprintf("filler line %d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := engine.store.AppendMessage(ctx, src.ID, "assistant", protocol.Message{
		Role:      "assistant",
		ToolCalls: []protocol.ToolCall{{ID: "new1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"check"}`)}},
	}); err != nil {
		t.Fatal(err)
	}
	newestSeq, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role: "tool", Name: "bash", ToolCallID: "new1", Content: "ERR_NEWEST_WITHIN_WINDOW_222 in worker.go:77",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Old row beyond the 200-message per-session cap must not be scanned; newest row must match.
	oldHits, err := engine.Recall(ctx, "XYZZY_ANCIENT_UNSCANNED_9999", 5, "")
	if err != nil || len(oldHits) != 0 {
		t.Fatalf("expected 0 hits beyond per-session message cap, got hits=%+v err=%v", oldHits, err)
	}
	newHits, err := engine.Recall(ctx, "ERR_NEWEST_WITHIN_WINDOW_222 worker.go:77", 5, "")
	if err != nil || len(newHits) != 1 || len(newHits[0].Evidence) == 0 || newHits[0].Evidence[0].FirstSeq != newestSeq {
		t.Fatalf("expected newest hit at seq %d, got hits=%+v err=%v", newestSeq, newHits, err)
	}

	// Verify byte budget stops cleanly on a tiny explicit budget.
	rows, readMsgs, readBytes, err := engine.loadSessionRawRows(ctx, src.ID, 50, 128)
	if err != nil {
		t.Fatalf("loadSessionRawRows small byte budget failed: %v", err)
	}
	if len(rows) >= 50 || readMsgs == 0 || readBytes == 0 {
		t.Fatalf("expected byte budget to cap loaded rows cleanly: loaded=%d readMsgs=%d readBytes=%d", len(rows), readMsgs, readBytes)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := engine.Recall(canceled, "ERR_NEWEST_WITHIN_WINDOW_222", 5, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// TestWP2SOL01AuthorizedCandidateWindowAndTransitiveExclusion regresses WP2-SOL-01:
//  1. 500 newer already-fenced sessions + maintenance sessions must NOT displace an older
//     authorized raw-only hit (QUOKKAZEBRANONCE) past the SQL LIMIT window.
//  2. Explicit exclude=<root> must exclude the full transitive descendant subtree
//     (root -> child -> grandchild -> greatgrandchild), not just one generation.
func TestWP2SOL01AuthorizedCandidateWindowAndTransitiveExclusion(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)

	if err := engine.store.Create(ctx, session.Session{
		ID: "auth_raw", Goal: "generic task", Status: "completed", CreatedAt: base, UpdatedAt: base,
	}); err != nil {
		t.Fatal(err)
	}
	appendPairedBashResult(t, engine, "auth_raw", "q1", "fatal: QUOKKAZEBRANONCE at pool.go:19")

	// Add 500 newer fenced sessions and 50 newer maintenance sessions.
	for i := 0; i < 500; i++ {
		id := fmt.Sprintf("fenced_%03d", i)
		ts := base.Add(time.Duration(i+1) * time.Minute)
		if err := engine.store.Create(ctx, session.Session{
			ID: id, Goal: "newer fenced", Status: "completed", CreatedAt: ts, UpdatedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
		fenceSession(t, engine, id)
	}
	for i := 0; i < 50; i++ {
		id := fmt.Sprintf("maint_%03d", i)
		ts := base.Add(time.Duration(600+i) * time.Minute)
		if err := engine.store.Create(ctx, session.Session{
			ID: id, Goal: "maintenance", Status: "completed", CreatedAt: ts, UpdatedAt: ts,
			Metadata: json.RawMessage(`{"purpose":"maintenance"}`),
		}); err != nil {
			t.Fatal(err)
		}
	}

	hits, err := engine.Recall(ctx, "QUOKKAZEBRANONCE", 5, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != "auth_raw" {
		t.Fatalf("expected auth_raw despite 500 newer fenced + 50 maintenance sessions, got %+v", hits)
	}

	// Transitive exclusion subtree: root -> child -> grandchild -> greatgrandchild.
	for i, id := range []string{"rel_root", "rel_child", "rel_grandchild", "rel_greatgrandchild", "rel_unrelated"} {
		ts := base.Add(time.Duration(700+i) * time.Minute)
		if err := engine.store.Create(ctx, session.Session{
			ID: id, Goal: "generic work", Status: "completed", CreatedAt: ts, UpdatedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
		appendPairedBashResult(t, engine, id, "t_"+id, "SUBTREE_MARKER_TOKEN_811 "+id)
	}
	for _, pair := range [][2]string{
		{"rel_root", "rel_child"},
		{"rel_child", "rel_grandchild"},
		{"rel_grandchild", "rel_greatgrandchild"},
	} {
		if err := engine.store.AddRelation(ctx, session.Relation{
			ParentSessionID: pair[0], ChildSessionID: pair[1], Kind: "task",
		}); err != nil {
			t.Fatal(err)
		}
	}

	subHits, err := engine.Recall(ctx, "SUBTREE_MARKER_TOKEN_811", 8, "rel_root")
	if err != nil {
		t.Fatal(err)
	}
	if len(subHits) != 1 || subHits[0].ID != "rel_unrelated" {
		t.Fatalf("expected only rel_unrelated when excluding rel_root subtree, got %+v", subHits)
	}
}

// TestWP2SOL02ConcurrentRevocationInvarianceAndEmptyCancel regresses WP2-SOL-02:
//  1. Revoking a contributing non-returned session z in the exit hook must NOT perturb surviving
//     session a's Coverage (query "zeta absent", limit=1).
//  2. Canceling ctx in the exit hook with 0 hits must return context.Canceled, not nil.
//  3. A DB failure in the exit fence check with 0 hits must fail closed with error.
func TestWP2SOL02ConcurrentRevocationInvarianceAndEmptyCancel(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))

	runCoverage := func(withRevokedZ bool) float64 {
		engine, _ := gitEngine(t)
		ctx := context.Background()
		base := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

		if err := engine.store.Create(ctx, session.Session{
			ID: "a", Goal: "generic", Status: "completed", CreatedAt: base.Add(time.Minute), UpdatedAt: base.Add(time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
		appendPairedBashResult(t, engine, "a", "ca", "zeta")

		if withRevokedZ {
			if err := engine.store.Create(ctx, session.Session{
				ID: "z", Goal: "generic", Status: "completed", CreatedAt: base, UpdatedAt: base,
			}); err != nil {
				t.Fatal(err)
			}
			appendPairedBashResult(t, engine, "z", "cz", "zeta")
			hook := func() {
				if _, err := engine.store.RevokeSession(ctx, "z", "concurrent_non_hit"); err != nil {
					t.Errorf("revoke z failed: %v", err)
				}
			}
			wp2BeforeRecallExitFenceCheck.Store(&hook)
			defer wp2BeforeRecallExitFenceCheck.Store(nil)
		}

		hits, err := engine.Recall(ctx, "zeta absent", 1, "")
		if err != nil {
			t.Fatalf("Recall failed (withRevokedZ=%v): %v", withRevokedZ, err)
		}
		if len(hits) != 1 || hits[0].ID != "a" || len(hits[0].Evidence) != 1 {
			t.Fatalf("unexpected hits (withRevokedZ=%v): %+v", withRevokedZ, hits)
		}
		return hits[0].Evidence[0].Coverage
	}

	covBaseline := runCoverage(false)
	covAfterConcurrentRevoke := runCoverage(true)
	if covBaseline != covAfterConcurrentRevoke {
		t.Fatalf("concurrent revocation of non-hit z perturbed surviving coverage: baseline=%v after=%v", covBaseline, covAfterConcurrentRevoke)
	}

	// Empty-hit exit hook cancellation must return context.Canceled.
	engine, _ := gitEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancelHook := func() { cancel() }
	wp2BeforeRecallExitFenceCheck.Store(&cancelHook)
	defer wp2BeforeRecallExitFenceCheck.Store(nil)
	if _, err := engine.Recall(ctx, "NO_SUCH_TOKEN_AT_ALL_XYZ", 5, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on empty-hit exit hook cancel, got %v", err)
	}
	wp2BeforeRecallExitFenceCheck.Store(nil)

	// Empty-hit exit hook DB error must fail closed.
	engine2, _ := gitEngine(t)
	dbErrHook := func() {
		engineSQL(t, engine2, `DROP TABLE source_fences`)
	}
	wp2BeforeRecallExitFenceCheck.Store(&dbErrHook)
	defer wp2BeforeRecallExitFenceCheck.Store(nil)
	if hits, err := engine2.Recall(context.Background(), "NO_SUCH_TOKEN_AT_ALL_XYZ", 5, ""); err == nil || len(hits) != 0 {
		t.Fatalf("expected DB error on empty-hit exit fence check, got hits=%+v err=%v", hits, err)
	}
}

// TestWP2SOL03UnnamedDerivativeToolResultAcrossWindowCutoffNotIndexed regresses WP2-SOL-03 +
// WP2-R2-SOL-02: when an assistant call falls outside the 200-row raw scan window while its tool
// result remains inside the window, raw recall MUST NOT index the result — even when the result
// self-declares Name="bash" (conservative positive identification). Only a tool result whose
// paired non-governed assistant call is inside the window is positively identified and retrievable.
func TestWP2SOL03UnnamedDerivativeToolResultAcrossWindowCutoffNotIndexed(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	seedAcrossCutoff := func(toolName string, resultName string, sentinel string, fillerRows int) string {
		src := newTestSession(t, engine, "generic history session")
		if _, err := engine.store.AppendMessage(ctx, src.ID, "assistant", protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "call_0", Name: toolName, Arguments: json.RawMessage(`{"id":"other"}`)},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
			Role: "tool", Name: resultName, ToolCallID: "call_0", Content: "payload: " + sentinel,
		}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < fillerRows; i++ {
			if _, err := engine.store.AppendMessage(ctx, src.ID, "user", protocol.Message{
				Role: "user", Content: fmt.Sprintf("ordinary filler message %d", i),
			}); err != nil {
				t.Fatal(err)
			}
		}
		return src.ID
	}

	// 199 filler rows push the assistant call row outside the 200-row scan window while leaving
	// the tool result row inside: ALL must fail closed (unnamed, spoofed bash, and unverified bash).
	seedAcrossCutoff("read_thread", "", "QUARTZDERIVREADTHREADSECRET", maxRawRecallMessagesPerSession-1)
	seedAcrossCutoff("recall", "", "TOPAZDERIVRECALLSECRET", maxRawRecallMessagesPerSession-1)
	seedAcrossCutoff("read_knowledge", "bash", "ONYXSPOOFEDBASHSCRAPESECRET", maxRawRecallMessagesPerSession-1)
	seedAcrossCutoff("bash", "bash", "AMBERUNVERIFIEDBASHACROSSCUTOFF", maxRawRecallMessagesPerSession-1)
	// 198 filler rows keep BOTH the assistant call AND its bash result inside the 200-row window.
	pairedInWindowID := seedAcrossCutoff("bash", "bash", "EMERALDPAIREDINWINDOWVISIBLE", maxRawRecallMessagesPerSession-2)

	for _, withheld := range []string{
		"QUARTZDERIVREADTHREADSECRET",
		"TOPAZDERIVRECALLSECRET",
		"ONYXSPOOFEDBASHSCRAPESECRET",
		"AMBERUNVERIFIEDBASHACROSSCUTOFF",
	} {
		hits, err := engine.Recall(ctx, withheld, 5, "")
		if err != nil || len(hits) != 0 {
			t.Fatalf("unresolved tool result across cutoff leaked for %q: hits=%+v err=%v", withheld, hits, err)
		}
	}
	okHits, err := engine.Recall(ctx, "EMERALDPAIREDINWINDOWVISIBLE", 5, "")
	if err != nil || len(okHits) != 1 || okHits[0].ID != pairedInWindowID {
		t.Fatalf("positively paired bash result within 200-row window should remain retrievable, got hits=%+v err=%v", okHits, err)
	}
}

// TestWP2SOL04AgentEvidenceDeliveryTranscriptWithholdsGovernedNotes regresses WP2-SOL-04:
// Full recall -> read_thread(transcript=true, before=ReadBefore) agent path must NOT leak withheld
// note_write args/results or cached read_thread/recall results on the delivered transcript page,
// while delivering adjacent visible facts and preserving Host & no-transcript CR-1B semantics.
func TestWP2SOL04AgentEvidenceDeliveryTranscriptWithholdsGovernedNotes(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(root, "gone_sol04.go"), []byte("package gone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const withheldNote = "WITHHELD_NOTE_TEXT_SOL04_992"
	const cachedDeriv = "CACHED_READ_THREAD_TEXT_SOL04_884"
	const visibleFact = "VISIBLE_ADJACENT_FACT_SOL04_773"

	a := &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("nw1", "note_write", `{"text":"`+withheldNote+`","cites":["gone_sol04.go"]}`)),
		{Message: protocol.Message{Role: "assistant", Content: "wrote note"}, FinishReason: "stop"},
	}}
	bindRef(engine, "a", a)
	src := newTestSession(t, engine, "generic adjacent thread")
	if res := run(t, engine, src.ID, AgentOptions{MaxSteps: 3}); res.Status != "completed" {
		t.Fatalf("src run failed: %+v", res)
	}
	// Append a cached read_thread exchange and an adjacent visible bash fact on the same page.
	if _, err := engine.store.AppendMessage(ctx, src.ID, "assistant", protocol.Message{
		Role:      "assistant",
		ToolCalls: []protocol.ToolCall{{ID: "rt_cached", Name: "read_thread", Arguments: json.RawMessage(`{"id":"other"}`)}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role: "tool", Name: "read_thread", ToolCallID: "rt_cached", Content: `{"id":"other","final":"` + cachedDeriv + `"}`,
	}); err != nil {
		t.Fatal(err)
	}
	factSeq := appendPairedBashResult(t, engine, src.ID, "b1", "stderr: "+visibleFact)

	// Delete cited file so the note becomes source_missing -> withheld for Agent.
	if err := os.Remove(filepath.Join(root, "gone_sol04.go")); err != nil {
		t.Fatal(err)
	}

	consumer := newTestSession(t, engine, "agent consumer")
	reader := threadReader{engine: engine, sessionID: consumer.ID, workspace: root}
	recAny, err := reader.Recall(ctx, visibleFact, 5)
	if err != nil {
		t.Fatal(err)
	}
	recMap := recAny.(map[string]any)
	recHits := recMap["hits"].([]RecallHit)
	if len(recHits) != 1 || recHits[0].ID != src.ID || len(recHits[0].Evidence) != 1 {
		t.Fatalf("unexpected recall hits: %+v", recHits)
	}
	before := recHits[0].Evidence[0].ReadBefore
	if before != factSeq+1 {
		t.Fatalf("unexpected ReadBefore=%d want %d", before, factSeq+1)
	}

	// Agent reads the advertised transcript page -> visibleFact delivered, withheldNote & cachedDeriv redacted!
	viewAny, err := reader.ReadThread(ctx, src.ID, true, before)
	if err != nil {
		t.Fatal(err)
	}
	view := viewAny.(ThreadView)
	rawAgentJSON, _ := json.Marshal(view)
	if !strings.Contains(string(rawAgentJSON), visibleFact) {
		t.Fatalf("expected adjacent visible fact on agent transcript page: %s", rawAgentJSON)
	}
	if strings.Contains(string(rawAgentJSON), withheldNote) {
		t.Fatalf("withheld source_missing note leaked on agent transcript page: %s", rawAgentJSON)
	}
	if strings.Contains(string(rawAgentJSON), cachedDeriv) {
		t.Fatalf("cached read_thread derivative result leaked on agent transcript page: %s", rawAgentJSON)
	}
	if len(view.Notes) != 1 || view.Notes[0].Applicability != threadctx.ApplicabilityMissing || view.Notes[0].Text != "" {
		t.Fatalf("expected structured note withheld as source_missing, got %+v", view.Notes)
	}

	// Host view still keeps full visibility (unchanged host semantics).
	hostView, err := engine.readThreadOverview(ctx, src.ID, root, false, transcriptRequest{want: true, before: before})
	if err != nil {
		t.Fatal(err)
	}
	rawHostJSON, _ := json.Marshal(hostView)
	if !strings.Contains(string(rawHostJSON), withheldNote) {
		t.Fatalf("expected Host transcript/notes view to retain full visibility: %s", rawHostJSON)
	}
}

// TestWP2SOL05DeliverableLocatorOnlyOversizeGroupCutTailAndWireSeq regresses WP2-SOL-05:
//  1. Oversize tool group (assistant + 41 tool results): seq 41 is dropped on oversizePage and
//     must NOT be advertised; seq 5 IS deliverable and round-trips cleanly via Agent read_thread.
//  2. Cut-tail (>4 KiB): token past the 4 KiB transcript cut must NOT be advertised; head token
//     within 4 KiB round-trips cleanly.
//  3. Sequence number above 2^53 (MaxExactWireSeq) must NOT be advertised.
func TestWP2SOL05DeliverableLocatorOnlyOversizeGroupCutTailAndWireSeq(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	// Case 1: Oversize group (1 assistant + 41 tool results = 42 rows; oversizePage shows first 40 only).
	sOver := newTestSession(t, engine, "generic batch execution")
	calls := make([]protocol.ToolCall, 41)
	for i := 0; i < 41; i++ {
		calls[i] = protocol.ToolCall{ID: fmt.Sprintf("oc_%d", i), Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo"}`)}
	}
	if _, err := engine.store.AppendMessage(ctx, sOver.ID, "assistant", protocol.Message{
		Role: "assistant", ToolCalls: calls,
	}); err != nil {
		t.Fatal(err)
	}
	var seq5 int64
	for i := 0; i < 41; i++ {
		content := fmt.Sprintf("step %d ok", i)
		if i == 4 {
			content = "QUARTZALPHAKEEP in alpha.go:5"
		}
		if i == 40 {
			content = "ZYGOTENEBULADROPPED in omega.rs:41"
		}
		seq, err := engine.store.AppendMessage(ctx, sOver.ID, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: fmt.Sprintf("oc_%d", i), Content: content,
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 4 {
			seq5 = seq
		}
	}

	// Late tool result (dropped on oversize page) must NEVER be advertised.
	droppedHits, err := engine.Recall(ctx, "ZYGOTENEBULADROPPED omega.rs:41", 5, "")
	if err != nil || len(droppedHits) != 0 {
		t.Fatalf("undeliverable oversize-dropped row was advertised: hits=%+v err=%v", droppedHits, err)
	}
	// Earlier tool result (shown on page) IS advertised and round-trips through Agent read_thread.
	shownHits, err := engine.Recall(ctx, "QUARTZALPHAKEEP alpha.go:5", 5, "")
	if err != nil || len(shownHits) != 1 || len(shownHits[0].Evidence) != 1 || shownHits[0].Evidence[0].LastSeq != seq5 {
		t.Fatalf("expected deliverable hit at seq %d, got hits=%+v err=%v", seq5, shownHits, err)
	}
	consumerS05 := newTestSession(t, engine, "reader s05")
	reader := threadReader{engine: engine, sessionID: consumerS05.ID, workspace: root}
	vAny, err := reader.ReadThread(ctx, sOver.ID, true, shownHits[0].Evidence[0].ReadBefore)
	if err != nil {
		t.Fatal(err)
	}
	foundSeq5 := false
	for _, m := range vAny.(ThreadView).Transcript.Messages {
		if m.Seq == seq5 && strings.Contains(m.Content, "QUARTZALPHAKEEP") {
			foundSeq5 = true
		}
	}
	if !foundSeq5 {
		t.Fatalf("round-trip read_thread(before=%d) did not deliver seq %d", shownHits[0].Evidence[0].ReadBefore, seq5)
	}

	// Case 2: Long row (>4 KiB cut tail).
	sLong := newTestSession(t, engine, "long output session")
	longBody := "SAPPHIREHEADVISIBLE " + strings.Repeat("a ", 2500) + " OBSIDIANCUTTAILHIDDEN"
	appendPairedBashResult(t, engine, sLong.ID, "l1", longBody)
	if cutHits, err := engine.Recall(ctx, "OBSIDIANCUTTAILHIDDEN", 5, ""); err != nil || len(cutHits) != 0 {
		t.Fatalf("cut-tail token past 4 KiB was advertised: hits=%+v err=%v", cutHits, err)
	}
	headHits, err := engine.Recall(ctx, "SAPPHIREHEADVISIBLE", 5, "")
	if err != nil || len(headHits) != 1 || len(headHits[0].Evidence) != 1 {
		t.Fatalf("expected head token hit, got hits=%+v err=%v", headHits, err)
	}
	vHeadAny, err := reader.ReadThread(ctx, sLong.ID, true, headHits[0].Evidence[0].ReadBefore)
	if err != nil {
		t.Fatal(err)
	}
	foundHead := false
	for _, m := range vHeadAny.(ThreadView).Transcript.Messages {
		if strings.Contains(m.Content, "SAPPHIREHEADVISIBLE") {
			foundHead = true
		}
	}
	if !foundHead {
		t.Fatalf("expected SAPPHIREHEADVISIBLE in delivered page: %+v", vHeadAny)
	}

	// Case 3: Sequence number > 2^53 (not exact on float64 JSON wire) must NOT be advertised.
	sHighSeq := newTestSession(t, engine, "high seq session")
	highSeq := int64(1<<53) + 10
	engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, 'assistant', ?)`,
		sHighSeq.ID, highSeq-1, `{"role":"assistant","tool_calls":[{"id":"h1","name":"bash","arguments":{"cmd":"check"}}]}`,
	)
	engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, 'tool', ?)`,
		sHighSeq.ID, highSeq, `{"role":"tool","name":"bash","tool_call_id":"h1","content":"AMETHYSTHIGHSEQWIRE"}`,
	)
	if highHits, err := engine.Recall(ctx, "AMETHYSTHIGHSEQWIRE", 5, ""); err != nil || len(highHits) != 0 {
		t.Fatalf("unrepresentable seq > 2^53 was advertised: hits=%+v err=%v", highHits, err)
	}
}

// TestWP2SOL06SQLiteByteBudgetStrictlyBoundsTransferredBytes regresses WP2-SOL-06:
// 50 x 256 KiB stored JSON rows (~13.1 MB) vs 8 MiB budget must transfer strictly <= 8 MiB from
// SQLite (exact 31 newest rows, zero over-materialization).
func TestWP2SOL06SQLiteByteBudgetStrictlyBoundsTransferredBytes(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	src := newTestSession(t, engine, "large payload session")
	blob := strings.Repeat("Z", 256<<10)
	for i := 0; i < 50; i++ {
		if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: fmt.Sprintf("b_%d", i), Content: blob,
		}); err != nil {
			t.Fatal(err)
		}
	}

	stored, readBytes, err := engine.loadSessionStoredWithinBudget(ctx, src.ID, maxRawRecallMessagesPerSession, maxRawRecallTotalBytes)
	if err != nil {
		t.Fatal(err)
	}
	if readBytes > maxRawRecallTotalBytes {
		t.Fatalf("transferred bytes %d exceeded 8 MiB budget %d", readBytes, maxRawRecallTotalBytes)
	}
	if len(stored) != 31 {
		t.Fatalf("expected exact 31 newest 256 KiB rows within 8 MiB budget, got %d (bytes=%d)", len(stored), readBytes)
	}
	// newTestSession inserts seq 0 (goal), so 50 appended tool rows have seq 1..50; newest 31 are 20..50.
	if stored[len(stored)-1].Seq != 50 || stored[0].Seq != 20 {
		t.Fatalf("expected newest contiguous window seq 20..50, got %d..%d", stored[0].Seq, stored[len(stored)-1].Seq)
	}
}

// TestWP2R3SOL01MaintenanceProjectionUnchangedOnGovernedHistory regresses WP2-R2-SOL-01:
// Engine.sourceProjection (maintenance wire) MUST retain read_knowledge call args and paired
// result with complete=true (identical to accepted WP-1), while Agent tool read_thread on the
// same session redacts both args and result and sets complete=false.
func TestWP2R3SOL01MaintenanceProjectionUnchangedOnGovernedHistory(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	src := newTestSession(t, engine, "maintenance governed history fixture")
	if _, err := engine.store.AppendMessage(ctx, src.ID, "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{
			{ID: "rk_1", Name: "read_knowledge", Arguments: json.RawMessage(`{"ref":"fixture"}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	const govResult = "MAINT_VISIBLE_KNOWLEDGE_BODY_SOL01"
	if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role: "tool", Name: "read_knowledge", ToolCallID: "rk_1", Content: govResult,
	}); err != nil {
		t.Fatal(err)
	}

	digest, err := engine.store.SourceVersion(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	rawProj, current, err := engine.sourceProjection(ctx, session.MaintenanceSource{
		Ref: knowledge.SourceRef{SessionID: src.ID, Digest: digest},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !current {
		t.Fatalf("expected current=true for unmodified source")
	}
	var proj struct {
		Thread ThreadView `json:"thread"`
	}
	if err := json.Unmarshal(rawProj, &proj); err != nil {
		t.Fatalf("unmarshal sourceProjection: %v", err)
	}
	if proj.Thread.Transcript == nil {
		t.Fatalf("expected transcript in sourceProjection: %s", rawProj)
	}
	if !proj.Thread.Transcript.Complete {
		t.Fatalf("WP2-R2-SOL-01 regression: maintenance sourceProjection set complete=false: %s", rawProj)
	}
	foundArgs, foundResult := false, false
	for _, m := range proj.Thread.Transcript.Messages {
		for _, tc := range m.ToolCalls {
			if tc.Name == "read_knowledge" && tc.Args == `{"ref":"fixture"}` {
				foundArgs = true
			}
		}
		if m.Role == "tool" && m.Content == govResult {
			foundResult = true
		}
	}
	if !foundArgs || !foundResult {
		t.Fatalf("WP2-R2-SOL-01 regression: maintenance sourceProjection redacted governed args/result (foundArgs=%v foundResult=%v): %s", foundArgs, foundResult, rawProj)
	}
	if proj.Thread.OverviewStatus != "" || proj.Thread.NextHint != "" {
		t.Fatalf("maintenance projection leaked CR-1B fields: overview=%q hint=%q", proj.Thread.OverviewStatus, proj.Thread.NextHint)
	}

	// Agent tool read_thread on the SAME session MUST still redact read_knowledge args & result!
	consumer := newTestSession(t, engine, "agent consumer sol01")
	reader := threadReader{engine: engine, sessionID: consumer.ID, workspace: root}
	agentAny, err := reader.ReadThread(ctx, src.ID, true, -1)
	if err != nil {
		t.Fatal(err)
	}
	agentView := agentAny.(ThreadView)
	agentJSON, _ := json.Marshal(agentView)
	if agentView.Transcript == nil || agentView.Transcript.Complete {
		t.Fatalf("expected Agent read_thread transcript to be redacted (complete=false): %s", agentJSON)
	}
	if strings.Contains(string(agentJSON), `"ref":"fixture"`) || strings.Contains(string(agentJSON), govResult) {
		t.Fatalf("Agent read_thread leaked governed read_knowledge args/result: %s", agentJSON)
	}
}

// TestWP2R3SOL02AgentTranscriptWithholdsConflictingToolResultName regresses WP2-R2-SOL-02:
// an imported/stored transcript with a governed assistant call (note_write) paired to a tool
// result claiming a conflicting ordinary Name ("bash") MUST have both call args and result body
// redacted on Agent read_thread, while Host view and ordinary bash controls remain visible.
func TestWP2R3SOL02AgentTranscriptWithholdsConflictingToolResultName(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	src := newTestSession(t, engine, "conflicting tool name fixture")
	const hiddenNoteArg = "QUARTZNOTESECRETARG"
	const hiddenNoteRes = "TOPAZSPOOFEDGOVRESULT"
	const hiddenMismatchRes = "BERYLMISMATCHORDRESULT"
	const visibleOrdinaryRes = "JADEVISIBLEBASHCONTROL"
	const visibleFact = "CITRINEUNRELATEDFACT"

	if _, err := engine.store.AppendMessage(ctx, src.ID, "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{
			{ID: "nw_spoof", Name: "note_write", Arguments: json.RawMessage(`{"text":"` + hiddenNoteArg + `"}`)},
			{ID: "ord_mismatch", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo mismatch"}`)},
			{ID: "ord_ok", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo visible"}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role: "tool", Name: "bash", ToolCallID: "nw_spoof", Content: hiddenNoteRes,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role: "tool", Name: "read_file", ToolCallID: "ord_mismatch", Content: hiddenMismatchRes,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", protocol.Message{
		Role: "tool", Name: "bash", ToolCallID: "ord_ok", Content: visibleOrdinaryRes,
	}); err != nil {
		t.Fatal(err)
	}
	factSeq, err := engine.store.AppendMessage(ctx, src.ID, "user", protocol.Message{
		Role: "user", Content: visibleFact,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Raw recall MUST NOT index the spoofed governed result or mismatched ordinary result.
	for _, q := range []string{hiddenNoteArg, hiddenNoteRes, hiddenMismatchRes} {
		hits, err := engine.Recall(ctx, q, 5, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != 0 {
			t.Fatalf("raw recall indexed conflicting/governed token %q: %+v", q, hits)
		}
	}

	// Recall on unrelated visible fact advertises the page containing the conflicting rows.
	hits, err := engine.Recall(ctx, visibleFact, 5, "")
	if err != nil || len(hits) != 1 || len(hits[0].Evidence) != 1 || hits[0].Evidence[0].ReadBefore != factSeq+1 {
		t.Fatalf("expected recall hit for %q at before=%d, got hits=%+v err=%v", visibleFact, factSeq+1, hits, err)
	}

	// Agent read_thread on that page MUST withhold conflicting governed & mismatched results,
	// while preserving the ordinary bash control and visible user fact.
	consumer := newTestSession(t, engine, "agent consumer sol02")
	reader := threadReader{engine: engine, sessionID: consumer.ID, workspace: root}
	agentAny, err := reader.ReadThread(ctx, src.ID, true, hits[0].Evidence[0].ReadBefore)
	if err != nil {
		t.Fatal(err)
	}
	agentView := agentAny.(ThreadView)
	agentJSON, _ := json.Marshal(agentView)
	for _, secret := range []string{hiddenNoteArg, hiddenNoteRes, hiddenMismatchRes} {
		if strings.Contains(string(agentJSON), secret) {
			t.Fatalf("WP2-R2-SOL-02 regression: Agent read_thread exposed %q: %s", secret, agentJSON)
		}
	}
	if !strings.Contains(string(agentJSON), visibleOrdinaryRes) || !strings.Contains(string(agentJSON), visibleFact) {
		t.Fatalf("Agent read_thread dropped ordinary bash or visible fact control: %s", agentJSON)
	}

	// Host view still keeps full visibility.
	hostView, err := engine.readThreadOverview(ctx, src.ID, root, false, transcriptRequest{want: true, before: hits[0].Evidence[0].ReadBefore})
	if err != nil {
		t.Fatal(err)
	}
	hostJSON, _ := json.Marshal(hostView)
	if !strings.Contains(string(hostJSON), hiddenNoteRes) {
		t.Fatalf("expected Host transcript view to retain original row: %s", hostJSON)
	}
}

// TestWP2R3SOL03RecallVerificationStrictlyWithinRawByteBudget regresses WP2-R2-SOL-03:
// One tool group with 1 assistant call + 16 named results of ~600 KiB each (~9.83 MiB total) with
// a query marker at the head of the last result. Total raw session_messages JSON bytes transferred
// across the ENTIRE Engine.Recall call (scan + verification) MUST remain strictly <= 8 MiB, and
// the unverifiable locator MUST be omitted (fail-closed), while a small session control succeeds.
func TestWP2R3SOL03RecallVerificationStrictlyWithinRawByteBudget(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	// Huge session (~9.83 MiB single tool group exceeding 8 MiB raw recall budget).
	sHuge := newTestSession(t, engine, "huge single tool group")
	calls := make([]protocol.ToolCall, 16)
	for i := 0; i < 16; i++ {
		calls[i] = protocol.ToolCall{ID: fmt.Sprintf("hg_%d", i), Name: "bash", Arguments: json.RawMessage(`{"cmd":"run"}`)}
	}
	if _, err := engine.store.AppendMessage(ctx, sHuge.ID, "assistant", protocol.Message{
		Role: "assistant", ToolCalls: calls,
	}); err != nil {
		t.Fatal(err)
	}
	const hugeMarker = "ZIRCONOVERCAPMARKER9832"
	pad := strings.Repeat("X", 600<<10)
	for i := 0; i < 16; i++ {
		body := pad
		if i == 15 {
			body = hugeMarker + " " + pad
		}
		if _, err := engine.store.AppendMessage(ctx, sHuge.ID, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: fmt.Sprintf("hg_%d", i), Content: body,
		}); err != nil {
			t.Fatal(err)
		}
	}

	var totalTransferred atomic.Int64
	obs := func(n int) { totalTransferred.Add(int64(n)) }
	wp2OnRawRecallBytesRead.Store(&obs)
	t.Cleanup(func() { wp2OnRawRecallBytesRead.Store(nil) })

	hits, err := engine.Recall(ctx, hugeMarker, 5, "")
	if err != nil {
		t.Fatal(err)
	}
	gotBytes := totalTransferred.Load()
	if gotBytes > maxRawRecallTotalBytes {
		t.Fatalf("WP2-R2-SOL-03 regression: Engine.Recall transferred %d raw JSON bytes > 8 MiB cap %d", gotBytes, maxRawRecallTotalBytes)
	}
	if gotBytes == 0 {
		t.Fatalf("expected non-zero bounded scan transfer, got 0")
	}
	// Verification cannot load all 17 rows (~9.83 MiB) within 8 MiB budget -> locator MUST be omitted!
	if len(hits) != 0 {
		t.Fatalf("WP2-R2-SOL-03 regression: unverifiable >8 MiB group hit was advertised: %+v (bytes=%d)", hits, gotBytes)
	}

	// Positive control: a small session fits in budget and verifies using cached rows (0 extra verification reads).
	sSmall := newTestSession(t, engine, "small control session")
	const smallMarker = "OPALCACHEDVERIFYCONTROL"
	appendPairedBashResult(t, engine, sSmall.ID, "sm_1", smallMarker)
	totalTransferred.Store(0)
	smallHits, err := engine.Recall(ctx, smallMarker, 5, sHuge.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(smallHits) != 1 || smallHits[0].ID != sSmall.ID || len(smallHits[0].Evidence) != 1 {
		t.Fatalf("expected small control hit to verify cleanly within budget, got %+v", smallHits)
	}
	if totalTransferred.Load() > maxRawRecallTotalBytes {
		t.Fatalf("small control exceeded budget: %d", totalTransferred.Load())
	}
}

// TestWP2R4SOL02PositiveIdentificationAndRoleMismatch regresses the Owner-adjudicated WP2-R2-SOL-02
// contract across BOTH Agent transcript projection and raw recall WITHOUT raising scan caps:
//   - Fixed bounds unchanged: transcriptGroupScan=500, maxRawRecallMessagesPerSession=200,
//     maxRawRecallTotalBytes=8 MiB.
//   - Exact 501-call accepted import (validateImportTranscript + importedRows) withholds governed
//     read_knowledge result spoofing Name="bash" when assistant call falls outside 500-row backscan
//     AND outside 200-row raw scan, while preserving Host & WP-1 maintenance projection.
//   - Covers normal trusted tool results (named & unnamed), unresolved/empty ToolCallID, spoofed
//     tool names (incl. case variation), duplicate/ambiguous call IDs & duplicate tool results,
//     intervening non-tool row / cross-page separation, SQL/JSON role mismatches, and privacy withdrawal.
func TestWP2R4SOL02PositiveIdentificationAndRoleMismatch(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	if transcriptGroupScan != 500 || maxRawRecallMessagesPerSession != 200 || maxRawRecallTotalBytes != (8<<20) {
		t.Fatalf("scan caps must remain frozen: groupScan=%d perSession=%d totalBytes=%d",
			transcriptGroupScan, maxRawRecallMessagesPerSession, maxRawRecallTotalBytes)
	}

	engine, root := gitEngine(t)
	ctx := context.Background()
	consumer := newTestSession(t, engine, "agent consumer sol02 r4")
	reader := threadReader{engine: engine, sessionID: consumer.ID, workspace: root}

	// 1. Exact 501-call accepted import counterexample (assistant call outside 500-row backscan &
	//    200-row raw scan; seq=2 is read_knowledge result spoofing Name="bash").
	const secret501 = "GOVERNEDBOUNDARYSHOWCASE"
	const secret501Tail = "GOVERNEDRAWSCANSHOWCASE"
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := engine.store.Create(ctx, session.Session{
		ID: "s_501_import", Goal: "imported 501-call batch", Status: "completed", CreatedAt: base, UpdatedAt: base,
	}); err != nil {
		t.Fatal(err)
	}
	calls501 := make([]protocol.ToolCall, 501)
	msgs501 := make([]protocol.Message, 0, 502)
	for i := 0; i < 501; i++ {
		name := "bash"
		if i == 1 || i == 400 {
			name = "read_knowledge"
		}
		calls501[i] = protocol.ToolCall{
			ID:        fmt.Sprintf("call_%03d", i),
			Name:      name,
			Arguments: json.RawMessage(`{"ref":"k"}`),
		}
	}
	msgs501 = append(msgs501, protocol.Message{Role: "assistant", ToolCalls: calls501})
	for i := 0; i < 501; i++ {
		body := fmt.Sprintf("ordinary output %d", i)
		if i == 1 {
			body = secret501
		}
		if i == 400 {
			body = secret501Tail
		}
		msgs501 = append(msgs501, protocol.Message{
			Role:       "tool",
			Name:       "bash", // spoofs ordinary tool name on governed i==1 and i==400!
			ToolCallID: fmt.Sprintf("call_%03d", i),
			Content:    body,
		})
	}
	imp := &pluginapi.ImportTranscript{
		SourceID:  "src-501",
		Goal:      "imported 501-call batch",
		CreatedAt: base,
		UpdatedAt: base,
		Messages:  msgs501,
	}
	if err := validateImportTranscript(imp); err != nil {
		t.Fatalf("expected 501-call import transcript to be accepted by Core: %v", err)
	}
	rows501, _ := importedRows(imp)
	for _, msg := range rows501 {
		if _, err := engine.store.AppendMessage(ctx, "s_501_import", msg.Role, msg); err != nil {
			t.Fatal(err)
		}
	}

	// Agent read_thread(before=502): assistant row is outside 500-row backscan -> MUST withhold seq=2!
	agent501Any, err := reader.ReadThread(ctx, "s_501_import", true, 502)
	if err != nil {
		t.Fatal(err)
	}
	agent501View := agent501Any.(ThreadView)
	agent501JSON, _ := json.Marshal(agent501View)
	if strings.Contains(string(agent501JSON), secret501) || strings.Contains(string(agent501JSON), secret501Tail) {
		t.Fatalf("WP2-R2-SOL-02 regression: 501-call Agent read_thread leaked governed content: %s", agent501JSON)
	}
	if agent501View.Transcript == nil || len(agent501View.Transcript.Messages) == 0 {
		t.Fatalf("expected oversize page messages, got %+v", agent501View.Transcript)
	}
	for _, pm := range agent501View.Transcript.Messages {
		if pm.Role == "tool" && (!pm.Cut || pm.Content != "") {
			t.Fatalf("unresolved tool row in 501-call backscan was not withheld: %+v", pm)
		}
	}
	// Agent read_thread(before=3) brings seq=0 (assistant) into view -> seq=2 STILL withheld because call_001 is read_knowledge!
	agentHeadAny, err := reader.ReadThread(ctx, "s_501_import", true, 3)
	if err != nil {
		t.Fatal(err)
	}
	agentHeadJSON, _ := json.Marshal(agentHeadAny)
	if strings.Contains(string(agentHeadJSON), secret501) {
		t.Fatalf("Agent read_thread(before=3) leaked governed seq=2: %s", agentHeadJSON)
	}

	// Raw recall MUST NOT index either seq=2 or seq=401 (both unresolved in 200-row window).
	for _, secret := range []string{secret501, secret501Tail} {
		hits, err := engine.Recall(ctx, secret, 5, "")
		if err != nil || len(hits) != 0 {
			t.Fatalf("raw recall leaked unresolved 501-call secret %q: hits=%+v err=%v", secret, hits, err)
		}
	}

	// Host view keeps full visibility on before=502 (frozen Host vs Agent boundary preserved!).
	host501View, err := engine.readThreadOverview(ctx, "s_501_import", root, false, transcriptRequest{want: true, before: 502})
	if err != nil {
		t.Fatal(err)
	}
	host501JSON, _ := json.Marshal(host501View)
	if !strings.Contains(string(host501JSON), secret501) {
		t.Fatalf("Host read_thread lost visibility on 501-call fixture: %s", host501JSON)
	}

	// 2. Comprehensive provenance & role-mismatch matrix in one authorized session.
	const (
		tokNormalNamed   = "TOPAZNORMALNAMEDVISIBLE"
		tokNormalUnnamed = "JADENORMALUNNAMEDVISIBLE"
		tokUnresolvedID  = "ONYXUNRESOLVEDCALLIDSECRET"
		tokEmptyID       = "AMBEREMPTYCALLIDSECRET"
		tokSpoofGov      = "RUBYSPOOFEDGOVCASEVARSECRET"
		tokDupSameName   = "OPALDUPSAMENAMESECRET"
		tokDupResults1   = "PEARLDUPRESULTFIRSTSECRET"
		tokDupResults2   = "PEARLDUPRESULTSECONDSECRET"
		tokCrossGroup    = "GARNETCROSSGROUPORPHANSECRET"
		tokRoleToolUser  = "QUARTZSQLTOOLJSONUSERSECRET"
		tokRoleUserTool  = "QUARTZSQLUSERJSONTOOLSECRET"
		tokRoleAsstUser  = "QUARTZSQLASSTJSONUSERSECRET"
		tokRoleUpperTool = "QUARTZUPPERTOOLROLESECRET"
		tokAnchor        = "SAPPHIREWITHDRAWALANCHOR"
	)
	sMat := newTestSession(t, engine, "sol02 provenance matrix")
	// Group A: normal named + normal unnamed + case-varied governed spoof + duplicate call ID + duplicate results
	if _, err := engine.store.AppendMessage(ctx, sMat.ID, "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{
			{ID: "ok_named", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo named"}`)},
			{ID: "ok_unnamed", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo unnamed"}`)},
			{ID: "gov_case", Name: "Read_Knowledge", Arguments: json.RawMessage(`{"ref":"k_case"}`)},
			{ID: "dup_same", Name: "bash", Arguments: json.RawMessage(`{"cmd":"a"}`)},
			{ID: "dup_same", Name: "bash", Arguments: json.RawMessage(`{"cmd":"b"}`)},
			{ID: "dup_res", Name: "bash", Arguments: json.RawMessage(`{"cmd":"dup_res"}`)},
			{ID: "cross_grp", Name: "bash", Arguments: json.RawMessage(`{"cmd":"earlier_group"}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tm := range []protocol.Message{
		{Role: "tool", Name: "bash", ToolCallID: "ok_named", Content: tokNormalNamed},
		{Role: "tool", Name: "", ToolCallID: "ok_unnamed", Content: tokNormalUnnamed},
		{Role: "tool", Name: "bash", ToolCallID: "unresolved_xyz", Content: tokUnresolvedID},
		{Role: "tool", Name: "bash", ToolCallID: "   ", Content: tokEmptyID},
		{Role: "tool", Name: "bash", ToolCallID: "gov_case", Content: tokSpoofGov},
		{Role: "tool", Name: "bash", ToolCallID: "dup_same", Content: tokDupSameName},
		{Role: "tool", Name: "bash", ToolCallID: "dup_res", Content: tokDupResults1},
		{Role: "tool", Name: "bash", ToolCallID: "dup_res", Content: tokDupResults2},
	} {
		if _, err := engine.store.AppendMessage(ctx, sMat.ID, "tool", tm); err != nil {
			t.Fatal(err)
		}
	}
	// Group B: intervening user row separates earlier cross_grp call from a later tool row claiming cross_grp.
	if _, err := engine.store.AppendMessage(ctx, sMat.ID, "user", protocol.Message{
		Role: "user", Content: "intervening user turn " + tokAnchor,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.store.AppendMessage(ctx, sMat.ID, "tool", protocol.Message{
		Role: "tool", Name: "bash", ToolCallID: "cross_grp", Content: tokCrossGroup,
	}); err != nil {
		t.Fatal(err)
	}
	// SQL/JSON role mismatches injected directly into SQLite.
	engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 50, 'tool', ?)`,
		sMat.ID, `{"role":"user","content":"`+tokRoleToolUser+`"}`)
	engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 51, 'user', ?)`,
		sMat.ID, `{"role":"tool","tool_call_id":"ok_named","name":"bash","content":"`+tokRoleUserTool+`"}`)
	engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 52, 'assistant', ?)`,
		sMat.ID, `{"role":"user","content":"`+tokRoleAsstUser+`","tool_calls":[{"id":"tainted_asst","name":"bash"}]}`)
	engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 53, 'tool', ?)`,
		sMat.ID, `{"role":"tool","tool_call_id":"tainted_asst","name":"bash","content":"TAINTEDASSTCHILDSECRET"}`)
	engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 54, 'TOOL', ?)`,
		sMat.ID, `{"role":"TOOL","tool_call_id":"ok_named","name":"bash","content":"`+tokRoleUpperTool+`"}`)

	forbiddenTokens := []string{
		tokUnresolvedID,
		tokEmptyID,
		tokSpoofGov,
		tokDupSameName,
		tokDupResults1,
		tokDupResults2,
		tokCrossGroup,
		tokRoleToolUser,
		tokRoleUserTool,
		tokRoleAsstUser,
		"TAINTEDASSTCHILDSECRET",
		tokRoleUpperTool,
	}
	// Check Agent read_thread transcript across the full session page: ZERO forbidden leaks!
	matAgentAny, err := reader.ReadThread(ctx, sMat.ID, true, -1)
	if err != nil {
		t.Fatal(err)
	}
	matAgentJSON, _ := json.Marshal(matAgentAny)
	for _, secret := range forbiddenTokens {
		if strings.Contains(string(matAgentJSON), secret) {
			t.Fatalf("Agent read_thread leaked forbidden token %q: %s", secret, matAgentJSON)
		}
		hits, err := engine.Recall(ctx, secret, 5, "")
		if err != nil || len(hits) != 0 {
			t.Fatalf("raw recall leaked forbidden token %q: hits=%+v err=%v", secret, hits, err)
		}
	}
	// Positive controls: BOTH named and unnamed paired bash results ARE visible in BOTH Agent transcript & raw recall!
	for _, okTok := range []string{tokNormalNamed, tokNormalUnnamed} {
		if !strings.Contains(string(matAgentJSON), okTok) {
			t.Fatalf("Agent read_thread dropped normal paired bash token %q: %s", okTok, matAgentJSON)
		}
		hits, err := engine.Recall(ctx, okTok, 5, "")
		if err != nil || len(hits) != 1 || hits[0].ID != sMat.ID || len(hits[0].Evidence) != 1 {
			t.Fatalf("raw recall missed normal paired bash token %q: hits=%+v err=%v", okTok, hits, err)
		}
	}

	// 3. Privacy withdrawal: revoking sMat immediately withdraws BOTH transcript AND raw recall!
	if _, err := engine.store.RevokeSession(ctx, sMat.ID, "sol02_withdrawal"); err != nil {
		t.Fatal(err)
	}
	withdrawnAny, err := reader.ReadThread(ctx, sMat.ID, true, -1)
	if err != nil {
		t.Fatal(err)
	}
	withdrawnView := withdrawnAny.(ThreadView)
	if !withdrawnView.Withdrawn || withdrawnView.Transcript != nil {
		t.Fatalf("expected revoked session transcript withdrawn, got %+v", withdrawnView)
	}
	for _, okTok := range []string{tokNormalNamed, tokNormalUnnamed, tokAnchor} {
		hits, err := engine.Recall(ctx, okTok, 5, "")
		if err != nil || len(hits) != 0 {
			t.Fatalf("withdrawn session leaked %q through raw recall: hits=%+v err=%v", okTok, hits, err)
		}
	}
}

type dynamicWP2Provider struct {
	mu       sync.Mutex
	step     func(turn int, req protocol.ProviderRequest) protocol.ProviderResponse
	requests []protocol.ProviderRequest
}

func (p *dynamicWP2Provider) Model() string { return "wp2-fake" }

func (p *dynamicWP2Provider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	turn := len(p.requests)
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	return p.step(turn, req), nil
}

// TestCoreSecSOL02CrossPageStrictRoleAndConcurrency verifies CORE-SEC-UNRESOLVED-TOOL-RESULT-PROVENANCE:
//   - Case 1: Cross-before pagination boundary conflicting ToolCallID (3-row, 56-result oversize,
//     >500-row cap fail-closed, corrupt suffix sibling, and legitimate multi-tool positive control),
//     without expanding frozen 500/200/8 MiB caps or returning seq >= before rows.
//   - Case 2: Strict SQL/JSON role contract for SQL role='tool' (missing, null, empty, wrong type,
//     duplicate/case-folded keys, SQL/JSON disagreement) across transcript and recall, preserving
//     Host/Maintenance visibility.
//   - Case 3: Runtime transcript and recall parity on rejected group boundaries.
//   - Concurrent revocation race safety and 8 MiB recall byte budget compliance.
func TestCoreSecSOL02CrossPageStrictRoleAndConcurrency(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	if transcriptGroupScan != 500 || maxRawRecallMessagesPerSession != 200 || maxRawRecallTotalBytes != (8<<20) {
		t.Fatalf("frozen scan caps changed: groupScan=%d perSession=%d totalBytes=%d",
			transcriptGroupScan, maxRawRecallMessagesPerSession, maxRawRecallTotalBytes)
	}

	engine, root := gitEngine(t)
	ctx := context.Background()
	consumer := newTestSession(t, engine, "coresec sol02 consumer")
	reader := threadReader{engine: engine, sessionID: consumer.ID, workspace: root}
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	createEmpty := func(id, goal string) string {
		if err := engine.store.Create(ctx, session.Session{
			ID: id, Goal: goal, Status: "completed", CreatedAt: base, UpdatedAt: base,
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}

	assertNoNewerSeqs := func(t *testing.T, v ThreadView, before int64) {
		t.Helper()
		if v.Transcript == nil {
			t.Fatalf("expected non-nil transcript")
		}
		for _, pm := range v.Transcript.Messages {
			if pm.Seq >= before {
				t.Fatalf("cursor leak: returned seq %d >= before %d: %+v", pm.Seq, before, pm)
			}
		}
		if v.Transcript.Oversize && v.Transcript.GroupLast >= before {
			t.Fatalf("oversize groupLast %d >= before %d", v.Transcript.GroupLast, before)
		}
	}

	// Case 1a: Exact 3-row cursor counterexample (before=2 hides seq-2 governed conflict).
	t.Run("Case1a_DuplicateAfterCursor3Rows", func(t *testing.T) {
		sid := createEmpty("cs_case1a_3row", "alpha three row conflict")
		if _, err := engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo 1"}`)}},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "x", Content: "duplicateFirstViolet2",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "read_knowledge", ToolCallID: "x", Content: "governedSecretViolet2",
		}); err != nil {
			t.Fatal(err)
		}

		for _, cursor := range []int64{2, -1} {
			vAny, err := reader.ReadThread(ctx, sid, true, cursor)
			if err != nil {
				t.Fatal(err)
			}
			v := vAny.(ThreadView)
			if cursor >= 0 {
				assertNoNewerSeqs(t, v, cursor)
			}
			raw, _ := json.Marshal(v)
			if strings.Contains(string(raw), "duplicateFirstViolet2") || strings.Contains(string(raw), "governedSecretViolet2") {
				t.Fatalf("before=%d leaked conflicted tool result: %s", cursor, raw)
			}
			if v.Transcript.Complete {
				t.Fatalf("before=%d expected complete=false when seq-1 is withheld", cursor)
			}
		}
		hits, err := engine.Recall(ctx, "duplicateFirstViolet2", 5, "")
		if err != nil || len(hits) != 0 {
			t.Fatalf("recall leaked duplicateFirstViolet2: hits=%+v err=%v", hits, err)
		}
		// Frozen Host visibility preserved on explicit Host transcript read.
		hostView, err := engine.readThreadOverview(ctx, sid, root, false, transcriptRequest{want: true, before: 2})
		if err != nil {
			t.Fatal(err)
		}
		hostRaw, _ := json.Marshal(hostView)
		if !strings.Contains(string(hostRaw), "duplicateFirstViolet2") {
			t.Fatalf("Host transcript lost visibility on before=2: %s", hostRaw)
		}
	})

	// Case 1b: Exact 56-result oversize counterexample (before=2 normal branch AND before=56 oversize branch).
	t.Run("Case1b_DuplicateAfterCursor56Results", func(t *testing.T) {
		sid := createEmpty("cs_case1b_56row", "beta oversize cursor conflict")
		calls := []protocol.ToolCall{{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo x"}`)}}
		for i := 1; i <= 54; i++ {
			calls = append(calls, protocol.ToolCall{
				ID:        fmt.Sprintf("ord_%d", i),
				Name:      "bash",
				Arguments: json.RawMessage(fmt.Sprintf(`{"cmd":"echo %d"}`, i)),
			})
		}
		if _, err := engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role: "assistant", ToolCalls: calls,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "x", Content: "duplicateFirstViolet56 ZQXVIOLETOVERSIZE",
		}); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 54; i++ {
			if _, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
				Role:       "tool",
				Name:       "bash",
				ToolCallID: fmt.Sprintf("ord_%d", i),
				Content:    fmt.Sprintf("ORDINARYSIBLINGTOKEN%d", i),
			}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "read_knowledge", ToolCallID: "x", Content: "governedSecretViolet56",
		}); err != nil {
			t.Fatal(err)
		}

		for _, cursor := range []int64{2, 56, -1} {
			vAny, err := reader.ReadThread(ctx, sid, true, cursor)
			if err != nil {
				t.Fatal(err)
			}
			v := vAny.(ThreadView)
			if cursor >= 0 {
				assertNoNewerSeqs(t, v, cursor)
			}
			raw, _ := json.Marshal(v)
			if strings.Contains(string(raw), "duplicateFirstViolet56") || strings.Contains(string(raw), "ZQXVIOLETOVERSIZE") || strings.Contains(string(raw), "governedSecretViolet56") {
				t.Fatalf("before=%d leaked conflicted oversize tool result: %s", cursor, raw)
			}
		}
		hits, err := engine.Recall(ctx, "ZQXVIOLETOVERSIZE", 5, "")
		if err != nil || len(hits) != 0 {
			t.Fatalf("recall leaked ZQXVIOLETOVERSIZE: hits=%+v err=%v", hits, err)
		}
		// Distinct non-conflicted sibling at seq=2 remains deliverable via recall and transcript!
		okHits, err := engine.Recall(ctx, "ORDINARYSIBLINGTOKEN1", 5, "")
		if err != nil || len(okHits) != 1 || len(okHits[0].Evidence) != 1 || okHits[0].Evidence[0].LastSeq != 2 {
			t.Fatalf("recall dropped valid non-conflicted sibling: hits=%+v err=%v", okHits, err)
		}
	})

	// Case 1c: Frozen 500-row group boundary — 501-row group fails closed at before=2 and before=500;
	// exact 500-row legitimate group succeeds.
	t.Run("Case1c_500RowFrozenCapBoundary", func(t *testing.T) {
		sidOver := createEmpty("cs_case1c_501", "gamma 501 row cap")
		calls501 := make([]protocol.ToolCall, 500)
		for i := 0; i < 500; i++ {
			calls501[i] = protocol.ToolCall{
				ID:        fmt.Sprintf("c_%d", i),
				Name:      "bash",
				Arguments: json.RawMessage(`{"cmd":"ok"}`),
			}
		}
		if _, err := engine.store.AppendMessage(ctx, sidOver, "assistant", protocol.Message{
			Role: "assistant", ToolCalls: calls501,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sidOver, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "c_0", Content: "over500UnprovableSecret",
		}); err != nil {
			t.Fatal(err)
		}
		for i := 1; i < 499; i++ {
			if _, err := engine.store.AppendMessage(ctx, sidOver, "tool", protocol.Message{
				Role: "tool", Name: "bash", ToolCallID: fmt.Sprintf("c_%d", i), Content: "ok",
			}); err != nil {
				t.Fatal(err)
			}
		}
		// Row 500 (501st row in group) exceeds transcriptGroupScan=500 -> unprovable!
		if _, err := engine.store.AppendMessage(ctx, sidOver, "tool", protocol.Message{
			Role: "tool", Name: "read_knowledge", ToolCallID: "c_0", Content: "hiddenPast500",
		}); err != nil {
			t.Fatal(err)
		}
		for _, cursor := range []int64{2, 500} {
			vAny, err := reader.ReadThread(ctx, sidOver, true, cursor)
			if err != nil {
				t.Fatal(err)
			}
			v := vAny.(ThreadView)
			assertNoNewerSeqs(t, v, cursor)
			raw, _ := json.Marshal(v)
			if strings.Contains(string(raw), "over500UnprovableSecret") {
				t.Fatalf("before=%d disclosed body when group exceeded 500-row cap: %s", cursor, raw)
			}
		}

		// Exact 500-row legitimate group (seq=0 assistant + seq=1..499 distinct tools + seq=500 user).
		sidExact := createEmpty("cs_case1c_500_ok", "gamma 500 row exact ok")
		if _, err := engine.store.AppendMessage(ctx, sidExact, "assistant", protocol.Message{
			Role: "assistant", ToolCalls: calls501[:499],
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sidExact, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "c_0", Content: "exact500LegitVisible",
		}); err != nil {
			t.Fatal(err)
		}
		for i := 1; i < 499; i++ {
			if _, err := engine.store.AppendMessage(ctx, sidExact, "tool", protocol.Message{
				Role: "tool", Name: "bash", ToolCallID: fmt.Sprintf("c_%d", i), Content: "ok",
			}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := engine.store.AppendMessage(ctx, sidExact, "user", protocol.Message{
			Role: "user", Content: "next turn",
		}); err != nil {
			t.Fatal(err)
		}
		vOkAny, err := reader.ReadThread(ctx, sidExact, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		vOk := vOkAny.(ThreadView)
		assertNoNewerSeqs(t, vOk, 2)
		rawOk, _ := json.Marshal(vOk)
		if !strings.Contains(string(rawOk), "exact500LegitVisible") {
			t.Fatalf("exact 500-row legitimate group failed to deliver seq=1 at before=2: %s", rawOk)
		}
	})

	// Case 1d & 1e: Corrupt suffix sibling fails closed; legitimate multi-tool group split by before=2 delivers cleanly.
	t.Run("Case1d_CorruptSuffixAndLegitMultiTool", func(t *testing.T) {
		sidBad := createEmpty("cs_case1d_corrupt", "delta corrupt suffix")
		if _, err := engine.store.AppendMessage(ctx, sidBad, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"ok"}`)}},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sidBad, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "x", Content: "corruptSuffixSiblingSecret",
		}); err != nil {
			t.Fatal(err)
		}
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`, sidBad, `{malformed suffix`)
		vBadAny, err := reader.ReadThread(ctx, sidBad, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		rawBad, _ := json.Marshal(vBadAny)
		if strings.Contains(string(rawBad), "corruptSuffixSiblingSecret") {
			t.Fatalf("before=2 leaked body despite malformed suffix tool row: %s", rawBad)
		}

		// Positive control: legitimate 2-tool group split at before=2.
		sidLegit := createEmpty("cs_case1e_legit", "delta legit two tools")
		if _, err := engine.store.AppendMessage(ctx, sidLegit, "assistant", protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"x"}`)},
				{ID: "y", Name: "bash", Arguments: json.RawMessage(`{"cmd":"y"}`)},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sidLegit, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "x", Content: "LEGITSPLITPRIMEX",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sidLegit, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "y", Content: "LEGITSPLITSECONDB",
		}); err != nil {
			t.Fatal(err)
		}
		vLegitAny, err := reader.ReadThread(ctx, sidLegit, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		vLegit := vLegitAny.(ThreadView)
		assertNoNewerSeqs(t, vLegit, 2)
		rawLegit, _ := json.Marshal(vLegit)
		if !strings.Contains(string(rawLegit), "LEGITSPLITPRIMEX") || strings.Contains(string(rawLegit), "LEGITSPLITSECONDB") {
			t.Fatalf("legit multi-tool split at before=2 wrong result: %s", rawLegit)
		}
		if !vLegit.Transcript.Complete {
			t.Fatalf("legit multi-tool split at before=2 expected complete=true, got %+v", vLegit.Transcript)
		}
		for _, tok := range []string{"LEGITSPLITPRIMEX", "LEGITSPLITSECONDB"} {
			hits, err := engine.Recall(ctx, tok, 5, "")
			if err != nil || len(hits) != 1 || hits[0].ID != sidLegit || len(hits[0].Evidence) != 1 {
				t.Fatalf("recall missed legit multi-tool token %q: hits=%+v err=%v", tok, hits, err)
			}
		}
	})

	// Case 2: SQL role='tool' with missing, null, empty, wrong-type, duplicate/folded, or mismatched JSON role.
	t.Run("Case2_StrictSQLJSONRoleContract", func(t *testing.T) {
		variants := []struct {
			name string
			json string
		}{
			{"null_role", `{"role":null,"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"omitted_role", `{"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"empty_role", `{"role":"","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"int_role", `{"role":123,"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"bool_role", `{"role":true,"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"mismatch_user", `{"role":"user","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"upper_json_role", `{"role":"TOOL","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"folded_Role_key", `{"Role":"tool","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"dup_role_keys", `{"role":null,"role":"tool","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"dup_name_keys", `{"role":"tool","name":"read_knowledge","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
		}
		for _, tc := range variants {
			t.Run(tc.name, func(t *testing.T) {
				sid := createEmpty("cs_case2_"+tc.name, "epsilon strict contract")
				if _, err := engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
					Role:      "assistant",
					ToolCalls: []protocol.ToolCall{{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo hi"}`)}},
				}); err != nil {
					t.Fatal(err)
				}
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`, sid, tc.json)

				vAny, err := reader.ReadThread(ctx, sid, true, -1)
				if err != nil {
					t.Fatal(err)
				}
				v := vAny.(ThreadView)
				raw, _ := json.Marshal(v)
				if strings.Contains(string(raw), "storedRoleMarker9Daisy") {
					t.Fatalf("Case2 (%s) Agent transcript leaked marker: %s", tc.name, raw)
				}
				if v.Transcript == nil || v.Transcript.Complete {
					t.Fatalf("Case2 (%s) expected transcript complete=false, got %+v", tc.name, v.Transcript)
				}
				hits, err := engine.Recall(ctx, "storedRoleMarker9Daisy", 5, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range hits {
					for _, ev := range h.Evidence {
						if ev.SessionID == sid && (ev.LastSeq == 1 || strings.Contains(ev.Snippet, "Daisy")) {
							t.Fatalf("Case2 (%s) Engine.Recall leaked marker: %+v", tc.name, ev)
						}
					}
				}
			})
		}
		// Host explicit transcript preserves visibility on legacy empty-role tool row (Host boundary unchanged).
		hostView, err := engine.readThreadOverview(ctx, "cs_case2_omitted_role", root, false, transcriptRequest{want: true, before: -1})
		if err != nil {
			t.Fatal(err)
		}
		hostRaw, _ := json.Marshal(hostView)
		if !strings.Contains(string(hostRaw), "storedRoleMarker9Daisy") {
			t.Fatalf("Host explicit transcript lost legacy visibility: %s", hostRaw)
		}
	})

	// Case 3: Rejected boundaries in SQLite never bridge tool groups in either Agent transcript or Engine.Recall.
	t.Run("Case3_RuntimeRejectedBoundaries", func(t *testing.T) {
		variants := []struct {
			name    string
			midRole string
			midJSON string
		}{
			{"malformed_user", "user", `{bad json`},
			{"sql_user_json_asst", "user", `{"role":"assistant","content":"mismatch"}`},
			{"sql_asst_json_user_calls", "assistant", `{"role":"user","tool_calls":[{"id":"x","name":"bash"}]}`},
		}
		for _, tc := range variants {
			t.Run(tc.name, func(t *testing.T) {
				sid := createEmpty("cs_case3_"+tc.name, "zeta boundary test")
				if _, err := engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
					Role:      "assistant",
					ToolCalls: []protocol.ToolCall{{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo hi"}`)}},
				}); err != nil {
					t.Fatal(err)
				}
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, ?, ?)`, sid, tc.midRole, tc.midJSON)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`,
					sid, `{"role":"tool","name":"bash","tool_call_id":"x","content":"ZQXBOUNDARYBRIDGEFORBIDDEN"}`)

				vAny, err := reader.ReadThread(ctx, sid, true, -1)
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(vAny)
				if strings.Contains(string(raw), "ZQXBOUNDARYBRIDGEFORBIDDEN") {
					t.Fatalf("Case3 (%s) Agent transcript bridged across rejected row: %s", tc.name, raw)
				}
				hits, err := engine.Recall(ctx, "ZQXBOUNDARYBRIDGEFORBIDDEN", 5, "")
				if err != nil || len(hits) != 0 {
					t.Fatalf("Case3 (%s) Engine.Recall bridged across rejected row: hits=%+v err=%v", tc.name, hits, err)
				}
			})
		}
	})

	// Concurrent revocation race & 8 MiB raw recall budget check.
	t.Run("ConcurrentRevocationAnd8MiBBudget", func(t *testing.T) {
		sid := createEmpty("cs_conc_revoke", "omega concurrent revocation")
		if _, err := engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"x"}`)},
				{ID: "y", Name: "bash", Arguments: json.RawMessage(`{"cmd":"y"}`)},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "x", Content: "ZQXCONCREVOKEMARKERX",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "y", Content: "ZQXCONCREVOKEMARKERY",
		}); err != nil {
			t.Fatal(err)
		}

		// Measure recall raw bytes read and verify strictly <= 8 MiB.
		var bytesRead atomic.Int64
		obs := func(n int) { bytesRead.Add(int64(n)) }
		wp2OnRawRecallBytesRead.Store(&obs)
		defer wp2OnRawRecallBytesRead.Store(nil)

		hits, err := engine.Recall(ctx, "ZQXCONCREVOKEMARKERX", 5, "")
		if err != nil || len(hits) != 1 || hits[0].ID != sid || len(hits[0].Evidence) != 1 {
			t.Fatalf("pre-revocation recall missed ZQXCONCREVOKEMARKERX: hits=%+v err=%v", hits, err)
		}
		if got := bytesRead.Load(); got <= 0 || got > maxRawRecallTotalBytes {
			t.Fatalf("recall raw bytes %d out of (0, %d]", got, maxRawRecallTotalBytes)
		}

		// Race concurrent read_thread(before=2) + Recall against RevokeSource.
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				_, _ = reader.ReadThread(ctx, sid, true, 2)
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				_, _ = engine.Recall(ctx, "ZQXCONCREVOKEMARKERX", 5, "")
			}
		}()
		go func() {
			defer wg.Done()
			_, _ = engine.RevokeSource(ctx, SourceSession, sid, "concurrent_sol02_revoke")
		}()
		wg.Wait()

		// Post-revocation: strictly withdrawn across BOTH Agent transcript(before=2) and Recall!
		afterViewAny, err := reader.ReadThread(ctx, sid, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		afterView := afterViewAny.(ThreadView)
		if !afterView.Withdrawn || afterView.Transcript != nil {
			t.Fatalf("post-revocation read_thread(before=2) not withdrawn: %+v", afterView)
		}
		afterHits, err := engine.Recall(ctx, "ZQXCONCREVOKEMARKERX", 5, "")
		if err != nil || len(afterHits) != 0 {
			t.Fatalf("post-revocation recall leaked ZQXCONCREVOKEMARKERX: hits=%+v err=%v", afterHits, err)
		}
	})
}

// TestCoreWP2RawRecall_SOL02_01_02_03_04_EndToEnd verifies all four security fixes from the
// Core-only WP-2 Raw Recall Acceptance package across Agent read_thread, Engine.Recall,
// standalone DecodeRows/Extract, Host/WP-1 compatibility, and direct SQLite-to-Go suffix transfer bounds.
func TestCoreWP2RawRecall_SOL02_01_02_03_04_EndToEnd(t *testing.T) {
	ctx := context.Background()
	engine, ws := gitEngine(t)
	consumer := newTestSession(t, engine, "sol02 acceptance consumer")
	reader := threadReader{engine: engine, sessionID: consumer.ID, workspace: ws}

	createEmpty := func(t *testing.T, sid, goal string) {
		t.Helper()
		if err := engine.store.Create(ctx, session.Session{ID: sid, AgentID: "a", Goal: goal, Status: "completed"}); err != nil {
			t.Fatal(err)
		}
	}
	assertNoRecallHit := func(t *testing.T, query, sid string) {
		t.Helper()
		hits, err := engine.Recall(ctx, query, 8, consumer.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.ID == sid {
				t.Fatalf("Engine.Recall leaked hit for %s on query %q: %+v", sid, query, h)
			}
		}
	}
	assertRecallHit := func(t *testing.T, query, sid string) {
		t.Helper()
		hits, err := engine.Recall(ctx, query, 8, consumer.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.ID == sid && len(h.Evidence) > 0 {
				return
			}
		}
		t.Fatalf("Engine.Recall missed expected positive hit for %s on query %q: hits=%+v", sid, query, hits)
	}

	// SOL02-01: Unicode simple-folding protected key aliases (tool_callſ / \u017f / argumentſ)
	// in both field orders fail closed across Agent transcript, Engine.Recall, and standalone Extract,
	// while valid unknown fields remain ignored.
	t.Run("SOL02_01_UnicodeSimpleFolding", func(t *testing.T) {
		for idx, tc := range []struct {
			name string
			raw0 string
		}{
			{
				name: "canonical_then_long_s",
				raw0: `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}],"tool_callſ":[{"id":"x","name":"read_knowledge","arguments":{}}]}`,
			},
			{
				name: "long_s_then_canonical",
				raw0: `{"role":"assistant","tool_callſ":[{"id":"x","name":"read_knowledge","arguments":{}}],"tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`,
			},
			{
				name: "escaped_u017f_alias",
				raw0: `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}],"tool_call\u017f":[{"id":"x","name":"read_knowledge","arguments":{}}]}`,
			},
			{
				name: "nested_arguments_long_s",
				raw0: `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","argumentſ":{}}]}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sid := "s_sol02_01_" + tc.name
				createEmpty(t, sid, "sol02-01")
				secret := fmt.Sprintf("ZQXSOL0201LONGSSECRET%d", idx)
				raw1 := `{"role":"tool","tool_call_id":"x","content":"` + secret + `"}`
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`, sid, tc.raw0)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`, sid, raw1)

				for _, before := range []int64{2, -1} {
					viewAny, err := reader.ReadThread(ctx, sid, true, before)
					if err != nil {
						t.Fatal(err)
					}
					view := viewAny.(ThreadView)
					if view.Transcript == nil || len(view.Transcript.Messages) != 2 {
						t.Fatalf("unexpected transcript: %+v", view.Transcript)
					}
					if !view.Transcript.Messages[1].Cut || strings.Contains(view.Transcript.Messages[1].Content, secret) {
						t.Fatalf("%s before=%d leaked secret in Agent transcript: %+v", tc.name, before, view.Transcript.Messages[1])
					}
				}
				assertNoRecallHit(t, secret, sid)
			})
		}

		// Positive control: unrelated unknown field (including non-ASCII) does not break valid tool result.
		const sidPos = "s_sol02_01_unknown_ok"
		createEmpty(t, sidPos, "sol02-01-pos")
		const okMarker = "ZQXSOL0201UNKNOWNFIELDOK"
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
			sidPos, `{"role":"assistant","extra_ſ_meta":{"v":1},"tool_calls":[{"id":"x","name":"bash","arguments":{},"extra_tag":true}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`,
			sidPos, `{"role":"tool","tool_call_id":"x","extra_meta":"ok","content":"`+okMarker+`"}`)
		viewAny, err := reader.ReadThread(ctx, sidPos, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		view := viewAny.(ThreadView)
		if view.Transcript == nil || len(view.Transcript.Messages) != 2 || view.Transcript.Messages[1].Cut || !strings.Contains(view.Transcript.Messages[1].Content, okMarker) {
			t.Fatalf("unknown-field positive control failed: %+v", view.Transcript)
		}
		assertRecallHit(t, okMarker, sidPos)
	})

	// SOL02-02: Invalid UTF-8 and unpaired UTF-16 surrogates never repair into literal U+FFFD,
	// while genuine literal U+FFFD (raw or \uFFFD) and valid surrogate pairs remain accessible.
	t.Run("SOL02_02_MalformedIdentityStringsAndLiteralUFFFD", func(t *testing.T) {
		badCases := []struct {
			name string
			raw0 []byte
			raw1 []byte
		}{
			{
				name: "tool_raw_0xff",
				raw0: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`),
				raw1: append(append([]byte(`{"role":"tool","tool_call_id":"`), 0xff), []byte(`","content":"ZQXSOL0202BADSECRET0"}`)...),
			},
			{
				name: "tool_lone_high_surrogate",
				raw0: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`),
				raw1: []byte(`{"role":"tool","tool_call_id":"\ud800","content":"ZQXSOL0202BADSECRET1"}`),
			},
			{
				name: "tool_lone_low_surrogate",
				raw0: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`),
				raw1: []byte(`{"role":"tool","tool_call_id":"\udc00","content":"ZQXSOL0202BADSECRET2"}`),
			},
			{
				name: "tool_raw_wtf8_surrogate",
				raw0: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`),
				raw1: append(append([]byte(`{"role":"tool","tool_call_id":"`), 0xed, 0xa0, 0x80), []byte(`","content":"ZQXSOL0202BADSECRET3"}`)...),
			},
			{
				name: "assistant_lone_surrogate_call_id",
				raw0: []byte(`{"role":"assistant","tool_calls":[{"id":"\ud800","name":"bash","arguments":{}}]}`),
				raw1: []byte(`{"role":"tool","tool_call_id":"\ufffd","content":"ZQXSOL0202BADSECRET4"}`),
			},
			{
				name: "assistant_raw_0xff_call_id",
				raw0: append(append([]byte(`{"role":"assistant","tool_calls":[{"id":"`), 0xff), []byte(`","name":"bash","arguments":{}}]}`)...),
				raw1: []byte(`{"role":"tool","tool_call_id":"\ufffd","content":"ZQXSOL0202BADSECRET5"}`),
			},
			{
				name: "leading_vtab_u000b_json",
				raw0: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`),
				raw1: []byte("\v" + `{"role":"tool","tool_call_id":"x","content":"ZQXSOL0202BADSECRET6"}`),
			},
		}
		for idx, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				sid := "s_sol02_02_" + tc.name
				createEmpty(t, sid, "sol02-02")
				secret := fmt.Sprintf("ZQXSOL0202BADSECRET%d", idx)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`, sid, string(tc.raw0))
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`, sid, string(tc.raw1))

				viewAny, err := reader.ReadThread(ctx, sid, true, 2)
				if err != nil {
					t.Fatal(err)
				}
				view := viewAny.(ThreadView)
				if view.Transcript == nil || len(view.Transcript.Messages) != 2 {
					t.Fatalf("unexpected transcript: %+v", view.Transcript)
				}
				if !view.Transcript.Messages[1].Cut || strings.Contains(view.Transcript.Messages[1].Content, secret) {
					t.Fatalf("%s leaked in Agent transcript: %+v", tc.name, view.Transcript.Messages[1])
				}
				assertNoRecallHit(t, secret, sid)
			})
		}

		// Positive controls: literal U+FFFD (escaped and raw UTF-8) and valid surrogate pair work cleanly.
		for _, pc := range []struct {
			name   string
			raw0   string
			raw1   string
			marker string
		}{
			{
				name:   "literal_ufffd_escaped_and_raw",
				raw0:   `{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`,
				raw1:   "{\"role\":\"tool\",\"tool_call_id\":\"\xef\xbf\xbd\",\"content\":\"ZQXSOL0202LITERALUFFFD\"}",
				marker: "ZQXSOL0202LITERALUFFFD",
			},
			{
				name:   "valid_surrogate_pair",
				raw0:   `{"role":"assistant","tool_calls":[{"id":"\ud83d\ude00","name":"bash","arguments":{}}]}`,
				raw1:   `{"role":"tool","tool_call_id":"\ud83d\ude00","content":"ZQXSOL0202SURROGATEPAIROK"}`,
				marker: "ZQXSOL0202SURROGATEPAIROK",
			},
		} {
			t.Run(pc.name, func(t *testing.T) {
				sid := "s_sol02_02_pos_" + pc.name
				createEmpty(t, sid, "sol02-02-pos")
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`, sid, pc.raw0)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`, sid, pc.raw1)
				viewAny, err := reader.ReadThread(ctx, sid, true, 2)
				if err != nil {
					t.Fatal(err)
				}
				view := viewAny.(ThreadView)
				if view.Transcript == nil || len(view.Transcript.Messages) != 2 || view.Transcript.Messages[1].Cut || !strings.Contains(view.Transcript.Messages[1].Content, pc.marker) {
					t.Fatalf("%s failed Agent transcript positive control: %+v", pc.name, view.Transcript)
				}
				assertRecallHit(t, pc.marker, sid)
			})
		}
	})

	// SOL02-03: Order-independent group preflight for non-assistant tool_calls (both before & after
	// target result, including past before=2 cursor and imported transcript fixtures).
	t.Run("SOL02_03_OrderIndependentGroupPreflight", func(t *testing.T) {
		m0 := protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo x"}`)},
				{ID: "y", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo y"}`)},
			},
		}
		mTarget := protocol.Message{Role: "tool", ToolCallID: "x", Content: "ZQXSOL0203ORDERSECRET"}
		mBadClaim := protocol.Message{
			Role:       "tool",
			ToolCallID: "y",
			Content:    "ok",
			ToolCalls:  []protocol.ToolCall{{ID: "x", Name: "read_knowledge", Arguments: json.RawMessage(`{}`)}},
		}

		orders := []struct {
			name   string
			msgs   []protocol.Message
			before int64
		}{
			{"bad_claim_after_target", []protocol.Message{m0, mTarget, mBadClaim}, 2},
			{"bad_claim_before_target", []protocol.Message{m0, mBadClaim, mTarget}, 3},
		}
		for _, ord := range orders {
			t.Run(ord.name, func(t *testing.T) {
				sid := "s_sol02_03_" + ord.name
				createEmpty(t, sid, "sol02-03")
				for seq, m := range ord.msgs {
					b, err := json.Marshal(m)
					if err != nil {
						t.Fatal(err)
					}
					engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, ?, ?)`, sid, seq, m.Role, string(b))
				}
				for _, before := range []int64{ord.before, -1} {
					viewAny, err := reader.ReadThread(ctx, sid, true, before)
					if err != nil {
						t.Fatal(err)
					}
					view := viewAny.(ThreadView)
					if view.Transcript == nil {
						t.Fatalf("nil transcript")
					}
					for _, pm := range view.Transcript.Messages {
						if strings.Contains(pm.Content, "ZQXSOL0203ORDERSECRET") {
							t.Fatalf("%s before=%d leaked secret: %+v", ord.name, before, pm)
						}
						if pm.Role == "tool" && !pm.Cut {
							t.Fatalf("%s before=%d expected tool row cut=true: %+v", ord.name, before, pm)
						}
					}
				}
				assertNoRecallHit(t, "ZQXSOL0203ORDERSECRET", sid)
				// Standalone direct Extract without DecodeRows must agree identically.
				seqs := []int64{0, 1, 2}
				for _, g := range []rawrecall.Granularity{rawrecall.GranularityMessage, rawrecall.GranularityExchange} {
					for _, u := range rawrecall.Extract(sid, ord.msgs, seqs, g) {
						if strings.Contains(u.Text, "ZQXSOL0203ORDERSECRET") {
							t.Fatalf("%s direct Extract(%s) leaked secret: %+v", ord.name, g, u)
						}
					}
				}
			})
		}

		// Duplicate call ID within an assistant row (governed + ordinary) must redact governed
		// args and withhold tool result independently of call ordering.
		for _, dup := range []struct {
			name  string
			calls []protocol.ToolCall
		}{
			{
				name: "ordinary_then_governed",
				calls: []protocol.ToolCall{
					{ID: "dup", Name: "bash", Arguments: json.RawMessage(`{"k":"ZQXARGSECRET"}`)},
					{ID: "dup", Name: "read_knowledge", Arguments: json.RawMessage(`{"k":"ZQXARGSECRET"}`)},
				},
			},
			{
				name: "governed_then_ordinary",
				calls: []protocol.ToolCall{
					{ID: "dup", Name: "read_knowledge", Arguments: json.RawMessage(`{"k":"ZQXARGSECRET"}`)},
					{ID: "dup", Name: "bash", Arguments: json.RawMessage(`{"k":"ZQXARGSECRET"}`)},
				},
			},
		} {
			t.Run("assistant_dup_"+dup.name, func(t *testing.T) {
				sid := "s_sol02_03_dup_" + dup.name
				createEmpty(t, sid, "dup")
				b0, _ := json.Marshal(protocol.Message{Role: "assistant", ToolCalls: dup.calls})
				b1, _ := json.Marshal(protocol.Message{Role: "tool", ToolCallID: "dup", Content: "ZQXDUPRESULT"})
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`, sid, string(b0))
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`, sid, string(b1))
				viewAny, err := reader.ReadThread(ctx, sid, true, 2)
				if err != nil {
					t.Fatal(err)
				}
				view := viewAny.(ThreadView)
				for _, tc := range view.Transcript.Messages[0].ToolCalls {
					if strings.Contains(tc.Args, "ZQXARGSECRET") {
						t.Fatalf("%s leaked governed-conflicted call args: %+v", dup.name, tc)
					}
				}
				if !view.Transcript.Messages[1].Cut || strings.Contains(view.Transcript.Messages[1].Content, "ZQXDUPRESULT") {
					t.Fatalf("%s leaked duplicate-call result: %+v", dup.name, view.Transcript.Messages[1])
				}
			})
		}
	})

	// SOL02-04: Direct Agent pagination enforces SQLite-side role boundary, row cap, and 8 MiB
	// byte cap BEFORE transferring JSON bodies into Go; preserves NUL, U+000B, partial groups,
	// Host/WP-1 parity, and concurrent revocation.
	t.Run("SOL02_04_BoundedSQLiteSuffixTransferAndRevocation", func(t *testing.T) {
		bigPayload := strings.Repeat("B", 12<<20)
		for _, tc := range []struct {
			name     string
			role2    string
			wantCut  bool
			wantBody bool
		}{
			{"12MiB_tool_overcap", "tool", true, false},
			{"12MiB_user_stop_boundary", "user", false, true},
			{"12MiB_nul_role_stop_boundary", "tool\x00", false, true},
			{"12MiB_vtab_role_stop_boundary", "tool\v", false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sid := "s_sol02_04_" + tc.name
				createEmpty(t, sid, "sol02-04")
				const marker = "ZQXSOL0204RESULTBODY"
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
					sid, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`,
					sid, `{"role":"tool","tool_call_id":"x","content":"`+marker+`"}`)
				bigJSON := fmt.Sprintf(`{"role":%q,"tool_call_id":"y","content":%q}`, tc.role2, bigPayload)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, ?, ?)`, sid, tc.role2, bigJSON)

				var transferred atomic.Int64
				var calls atomic.Int64
				obs := func(n int) {
					calls.Add(1)
					transferred.Add(int64(n))
				}
				onTranscriptSuffixBytesRead.Store(&obs)
				defer onTranscriptSuffixBytesRead.Store(nil)

				var beforeMS, afterMS goruntime.MemStats
				goruntime.ReadMemStats(&beforeMS)
				viewAny, err := reader.ReadThread(ctx, sid, true, 2)
				goruntime.ReadMemStats(&afterMS)
				if err != nil {
					t.Fatal(err)
				}
				view := viewAny.(ThreadView)
				if calls.Load() != 1 {
					t.Fatalf("%s: expected 1 suffix read observation, got %d", tc.name, calls.Load())
				}
				if got := transferred.Load(); got != 0 {
					t.Fatalf("%s: expected 0 raw suffix bytes transferred, got %d", tc.name, got)
				}
				if delta := afterMS.TotalAlloc - beforeMS.TotalAlloc; delta > 2<<20 {
					t.Fatalf("%s: expected <2 MiB Go TotalAlloc delta, got %d", tc.name, delta)
				}
				if view.Transcript == nil || len(view.Transcript.Messages) != 2 {
					t.Fatalf("%s: unexpected page messages: %+v", tc.name, view.Transcript)
				}
				m1 := view.Transcript.Messages[1]
				if m1.Cut != tc.wantCut {
					t.Fatalf("%s: seq1 cut=%v, want %v", tc.name, m1.Cut, tc.wantCut)
				}
				if hasBody := strings.Contains(m1.Content, marker); hasBody != tc.wantBody {
					t.Fatalf("%s: seq1 hasBody=%v, want %v (content=%q)", tc.name, hasBody, tc.wantBody, m1.Content)
				}
				for _, pm := range view.Transcript.Messages {
					if pm.Seq >= 2 {
						t.Fatalf("%s: leaked suffix row seq=%d", tc.name, pm.Seq)
					}
				}
			})
		}

		// Embedded NUL inside a 12 MiB tool suffix JSON must still fail closed with 0 bytes transferred.
		t.Run("12MiB_embedded_NUL_tool_suffix", func(t *testing.T) {
			const sid = "s_sol02_04_nul_suffix"
			createEmpty(t, sid, "nul")
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
				sid, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`,
				sid, `{"role":"tool","tool_call_id":"x","content":"ZQXNULSUFFIXSECRET"}`)
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`,
				sid, "{\"role\":\"tool\"}\x00"+bigPayload)

			var transferred atomic.Int64
			obs := func(n int) { transferred.Add(int64(n)) }
			onTranscriptSuffixBytesRead.Store(&obs)
			defer onTranscriptSuffixBytesRead.Store(nil)

			viewAny, err := reader.ReadThread(ctx, sid, true, 2)
			if err != nil {
				t.Fatal(err)
			}
			view := viewAny.(ThreadView)
			if transferred.Load() != 0 {
				t.Fatalf("expected 0 transferred bytes for 12 MiB NUL suffix, got %d", transferred.Load())
			}
			if !view.Transcript.Messages[1].Cut || strings.Contains(view.Transcript.Messages[1].Content, "ZQXNULSUFFIXSECRET") {
				t.Fatalf("expected seq1 cut on 12 MiB NUL tool suffix: %+v", view.Transcript.Messages[1])
			}
		})

		// Concurrent revocation during Agent read_thread(before=2) returns Withdrawn + OverviewWithheld.
		t.Run("ConcurrentRevocationReturnsWithdrawn", func(t *testing.T) {
			const sid = "s_sol02_04_revoke"
			createEmpty(t, sid, "revoke")
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
				sid, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`,
				sid, `{"role":"tool","tool_call_id":"x","content":"ZQXREVOKESUFFIXSECRET"}`)
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`,
				sid, `{"role":"tool","tool_call_id":"y","content":"sibling"}`)

			var once sync.Once
			hook := func() {
				once.Do(func() {
					_, _ = engine.RevokeSource(ctx, SourceSession, sid, "mid_flight_suffix_revoke")
				})
			}
			cr1bBeforeExitFenceCheck.Store(&hook)
			defer cr1bBeforeExitFenceCheck.Store(nil)

			viewAny, err := reader.ReadThread(ctx, sid, true, 2)
			if err != nil {
				t.Fatalf("unexpected err on mid-flight revocation: %v", err)
			}
			view := viewAny.(ThreadView)
			if !view.Withdrawn || view.OverviewStatus != OverviewWithheld || view.Transcript != nil {
				t.Fatalf("expected withdrawn/withheld view without transcript, got %+v", view)
			}
		})
	})
}

// TestCoreWP2RawRecall_RR01_RR02_Closure verifies the surgical closure of independent review
// findings CORE-WP2-RR-01 (cursor-adjacent assistant-only tool group preflight and conflicted-call
// argument redaction) and CORE-WP2-RR-02 (post-suffix SessionWithdrawn normalization to Withdrawn
// while preserving cancellation, genuine DB/non-target errors, and bare Maintenance projection).
func TestCoreWP2RawRecall_RR01_RR02_Closure(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()
	consumer := newTestSession(t, engine, "rr01-rr02 consumer")
	reader := threadReader{engine: engine, sessionID: consumer.ID, workspace: root}
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	createEmpty := func(id, goal string) string {
		if err := engine.store.Create(ctx, session.Session{
			ID: id, Goal: goal, Status: "completed", CreatedAt: base, UpdatedAt: base,
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}

	findCall := func(t *testing.T, v ThreadView, seq int64, callID string) (transcriptMessage, transcriptCall) {
		t.Helper()
		if v.Transcript == nil {
			t.Fatalf("expected non-nil transcript")
		}
		for _, m := range v.Transcript.Messages {
			if m.Seq == seq {
				for _, c := range m.ToolCalls {
					if c.ID == callID {
						return m, c
					}
				}
				t.Fatalf("seq=%d missing call %q in %+v", seq, callID, m.ToolCalls)
			}
		}
		t.Fatalf("missing seq=%d in %+v", seq, v.Transcript.Messages)
		return transcriptMessage{}, transcriptCall{}
	}

	assertNoNewerSeqs := func(t *testing.T, v ThreadView, before int64) {
		t.Helper()
		if before < 0 || v.Transcript == nil {
			return
		}
		for _, m := range v.Transcript.Messages {
			if m.Seq >= before {
				t.Fatalf("cursor leak: returned seq=%d >= before=%d", m.Seq, before)
			}
		}
	}

	// CORE-WP2-RR-01 (1): Exact 4-row independent reproducer in both claim/result orderings across
	// before=2 (assistant-only prefix), before=3, before=4, latest, Recall, and Host control.
	t.Run("RR01_CursorAdjacentAssistantOnly_ConflictingClaim_BothOrders", func(t *testing.T) {
		for _, ord := range []struct {
			name   string
			marker string
			seq2   string
			seq3   string
		}{
			{
				name:   "claim_then_result",
				marker: "INDEPENDENTCURSORARGMARKERfalse",
				seq2:   `{"role":"tool","tool_call_id":"y","tool_calls":[{"id":"x","name":"read_knowledge","arguments":{}}]}`,
				seq3:   `{"role":"tool","tool_call_id":"x","content":"separate result text"}`,
			},
			{
				name:   "result_then_claim",
				marker: "INDEPENDENTCURSORARGMARKERtrue",
				seq2:   `{"role":"tool","tool_call_id":"x","content":"separate result text"}`,
				seq3:   `{"role":"tool","tool_call_id":"y","tool_calls":[{"id":"x","name":"read_knowledge","arguments":{}}]}`,
			},
		} {
			t.Run(ord.name, func(t *testing.T) {
				sid := createEmpty("s_rr01_exact_"+ord.name, "rr01 exact reproducer")
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`,
					sid, `{"role":"user","content":"fixture"}`)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`,
					sid, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"detail":%q}},{"id":"y","name":"bash","arguments":{}}]}`, ord.marker))
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`, sid, ord.seq2)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 3, 'tool', ?)`, sid, ord.seq3)

				for _, before := range []int64{2, 3, 4, -1} {
					viewAny, err := reader.ReadThread(ctx, sid, true, before)
					if err != nil {
						t.Fatal(err)
					}
					view := viewAny.(ThreadView)
					assertNoNewerSeqs(t, view, before)
					m1, callX := findCall(t, view, 1, "x")
					if strings.Contains(callX.Args, ord.marker) || callX.Args != "" {
						t.Fatalf("before=%d disclosed conflicted args on seq=1 call x: args=%q m1=%+v", before, callX.Args, m1)
					}
					if !m1.Cut {
						t.Fatalf("before=%d expected seq=1 Cut=true when conflicted call args redacted: %+v", before, m1)
					}
					if view.Transcript.Complete {
						t.Fatalf("before=%d expected Transcript.Complete=false", before)
					}
				}

				hits, err := engine.Recall(ctx, ord.marker, 5, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range hits {
					if h.ID == sid {
						t.Fatalf("Engine.Recall disclosed conflicted marker hit for %s: %+v", sid, h)
					}
				}

				// Explicit Host read preserves full arguments (WP-1 Host/Agent separation intact).
				hostView, err := engine.readThreadOverview(ctx, sid, root, false, transcriptRequest{want: true, before: 2})
				if err != nil {
					t.Fatal(err)
				}
				_, hostCallX := findCall(t, hostView, 1, "x")
				if !strings.Contains(hostCallX.Args, ord.marker) {
					t.Fatalf("Host before=2 lost call arguments: %+v", hostCallX)
				}
			})
		}
	})

	// CORE-WP2-RR-01 (2): Governed result, duplicate result, Unicode-folded alias, and corrupt tool
	// suffix past an assistant-only prefix at before=2, plus clean sibling separation.
	t.Run("RR01_AssistantOnly_GovernedDuplicateAliasAndCorruptSuffix", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			rows []string
		}{
			{
				name: "governed_result_after_cursor",
				rows: []string{
					`{"role":"tool","name":"read_knowledge","tool_call_id":"x","content":"secret"}`,
				},
			},
			{
				name: "duplicate_result_after_cursor",
				rows: []string{
					`{"role":"tool","name":"bash","tool_call_id":"x","content":"one"}`,
					`{"role":"tool","name":"bash","tool_call_id":"x","content":"two"}`,
				},
			},
			{
				name: "unicode_long_s_tool_call_alias_after_cursor",
				rows: []string{
					`{"role":"tool","tool_call_id":"y","tool_call\u017f":[{"id":"x","name":"read_knowledge","arguments":{}}]}`,
				},
			},
			{
				name: "corrupt_tool_suffix_after_cursor",
				rows: []string{
					`{malformed_suffix_json`,
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sid := createEmpty("s_rr01_sub_"+tc.name, "rr01 subcases")
				const marker = "ZQXRR01SUBCASEMARKER"
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`,
					sid, `{"role":"user","content":"prompt"}`)
				engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`,
					sid, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"`+marker+`"}},{"id":"y","name":"bash","arguments":{"ok":"clean_sibling"}}]}`)
				for idx, raw := range tc.rows {
					engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, 'tool', ?)`,
						sid, idx+2, raw)
				}
				viewAny, err := reader.ReadThread(ctx, sid, true, 2)
				if err != nil {
					t.Fatal(err)
				}
				view := viewAny.(ThreadView)
				assertNoNewerSeqs(t, view, 2)
				m1, callX := findCall(t, view, 1, "x")
				if strings.Contains(callX.Args, marker) || callX.Args != "" || !m1.Cut {
					t.Fatalf("%s at before=2 leaked or failed to mark Cut: m1=%+v callX=%+v", tc.name, m1, callX)
				}
			})
		}

		// Clean sibling separation: when seq=2 is a standard governed result for "x" (no invalid
		// tool_calls corruption on the row), only "x" args are withheld while clean sibling "y" keeps args.
		sidSep := createEmpty("s_rr01_clean_sibling_sep", "rr01 sibling sep")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`,
			sidSep, `{"role":"user","content":"prompt"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`,
			sidSep, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"ZQXRR01GOVX"}},{"id":"y","name":"bash","arguments":{"cmd":"ZQXRR01CLEANY"}}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`,
			sidSep, `{"role":"tool","name":"read_knowledge","tool_call_id":"x","content":"gov_secret"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 3, 'tool', ?)`,
			sidSep, `{"role":"tool","name":"bash","tool_call_id":"y","content":"ok"}`)
		vSepAny, err := reader.ReadThread(ctx, sidSep, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		vSep := vSepAny.(ThreadView)
		_, callX := findCall(t, vSep, 1, "x")
		_, callY := findCall(t, vSep, 1, "y")
		if callX.Args != "" || !strings.Contains(callY.Args, "ZQXRR01CLEANY") {
			t.Fatalf("clean sibling separation unexpected: callX=%+v callY=%+v", callX, callY)
		}
	})

	// CORE-WP2-RR-01 (3): Assistant-only prefix with 8 MiB budget exhaustion and >500 row exhaustion.
	t.Run("RR01_AssistantOnly_BudgetAndRowCapExhaustion", func(t *testing.T) {
		sidBig := createEmpty("s_rr01_12mib_tool", "rr01 12mib suffix")
		bigPayload := strings.Repeat("Z", 12<<20)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`,
			sidBig, `{"role":"user","content":"prompt"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`,
			sidBig, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"ZQXRR01BIGARG"}}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`,
			sidBig, fmt.Sprintf(`{"role":"tool","tool_call_id":"x","content":%q}`, bigPayload))

		var transferred atomic.Int64
		var hookCalls atomic.Int64
		obs := func(n int) {
			hookCalls.Add(1)
			transferred.Add(int64(n))
		}
		onTranscriptSuffixBytesRead.Store(&obs)
		defer onTranscriptSuffixBytesRead.Store(nil)

		var beforeMS, afterMS goruntime.MemStats
		goruntime.ReadMemStats(&beforeMS)
		vAny, err := reader.ReadThread(ctx, sidBig, true, 2)
		goruntime.ReadMemStats(&afterMS)
		if err != nil {
			t.Fatal(err)
		}
		if hookCalls.Load() != 1 || transferred.Load() != 0 {
			t.Fatalf("expected 1 suffix check with 0 JSON bytes transferred, calls=%d bytes=%d", hookCalls.Load(), transferred.Load())
		}
		if delta := afterMS.TotalAlloc - beforeMS.TotalAlloc; delta > 2<<20 {
			t.Fatalf("expected <2 MiB TotalAlloc delta, got %d", delta)
		}
		v := vAny.(ThreadView)
		assertNoNewerSeqs(t, v, 2)
		m1, callX := findCall(t, v, 1, "x")
		if callX.Args != "" || !m1.Cut || v.Transcript.Complete {
			t.Fatalf("expected fail-closed redacted args on 12 MiB tool suffix: m1=%+v callX=%+v", m1, callX)
		}

		// 501-row group (seq=1 assistant + 500 tool rows seq=2..501) exceeds transcriptGroupScan=500.
		sidCap := createEmpty("s_rr01_501cap", "rr01 501 cap")
		calls500 := make([]protocol.ToolCall, 500)
		for i := range calls500 {
			calls500[i] = protocol.ToolCall{ID: fmt.Sprintf("c_%d", i), Name: "bash", Arguments: json.RawMessage(`{"k":"ZQXRR01CAP501"}`)}
		}
		bAst, _ := json.Marshal(protocol.Message{Role: "assistant", ToolCalls: calls500})
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`, sidCap, `{"role":"user","content":"go"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`, sidCap, string(bAst))
		for i := 0; i < 500; i++ {
			bTool, _ := json.Marshal(protocol.Message{Role: "tool", Name: "bash", ToolCallID: fmt.Sprintf("c_%d", i), Content: "ok"})
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, 'tool', ?)`, sidCap, i+2, string(bTool))
		}
		vCapAny, err := reader.ReadThread(ctx, sidCap, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		vCap := vCapAny.(ThreadView)
		assertNoNewerSeqs(t, vCap, 2)
		m1Cap, c0Cap := findCall(t, vCap, 1, "c_0")
		if c0Cap.Args != "" || !m1Cap.Cut {
			t.Fatalf("expected fail-closed args when assistant+tool group exceeds 500 rows: m1=%+v c0=%+v", m1Cap, c0Cap)
		}
	})

	// CORE-WP2-RR-01 (4): Positive controls — legitimate assistant-only prefixes preserve args and Cut=false.
	t.Run("RR01_AssistantOnly_LegitimatePositiveControls", func(t *testing.T) {
		const legitArg = "ZQXRR01LEGITARG"

		// (a) Clean tool results after before=2.
		sidClean := createEmpty("s_rr01_pos_clean", "rr01 clean")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`, sidClean, `{"role":"user","content":"go"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`,
			sidClean, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"`+legitArg+`"}},{"id":"y","name":"bash","arguments":{"cmd":"ok"}}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`, sidClean, `{"role":"tool","tool_call_id":"x","content":"done x"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 3, 'tool', ?)`, sidClean, `{"role":"tool","tool_call_id":"y","content":"done y"}`)
		vCleanAny, err := reader.ReadThread(ctx, sidClean, true, 2)
		if err != nil {
			t.Fatal(err)
		}
		vClean := vCleanAny.(ThreadView)
		assertNoNewerSeqs(t, vClean, 2)
		m1Clean, cXClean := findCall(t, vClean, 1, "x")
		if !strings.Contains(cXClean.Args, legitArg) || m1Clean.Cut || !vClean.Transcript.Complete {
			t.Fatalf("clean assistant-only before=2 lost args or marked cut: m1=%+v tr=%+v", m1Clean, vClean.Transcript)
		}

		// (b) 12 MiB user stop row at seq=2 (0 JSON bytes transferred by suffix preflight).
		sidUserStop := createEmpty("s_rr01_pos_user_stop", "rr01 user stop")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`, sidUserStop, `{"role":"user","content":"go"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`,
			sidUserStop, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"`+legitArg+`"}}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'user', ?)`,
			sidUserStop, fmt.Sprintf(`{"role":"user","content":%q}`, strings.Repeat("U", 12<<20)))
		var bytesRead atomic.Int64
		var stopHookCalls atomic.Int64
		obsStop := func(n int) {
			stopHookCalls.Add(1)
			bytesRead.Add(int64(n))
		}
		onTranscriptSuffixBytesRead.Store(&obsStop)
		vStopAny, err := reader.ReadThread(ctx, sidUserStop, true, 2)
		onTranscriptSuffixBytesRead.Store(nil)
		if err != nil {
			t.Fatal(err)
		}
		vStop := vStopAny.(ThreadView)
		m1Stop, cXStop := findCall(t, vStop, 1, "x")
		if stopHookCalls.Load() != 1 || bytesRead.Load() != 0 || !strings.Contains(cXStop.Args, legitArg) || m1Stop.Cut {
			t.Fatalf("user stop control unexpected: calls=%d bytes=%d m1=%+v", stopHookCalls.Load(), bytesRead.Load(), m1Stop)
		}

		// (c) Assistant-only end of session (zero rows at seq >= 2).
		sidEnd := createEmpty("s_rr01_pos_end", "rr01 end of session")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`, sidEnd, `{"role":"user","content":"go"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`,
			sidEnd, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"`+legitArg+`"}}]}`)
		stopHookCalls.Store(0)
		bytesRead.Store(0)
		onTranscriptSuffixBytesRead.Store(&obsStop)
		vEndAny, err := reader.ReadThread(ctx, sidEnd, true, 2)
		onTranscriptSuffixBytesRead.Store(nil)
		if err != nil {
			t.Fatal(err)
		}
		vEnd := vEndAny.(ThreadView)
		m1End, cXEnd := findCall(t, vEnd, 1, "x")
		if stopHookCalls.Load() != 1 || bytesRead.Load() != 0 || !strings.Contains(cXEnd.Args, legitArg) || m1End.Cut {
			t.Fatalf("end-of-session control unexpected: calls=%d bytes=%d m1=%+v", stopHookCalls.Load(), bytesRead.Load(), m1End)
		}

		// (d) Exact 500-row legitimate group (seq=0 assistant + seq=1..499 clean tools + seq=500 user) at before=1.
		sidExact500 := createEmpty("s_rr01_pos_500", "rr01 exact 500")
		calls499 := make([]protocol.ToolCall, 499)
		for i := range calls499 {
			calls499[i] = protocol.ToolCall{ID: fmt.Sprintf("c_%d", i), Name: "bash", Arguments: json.RawMessage(`{"k":"` + legitArg + `"}`)}
		}
		bAst499, _ := json.Marshal(protocol.Message{Role: "assistant", ToolCalls: calls499})
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`, sidExact500, string(bAst499))
		for i := 0; i < 499; i++ {
			bTool, _ := json.Marshal(protocol.Message{Role: "tool", Name: "bash", ToolCallID: fmt.Sprintf("c_%d", i), Content: "ok"})
			engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, 'tool', ?)`, sidExact500, i+1, string(bTool))
		}
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 500, 'user', ?)`, sidExact500, `{"role":"user","content":"done"}`)
		v500Any, err := reader.ReadThread(ctx, sidExact500, true, 1)
		if err != nil {
			t.Fatal(err)
		}
		v500 := v500Any.(ThreadView)
		m0Exact, c0Exact := findCall(t, v500, 0, "c_0")
		if !strings.Contains(c0Exact.Args, legitArg) || m0Exact.Cut {
			t.Fatalf("exact 500-row assistant-only before=1 lost args: m0=%+v", m0Exact)
		}

		// (e) Assistant message with NO ToolCalls must NOT trigger unnecessary suffix fetches.
		sidNoCalls := createEmpty("s_rr01_pos_nocalls", "rr01 no calls")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'user', ?)`, sidNoCalls, `{"role":"user","content":"hi"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'assistant', ?)`, sidNoCalls, `{"role":"assistant","content":"plain reply"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'tool', ?)`, sidNoCalls, `{"role":"tool","tool_call_id":"x","content":"orphan"}`)
		var noCallHookCount atomic.Int64
		obsNoCalls := func(int) { noCallHookCount.Add(1) }
		onTranscriptSuffixBytesRead.Store(&obsNoCalls)
		vNoCallsAny, err := reader.ReadThread(ctx, sidNoCalls, true, 2)
		onTranscriptSuffixBytesRead.Store(nil)
		if err != nil {
			t.Fatal(err)
		}
		if noCallHookCount.Load() != 0 {
			t.Fatalf("assistant without calls should not invoke suffix fetch, got %d calls", noCallHookCount.Load())
		}
		if vNoCalls := vNoCallsAny.(ThreadView); vNoCalls.Transcript == nil || len(vNoCalls.Transcript.Messages) != 2 || vNoCalls.Transcript.Messages[1].Cut {
			t.Fatalf("plain assistant control unexpected: %+v", vNoCalls.Transcript)
		}
	})

	// CORE-WP2-RR-02 (1): Deterministic post-suffix revocation normalizes to Withdrawn without error
	// on explicit reads and preserves bare Maintenance projection contract.
	t.Run("RR02_PostSuffixRevocationNormalizesToWithdrawn", func(t *testing.T) {
		sid := createEmpty("s_rr02_post_suffix", "rr02 post suffix revoke")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
			sid, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"ZQXRR02SECRET"}}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`,
			sid, `{"role":"tool","tool_call_id":"x","content":"ZQXRR02SECRET"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'user', ?)`,
			sid, `{"role":"user","content":"later"}`)

		var once sync.Once
		var revErr error
		var observedBytes atomic.Int64
		obs := func(n int) {
			observedBytes.Store(int64(n))
			once.Do(func() {
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, revErr = engine.store.RevokeSession(context.Background(), sid, "rr02_post_suffix_revoke")
				}()
				<-done
			})
		}
		onTranscriptSuffixBytesRead.Store(&obs)
		viewAny, err := reader.ReadThread(ctx, sid, true, 2)
		onTranscriptSuffixBytesRead.Store(nil)
		if revErr != nil {
			t.Fatalf("RevokeSession failed: %v", revErr)
		}
		if observedBytes.Load() != 0 {
			t.Fatalf("expected 0 suffix bytes before user stop row, got %d", observedBytes.Load())
		}
		if err != nil {
			t.Fatalf("expected post-suffix revocation to normalize to Withdrawn view without error, got err=%v", err)
		}
		view := viewAny.(ThreadView)
		if !view.Withdrawn || view.OverviewStatus != OverviewWithheld || view.NextHint != "" ||
			view.Transcript != nil || view.Evidence != nil || view.Goal != "" || view.Final != "" {
			t.Fatalf("expected clean withdrawn view, got %+v", view)
		}
		raw, _ := json.Marshal(view)
		if strings.Contains(string(raw), "ZQXRR02SECRET") || strings.Contains(string(raw), "rr02 post suffix revoke") {
			t.Fatalf("withdrawn view leaked revoked content: %s", raw)
		}
		_, suffixBytes, complete, suffixErr := engine.store.ReadToolSuffixWithinBudget(ctx, sid, 2, 500, maxRawRecallTotalBytes)
		if !errors.Is(suffixErr, session.ErrFenced) || suffixBytes != 0 || complete {
			t.Fatalf("subsequent direct suffix read = (bytes=%d, complete=%v, err=%v), want ErrFenced/0/false", suffixBytes, complete, suffixErr)
		}

		// Exit-fence control remains intact.
		sidExit := createEmpty("s_rr02_exit_fence", "rr02 exit fence")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
			sidExit, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`,
			sidExit, `{"role":"tool","tool_call_id":"x","content":"ZQXRR02EXITSECRET"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'user', ?)`,
			sidExit, `{"role":"user","content":"later"}`)
		var exitOnce sync.Once
		exitHook := func() {
			exitOnce.Do(func() {
				if _, err := engine.RevokeSource(context.Background(), SourceSession, sidExit, "rr02_exit_fence"); err != nil {
					t.Errorf("exit RevokeSource: %v", err)
				}
			})
		}
		cr1bBeforeExitFenceCheck.Store(&exitHook)
		exitAny, err := reader.ReadThread(ctx, sidExit, true, 2)
		cr1bBeforeExitFenceCheck.Store(nil)
		if err != nil {
			t.Fatalf("exit-fence read_thread failed: %v", err)
		}
		exitView := exitAny.(ThreadView)
		if !exitView.Withdrawn || exitView.OverviewStatus != OverviewWithheld || exitView.Transcript != nil || exitView.Evidence != nil {
			t.Fatalf("exit-fence view invalid: %+v", exitView)
		}

		// Explicit Host read on revoked sid also returns Withdrawn / OverviewWithheld without error.
		hostRevoked, err := engine.readThreadOverview(ctx, sid, root, false, transcriptRequest{want: true, before: 2})
		if err != nil {
			t.Fatalf("host readThreadOverview on revoked session returned err=%v", err)
		}
		if !hostRevoked.Withdrawn || hostRevoked.OverviewStatus != OverviewWithheld || hostRevoked.NextHint != "" || hostRevoked.Transcript != nil || hostRevoked.Evidence != nil {
			t.Fatalf("host revoked view unexpected: %+v", hostRevoked)
		}

		// Bare Maintenance readThread & sourceProjection preservation check:
		// (a) Fenced target via bare readThread omits OverviewStatus/NextHint and returns Withdrawn=true;
		// (b) Unfenced sourceProjection emits normal bare projection without OverviewStatus/NextHint.
		bareFenced, err := engine.readThread(ctx, sid, root, true, transcriptRequest{want: true, before: 2})
		if err != nil {
			t.Fatalf("bare readThread on fenced session returned err=%v", err)
		}
		if !bareFenced.Withdrawn || bareFenced.OverviewStatus != "" || bareFenced.NextHint != "" || bareFenced.Transcript != nil || bareFenced.Evidence != nil {
			t.Fatalf("bare readThread fenced view broke Maintenance contract: %+v", bareFenced)
		}
		sidMaint := createEmpty("s_rr02_maint_ok", "maintenance source ok")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
			sidMaint, `{"role":"assistant","content":"maint_visible"}`)
		digest, err := engine.store.SourceVersion(ctx, sidMaint)
		if err != nil {
			t.Fatal(err)
		}
		rawProj, current, err := engine.sourceProjection(ctx, session.MaintenanceSource{
			Ref: knowledge.SourceRef{SessionID: sidMaint, Digest: digest},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !current {
			t.Fatalf("expected current=true for unmodified maintenance source")
		}
		var proj struct {
			Thread ThreadView `json:"thread"`
		}
		if err := json.Unmarshal(rawProj, &proj); err != nil {
			t.Fatalf("unmarshal sourceProjection: %v", err)
		}
		if proj.Thread.Withdrawn || proj.Thread.OverviewStatus != "" || proj.Thread.NextHint != "" ||
			proj.Thread.Transcript == nil || !proj.Thread.Transcript.Complete ||
			!strings.Contains(string(rawProj), "maint_visible") {
			t.Fatalf("maintenance sourceProjection contract unexpected: %s", rawProj)
		}
	})

	// CORE-WP2-RR-02 (2): Context cancellation, unrelated revocation, and genuine DB / non-withdrawn errors stay distinguishable.
	t.Run("RR02_CancellationDBErrorAndNonWithdrawnPreserved", func(t *testing.T) {
		sid := createEmpty("s_rr02_cancel", "rr02 cancel")
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 0, 'assistant', ?)`,
			sid, `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"ZQXRR02KEEP"}}]}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 1, 'tool', ?)`,
			sid, `{"role":"tool","tool_call_id":"x","content":"ok"}`)
		engineSQL(t, engine, `INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, 2, 'user', ?)`,
			sid, `{"role":"user","content":"stop"}`)

		otherSID := createEmpty("s_rr02_unrelated", "rr02 unrelated")
		var onceOther sync.Once
		var otherRevErr error
		otherObs := func(int) {
			onceOther.Do(func() {
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, otherRevErr = engine.store.RevokeSession(context.Background(), otherSID, "rr02_unrelated")
				}()
				<-done
			})
		}
		onTranscriptSuffixBytesRead.Store(&otherObs)
		unrelAny, err := reader.ReadThread(ctx, sid, true, 2)
		onTranscriptSuffixBytesRead.Store(nil)
		if otherRevErr != nil {
			t.Fatalf("revoke unrelated session: %v", otherRevErr)
		}
		if err != nil {
			t.Fatalf("unrelated revocation affected target session read: %v", err)
		}
		unrelView := unrelAny.(ThreadView)
		_, unrelCallX := findCall(t, unrelView, 0, "x")
		if unrelView.Withdrawn || unrelView.Transcript == nil || !strings.Contains(unrelCallX.Args, "ZQXRR02KEEP") {
			t.Fatalf("unrelated revocation altered target view: %+v", unrelView)
		}

		cctx, cancel := context.WithCancel(ctx)
		cancelObs := func(int) { cancel() }
		onTranscriptSuffixBytesRead.Store(&cancelObs)
		cvAny, cerr := reader.ReadThread(cctx, sid, true, 2)
		onTranscriptSuffixBytesRead.Store(nil)
		if !errors.Is(cerr, context.Canceled) {
			t.Fatalf("expected context.Canceled after suffix read cancellation, got view=%+v err=%v", cvAny, cerr)
		}
		if cv := cvAny.(ThreadView); cv.Withdrawn || cv.OverviewStatus != "" || cv.Transcript != nil {
			t.Fatalf("cancelled read must not degrade to Withdrawn: %+v", cv)
		}

		// Closed-store DB error must return a real non-ErrFenced error, never Withdrawn.
		errEngine, errRoot := gitEngine(t)
		const sidErr = "s_rr02_closed_db"
		if err := errEngine.store.Create(ctx, session.Session{
			ID: sidErr, Goal: "db err", Status: "active", CreatedAt: base, UpdatedAt: base,
		}); err != nil {
			t.Fatal(err)
		}
		errReader := threadReader{engine: errEngine, sessionID: sidErr, workspace: errRoot}
		errEngine.Close()
		dbViewAny, dbErr := errReader.ReadThread(ctx, sidErr, true, 2)
		if dbErr == nil || errors.Is(dbErr, session.ErrFenced) {
			t.Fatalf("closed store expected non-ErrFenced error, got err=%v", dbErr)
		}
		if dbView := dbViewAny.(ThreadView); dbView.Withdrawn || dbView.OverviewStatus != "" {
			t.Fatalf("closed store must not return Withdrawn: %+v", dbView)
		}
	})
}
