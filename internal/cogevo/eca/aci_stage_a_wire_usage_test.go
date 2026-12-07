package eca_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

type rawWireServer struct {
	mu       sync.Mutex
	handlers []func(w http.ResponseWriter, r *http.Request)
	calls    int
}

func (s *rawWireServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	idx := s.calls
	s.calls++
	var fn func(http.ResponseWriter, *http.Request)
	if idx < len(s.handlers) {
		fn = s.handlers[idx]
	} else if len(s.handlers) > 0 {
		fn = s.handlers[len(s.handlers)-1]
	}
	s.mu.Unlock()
	if fn == nil {
		http.Error(w, "no handler scripted", http.StatusInternalServerError)
		return
	}
	fn(w, r)
}

func setupRawStageAXDG(t *testing.T, disableStreaming bool, handlers ...func(w http.ResponseWriter, r *http.Request)) (*rawWireServer, config.ModelRef, config.ResolvedModel) {
	t.Helper()
	srvObj := &rawWireServer{handlers: handlers}
	srv := httptest.NewServer(http.HandlerFunc(srvObj.serve))
	t.Cleanup(srv.Close)

	xdg := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(xdg); err == nil {
		xdg = resolved
	}
	lcDir := filepath.Join(xdg, "lumencortex")
	if err := os.MkdirAll(lcDir, 0o755); err != nil {
		t.Fatalf("mkdir xdg: %v", err)
	}
	streamJSON := ""
	if disableStreaming {
		streamJSON = `,"disableStreaming":true`
	}
	rawCfg := fmt.Sprintf(`{"model":"offline/scripted","providers":{"offline":{"settings":{"baseURL":%q%s},"models":{"scripted":{"modelID":%q}}}}}`,
		srv.URL+"/v1", streamJSON, eca.StageAModelDeepSeekV41Flash)
	if err := os.WriteFile(filepath.Join(lcDir, config.FileName), []byte(rawCfg), 0o644); err != nil {
		t.Fatalf("write offline config: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	m, err := cfg.Resolve("offline/scripted")
	if err != nil {
		t.Fatalf("cfg.Resolve: %v", err)
	}
	return srvObj, config.ModelRef("offline/scripted"), m
}

func sseSingleChunkHandler(chunkJSON string, sendDone bool) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", chunkJSON)
		if sendDone {
			fmt.Fprint(w, "data: [DONE]\n\n")
		}
	}
}

