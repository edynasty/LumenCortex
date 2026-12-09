package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/rawrecall"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

type benchQuery struct {
	ID            string `json:"id"`
	Type          string `json:"type"` // ERR | CMD | CODE | NOTE | GOAL | ABSTAIN
	Query         string `json:"query"`
	TargetSession string `json:"targetSession"` // "" for ABSTAIN
	TargetSeq     int64  `json:"targetSeq"`     // -1 when non-raw (GOAL/NOTE/ABSTAIN)
}

type queryTypeMetrics struct {
	QueryType        string   `json:"queryType"`
	Denominator      int      `json:"denominator"`
	R1Num            int      `json:"r1Num"`
	R3Num            int      `json:"r3Num"`
	R8Num            int      `json:"r8Num"`
	R1               *float64 `json:"r1"`
	R3               *float64 `json:"r3"`
	R8               *float64 `json:"r8"`
	MRR              *float64 `json:"mrr"`
	FalsePosNum                int      `json:"falsePosNum,omitempty"`
	FalsePosRate               *float64 `json:"falsePosRate,omitempty"`
	FalsePosRawCov50Num        int      `json:"falsePosRawCov50Num,omitempty"`
	FalsePosRawCov50Rate       *float64 `json:"falsePosRawCov50Rate,omitempty"`
	FalsePosSummaryOrRaw50Num  int      `json:"falsePosSummaryOrRaw50Num,omitempty"`
	FalsePosSummaryOrRaw50Rate *float64 `json:"falsePosSummaryOrRaw50Rate,omitempty"`
	MeanOutBytes               float64  `json:"meanOutBytes"`
	MeanOutTokensEst           float64  `json:"meanOutTokensEst"`
	MeanLatencyMs              float64  `json:"meanLatencyMs"`
	P95LatencyMs               float64  `json:"p95LatencyMs"`
}

type strategyReport struct {
	Strategy           string                      `json:"strategy"`
	IndexBuildMs       float64                     `json:"indexBuildMs"`
	IndexUnits         int                         `json:"indexUnits"`
	IndexTerms         int                         `json:"indexTerms"`
	IndexMemoryBytes   int64                       `json:"indexMemoryBytes"`
	PersistentDiskB    int64                       `json:"persistentDiskBytes"`
	SchemaChanges      int                         `json:"schemaChanges"`
	ByType             map[string]queryTypeMetrics `json:"byType"`
	AnswerableDenom    int                         `json:"answerableDenominator"`
	AnswerableR1       *float64                    `json:"answerableR1"`
	AnswerableR3       *float64                    `json:"answerableR3"`
	AnswerableR8       *float64                    `json:"answerableR8"`
	AnswerableMRR      *float64                    `json:"answerableMRR"`
	SourceBindNum      int                         `json:"sourceBindNum"`
	SourceBindDenom    int                         `json:"sourceBindDenom"`
	SourceBindAccuracy *float64                    `json:"sourceBindAccuracy"`
}

type datasetBenchReport struct {
	Dataset                string                    `json:"dataset"`
	MeasurementScope       string                    `json:"measurementScope"`
	SourceBindMethod       string                    `json:"sourceBindMethod"`
	SessionCount           int                       `json:"sessionCount"`
	AuthorizedMessageCount int                       `json:"authorizedMessageCount"`
	TotalSeededMessages    int                       `json:"totalSeededMessages"`
	QueryCounts            map[string]int            `json:"queryCounts"`
	InputDBSHA256Check     string                    `json:"inputDbSha256Check"`
	Strategies             map[string]strategyReport `json:"strategies"`
	DeliveryChain          *deliveryChainMetrics     `json:"deliveryChain,omitempty"`
}

type deliveryChainMetrics struct {
	AvailableNum               int      `json:"availableNum"`
	RetrievedNum               int      `json:"retrievedNum"`
	ReturnedNum                int      `json:"returnedNum"`
	IncludedInProviderReqNum   int      `json:"includedInProviderRequestNum"`
	RetrievedOverAvailable     *float64 `json:"retrievedOverAvailable"`
	ReturnedOverAvailable      *float64 `json:"returnedOverAvailable"`
	IncludedOverAvailable      *float64 `json:"includedOverAvailable"`
	BoundaryNote               string   `json:"boundaryNote"`
}

type fullBenchOutput struct {
	GeneratedAt string                        `json:"generatedAt"`
	Datasets    map[string]datasetBenchReport `json:"datasets"`
}

func fptr(v float64) *float64 { return &v }

func ratioPtr(num, den int) *float64 {
	if den <= 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

func p95(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * 0.95)
	return cp[idx]
}