func TestStageA_PositiveTokenDiscrepancy_Real80Plus1Equals140AndCoreStrictUnchanged(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	manifest := eca.BuildPhase3CorpusSpec()
	hintText := "hint-payload-for-real-80-1-140"
	placeboText := "placebo-payload-for-real-80-1-140"

	// Exact wire shape observed from live https://ai.edynasty.asia/v1 on 2026-12-06, including
	// reasoning_content AND a marker inside opaque response id to prove neither hidden reasoning
	// nor raw upstream response id text is ever persisted in wire evidence or SQLite.
	realChunk := `{"id":"SECRET_ID_MARKER_f1ab7bf8db0d45bc8eb79a6bdf972c8b","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"reasoning_content":"SECRET_REASONING_NEVER_STORE"},"finish_reason":"length"}],"usage":{"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":1},"cost":0.00001,"prompt_tokens":80,"total_tokens":140}}`
	equalChunk := `{"id":"eq-resp-1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":20,"total_tokens":100}}`
	cachedPosChunk := `{"id":"cache-pos-1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"prompt_tokens_details":{"cached_tokens":32},"completion_tokens":5,"total_tokens":110}}`
	negChunk := `{"id":"neg-resp-1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":70}}`

	// 1) Prove shared Core Provider strict semantics are 100% UNCHANGED on BOTH 80+1!=140 and 80+1>70.
	_, _, resolvedDirect := setupRawStageAXDG(t, false,
		sseSingleChunkHandler(realChunk, true),
		sseSingleChunkHandler(negChunk, true),
	)
	directProv, err := provider.FromModel(resolvedDirect, provider.Options{})
	if err != nil {
		t.Fatalf("provider.FromModel: %v", err)
	}
	respPos, err := directProv.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: hintText}}, MaxTokens: 1})
	if err != nil {
		t.Fatalf("direct Complete pos: %v", err)
	}
	if respPos.Usage.InputUsage == nil || respPos.Usage.InputUsage.InvalidTotals != 1 || respPos.Usage.PromptTokens != 80 || respPos.Usage.CompletionTokens != 1 || respPos.Usage.TotalTokens != 140 {
		t.Fatalf("shared Core wireusage MUST still mark 80+1!=140 InvalidTotals=1, got %+v", respPos.Usage)
	}
	respNeg, err := directProv.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: hintText}}, MaxTokens: 1})
	if err != nil {
		t.Fatalf("direct Complete neg: %v", err)
	}
	if respNeg.Usage.InputUsage == nil || respNeg.Usage.InputUsage.InvalidTotals != 1 || respNeg.Usage.TotalTokens != 81 {
		t.Fatalf("shared Core wireusage MUST still normalize 70->81 and mark InvalidTotals=1, got %+v", respNeg.Usage)
	}

	// 2) Stage A accepts the real 80+1!=140 positive discrepancy with ExtraTokens=59, TotalTokens=140,
	// ReasoningTokens=1, Cache=UNKNOWN, PositiveTotalDiscrepancy=true, and zero stored reasoning text.
	_, modelRef, _ := setupRawStageAXDG(t, false,
		sseSingleChunkHandler(realChunk, true),
		sseSingleChunkHandler(realChunk, true),
	)
	dbPath := filepath.Join(t.TempDir(), "stage-a-pos-80-1-140.db")
	preregReq := stageATestPreregRequest(t, "pos-discrepancy-80-1-140", now)
	preregReq.InitialTemplates.PromptTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(hintText))
	preregReq.InitialTemplates.PlaceboTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(placeboText))
	store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, preregReq)
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	defer func() { _ = store.Close() }()
	auth := stageATestOwnerAuth(spec, now)
	hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun: %v", err)
	}
	delta, err := store.ExecuteStageAHandshake(ctx, auth, hs.AttemptID, modelRef, hintText, placeboText)
	if err != nil {
		t.Fatalf("ExecuteStageAHandshake on real 80+1!=140 failed: %v", err)
	}
	if delta != 0 {
		t.Fatalf("expected delta=0, got %d", delta)
	}
	reqs, err := store.ListRequests(ctx)
	if err != nil {
		t.Fatalf("ListRequests: %v", err)
	}
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(reqs))
	}
	for i, r := range reqs {
		if !r.UsageConfirmed || r.UnconfirmedLocked || !r.PositiveTotalDiscrepancy {
			t.Fatalf("req[%d] expected confirmed positive discrepancy: %+v", i, r)
		}
		if r.PromptTokens == nil || *r.PromptTokens != 80 ||
			r.CompletionTokens == nil || *r.CompletionTokens != 1 ||
			r.ReasoningTokens == nil || *r.ReasoningTokens != 1 ||
			r.ExtraTokens != 59 ||
			r.TotalTokens == nil || *r.TotalTokens != 140 ||
			r.CacheReadTokens != nil || r.CacheWriteTokens != nil ||
			r.Sub2APIActualCostUSD != nil {
			t.Fatalf("req[%d] unexpected counters: %+v", i, r)
		}
		wantIDSHA := eca.ComputeStageASHA256Digest([]byte("SECRET_ID_MARKER_f1ab7bf8db0d45bc8eb79a6bdf972c8b"))
		if r.WireUsageEvidence == nil || !r.WireUsageEvidence.PositiveTotalDiscrepancy ||
			r.WireUsageEvidence.RequestID != r.RequestID ||
			r.WireUsageEvidence.RouteID != r.RouteID ||
			r.WireUsageEvidence.ExpectedModelID != eca.StageAModelDeepSeekV41Flash ||
			r.WireUsageEvidence.ObservedResponseModel != eca.StageAModelDeepSeekV41Flash ||
			r.WireUsageEvidence.ObservedResponseIDSHA256 != wantIDSHA ||
			r.WireUsageEvidence.DiscrepancyCode != eca.StageADiscrepancyCodePositiveTotalUnconfirmed ||
			r.WireUsageEvidence.WireTotalTokens == nil || *r.WireUsageEvidence.WireTotalTokens != 140 ||
			r.WireUsageEvidence.ExtraTokens != 59 {
			t.Fatalf("req[%d] unexpected wire evidence: %+v", i, r.WireUsageEvidence)
		}
	}
	rawDB, err := os.ReadFile(dbPath)
	if err == nil && (strings.Contains(string(rawDB), "SECRET_REASONING_NEVER_STORE") || strings.Contains(string(rawDB), "SECRET_ID_MARKER")) {
		t.Fatalf("hidden reasoning or raw opaque response id text leaked into SQLite database")
	}
	sum, err := store.AccountingSummary(ctx)
	if err != nil {
		t.Fatalf("AccountingSummary: %v", err)
	}
	if sum.HasUnconfirmedAccountingLock || sum.PositiveTotalDiscrepancyRequests != 2 ||
		sum.PromptTokens == nil || *sum.PromptTokens != 160 ||
		sum.CompletionTokens == nil || *sum.CompletionTokens != 2 ||
		sum.ReasoningTokens == nil || *sum.ReasoningTokens != 2 ||
		sum.ExtraTokens != 118 ||
		sum.TotalTokens == nil || *sum.TotalTokens != 280 ||
		sum.ActualCostUSD != nil || sum.ActualCostUSDStatus != "unknown" {
		t.Fatalf("unexpected accounting summary: %+v", sum)
	}

	// 3) Normal exact equality (80+20=100) + valid cached positive discrepancy (80+5<110, cached=32).
	_, modelRef2, _ := setupRawStageAXDG(t, false,
		sseSingleChunkHandler(equalChunk, true),
		sseSingleChunkHandler(cachedPosChunk, true),
	)
	dbPath2 := filepath.Join(t.TempDir(), "stage-a-equal-and-cached-pos.db")
	preregReq2 := stageATestPreregRequest(t, "equal-and-cached-pos", now)
	preregReq2.InitialTemplates.PromptTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(hintText))
	preregReq2.InitialTemplates.PlaceboTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(placeboText))
	store2, spec2, err := eca.PreregisterStageAOptionA(ctx, dbPath2, &manifest, eca.FrozenPhase3CorpusManifestSHA256, preregReq2)
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA 2: %v", err)
	}
	defer func() { _ = store2.Close() }()
	auth2 := stageATestOwnerAuth(spec2, now)
	hs2, err := store2.BeginHandshakeRun(ctx, auth2, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun 2: %v", err)
	}
	if _, err := store2.ExecuteStageAHandshake(ctx, auth2, hs2.AttemptID, modelRef2, hintText, placeboText); err != nil {
		t.Fatalf("ExecuteStageAHandshake 2: %v", err)
	}
	reqs2, err := store2.ListRequests(ctx)
	if err != nil || len(reqs2) != 2 {
		t.Fatalf("ListRequests 2: len=%d err=%v", len(reqs2), err)
	}
	if reqs2[0].PositiveTotalDiscrepancy || reqs2[0].ExtraTokens != 0 || *reqs2[0].TotalTokens != 100 {
		t.Fatalf("normal equal request mishandled: %+v", reqs2[0])
	}
	if !reqs2[1].PositiveTotalDiscrepancy || reqs2[1].ExtraTokens != 25 || *reqs2[1].TotalTokens != 110 ||
		reqs2[1].CacheReadTokens == nil || *reqs2[1].CacheReadTokens != 32 {
		t.Fatalf("cached positive discrepancy request mishandled: %+v", reqs2[1])
	}

	// 4) Also verify non-streaming JSON positive discrepancy observer path via internal test
	// (provider/openai config always uses streaming; non-stream JSON is covered in internal unit test).
}

func TestStageA_PositiveTokenDiscrepancy_StrictRejectionMatrix(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	manifest := eca.BuildPhase3CorpusSpec()
	hintText := "hint-reject-matrix"
	placeboText := "placebo-reject-matrix"

	cases := []struct {
		name    string
		handler func(http.ResponseWriter, *http.Request)
	}{
		{
			name:    "negative_discrepancy_normalized_by_core_max",
			handler: sseSingleChunkHandler(`{"id":"c1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":70}}`, true),
		},
		{
			name:    "invalid_total_string_normalized_by_core",
			handler: sseSingleChunkHandler(`{"id":"c2","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":"bad"}}`, true),
		},
		{
			name:    "invalid_total_float",
			handler: sseSingleChunkHandler(`{"id":"c3","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140.5}}`, true),
		},
		{
			name:    "invalid_total_negative",
			handler: sseSingleChunkHandler(`{"id":"c4","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":-5}}`, true),
		},
		{
			name:    "missing_prompt_tokens",
			handler: sseSingleChunkHandler(`{"id":"c5","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name:    "missing_completion_tokens",
			handler: sseSingleChunkHandler(`{"id":"c6","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"total_tokens":140}}`, true),
		},
		{
			name:    "cache_conflict_hit_plus_miss_mismatch",
			handler: sseSingleChunkHandler(`{"id":"c7","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"prompt_cache_hit_tokens":30,"prompt_cache_miss_tokens":40,"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name:    "cache_conflict_exceeds_prompt",
			handler: sseSingleChunkHandler(`{"id":"c8","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"prompt_tokens_details":{"cached_tokens":90},"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name:    "cache_conflict_hit_vs_details",
			handler: sseSingleChunkHandler(`{"id":"c9","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"prompt_cache_hit_tokens":20,"prompt_tokens_details":{"cached_tokens":30},"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name:    "cache_malformed_details",
			handler: sseSingleChunkHandler(`{"id":"c10","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"prompt_tokens_details":false,"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name:    "integer_overflow_total",
			handler: sseSingleChunkHandler(`{"id":"c11","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":99999999999999999999999}}`, true),
		},
		{
			name:    "integer_overflow_prompt_plus_completion",
			handler: sseSingleChunkHandler(`{"id":"c12","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9223372036854775807,"completion_tokens":1,"total_tokens":9223372036854775807}}`, true),
		},
		{
			name:    "conflicting_duplicate_json_key_in_usage",
			handler: sseSingleChunkHandler(`{"id":"c13","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"prompt_tokens":81,"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name: "conflicting_prompt_or_rollback_usage_across_sse_chunks",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"c14","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"}}],"usage":{"prompt_tokens":80,"completion_tokens":2,"total_tokens":141}}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"c14","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			},
		},
		{
			name:    "sse_incomplete_truncated_without_finish_or_done",
			handler: sseSingleChunkHandler(`{"id":"c15","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"}}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`, false),
		},
		{
			name:    "model_drift_in_response",
			handler: sseSingleChunkHandler(`{"id":"c16","model":"deepseek-v4.1-flash-economy","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name:    "reasoning_tokens_exceeds_completion",
			handler: sseSingleChunkHandler(`{"id":"c17","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":2},"total_tokens":140}}`, true),
		},
		{
			name: "post_finish_non_empty_choices_rejected_by_core",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"c18","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"c18","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"late"}}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			},
		},
		{
			name: "trailing_drain_cap_exceeded_after_done",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				fmt.Fprint(w, `data: {"id":"c19","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				// Exceed Core's 4 KiB post-terminal drain cap -> Core emits POST_TERMINAL_DRAIN_CAP_EXCEEDED
				// and DrainStatusCapExceeded; Stage A fails closed for usage confirmation.
				fmt.Fprintf(w, ": %s\n\n", strings.Repeat("x", 5000))
				if flusher != nil {
					flusher.Flush()
				}
			},
		},
		{
			name: "mid_stream_model_identity_conflict_rejected_by_core",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"c19b","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"}}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"c19b","model":"deepseek-v4.1-flash-sg","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			},
		},
		{
			name:    "positive_discrepancy_missing_observed_model",
			handler: sseSingleChunkHandler(`{"id":"c20","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`, true),
		},
		{
			name:    "positive_discrepancy_null_observed_model",
			handler: sseSingleChunkHandler(`{"id":"c21","model":null,"choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`, true),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, modelRef, _ := setupRawStageAXDG(t, false, tc.handler)
			dbPath := filepath.Join(t.TempDir(), tc.name+".db")
			preregReq := stageATestPreregRequest(t, "reject-"+tc.name, now)
			preregReq.InitialTemplates.PromptTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(hintText))
			preregReq.InitialTemplates.PlaceboTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(placeboText))
			store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, preregReq)
			if err != nil {
				t.Fatalf("PreregisterStageAOptionA: %v", err)
			}
			defer func() { _ = store.Close() }()
			auth := stageATestOwnerAuth(spec, now)
			hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
			if err != nil {
				t.Fatalf("BeginHandshakeRun: %v", err)
			}
			_, err = store.ExecuteStageAHandshake(ctx, auth, hs.AttemptID, modelRef, hintText, placeboText)
			if err == nil {
				t.Fatalf("expected failure for %s, got nil", tc.name)
			}
			if srv.calls != 1 {
				t.Fatalf("fail-closed must stop after 1 request, saw %d calls", srv.calls)
			}
			reqs, listErr := store.ListRequests(ctx)
			if listErr != nil || len(reqs) != 1 {
				t.Fatalf("expected 1 persisted request, got len=%d err=%v", len(reqs), listErr)
			}
			if reqs[0].UsageConfirmed || !reqs[0].UnconfirmedLocked {
				t.Fatalf("expected unconfirmed_locked=true & usage_confirmed=false for %s, got %+v", tc.name, reqs[0])
			}
			sum, _ := store.AccountingSummary(ctx)
			if !sum.HasUnconfirmedAccountingLock {
				t.Fatalf("expected store-wide unconfirmed lock active for %s", tc.name)
			}
			// For non-transport/non-malformed-adapter cases (where Core returned a valid ProviderResponse
			// whose usage/meta failed Stage A confirmation), error MUST specifically be ErrStageAUnconfirmedAccountingLocked.
			adapterRejected := tc.name == "sse_incomplete_truncated_without_finish_or_done" ||
				tc.name == "post_finish_non_empty_choices_rejected_by_core" ||
				tc.name == "mid_stream_model_identity_conflict_rejected_by_core"
			if !adapterRejected && !errors.Is(err, eca.ErrStageAUnconfirmedAccountingLocked) {
				t.Fatalf("expected ErrStageAUnconfirmedAccountingLocked for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestStageA_ReconciliationAuditIdempotencyMultiLockAndLegacyUpgrade(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	manifest := eca.BuildPhase3CorpusSpec()
	hintText := "hint-reconcile"
	placeboText := "placebo-reconcile"

	// Create a store and trigger an unconfirmed lock on a real metered request (negative discrepancy
	// simulating an old-binary lock on a succeeded forwarded request), then simulate legacy schema
	// compatibility on OpenStageAStore + test full reconciliation semantics.
	negChunk := `{"id":"legacy-1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":70}}`
	_, modelRef, _ := setupRawStageAXDG(t, false, sseSingleChunkHandler(negChunk, true))

	dbPath := filepath.Join(t.TempDir(), "stage-a-reconcile.db")
	preregReq := stageATestPreregRequest(t, "reconcile-audit-idempotency", now)
	preregReq.InitialTemplates.PromptTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(hintText))
	preregReq.InitialTemplates.PlaceboTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(placeboText))
	store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, preregReq)
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	auth := stageATestOwnerAuth(spec, now)
	hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun: %v", err)
	}
	// Pre-register a second request on the same attempt before triggering the first lock so we can
	// settle BOTH as unconfirmed-locked and prove global lock stays active until ALL are reconciled.
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-second-locked", AttemptID: hs.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); err != nil {
		t.Fatalf("RecordRequestStart second: %v", err)
	}
	if _, err := store.ExecuteStageAHandshake(ctx, auth, hs.AttemptID, modelRef, hintText, placeboText); !errors.Is(err, eca.ErrStageAUnconfirmedAccountingLocked) {
		t.Fatalf("expected ErrStageAUnconfirmedAccountingLocked, got %v", err)
	}
	if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
		RequestID: "req-second-locked", Status: eca.StageARequestUnconfirmed,
		CacheInclusiveInPrompt: true, UsageConfirmed: false, FinishedAt: now,
	}); err != nil {
		t.Fatalf("SettleRequest second: %v", err)
	}
	reqs, err := store.ListRequests(ctx)
	if err != nil || len(reqs) != 2 {
		t.Fatalf("expected 2 requests, got len=%d err=%v", len(reqs), err)
	}
	var meteredReqID string
	for _, r := range reqs {
		if r.RequestID != "req-second-locked" {
			meteredReqID = r.RequestID
		}
	}
	if meteredReqID == "" {
		t.Fatalf("missing metered request in %+v", reqs)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Simulate reopening a pre-upgrade DB that lacks stage_a_usage_reconciliations table.
	rawSQL, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := rawSQL.ExecContext(ctx, `DROP TABLE stage_a_usage_reconciliations`); err != nil {
		t.Fatalf("drop table for legacy migration test: %v", err)
	}
	_ = rawSQL.Close()

	reopened, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("OpenStageAStore after legacy schema: %v", err)
	}

	p80, c1, r1, t140, t70, cr10, cm75 := int64(80), int64(1), int64(1), int64(140), int64(70), int64(10), int64(75)
	validEv := &eca.StageAWireUsageEvidence{
		RequestID:                meteredReqID,
		RouteID:                  spec.RouteID,
		ExpectedModelID:          eca.StageAModelDeepSeekV41Flash,
		ObservedResponseModel:    eca.StageAModelDeepSeekV41Flash,
		ObservedResponseIDSHA256: eca.ComputeStageASHA256Digest([]byte("f1ab7bf8db0d45bc8eb79a6bdf972c8b")),
		HTTPStatus:               http.StatusOK,
		StreamMode:               true,
		StreamComplete:           true,
		WirePromptTokens:         &p80,
		WireCompletionTokens:     &c1,
		WireTotalTokens:          &t140,
		WireReasoningTokens:      &r1,
		PositiveTotalDiscrepancy: true,
		ExtraTokens:              59,
		DiscrepancyCode:          eca.StageADiscrepancyCodePositiveTotalUnconfirmed,
		SourceEvidenceRef:        "correlation-proxy.jsonl#L1",
	}

	// Reject bad correlation, missing evidence on ANY metered unlock (even ExtraTokens=0),
	// optional counter parity mismatch (reasoning/cache), missing observed model, arbitrary text,
	// or negative discrepancy.
	badCases := []eca.StageARequestSettlement{
		{
			// P1-1: metered unlock with ExtraTokens=0 and NO wire evidence MUST be rejected!
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1,
			CacheInclusiveInPrompt: true, ExtraTokens: 0, PositiveTotalDiscrepancy: false, UsageConfirmed: true,
			WireUsageEvidence: nil,
		},
		{
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: nil, // missing evidence
		},
		{
			// P1-2a: WireReasoningTokens=nil cannot write ReasoningTokens=1 into ledger!
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: meteredReqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t140,
				WireReasoningTokens: nil, PositiveTotalDiscrepancy: true, ExtraTokens: 59,
			},
		},
		{
			// P1-2b: WireCacheMiss=75 with nil WireCacheRead cannot write CacheRead=10 (75+10!=80)!
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, CacheReadTokens: &cr10,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: meteredReqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t140,
				WireCacheMissTokens: &cm75, PositiveTotalDiscrepancy: true, ExtraTokens: 59,
			},
		},
		{
			// P1-4: positive discrepancy reconciliation requires explicit non-empty ObservedResponseModel!
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: meteredReqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: "",
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t140,
				WireReasoningTokens: &r1, PositiveTotalDiscrepancy: true, ExtraTokens: 59,
			},
		},
		{
			// P2-2a: arbitrary prose in SourceEvidenceRef MUST be rejected!
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			SourceEvidenceRef: "arbitrary prose with spaces\nand hidden text",
			WireUsageEvidence: validEv,
		},
		{
			// P2-2b: arbitrary DiscrepancyCode MUST be rejected!
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: meteredReqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t140,
				WireReasoningTokens: &r1, PositiveTotalDiscrepancy: true, ExtraTokens: 59,
				DiscrepancyCode: "FREE_TEXT_NOTE_NOT_ALLOWED",
			},
		},
		{
			// P2-2c: non-SHA256 ObservedResponseIDSHA256 MUST be rejected!
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: meteredReqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseIDSHA256: "raw-unhashed-response-id",
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t140,
				WireReasoningTokens: &r1, PositiveTotalDiscrepancy: true, ExtraTokens: 59,
			},
		},
		{
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: "wrong-request-id", RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t140,
				WireReasoningTokens: &r1, PositiveTotalDiscrepancy: true, ExtraTokens: 59,
			},
		},
		{
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: meteredReqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: "deepseek-v4.1-flash-economy",
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t140,
				WireReasoningTokens: &r1, PositiveTotalDiscrepancy: true, ExtraTokens: 59,
			},
		},
		{
			// Round 2 P2-1: unchecked st.UpstreamResponseModel="PRIVATE_MARKER" MUST be rejected!
			RequestID: meteredReqID, UpstreamResponseModel: "PRIVATE_MARKER",
			PromptTokens: &p80, CompletionTokens: &c1, ReasoningTokens: &r1,
			CacheInclusiveInPrompt: true, ExtraTokens: 59, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: validEv,
		},
		{
			RequestID: meteredReqID, PromptTokens: &p80, CompletionTokens: &c1,
			CacheInclusiveInPrompt: true, ExtraTokens: 0, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: meteredReqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
				HTTPStatus: 200, StreamComplete: true, WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &t70,
				PositiveTotalDiscrepancy: true, ExtraTokens: 0,
			},
		},
	}
	for i, bad := range badCases {
		if err := reopened.ReconcileUnconfirmedRequestUsage(ctx, bad); err == nil {
			t.Fatalf("bad reconciliation case %d unexpectedly succeeded", i)
		}
	}

	// Reconcile the first (metered) request with authoritative 80 / 1 / reasoning=1 / extra=59 / total=140 evidence.
	goodSt := eca.StageARequestSettlement{
		RequestID:                meteredReqID,
		PromptTokens:             &p80,
		CompletionTokens:         &c1,
		ReasoningTokens:          &r1,
		CacheInclusiveInPrompt:   true,
		ExtraTokens:              59,
		PositiveTotalDiscrepancy: true,
		WireUsageEvidence:        validEv,
		SourceEvidenceRef:        "correlation-proxy.jsonl#L1",
		UsageConfirmed:           true,
		FinishedAt:               now,
	}
	if err := reopened.ReconcileUnconfirmedRequestUsage(ctx, goodSt); err != nil {
		t.Fatalf("ReconcileUnconfirmedRequestUsage valid: %v", err)
	}

	// Global lock MUST remain active because req-second-locked is still unconfirmed_locked=1!
	sumMid, err := reopened.AccountingSummary(ctx)
	if err != nil {
		t.Fatalf("AccountingSummary mid: %v", err)
	}
	if !sumMid.HasUnconfirmedAccountingLock {
		t.Fatalf("global lock MUST remain active while second request is still locked")
	}
	if _, err := reopened.MarkInterruptedAttempt(ctx, hs.AttemptID, "close handshake after partial reconcile", now); err != nil {
		t.Fatalf("MarkInterruptedAttempt: %v", err)
	}
	if _, err := reopened.BeginHandshakeRun(ctx, auth, 2, now); !errors.Is(err, eca.ErrStageAUnconfirmedAccountingLocked) {
		t.Fatalf("expected global lock to block BeginHandshakeRun while second request locked, got %v", err)
	}

	// Verify append-only reconciliation audit preserved prior unconfirmed state.
	recs, err := reopened.ListUsageReconciliations(ctx)
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 reconciliation audit entry, got len=%d err=%v", len(recs), err)
	}
	if recs[0].RequestID != meteredReqID || recs[0].PriorStatus != eca.StageARequestSucceeded ||
		recs[0].PriorUsageConfirmed || !recs[0].PriorUnconfirmedLocked ||
		recs[0].PromptTokens != 80 || recs[0].CompletionTokens != 1 ||
		recs[0].ReasoningTokens == nil || *recs[0].ReasoningTokens != 1 ||
		recs[0].ExtraTokens != 59 || recs[0].TotalTokens != 140 ||
		!recs[0].PositiveTotalDiscrepancy || recs[0].SourceEvidenceRef != "correlation-proxy.jsonl#L1" {
		t.Fatalf("unexpected reconciliation audit record: %+v", recs[0])
	}

	// Repeated identical reconciliation MUST be idempotent (no error, no duplicate audit row).
	if err := reopened.ReconcileUnconfirmedRequestUsage(ctx, goodSt); err != nil {
		t.Fatalf("repeated identical reconciliation should be idempotent, got %v", err)
	}
	recsAfterRepeat, _ := reopened.ListUsageReconciliations(ctx)
	if len(recsAfterRepeat) != 1 {
		t.Fatalf("idempotent repeat must not append duplicate audit row, got %d", len(recsAfterRepeat))
	}

	// Conflicting re-reconciliation MUST fail closed.
	p81 := int64(81)
	conflictSt := goodSt
	conflictSt.PromptTokens = &p81
	if err := reopened.ReconcileUnconfirmedRequestUsage(ctx, conflictSt); err == nil {
		t.Fatalf("conflicting re-reconciliation must fail")
	}

	// Reconcile the second locked request -> global lock MUST clear now!
	if err := reopened.ReconcileUnconfirmedRequestUsage(ctx, eca.StageARequestSettlement{
		RequestID: "req-second-locked", PromptTokens: int64Ptr(10), CompletionTokens: int64Ptr(2),
		CacheInclusiveInPrompt: true, UsageConfirmed: true, FinishedAt: now,
	}); err != nil {
		t.Fatalf("reconcile second request: %v", err)
	}
	sumCleared, err := reopened.AccountingSummary(ctx)
	if err != nil {
		t.Fatalf("AccountingSummary cleared: %v", err)
	}
	if sumCleared.HasUnconfirmedAccountingLock {
		t.Fatalf("expected global lock cleared after all requests reconciled")
	}
	_ = reopened.Close()

	// Post-restart idempotency check!
	reopened2, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("OpenStageAStore restart: %v", err)
	}
	defer func() { _ = reopened2.Close() }()
	if err := reopened2.ReconcileUnconfirmedRequestUsage(ctx, goodSt); err != nil {
		t.Fatalf("post-restart identical reconciliation must be idempotent, got %v", err)
	}
	recsAfterRestart, err := reopened2.ListUsageReconciliations(ctx)
	if err != nil || len(recsAfterRestart) != 2 {
		t.Fatalf("expected exactly 2 reconciliation audit rows after restart, got len=%d err=%v", len(recsAfterRestart), err)
	}
	// Verify store is unlocked after restart and can reserve handshake slot 2 cleanly.
	if _, err := reopened2.BeginHandshakeRun(ctx, auth, 2, now); err != nil {
		t.Fatalf("expected unlocked store after restart reconciliation, got %v", err)
	}
}