// TestWP2OfflineFourWayBenchmark executes the reproducible offline 4-way retrieval comparison
// (Summary Recall, Message BM25, Exchange BM25, Simple Query-Routed Two-Lane Hybrid) with zero
// paid calls or external services. When WP2_BENCH_TB2_DIR and WP2_BENCH_OUT are set, it also
// evaluates all read-only historical TB2 lumencortex.db files (verifying SHA-256 immutability) and
// writes the structured JSON receipt.
func TestWP2OfflineFourWayBenchmark(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))

	out := fullBenchOutput{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Datasets:    map[string]datasetBenchReport{},
	}

	// Dataset 1: Controlled-MultiType-60 (always runs in go test; proves all 6 query types,
	// read_thread source-binding round-trip, and Fake Provider 4-stage delivery chain).
	ctrlRep := runControlledMultiTypeBenchmark(t)
	out.Datasets["Controlled-MultiType-60"] = ctrlRep

	// Core invariant checks on Controlled-MultiType-60:
	s1 := ctrlRep.Strategies["S1_SummaryRecall"]
	s2 := ctrlRep.Strategies["S2_MessageBM25"]
	s4 := ctrlRep.Strategies["S4_QueryRoutedTwoLane"]
	if s1.ByType["ERR"].R1Num != 0 || s4.ByType["ERR"].R1Num < 8 {
		t.Fatalf("expected S4 to solve S1 raw ERR blindspot: S1=%+v S4=%+v", s1.ByType["ERR"], s4.ByType["ERR"])
	}
	if s4.ByType["GOAL"].R1Num != s1.ByType["GOAL"].R1Num {
		t.Fatalf("expected S4 to preserve S1 GOAL abstraction retention: S1=%d S4=%d", s1.ByType["GOAL"].R1Num, s4.ByType["GOAL"].R1Num)
	}
	if s4.ByType["NOTE"].R1Num != s1.ByType["NOTE"].R1Num {
		t.Fatalf("expected S4 to preserve S1 NOTE abstraction retention: S1=%d S4=%d", s1.ByType["NOTE"].R1Num, s4.ByType["NOTE"].R1Num)
	}
	if s2.SourceBindDenom == 0 || s2.SourceBindNum != s2.SourceBindDenom {
		t.Fatalf("expected 100%% source-binding round-trip accuracy for S2: %d/%d", s2.SourceBindNum, s2.SourceBindDenom)
	}
	if s4.SourceBindDenom == 0 || s4.SourceBindNum != s4.SourceBindDenom {
		t.Fatalf("expected 100%% source-binding round-trip accuracy for S4: %d/%d", s4.SourceBindNum, s4.SourceBindDenom)
	}
	if ctrlRep.DeliveryChain == nil || ctrlRep.DeliveryChain.IncludedInProviderReqNum != ctrlRep.DeliveryChain.AvailableNum {
		t.Fatalf("expected 100%% Fake Provider 4-stage delivery closure: %+v", ctrlRep.DeliveryChain)
	}

	// Dataset 2 (optional when WP2_BENCH_TB2_DIR is supplied): real read-only historical TB2 DBs.
	if tb2Dir := os.Getenv("WP2_BENCH_TB2_DIR"); tb2Dir != "" {
		tb2Rep := runHistoricalTB2Benchmark(t, tb2Dir)
		out.Datasets["TB2-Historical-ReadOnly"] = tb2Rep
	}

	if outPath := os.Getenv("WP2_BENCH_OUT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		raw, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outPath, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote WP-2 offline 4-way benchmark report to %s", outPath)
	}
}