func TestStageA_AccountingSummaryOverflowDoesNotWrapNegative(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	manifest := eca.BuildPhase3CorpusSpec()
	dbPath := filepath.Join(t.TempDir(), "stage-a-summary-overflow.db")
	_ = stageATestXDG(t)
	store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest(t, "summary-overflow", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	defer func() { _ = store.Close() }()
	auth := stageATestOwnerAuth(spec, now)
	hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun: %v", err)
	}

	// Exact Sol P2-1 counterexample: 5 individually valid 80/1/2305843009213693951 requests
	// whose sum overflows int64 MUST return an explicit overflow error instead of wrapping negative.
	const hugeTotal int64 = 2305843009213693951
	p80, c1 := int64(80), int64(1)
	extra := hugeTotal - p80 - c1
	for i := 0; i < 5; i++ {
		reqID := fmt.Sprintf("req-huge-%d", i)
		if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
			RequestID: reqID, AttemptID: hs.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
		}); err != nil {
			t.Fatalf("RecordRequestStart %d: %v", i, err)
		}
		if err := store.MarkRequestForwarded(ctx, reqID); err != nil {
			t.Fatalf("MarkRequestForwarded %d: %v", i, err)
		}
		tot := hugeTotal
		if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
			RequestID: reqID, Status: eca.StageARequestSucceeded,
			PromptTokens: &p80, CompletionTokens: &c1, ExtraTokens: extra,
			CacheInclusiveInPrompt: true, PositiveTotalDiscrepancy: true, UsageConfirmed: true,
			WireUsageEvidence: &eca.StageAWireUsageEvidence{
				RequestID: reqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
				ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
				HTTPStatus: http.StatusOK, StreamMode: true, StreamComplete: true,
				WirePromptTokens: &p80, WireCompletionTokens: &c1, WireTotalTokens: &tot,
				PositiveTotalDiscrepancy: true, ExtraTokens: extra,
				DiscrepancyCode: eca.StageADiscrepancyCodePositiveTotalUnconfirmed,
			},
			FinishedAt: now,
		}); err != nil {
			t.Fatalf("SettleRequest %d: %v", i, err)
		}
	}

	sum, err := store.AccountingSummary(ctx)
	if err == nil {
		t.Fatalf("expected explicit overflow error from AccountingSummary, got wrapped summary: %+v", sum)
	}
	if !errors.Is(err, eca.ErrStageAPreregistrationInvalid) || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("expected overflow error, got %v", err)
	}
}

func TestStageA_FailedRequestZeroUsageRequiresAuthoritativeEvidence(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	manifest := eca.BuildPhase3CorpusSpec()
	hintText := "hint-failed-zero"
	placeboText := "placebo-failed-zero"

	for _, tc := range []struct {
		name    string
		handler func(w http.ResponseWriter, r *http.Request)
	}{
		{
			name: "http_502_bad_gateway",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "upstream gateway 502", http.StatusBadGateway)
			},
		},
		{
			name: "truncated_sse_stream",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`+"\n\n")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, modelRef, _ := setupRawStageAXDG(t, false, tc.handler)
			dbPath := filepath.Join(t.TempDir(), "stage-a-failed-zero.db")
			preregReq := stageATestPreregRequest(t, "failed-zero-auth-"+tc.name, now)
			preregReq.InitialTemplates.PromptTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(hintText))
			preregReq.InitialTemplates.PlaceboTemplateSHA256 = eca.ComputeStageASHA256Digest([]byte(placeboText))
			store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, preregReq)
			if err != nil {
				t.Fatalf("PreregisterStageAOptionA: %v", err)
			}
			defer func() { _ = store.Close() }()
			auth := stageATestOwnerAuth(spec, now)
			hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
			if err != nil {
				t.Fatalf("BeginHandshakeRun: %v", err)
			}
			if _, err := store.ExecuteStageAHandshake(ctx, auth, hs.AttemptID, modelRef, hintText, placeboText); err == nil {
				t.Fatalf("expected failure for %s", tc.name)
			}
			reqs, err := store.ListRequests(ctx)
			if err != nil || len(reqs) != 1 || reqs[0].Status != eca.StageARequestFailed || !reqs[0].UnconfirmedLocked {
				t.Fatalf("expected 1 locked failed request, got %+v err=%v", reqs, err)
			}
			reqID := reqs[0].RequestID
			z := int64(0)

			// Sol Round 2 & Round 3 P1 counterexamples: NO caller-constructed zero-usage claim
			// (whether HTTPStatus=0, HTTPStatus=502+SourceEvidenceRef, or even a forged HTTPStatus=200
			// + StreamComplete=true) may clear the accounting lock of a failed metered request without
			// a verified upstream usage record; usage MUST remain UNKNOWN and lock MUST stay active.
			unverified := []*eca.StageAWireUsageEvidence{
				{
					RequestID: reqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
					HTTPStatus: 0, StreamComplete: false,
					WirePromptTokens: &z, WireCompletionTokens: &z, WireTotalTokens: &z,
				},
				{
					RequestID: reqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
					HTTPStatus: http.StatusBadGateway, StreamComplete: false,
					WirePromptTokens: &z, WireCompletionTokens: &z, WireTotalTokens: &z,
					SourceEvidenceRef: "sub2api:usage_logs#zero",
				},
				{
					RequestID: reqID, RouteID: spec.RouteID, ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
					ObservedResponseModel: eca.StageAModelDeepSeekV41Flash,
					HTTPStatus: http.StatusOK, StreamComplete: true,
					WirePromptTokens: &z, WireCompletionTokens: &z, WireTotalTokens: &z,
					SourceEvidenceRef: "forged-200:zero",
				},
			}
			for i, ev := range unverified {
				if err := store.ReconcileUnconfirmedRequestUsage(ctx, eca.StageARequestSettlement{
					RequestID: reqID, PromptTokens: &z, CompletionTokens: &z,
					CacheInclusiveInPrompt: true, UsageConfirmed: true, WireUsageEvidence: ev,
				}); !errors.Is(err, eca.ErrStageAUnconfirmedAccountingLocked) {
					t.Fatalf("unverified zero-usage claim %d returned %v, want ErrStageAUnconfirmedAccountingLocked", i, err)
				}
			}
			sumLocked, err := store.AccountingSummary(ctx)
			if err != nil || !sumLocked.HasUnconfirmedAccountingLock || sumLocked.TotalTokens != nil || sumLocked.TotalTokensStatus != "unknown" {
				t.Fatalf("expected lock active and usage UNKNOWN after rejected zero-usage claims, sum=%+v err=%v", sumLocked, err)
			}
		})
	}
}

func TestStageA_SettleRequestRejectsUncheckedUpstreamResponseModelWithoutWireEvidence(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	manifest := eca.BuildPhase3CorpusSpec()
	setupRawStageAXDG(t, false, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unused", http.StatusBadGateway)
	})
	dbPath := filepath.Join(t.TempDir(), "stage-a-settle-model.db")
	store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest(t, "settle-model-guard", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	defer func() { _ = store.Close() }()
	auth := stageATestOwnerAuth(spec, now)
	hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun: %v", err)
	}
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-unchecked-model", AttemptID: hs.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); err != nil {
		t.Fatalf("RecordRequestStart: %v", err)
	}
	// Sol Round 3 P2 counterexample: direct SettleRequest with Status=failed,
	// UpstreamResponseModel="PRIVATE_MARKER", and nil WireUsageEvidence MUST be rejected and never persisted.
	if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
		RequestID:              "req-unchecked-model",
		Status:                 eca.StageARequestFailed,
		UpstreamResponseModel:  "PRIVATE_MARKER",
		CacheInclusiveInPrompt: true,
		UsageConfirmed:         false,
	}); !errors.Is(err, eca.ErrStageAPreregistrationInvalid) {
		t.Fatalf("expected ErrStageAPreregistrationInvalid for unchecked upstreamResponseModel without wire evidence, got %v", err)
	}
	reqs, err := store.ListRequests(ctx)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("ListRequests: %+v err=%v", reqs, err)
	}
	if reqs[0].UpstreamResponseModel != "" {
		t.Fatalf("PRIVATE_MARKER was persisted to stage_a_requests: %q", reqs[0].UpstreamResponseModel)
	}
}