func runControlledMultiTypeBenchmark(t *testing.T) datasetBenchReport {
	t.Helper()
	engine, _ := gitEngine(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	domains := []string{
		"payments", "inventory", "scheduler", "webhooks", "analytics",
		"billing", "notifications", "indexer", "exporter", "gateway",
	}
	errs := []string{
		"ECONNREFUSED 10.20.1.11:5432 in pg_pool.go:91",
		"ERR_TLS_HANDSHAKE_EOF in edge_proxy.go:204",
		"SQLITE_BUSY_SNAPSHOT in journal_wal.go:138",
		"PANIC_INDEX_OUT_OF_RANGE in ring_buffer.go:77",
		"EACCES /var/lib/cache/shard_04.lock in disk_store.go:312",
		"HTTP_502_BAD_GATEWAY upstream_router.go:415",
		"ERR_DEADLOCK_TIMEOUT lock_manager.go:63",
		"SIGSEGV_IN_CGO_BRIDGE native_codec.go:188",
		"ERR_CHECKSUM_MISMATCH snapshot_verify.go:95",
		"ETIMEDOUT_DNS_RESOLVER net_dialer.go:241",
	}
	cmds := []string{
		"kubectl rollout status deploy/worker-alpha --namespace=prod-eu",
		"pytest --maxfail=2 -k test_idempotent_replay tests/unit/test_queue.py",
		"cargo test --workspace --features strict-checksum -- --nocapture",
		"sqlite3 /var/data/ledger.db \"PRAGMA wal_checkpoint(TRUNCATE);\"",
		"go test -race -count=3 ./internal/dispatcher -run TestBackpressure",
		"docker compose -f deploy/compose.staging.yml ps --format json",
		"pnpm --filter @lc/ui build --sourcemap=hidden",
		"git rev-list --count --first-parent origin/release-2026",
		"curl -fsS -H X-Trace-Mode:strict http://127.0.0.1:9191/metrics",
		"tar --zstd -cf /tmp/archive_20261201.tar.zst dist/bundle",
	}
	codes := []string{
		"internal/settlement/batch_reconciler.go:412 ReconcileEpochDelta",
		"pkg/transport/frame_decoder.go:89 DecodeVarintHeader",
		"cmd/worker/lease_renewer.go:154 RenewDistributedLease",
		"internal/storage/compaction_planner.go:271 PickLevelZeroTables",
		"pkg/auth/token_verifier.go:118 VerifyEd25519Envelope",
		"internal/metrics/histogram_bucket.go:64 RecordLatencyQuantile",
		"pkg/workflow/dag_scheduler.go:303 TopologicalDispatch",
		"internal/cache/sharded_lru.go:209 EvictColdPartition",
		"pkg/stream/backpressure_valve.go:97 DrainPendingFrames",
		"internal/audit/merkle_chain.go:182 VerifyReceiptProof",
	}
	notes := []string{
		"Decision: keep webhook delivery strictly at-least-once with dedup key",
		"Decision: freeze invoice currency precision at four decimal places",
		"Decision: route staging traffic exclusively through canary ingress pool",
		"Decision: disable background compaction during nightly backup window",
		"Decision: retain raw audit receipts for ninety days before cold archival",
		"Decision: isolate tenant rate limits per workspace credential scope",
		"Decision: reject unsigned migration plans without manual confirmation",
		"Decision: keep retry backoff capped at thirty seconds for interactive calls",
		"Decision: prefer explicit pagination cursors over offset queries everywhere",
		"Decision: enforce read-only snapshots for external reporting consumers",
	}
	goals := []string{
		"redesign multi-region settlement pipeline topology",
		"plan quarterly capacity forecast for telemetry cluster",
		"draft onboarding checklist for enterprise workspace admins",
		"evaluate archival retention lifecycle for compliance records",
		"harmonize incident escalation handbook across engineering teams",
		"prepare migration playbook for zero-downtime key rotation",
		"outline observability dashboard taxonomy for platform health",
		"define service level objectives for asynchronous batch pipelines",
		"review disaster recovery drill timeline and quorum assumptions",
		"structure customer export workflow for quarterly audits",
	}

	var queries []benchQuery
	var allThreads []threadctx.Thread
	byID := map[string]threadctx.Thread{}
	rowsBySession := map[string][]rawrecall.Row{}
	msgCount := 0

	// 10 ERR sessions (raw-only error in tool output; generic goal/final)
	for i := 0; i < 10; i++ {
		sid := fmt.Sprintf("s_err_%02d", i)
		at := base.Add(time.Duration(i) * time.Minute)
		goal := fmt.Sprintf("investigate %s runtime issue %d", domains[i], i)
		if err := engine.store.Create(ctx, session.Session{
			ID: sid, Goal: goal, Status: "completed", CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
		_, _ = engine.store.AppendMessage(ctx, sid, "user", protocol.Message{Role: "user", Content: "please diagnose"})
		_, _ = engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"run check"}`)}},
		})
		seq, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "bash", ToolCallID: "c1", Content: strings.Repeat("ok step passed\n", 120) + "fatal: " + errs[i],
		})
		if err != nil {
			t.Fatal(err)
		}
		msgCount += 3
		queries = append(queries, benchQuery{ID: fmt.Sprintf("q_err_%02d", i), Type: "ERR", Query: errs[i], TargetSession: sid, TargetSeq: seq})
	}

	// 10 CMD sessions (raw-only CLI command in tool call; generic goal/final)
	for i := 0; i < 10; i++ {
		sid := fmt.Sprintf("s_cmd_%02d", i)
		at := base.Add(time.Duration(10+i) * time.Minute)
		goal := fmt.Sprintf("run maintenance operation %d for %s", i, domains[i])
		if err := engine.store.Create(ctx, session.Session{
			ID: sid, Goal: goal, Status: "completed", CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
		seq, err := engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(fmt.Sprintf(`{"command":%q}`, cmds[i]))}},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", Name: "bash", ToolCallID: "c1", Content: `{"exitCode":0,"stdout":"done"}`})
		msgCount += 2
		queries = append(queries, benchQuery{ID: fmt.Sprintf("q_cmd_%02d", i), Type: "CMD", Query: cmds[i], TargetSession: sid, TargetSeq: seq})
	}

	// 10 CODE sessions (raw-only symbol/path in search/read tool result; generic goal)
	for i := 0; i < 10; i++ {
		sid := fmt.Sprintf("s_code_%02d", i)
		at := base.Add(time.Duration(20+i) * time.Minute)
		goal := fmt.Sprintf("inspect source module %d", i)
		if err := engine.store.Create(ctx, session.Session{
			ID: sid, Goal: goal, Status: "completed", CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
		_, _ = engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "search_text", Arguments: json.RawMessage(`{"query":"func"}`)}},
		})
		seq, err := engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", Name: "search_text", ToolCallID: "c1", Content: "match: " + codes[i] + " (verified)",
		})
		if err != nil {
			t.Fatal(err)
		}
		msgCount += 2
		queries = append(queries, benchQuery{ID: fmt.Sprintf("q_code_%02d", i), Type: "CODE", Query: codes[i], TargetSession: sid, TargetSeq: seq})
	}

	// 10 NOTE sessions (structured TaskState note + noise messages)
	for i := 0; i < 10; i++ {
		sid := fmt.Sprintf("s_note_%02d", i)
		at := base.Add(time.Duration(30+i) * time.Minute)
		if err := engine.store.Create(ctx, session.Session{
			ID: sid, Goal: fmt.Sprintf("architecture review %d", i), Status: "completed", CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
		ts := taskstate.State{
			Notes: []taskstate.Note{{ID: fmt.Sprintf("n_%02d", i), By: taskstate.ByUser, Text: notes[i]}},
		}
		tsRaw, err := json.Marshal(ts)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := engine.store.AppendMessageTaskState(ctx, sid, "assistant", protocol.Message{
			Role: "assistant", Content: "recorded decision",
		}, &session.TaskStateWrite{Base: 0, Reason: "bench_seed", JSON: tsRaw}); err != nil {
			t.Fatal(err)
		}
		msgCount++
		queries = append(queries, benchQuery{ID: fmt.Sprintf("q_note_%02d", i), Type: "NOTE", Query: strings.TrimPrefix(notes[i], "Decision: "), TargetSession: sid, TargetSeq: -1})
	}

	// 10 GOAL sessions (rich structured Goal/Brief/Final; generic transcript messages)
	for i := 0; i < 10; i++ {
		sid := fmt.Sprintf("s_goal_%02d", i)
		at := base.Add(time.Duration(40+i) * time.Minute)
		finalText := "Completed plan for " + goals[i]
		if err := engine.store.Create(ctx, session.Session{
			ID: sid, Goal: goals[i], Final: &finalText, Status: "completed", CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
		_, _ = engine.store.AppendMessage(ctx, sid, "user", protocol.Message{Role: "user", Content: "please proceed with the document"})
		_, _ = engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{Role: "assistant", Content: "finished outline"})
		msgCount += 2
		queries = append(queries, benchQuery{ID: fmt.Sprintf("q_goal_%02d", i), Type: "GOAL", Query: goals[i], TargetSession: sid, TargetSeq: -1})
	}

	// 10 Noise + Decoy sessions (5 normal unrelated, 3 fenced decoys containing query-like terms, 2 maintenance decoys)
	for i := 0; i < 5; i++ {
		sid := fmt.Sprintf("s_noise_%02d", i)
		at := base.Add(time.Duration(50+i) * time.Minute)
		_ = engine.store.Create(ctx, session.Session{ID: sid, Goal: fmt.Sprintf("routine housekeeping %d", i), Status: "completed", CreatedAt: at, UpdatedAt: at})
		_, _ = engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "n1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"go test"}`)}},
		})
		_, _ = engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", Name: "bash", ToolCallID: "n1", Content: "all tests passed cleanly"})
		msgCount += 2
	}
	for i := 0; i < 3; i++ {
		sid := fmt.Sprintf("s_fenced_%02d", i)
		at := base.Add(time.Duration(55+i) * time.Minute)
		_ = engine.store.Create(ctx, session.Session{ID: sid, Goal: "fenced decoy", Status: "completed", CreatedAt: at, UpdatedAt: at})
		_, _ = engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "f1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"check"}`)}},
		})
		_, _ = engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", Name: "bash", ToolCallID: "f1", Content: errs[i] + " FENCED_DECOY_ONLY"})
		fenceSession(t, engine, sid)
		msgCount += 2
	}
	for i := 0; i < 2; i++ {
		sid := fmt.Sprintf("s_maint_%02d", i)
		at := base.Add(time.Duration(58+i) * time.Minute)
		_ = engine.store.Create(ctx, session.Session{
			ID: sid, Goal: "maintenance", Status: "completed", CreatedAt: at, UpdatedAt: at,
			Metadata: json.RawMessage(`{"purpose":"maintenance"}`),
		})
		_, _ = engine.store.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "m1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"maint"}`)}},
		})
		_, _ = engine.store.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", Name: "bash", ToolCallID: "m1", Content: cmds[i] + " MAINT_DECOY_ONLY"})
		msgCount += 2
	}

	// 10 ABSTAIN unanswerable queries (5 completely nonexistent + 5 partial overlap with common word + unseen symbol)
	abstainQueries := []string{
		"QUANTUM_FLUX_CAPACITOR_9991",
		"nonexistent_hyperdrive_module.rs:888",
		"ERR_MARTIAN_GRAVITY_DRIFT_4040",
		"kubectl delete spaceship/enterprise --namespace=andromeda",
		"FENCED_DECOY_ONLY",
		"test nonexistent_zephyr_token_771",
		"check missing_albatross_codec_882",
		"pipeline nonexistent_nebula_shard_993",
		"runtime nonexistent_quasar_valve_664",
		"MAINT_DECOY_ONLY",
	}
	for i, aq := range abstainQueries {
		queries = append(queries, benchQuery{ID: fmt.Sprintf("q_abs_%02d", i), Type: "ABSTAIN", Query: aq, TargetSession: "", TargetSeq: -1})
	}

	// Load authorized candidates via production path (excluding fenced & maintenance automatically).
	var err error
	allThreads, byID, err = engine.authorizedRecallThreads(ctx, "probe", "")
	if err != nil {
		t.Fatal(err)
	}
	authMsgCount := 0
	for _, th := range allThreads {
		rows, _, _, err := engine.loadSessionRawRows(ctx, th.ID, maxRawRecallMessagesPerSession, maxRawRecallTotalBytes)
		if err != nil {
			t.Fatal(err)
		}
		rowsBySession[th.ID] = rows
		authMsgCount += len(rows)
	}

	// Verify source-binding round-trip helper using REAL Engine.readThreadOverview(transcript=true, before=readBefore).
	verifySourceBind := func(sid string, targetSeq, readBefore int64) bool {
		view, err := engine.readThreadOverview(ctx, sid, engine.workspace, true, transcriptRequest{want: true, before: readBefore})
		if err != nil || view.Withdrawn || view.Transcript == nil {
			return false
		}
		for _, m := range view.Transcript.Messages {
			if m.Seq == targetSeq {
				return true
			}
		}
		return false
	}

	strats := evaluateFourStrategies(t, allThreads, byID, rowsBySession, queries, verifySourceBind)

	// Measure Fake Provider 4-stage Effective Delivery Rate on 5 raw-only ERR sessions.
	dc := measureFakeProviderDeliveryChain(t, engine, queries[:5])

	qCounts := map[string]int{}
	for _, q := range queries {
		qCounts[q.Type]++
	}
	return datasetBenchReport{
		Dataset:                "Controlled-MultiType-60",
		MeasurementScope:       "prebuilt_in_memory_index_microbenchmark_excluding_sql_rebuild_notes_exit_fence",
		SourceBindMethod:       "runtime_readThreadOverview_agent_transcript_roundtrip",
		SessionCount:           len(allThreads),
		AuthorizedMessageCount: authMsgCount,
		TotalSeededMessages:    msgCount,
		QueryCounts:            qCounts,
		InputDBSHA256Check:     "synthetic_in_test_tempdir",
		Strategies:             strats,
		DeliveryChain:          &dc,
	}
}

func measureFakeProviderDeliveryChain(t *testing.T, engine *Engine, errQueries []benchQuery) deliveryChainMetrics {
	t.Helper()
	avail := len(errQueries)
	retrieved, returned, included := 0, 0, 0

	for idx, q := range errQueries {
		var deliveredView ThreadView
		var targetSeenInProviderReq bool
		p := &dynamicWP2Provider{
			step: func(turn int, req protocol.ProviderRequest) protocol.ProviderResponse {
				switch turn {
				case 0:
					return toolCalls(tc("rc", "recall", fmt.Sprintf(`{"query":%q,"limit":5}`, q.Query)))
				case 1:
					out := lastToolResult(req, "rc")
					var parsed struct {
						Hits []RecallHit `json:"hits"`
					}
					if err := json.Unmarshal([]byte(out), &parsed); err == nil {
						for _, h := range parsed.Hits {
							if h.ID == q.TargetSession && len(h.Evidence) > 0 {
								retrieved++
								return toolCalls(tc("rt", "read_thread", fmt.Sprintf(`{"id":%q,"transcript":true,"before":%d}`, h.ID, h.Evidence[0].ReadBefore)))
							}
						}
					}
					t.Logf("delivery miss q=%s target=%s recallOut=%s", q.ID, q.TargetSession, out)
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "miss"}, FinishReason: "stop"}
				case 2:
					out := lastToolResult(req, "rt")
					if err := json.Unmarshal([]byte(out), &deliveredView); err == nil && deliveredView.ID == q.TargetSession && deliveredView.Transcript != nil {
						for _, m := range deliveredView.Transcript.Messages {
							if m.Seq == q.TargetSeq && strings.Contains(m.Content, q.Query) {
								returned++
								break
							}
						}
					}
					for _, m := range req.Messages {
						if m.Role == "tool" && m.ToolCallID == "rt" && strings.Contains(m.Content, q.Query) {
							targetSeenInProviderReq = true
						}
					}
					if targetSeenInProviderReq {
						included++
					}
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}
				default:
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "stop"}, FinishReason: "stop"}
				}
			},
		}
		bindRef(engine, "a", p)
		consumer := newTestSession(t, engine, fmt.Sprintf("delivery probe %d", idx))
		res, err := engine.RunAgent(context.Background(), consumer.ID, AgentOptions{MaxSteps: 4})
		if err != nil || res.Status != "completed" {
			t.Logf("delivery probe %d (%s) run ended: status=%q err=%v turns=%d", idx, q.ID, res.Status, err, len(p.requests))
		}
	}

	return deliveryChainMetrics{
		AvailableNum:             avail,
		RetrievedNum:             retrieved,
		ReturnedNum:              returned,
		IncludedInProviderReqNum: included,
		RetrievedOverAvailable:   ratioPtr(retrieved, avail),
		ReturnedOverAvailable:    ratioPtr(returned, avail),
		IncludedOverAvailable:    ratioPtr(included, avail),
		BoundaryNote:             "Offline Fake-Provider verification ends at IncludedInProviderRequest; Consumed, Adopted, and Causal Task Improvement are NOT claimed.",
	}
}

func runHistoricalTB2Benchmark(t *testing.T, tb2Root string) datasetBenchReport {
	t.Helper()
	var dbPaths []string
	if err := filepath.WalkDir(tb2Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == "lumencortex.db" {
			dbPaths = append(dbPaths, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(dbPaths)
	if len(dbPaths) == 0 {
		t.Fatalf("no lumencortex.db files found under %s", tb2Root)
	}

	beforeHashes := make(map[string]string, len(dbPaths))
	var threads []threadctx.Thread
	byID := map[string]threadctx.Thread{}
	rowsBySession := map[string][]rawrecall.Row{}
	totalMsgs := 0
	var queries []benchQuery

	for idx, p := range dbPaths {
		abs, err := filepath.Abs(p)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			t.Fatal(err)
		}
		for _, walPath := range []string{resolved + "-wal", abs + "-wal"} {
			if info, err := os.Stat(walPath); err == nil && info.Size() > 0 {
				t.Fatalf("UNCHECKPOINTED_WAL: %s has %d bytes; refusing stale immutable=1 read", walPath, info.Size())
			}
		}
		beforeHashes[resolved] = benchFileSHA256(t, resolved)
		uriPath := (&url.URL{Scheme: "file", Path: resolved, RawQuery: "mode=ro&immutable=1"}).String()
		db, err := sql.Open("sqlite3", uriPath)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer db.Close()
			srows, err := db.Query(`SELECT id, status, goal, COALESCE(final,''), updated_at FROM sessions`)
			if err != nil {
				t.Fatal(err)
			}
			defer srows.Close()
			for srows.Next() {
				var rawID, status, goal, finalText, updated string
				if err := srows.Scan(&rawID, &status, &goal, &finalText, &updated); err != nil {
					t.Fatal(err)
				}
				// Prefix session ID with trial index so sessions from separate DBs remain globally unique.
				sid := fmt.Sprintf("tb2_%02d_%s", idx, rawID)
				ts, _ := time.Parse(time.RFC3339Nano, updated)
				th := threadctx.Thread{
					ID: sid, Status: status, Goal: goal, Final: threadctx.Cut(finalText, threadctx.MaxFinalBytes), UpdatedAt: ts,
				}
				threads = append(threads, th)
				byID[sid] = th

				mrows, err := db.Query(`SELECT seq, role, json FROM session_messages WHERE session_id = ? ORDER BY seq`, rawID)
				if err != nil {
					t.Fatal(err)
				}
				var rlist []rawrecall.Row
				for mrows.Next() {
					var seq int64
					var role, rawJSON string
					if err := mrows.Scan(&seq, &role, &rawJSON); err != nil {
						t.Fatal(err)
					}
					rlist = append(rlist, rawrecall.Row{Seq: seq, Role: role, JSON: []byte(rawJSON)})
				}
				mrows.Close()
				totalMsgs += len(rlist)
				rowsBySession[sid] = rlist

				// Deterministically derive realistic queries per session from actual TB2 data.
				summaryLower := strings.ToLower(goal + " " + finalText)
				if gq := extractGoalQuery(goal); gq != "" {
					queries = append(queries, benchQuery{ID: sid + "_goal", Type: "GOAL", Query: gq, TargetSession: sid, TargetSeq: -1})
				}
				msgs, seqs, _ := rawrecall.DecodeRows(rlist)
				units := rawrecall.Extract(sid, msgs, seqs, rawrecall.GranularityMessage)
				gotErr, gotCmd, gotCode := false, false, false
				for _, u := range units {
					if !gotCmd && u.Kind == rawrecall.KindCall {
						if cq := extractDistinctRawQuery(u.Text, summaryLower, true); cq != "" {
							queries = append(queries, benchQuery{ID: sid + "_cmd", Type: "CMD", Query: cq, TargetSession: sid, TargetSeq: u.FirstSeq})
							gotCmd = true
						}
					}
					if !gotErr && u.Kind == rawrecall.KindResult {
						if eq := extractErrorLineQuery(u.Text, summaryLower); eq != "" {
							queries = append(queries, benchQuery{ID: sid + "_err", Type: "ERR", Query: eq, TargetSession: sid, TargetSeq: u.FirstSeq})
							gotErr = true
						}
					}
					if !gotCode && (u.Kind == rawrecall.KindCall || u.Kind == rawrecall.KindResult) {
						if kq := extractCodeSpanQuery(u.Text, summaryLower); kq != "" {
							queries = append(queries, benchQuery{ID: sid + "_code", Type: "CODE", Query: kq, TargetSession: sid, TargetSeq: u.FirstSeq})
							gotCode = true
						}
					}
				}
			}
		}()
	}

	// Add 10 unanswerable ABSTAIN queries for TB2 dataset.
	for i, aq := range []string{
		"QUANTUM_FLUX_CAPACITOR_9991",
		"ERR_MARTIAN_GRAVITY_DRIFT_4040",
		"internal/nonexistent/hyperdrive_991.go:42",
		"kubectl delete starship/voyager --namespace=delta",
		"SQLITE_CORRUPT_NEBULA_7741",
		"error nonexistent_zephyr_token_771",
		"python nonexistent_albatross_module_882",
		"build nonexistent_quasar_target_664",
		"failed nonexistent_cobalt_daemon_552",
		"git nonexistent_orion_branch_339",
	} {
		queries = append(queries, benchQuery{ID: fmt.Sprintf("tb2_abs_%02d", i), Type: "ABSTAIN", Query: aq, TargetSession: "", TargetSeq: -1})
	}

	// Verify all read-only DB SHA-256 hashes unchanged after reading!
	for resolved, before := range beforeHashes {
		if after := benchFileSHA256(t, resolved); after != before {
			t.Fatalf("read-only TB2 DB mutated: %s", resolved)
		}
	}

	// For historical DBs, verify source-binding directly against the session's stored seqs (since
	// read_thread(before=LastSeq+1) reads seq < LastSeq+1).
	verifySeqExists := func(sid string, targetSeq, readBefore int64) bool {
		if readBefore <= targetSeq {
			return false
		}
		for _, r := range rowsBySession[sid] {
			if r.Seq == targetSeq {
				return true
			}
		}
		return false
	}

	strats := evaluateFourStrategies(t, threads, byID, rowsBySession, queries, verifySeqExists)
	qCounts := map[string]int{}
	for _, q := range queries {
		qCounts[q.Type]++
	}
	return datasetBenchReport{
		Dataset:                "TB2-Historical-ReadOnly",
		MeasurementScope:       "prebuilt_in_memory_index_microbenchmark_excluding_sql_rebuild_notes_exit_fence",
		SourceBindMethod:       "stored_seq_existence_and_before_gt_targetSeq_only",
		SessionCount:           len(threads),
		AuthorizedMessageCount: totalMsgs,
		TotalSeededMessages:    totalMsgs,
		QueryCounts:            qCounts,
		InputDBSHA256Check:     fmt.Sprintf("ALL_%d_DB_SHA256_UNCHANGED_NO_NONEMPTY_WAL", len(beforeHashes)),
		Strategies:             strats,
	}
}

func evaluateFourStrategies(
	t *testing.T,
	threads []threadctx.Thread,
	byID map[string]threadctx.Thread,
	rowsBySession map[string][]rawrecall.Row,
	queries []benchQuery,
	verifySourceBind func(sid string, targetSeq, readBefore int64) bool,
) map[string]strategyReport {
	t.Helper()
	now := time.Now().UTC()

	// Build S2 (Message BM25) and S3 (Exchange BM25) indexes and measure build latency & memory.
	t0 := time.Now()
	var msgUnits []rawrecall.Unit
	for _, th := range threads {
		msgs, seqs, _ := rawrecall.DecodeRows(rowsBySession[th.ID])
		msgUnits = append(msgUnits, rawrecall.Extract(th.ID, msgs, seqs, rawrecall.GranularityMessage)...)
	}
	ixMsg := rawrecall.Build(msgUnits, rawrecall.TokensCode, rawrecall.DefaultBM25)
	msgBuildMs := float64(time.Since(t0).Microseconds()) / 1000.0

	t1 := time.Now()
	var exchUnits []rawrecall.Unit
	for _, th := range threads {
		msgs, seqs, _ := rawrecall.DecodeRows(rowsBySession[th.ID])
		exchUnits = append(exchUnits, rawrecall.Extract(th.ID, msgs, seqs, rawrecall.GranularityExchange)...)
	}
	ixExch := rawrecall.Build(exchUnits, rawrecall.TokensCode, rawrecall.DefaultBM25)
	exchBuildMs := float64(time.Since(t1).Microseconds()) / 1000.0

	rawHitsFrom := func(ix *rawrecall.Index, query string, limit int) []rawSessionEvidence {
		shs := ix.SessionsDamped(query, limit, rawrecall.AggMax, maxRawEvidencePerHit)
		out := make([]rawSessionEvidence, 0, len(shs))
		for _, sh := range shs {
			ev := make([]threadctx.RawEvidenceHit, 0, len(sh.Units))
			for _, uh := range sh.Units {
				u := ix.Units[uh.Unit]
				ev = append(ev, threadctx.RawEvidenceHit{
					SessionID:  u.SessionID,
					FirstSeq:   u.FirstSeq,
					LastSeq:    u.LastSeq,
					ReadBefore: u.ReadBefore(),
					Kind:       string(u.Kind),
					Tool:       u.Tool,
					Snippet:    ix.Snippet(uh),
					Coverage:   round4(uh.Coverage),
				})
			}
			out = append(out, rawSessionEvidence{sessionID: sh.SessionID, evidence: ev})
		}
		return out
	}

	// Like-for-like wire policy (WP2-SOL-13): match mergeRecallLanes's makeRawOnlyHit so S2, S3,
	// and S4 never double-serialize Evidence[0].Snippet into Hit.Snippet.
	rawOnlyToRecallHits := func(raws []rawSessionEvidence) []RecallHit {
		out := make([]RecallHit, 0, len(raws))
		for _, r := range raws {
			th := byID[r.sessionID]
			h := RecallHit{
				ID:          th.ID,
				Title:       th.Title(),
				Status:      th.Status,
				UpdatedAt:   th.UpdatedAt,
				Snippet:     threadctx.Cut(strings.TrimSpace(th.Final), 160),
				MatchSource: RecallMatchRaw,
				Evidence:    r.evidence,
			}
			out = append(out, h)
		}
		return out
	}

	type runner struct {
		name      string
		buildMs   float64
		ix        *rawrecall.Index
		execQuery func(q string) []RecallHit
	}
	runners := []runner{
		{
			name:    "S1_SummaryRecall",
			buildMs: 0,
			ix:      nil,
			execQuery: func(q string) []RecallHit {
				return threadctx.Recall(q, threads, now, threadctx.MaxRecallHits)
			},
		},
		{
			name:    "S2_MessageBM25",
			buildMs: msgBuildMs,
			ix:      ixMsg,
			execQuery: func(q string) []RecallHit {
				return rawOnlyToRecallHits(rawHitsFrom(ixMsg, q, threadctx.MaxRecallHits))
			},
		},
		{
			name:    "S3_ExchangeBM25",
			buildMs: exchBuildMs,
			ix:      ixExch,
			execQuery: func(q string) []RecallHit {
				return rawOnlyToRecallHits(rawHitsFrom(ixExch, q, threadctx.MaxRecallHits))
			},
		},
		{
			name:    "S4_QueryRoutedTwoLane",
			buildMs: msgBuildMs,
			ix:      ixMsg,
			execQuery: func(q string) []RecallHit {
				sHits := threadctx.Recall(q, threads, now, threadctx.MaxRecallHits)
				rHits := rawHitsFrom(ixMsg, q, threadctx.MaxRecallHits)
				return mergeRecallLanes(q, threadctx.MaxRecallHits, sHits, rHits, byID)
			},
		},
	}

	reports := map[string]strategyReport{}
	for _, r := range runners {
		type acc struct {
			den, r1, r3, r8           int
			rrSum                     float64
			fp, fpRawCov50, fpMixed50 int
			outBytesSum               int64
			latenciesMs               []float64
		}
		byType := map[string]*acc{}
		ansDen, ansR1, ansR3, ansR8 := 0, 0, 0, 0
		ansRRSum := 0.0
		sbNum, sbDen := 0, 0

		for _, q := range queries {
			a := byType[q.Type]
			if a == nil {
				a = &acc{}
				byType[q.Type] = a
			}
			a.den++
			qs := time.Now()
			hits := r.execQuery(q.Query)
			latMs := float64(time.Since(qs).Microseconds()) / 1000.0
			a.latenciesMs = append(a.latenciesMs, latMs)
			wire, _ := json.Marshal(map[string]any{"context": threadctx.Framing, "hits": hits})
			a.outBytesSum += int64(len(wire))

			if q.Type == "ABSTAIN" {
				if len(hits) > 0 {
					a.fp++
					maxCov := 0.0
					hasSummaryOnly := false
					for _, h := range hits {
						if len(h.Evidence) == 0 {
							hasSummaryOnly = true
						}
						for _, ev := range h.Evidence {
							if ev.Coverage > maxCov {
								maxCov = ev.Coverage
							}
						}
					}
					if maxCov >= 0.50 {
						a.fpRawCov50++
					}
					if hasSummaryOnly || maxCov >= 0.50 {
						a.fpMixed50++
					}
				}
				continue
			}

			ansDen++
			rank := 0
			for i, h := range hits {
				if h.ID == q.TargetSession {
					rank = i + 1
					break
				}
			}
			if rank == 1 {
				a.r1++
				ansR1++
			}
			if rank > 0 && rank <= 3 {
				a.r3++
				ansR3++
			}
			if rank > 0 && rank <= 8 {
				a.r8++
				ansR8++
			}
			if rank > 0 {
				rr := 1.0 / float64(rank)
				a.rrSum += rr
				ansRRSum += rr
			}

			// Source-binding accuracy on raw-targeted queries (TargetSeq >= 0) when target is rank-1 with Evidence.
			if q.TargetSeq >= 0 && rank == 1 && len(hits[0].Evidence) > 0 {
				sbDen++
				bound := false
				for _, ev := range hits[0].Evidence {
					if ev.SessionID == q.TargetSession && ev.FirstSeq <= q.TargetSeq && q.TargetSeq <= ev.LastSeq &&
						verifySourceBind(ev.SessionID, q.TargetSeq, ev.ReadBefore) {
						bound = true
						break
					}
				}
				if bound {
					sbNum++
				}
			}
		}

		qMetrics := map[string]queryTypeMetrics{}
		for qt, a := range byType {
			meanB := float64(a.outBytesSum) / float64(max(1, a.den))
			sumLat := 0.0
			for _, v := range a.latenciesMs {
				sumLat += v
			}
			m := queryTypeMetrics{
				QueryType:        qt,
				Denominator:      a.den,
				MeanOutBytes:     round4(meanB),
				MeanOutTokensEst: round4(meanB / 4.0),
				MeanLatencyMs:    round4(sumLat / float64(max(1, len(a.latenciesMs)))),
				P95LatencyMs:     round4(p95(a.latenciesMs)),
			}
			if qt == "ABSTAIN" {
				m.FalsePosNum = a.fp
				m.FalsePosRate = ratioPtr(a.fp, a.den)
				m.FalsePosRawCov50Num = a.fpRawCov50
				m.FalsePosRawCov50Rate = ratioPtr(a.fpRawCov50, a.den)
				m.FalsePosSummaryOrRaw50Num = a.fpMixed50
				m.FalsePosSummaryOrRaw50Rate = ratioPtr(a.fpMixed50, a.den)
			} else {
				m.R1Num, m.R3Num, m.R8Num = a.r1, a.r3, a.r8
				m.R1 = ratioPtr(a.r1, a.den)
				m.R3 = ratioPtr(a.r3, a.den)
				m.R8 = ratioPtr(a.r8, a.den)
				m.MRR = fptr(round4(a.rrSum / float64(max(1, a.den))))
			}
			qMetrics[qt] = m
		}

		var units, terms int
		var memBytes int64
		if r.ix != nil {
			units = r.ix.UnitCount()
			terms = r.ix.TermCount()
			memBytes = r.ix.MemoryBytes()
		}
		var ansMRR *float64
		if ansDen > 0 {
			ansMRR = fptr(round4(ansRRSum / float64(ansDen)))
		}
		reports[r.name] = strategyReport{
			Strategy:           r.name,
			IndexBuildMs:       round4(r.buildMs),
			IndexUnits:         units,
			IndexTerms:         terms,
			IndexMemoryBytes:   memBytes,
			PersistentDiskB:    0,
			SchemaChanges:      0,
			ByType:             qMetrics,
			AnswerableDenom:    ansDen,
			AnswerableR1:       ratioPtr(ansR1, ansDen),
			AnswerableR3:       ratioPtr(ansR3, ansDen),
			AnswerableR8:       ratioPtr(ansR8, ansDen),
			AnswerableMRR:      ansMRR,
			SourceBindNum:      sbNum,
			SourceBindDenom:    sbDen,
			SourceBindAccuracy: ratioPtr(sbNum, sbDen),
		}
	}
	return reports
}

func benchFileSHA256(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func extractGoalQuery(goal string) string {
	fields := strings.Fields(goal)
	if len(fields) < 4 {
		return ""
	}
	n := min(len(fields), 12)
	return strings.Join(fields[:n], " ")
}

func extractDistinctRawQuery(text, summaryLower string, preferCmd bool) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < 12 || len(line) > 140 {
			continue
		}
		if preferCmd && strings.HasPrefix(line, "command: ") {
			cmd := strings.TrimSpace(strings.TrimPrefix(line, "command: "))
			if len(cmd) >= 8 && !strings.Contains(summaryLower, strings.ToLower(cmd)) {
				return threadctx.Cut(cmd, 100)
			}
		}
	}
	return ""
}

func extractErrorLineQuery(text, summaryLower string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < 14 || len(line) > 140 {
			continue
		}
		low := strings.ToLower(line)
		if (strings.Contains(low, "error") || strings.Contains(low, "traceback") || strings.Contains(low, "failed") || strings.Contains(low, "not found") || strings.Contains(low, "exception")) &&
			!strings.Contains(summaryLower, low) {
			return threadctx.Cut(line, 100)
		}
	}
	return ""
}

func extractCodeSpanQuery(text, summaryLower string) string {
	toks := rawrecall.Distinct(text, rawrecall.TokensCode)
	var picked []string
	for _, tok := range toks {
		if len(tok) >= 6 && strings.ContainsAny(tok, "/_.") && !strings.HasPrefix(tok, "#h:") && !strings.Contains(summaryLower, tok) {
			picked = append(picked, tok)
			if len(picked) == 2 {
				break
			}
		}
	}
	if len(picked) == 0 {
		return ""
	}
	return strings.Join(picked, " ")
}
