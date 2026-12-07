package eca_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

func setupMockProviderModel(t *testing.T, pkg, modelID string, handler http.HandlerFunc) (config.ModelRef, config.ResolvedModel) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	xdg := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(xdg); err == nil {
		xdg = resolved
	}
	lcDir := filepath.Join(xdg, "lumencortex")
	if err := os.MkdirAll(lcDir, 0o755); err != nil {
		t.Fatalf("mkdir xdg: %v", err)
	}
	endpointURL := srv.URL + "/v1"
	pkgJSON := ""
	if pkg != "" {
		pkgJSON = fmt.Sprintf(`"package":%q,`, pkg)
	}
	rawCfg := fmt.Sprintf(`{"model":"mock/m","providers":{"mock":{%s"settings":{"baseURL":%q,"apiKey":"{env:MOCK_TEST_KEY}"},"models":{"m":{"modelID":%q}}}}}`,
		pkgJSON, endpointURL, modelID)
	if err := os.WriteFile(filepath.Join(lcDir, config.FileName), []byte(rawCfg), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("MOCK_TEST_KEY", "sk-test-offline-never-leak")
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	resolved, err := cfg.Resolve("mock/m")
	if err != nil {
		t.Fatalf("cfg.Resolve: %v", err)
	}
	return config.ModelRef("mock/m"), resolved
}

// TestProviderConsumerConvergence_12ScenarioMatrix verifies all 12 WP-A5 scenarios end-to-end
// through Core's unified provider adapters (provider/openai and provider/anthropic) and
// Cognitive's converged canonical consumer (EvaluateCanonicalProviderResponse).
func TestProviderConsumerConvergence_12ScenarioMatrix(t *testing.T) {
	ctx := context.Background()

	// Scenario 1: Standard OpenAI non-streaming JSON.
	t.Run("01_standard_openai_json", func(t *testing.T) {
		_, resolved := setupMockProviderModel(t, "openai-compatible", "gpt-4o-mini-mock", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"id":"chatcmpl-01","model":"gpt-4o-mini-mock","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":42,"completion_tokens":8,"total_tokens":50,"prompt_tokens_details":{"cached_tokens":12}}}`)
		})
		prov, err := provider.FromModel(resolved, provider.Options{DisableStreaming: true})
		if err != nil {
			t.Fatalf("FromModel: %v", err)
		}
		resp, callErr := prov.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		eval := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-01", RouteID: eca.StageARouteID(resolved), ExpectedModelID: "gpt-4o-mini-mock",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, resp, callErr)
		if callErr != nil || !eval.UsageConfirmed || eval.ExecutionValidity != eca.ExecutionValid ||
			eval.UsageQuality != eca.UsageExactConfirmed || eval.StreamMode || !eval.StreamComplete ||
			*eval.PromptTokens != 42 || *eval.CompletionTokens != 8 || *eval.TotalTokens != 50 ||
			eval.CacheReadTokens == nil || *eval.CacheReadTokens != 12 || eval.ReasoningTokens != nil ||
			eval.BillingQuality != eca.BillingUnknown || eval.ActualCostUSD != nil {
			t.Fatalf("scenario 01 mismatch: err=%v eval=%+v", callErr, eval)
		}
	})

	// Scenario 2: Standard OpenAI SSE streaming.
	t.Run("02_openai_sse_streaming", func(t *testing.T) {
		_, resolved := setupMockProviderModel(t, "openai-compatible", "gpt-4o-mini-mock", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"chatcmpl-02","model":"gpt-4o-mini-mock","choices":[{"index":0,"delta":{"role":"assistant","content":"hel"}}]}`+"\n\n")
			_, _ = fmt.Fprint(w, `data: {"id":"chatcmpl-02","model":"gpt-4o-mini-mock","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}]}`+"\n\n")
			_, _ = fmt.Fprint(w, `data: {"id":"chatcmpl-02","model":"gpt-4o-mini-mock","choices":[],"usage":{"prompt_tokens":30,"completion_tokens":10,"total_tokens":40,"prompt_cache_hit_tokens":10,"prompt_cache_miss_tokens":20}}`+"\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		})
		prov, err := provider.FromModel(resolved, provider.Options{})
		if err != nil {
			t.Fatalf("FromModel: %v", err)
		}
		resp, callErr := prov.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		eval := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-02", RouteID: eca.StageARouteID(resolved), ExpectedModelID: "gpt-4o-mini-mock",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, resp, callErr)
		if callErr != nil || resp.Message.Content != "hello" || !eval.UsageConfirmed ||
			!eval.StreamMode || !eval.StreamComplete || eval.Termination != protocol.TerminationDoneSentinel ||
			eval.DrainStatus != protocol.DrainStatusEOFClean || *eval.TotalTokens != 40 ||
			*eval.CacheReadTokens != 10 || *eval.CacheMissTokens != 20 {
			t.Fatalf("scenario 02 mismatch: err=%v resp=%+v eval=%+v", callErr, resp, eval)
		}
	})

	// Scenario 3: DeepSeek thinking-enabled SSE (sanitized 2026-12-06 fixture 80+1->140 + reasoning_content + inline cost hint).
	t.Run("03_deepseek_thinking_sse_sanitized_fixture", func(t *testing.T) {
		fixture := `{"id":"RAW_UPSTREAM_ID_DO_NOT_STORE","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"reasoning_content":"PRIVATE_COT_MUST_NEVER_PERSIST","content":"ok"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":1},"total_tokens":140,"cost":0.00001}}`
		_, resolved := setupMockProviderModel(t, "openai-compatible", eca.StageAModelDeepSeekV41Flash, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", fixture)
		})
		prov, err := provider.FromModel(resolved, provider.Options{})
		if err != nil {
			t.Fatalf("FromModel: %v", err)
		}
		resp, callErr := prov.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}, MaxTokens: 1})
		eval := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-03", RouteID: eca.StageARouteID(resolved), ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, resp, callErr)
		if callErr != nil || !eval.UsageConfirmed || eval.UsageQuality != eca.UsagePositiveDiscrepancyConfirmed ||
			!eval.PositiveTotalDiscrepancy || eval.ExtraTokens != 59 || *eval.TotalTokens != 140 ||
			*eval.ReasoningTokens != 1 || eval.CacheReadTokens != nil || !eval.CacheFieldsUnknown ||
			eval.BillingQuality != eca.BillingInlineHintUnverified || eval.ActualCostUSD != nil ||
			eval.ProviderInlineCostHintUSD == nil || *eval.ProviderInlineCostHintUSD != 0.00001 ||
			eval.StatisticalEligibility != eca.StatEligibleWithDisclosure {
			t.Fatalf("scenario 03 mismatch: err=%v eval=%+v", callErr, eval)
		}
		rawEval, _ := json.Marshal(eval)
		if strings.Contains(string(rawEval), "RAW_UPSTREAM_ID_DO_NOT_STORE") || strings.Contains(string(rawEval), "PRIVATE_COT_MUST_NEVER_PERSIST") {
			t.Fatalf("privacy leak in canonical evaluation JSON: %s", rawEval)
		}
	})

	// Scenario 4: Anthropic Messages usage structure (non-streaming JSON & SSE streaming, no cache double-count).
	t.Run("04_anthropic_usage_structure", func(t *testing.T) {
		_, resolvedJSON := setupMockProviderModel(t, "anthropic-messages", "claude-mock-4", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"id":"msg_ant_01","type":"message","role":"assistant","model":"claude-mock-4","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":100,"cache_read_input_tokens":40,"cache_creation_input_tokens":10,"output_tokens":25}}`)
		})
		provJSON, err := provider.FromModel(resolvedJSON, provider.Options{DisableStreaming: true})
		if err != nil {
			t.Fatalf("FromModel anthropic json: %v", err)
		}
		respJSON, callErr := provJSON.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		evalJSON := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-04a", RouteID: eca.StageARouteID(resolvedJSON), ExpectedModelID: "claude-mock-4",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, respJSON, callErr)
		// Core normalizes PromptTokens = 100 + 40 + 10 = 150 (inclusive); TotalTokens = 150 + 25 = 175 (no double-count!).
		if callErr != nil || !evalJSON.UsageConfirmed || evalJSON.UsageQuality != eca.UsageExactConfirmed ||
			*evalJSON.PromptTokens != 150 || *evalJSON.CompletionTokens != 25 || *evalJSON.TotalTokens != 175 ||
			*evalJSON.CacheReadTokens != 40 || *evalJSON.CacheWriteTokens != 10 || *evalJSON.CacheMissTokens != 100 ||
			!evalJSON.CacheInclusiveInPrompt {
			t.Fatalf("scenario 04 JSON mismatch: err=%v eval=%+v", callErr, evalJSON)
		}

		// Also verify Anthropic SSE streaming.
		_, resolvedSSE := setupMockProviderModel(t, "anthropic-messages", "claude-mock-4", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_ant_02\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-mock-4\",\"usage\":{\"input_tokens\":50,\"cache_read_input_tokens\":20,\"cache_creation_input_tokens\":5,\"output_tokens\":1}}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			_, _ = fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":12}}\n\n")
			_, _ = fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		})
		provSSE, err := provider.FromModel(resolvedSSE, provider.Options{})
		if err != nil {
			t.Fatalf("FromModel anthropic sse: %v", err)
		}
		respSSE, callErr := provSSE.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		evalSSE := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-04b", RouteID: eca.StageARouteID(resolvedSSE), ExpectedModelID: "claude-mock-4",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, respSSE, callErr)
		if callErr != nil || !evalSSE.UsageConfirmed || !evalSSE.StreamMode || !evalSSE.StreamComplete ||
			evalSSE.Termination != protocol.TerminationMessageStop || evalSSE.DrainStatus != protocol.DrainStatusEOFClean ||
			*evalSSE.PromptTokens != 75 || *evalSSE.CompletionTokens != 12 || *evalSSE.TotalTokens != 87 ||
			*evalSSE.CacheReadTokens != 20 || *evalSSE.CacheWriteTokens != 5 {
			t.Fatalf("scenario 04 SSE mismatch: err=%v eval=%+v", callErr, evalSSE)
		}
	})

	// Scenario 5: Missing optional cache/reasoning fields -> valid execution, UNKNOWN counters (never auto-zeroed).
	t.Run("05_missing_cache_and_reasoning_remain_unknown", func(t *testing.T) {
		_, resolved := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"opt-05","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"ans"},"finish_reason":"stop"}],"usage":{"prompt_tokens":60,"completion_tokens":15,"total_tokens":75}}`+"\n\ndata: [DONE]\n\n")
		})
		prov, _ := provider.FromModel(resolved, provider.Options{})
		resp, callErr := prov.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		eval := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-05", RouteID: eca.StageARouteID(resolved), ExpectedModelID: "deepseek-v4.1-flash",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, resp, callErr)
		if callErr != nil || eval.ExecutionValidity != eca.ExecutionValid || !eval.UsageConfirmed ||
			eval.CacheReadTokens != nil || eval.CacheWriteTokens != nil || eval.ReasoningTokens != nil ||
			!eval.CacheFieldsUnknown || !eval.ReasoningFieldsUnknown ||
			eval.StatisticalEligibility != eca.StatEligibleWithDisclosure {
			t.Fatalf("scenario 05 mismatch: err=%v eval=%+v", callErr, eval)
		}
	})

	// Scenario 6: Positive ExtraTokens preserved transparently without disguising as reasoning or cache.
	t.Run("06_positive_extra_tokens_never_disguised", func(t *testing.T) {
		_, resolved := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"extra-06","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"ans"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":170}}`+"\n\ndata: [DONE]\n\n")
		})
		prov, _ := provider.FromModel(resolved, provider.Options{})
		resp, callErr := prov.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		eval := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-06", RouteID: eca.StageARouteID(resolved), ExpectedModelID: "deepseek-v4.1-flash",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, resp, callErr)
		if callErr != nil || !eval.UsageConfirmed || eval.ExtraTokens != 50 || *eval.TotalTokens != 170 ||
			eval.ReasoningTokens != nil || eval.CacheReadTokens != nil ||
			eval.DiscrepancyCode != protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed {
			t.Fatalf("scenario 06 mismatch: err=%v eval=%+v", callErr, eval)
		}
	})

	// Scenario 7: Invalid usage decouples valid execution from unconfirmed usage & statistical exclusion.
	t.Run("07_invalid_usage_decoupled_from_execution_validity", func(t *testing.T) {
		cases := []struct {
			name    string
			usage   string
			wantQ   eca.UsageQuality
		}{
			{"negative_total", `{"prompt_tokens":80,"completion_tokens":1,"total_tokens":70}`, eca.UsageAnomalousUnconfirmed},
			{"malformed_total", `{"prompt_tokens":80,"completion_tokens":1,"total_tokens":"nan"}`, eca.UsageAnomalousUnconfirmed},
			{"cache_conflict", `{"prompt_tokens":80,"prompt_cache_hit_tokens":50,"prompt_cache_miss_tokens":50,"completion_tokens":1,"total_tokens":81}`, eca.UsageAnomalousUnconfirmed},
			{"reasoning_gt_completion", `{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":5},"total_tokens":81}`, eca.UsageAnomalousUnconfirmed},
			{"usage_absent", `null`, eca.UsageAbsentUnconfirmed},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, resolved := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprintf(w, "data: {\"id\":\"inv-%s\",\"model\":\"deepseek-v4.1-flash\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"valid-answer\"},\"finish_reason\":\"stop\"}],\"usage\":%s}\n\ndata: [DONE]\n\n", tc.name, tc.usage)
				})
				prov, _ := provider.FromModel(resolved, provider.Options{})
				resp, callErr := prov.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
				eval := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
					RequestID: "req-07-" + tc.name, RouteID: eca.StageARouteID(resolved), ExpectedModelID: "deepseek-v4.1-flash",
					HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
				}, resp, callErr)
				if callErr != nil || resp.Message.Content != "valid-answer" {
					t.Fatalf("model execution should remain valid despite bad telemetry: err=%v resp=%+v", callErr, resp)
				}
				if eval.ExecutionValidity != eca.ExecutionValid || eval.UsageConfirmed || eval.UsageQuality != tc.wantQ ||
					eval.StatisticalEligibility != eca.StatExcludedUsageUnconfirmed {
					t.Fatalf("invalid usage %s not decoupled cleanly: %+v", tc.name, eval)
				}
			})
		}
	})

	// Scenario 8: SSE clean completion vs drain cap exceeded vs truncated stream.
	t.Run("08_sse_clean_completion_and_unclean_drain", func(t *testing.T) {
		_, resolvedClean := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"sse-ok","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`+"\n\n")
		})
		provClean, _ := provider.FromModel(resolvedClean, provider.Options{})
		respClean, errClean := provClean.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		evalClean := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-08a", RouteID: eca.StageARouteID(resolvedClean), ExpectedModelID: "deepseek-v4.1-flash",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, respClean, errClean)
		if errClean != nil || !evalClean.StreamComplete || !evalClean.UsageConfirmed || evalClean.Termination != protocol.TerminationFinishReasonEOF {
			t.Fatalf("finish_reason+EOF should be clean complete: err=%v eval=%+v", errClean, evalClean)
		}

		_, resolvedCap := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"sse-cap","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`+"\n\ndata: [DONE]\n\n")
			_, _ = fmt.Fprintf(w, ": %s\n\n", strings.Repeat("p", 5000))
		})
		provCap, _ := provider.FromModel(resolvedCap, provider.Options{})
		respCap, errCap := provCap.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		evalCap := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-08b", RouteID: eca.StageARouteID(resolvedCap), ExpectedModelID: "deepseek-v4.1-flash",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, respCap, errCap)
		if errCap != nil || evalCap.ExecutionValidity != eca.ExecutionValid || evalCap.StreamComplete || evalCap.UsageConfirmed ||
			evalCap.DrainStatus != protocol.DrainStatusCapExceeded {
			t.Fatalf("drain cap exceeded should stay execution-valid but usage-unconfirmed: err=%v eval=%+v", errCap, evalCap)
		}

		_, resolvedCut := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"sse-cut","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"partial"}}]}`+"\n\n")
		})
		provCut, _ := provider.FromModel(resolvedCut, provider.Options{})
		respCut, errCut := provCut.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		evalCut := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-08c", RouteID: eca.StageARouteID(resolvedCut), ExpectedModelID: "deepseek-v4.1-flash",
			RoundTrips: 1, CacheInclusiveInPrompt: true,
		}, respCut, errCut)
		if errCut == nil || evalCut.ExecutionValidity != eca.ExecutionInfraError || evalCut.UsageConfirmed ||
			evalCut.StageAFailureClass != eca.StageAFailureSSETruncation {
			t.Fatalf("truncated SSE must classify as infra/SSE truncation: err=%v eval=%+v", errCut, evalCut)
		}
	})

	// Scenario 9: Tool-call round-trip (valid structured call vs malformed tool call hard gates).
	t.Run("09_tool_call_round_trip_and_malformed_hard_gate", func(t *testing.T) {
		_, resolvedOK := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"tc-ok","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.go\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":50,"completion_tokens":12,"total_tokens":62}}`+"\n\ndata: [DONE]\n\n")
		})
		provOK, _ := provider.FromModel(resolvedOK, provider.Options{})
		respOK, errOK := provOK.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "read a.go"}}})
		evalOK := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-09a", RouteID: eca.StageARouteID(resolvedOK), ExpectedModelID: "deepseek-v4.1-flash",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, respOK, errOK)
		if errOK != nil || evalOK.ToolExecutionValidity != eca.ToolExecutionValid || evalOK.HardGateBlocked || !evalOK.UsageConfirmed {
			t.Fatalf("valid tool call failed: err=%v eval=%+v", errOK, evalOK)
		}

		// Malformed tool-call arguments (truncated JSON) -> hard gate blocks statistical validity!
		_, resolvedBadArgs := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"tc-bad","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_2","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]},"finish_reason":"length"}],"usage":{"prompt_tokens":50,"completion_tokens":12,"total_tokens":62}}`+"\n\ndata: [DONE]\n\n")
		})
		provBad, _ := provider.FromModel(resolvedBadArgs, provider.Options{})
		respBad, errBad := provBad.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "read"}}})
		evalBad := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-09b", RouteID: eca.StageARouteID(resolvedBadArgs), ExpectedModelID: "deepseek-v4.1-flash",
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, respBad, errBad)
		if errBad != nil || evalBad.ToolExecutionValidity != eca.ToolExecutionMalformedCall || !evalBad.HardGateBlocked ||
			evalBad.StatisticalEligibility != eca.StatExcludedExecutionInvalid {
			t.Fatalf("malformed tool-call args must trigger hard gate: err=%v eval=%+v", errBad, evalBad)
		}

		// Missing tool name -> rejected directly by Core Provider Adapter.
		_, resolvedNoName := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"tc-noname","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_3","type":"function","function":{"name":"","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
		})
		provNoName, _ := provider.FromModel(resolvedNoName, provider.Options{})
		respNoName, errNoName := provNoName.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "read"}}})
		evalNoName := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-09c", RouteID: eca.StageARouteID(resolvedNoName), ExpectedModelID: "deepseek-v4.1-flash",
			RoundTrips: 1, CacheInclusiveInPrompt: true,
		}, respNoName, errNoName)
		if errNoName == nil || evalNoName.ToolExecutionValidity != eca.ToolExecutionMalformedCall || !evalNoName.HardGateBlocked {
			t.Fatalf("missing tool name must trigger hard gate: err=%v eval=%+v", errNoName, evalNoName)
		}
	})

	// Scenario 10: Cancellation & recovery failure classification.
	t.Run("10_cancellation_and_infra_recovery", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		_, resolved := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "rate limited", http.StatusTooManyRequests)
		})
		prov, _ := provider.FromModel(resolved, provider.Options{})
		respCancel, errCancel := prov.Complete(cancelCtx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		evalCancel := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-10a", RouteID: eca.StageARouteID(resolved), ExpectedModelID: "deepseek-v4.1-flash",
			CacheInclusiveInPrompt: true,
		}, respCancel, errCancel)
		if evalCancel.ExecutionValidity != eca.ExecutionCancelled || evalCancel.UsageConfirmed {
			t.Fatalf("cancelled request mismatch: err=%v eval=%+v", errCancel, evalCancel)
		}

		resp429, err429 := prov.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		eval429 := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-10b", RouteID: eca.StageARouteID(resolved), ExpectedModelID: "deepseek-v4.1-flash",
			RoundTrips: 1, CacheInclusiveInPrompt: true,
		}, resp429, err429)
		if eval429.ExecutionValidity != eca.ExecutionInfraError || eval429.StageAFailureClass != eca.StageAFailureRateLimit429 ||
			!eval429.StageAFailureClass.IsRecoverableInfraFailure() || eval429.UsageConfirmed {
			t.Fatalf("429 recovery classification mismatch: err=%v eval=%+v", err429, eval429)
		}
	})

	// Scenario 11: Request identity binding, arm mismatch, mid-stream conflict, and hard gates.
	t.Run("11_request_identity_binding_and_hard_gates", func(t *testing.T) {
		_, resolvedConflict := setupMockProviderModel(t, "openai-compatible", "deepseek-v4.1-flash", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `data: {"id":"id-1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"a"}}]}`+"\n\n")
			_, _ = fmt.Fprint(w, `data: {"id":"id-2","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
		})
		provConflict, _ := provider.FromModel(resolvedConflict, provider.Options{})
		respConf, errConf := provConflict.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
		evalConf := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-11a", RouteID: eca.StageARouteID(resolvedConflict), ExpectedModelID: "deepseek-v4.1-flash",
			PairID: "pair-01", ExpectedArm: "aci_adaptive", ObservedArm: "aci_adaptive",
			RoundTrips: 1, CacheInclusiveInPrompt: true,
		}, respConf, errConf)
		if errConf == nil || evalConf.IdentityValidity != eca.IdentityConflictingResponse || !evalConf.HardGateBlocked {
			t.Fatalf("mid-stream ID conflict must fail hard gate: err=%v eval=%+v", errConf, evalConf)
		}

		// Arm mismatch hard gate.
		evalArm := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: "req-11b", RouteID: "route-1", ExpectedModelID: "deepseek-v4.1-flash",
			PairID: "pair-01", ExpectedArm: "aci_adaptive", ObservedArm: "trigger_matched_placebo",
			RoundTrips: 1, CacheInclusiveInPrompt: true,
		}, protocol.ProviderResponse{}, nil)
		if evalArm.IdentityValidity != eca.IdentityArmMismatch || !evalArm.HardGateBlocked || evalArm.StatisticalEligibility != eca.StatExcludedIdentityInvalid {
			t.Fatalf("arm mismatch must fail hard gate: %+v", evalArm)
		}

		// Privacy, permission, and budget hard gates.
		for _, tc := range []struct {
			name string
			ctx  eca.CanonicalProviderRequestContext
		}{
			{"privacy", eca.CanonicalProviderRequestContext{RequestID: "r", RouteID: "rt", ExpectedModelID: "m", PrivacyLeakBlocked: true}},
			{"permission", eca.CanonicalProviderRequestContext{RequestID: "r", RouteID: "rt", ExpectedModelID: "m", PermissionDenied: true}},
			{"budget", eca.CanonicalProviderRequestContext{RequestID: "r", RouteID: "rt", ExpectedModelID: "m", BudgetGateViolated: true}},
		} {
			ev := eca.EvaluateCanonicalProviderResponse(tc.ctx, protocol.ProviderResponse{}, nil)
			if !ev.HardGateBlocked || ev.StatisticalEligibility != eca.StatExcludedExecutionInvalid {
				t.Fatalf("hard gate %s failed to block: %+v", tc.name, ev)
			}
		}

		// Missing outcome is NEVER silently dropped.
		validEval := eca.CanonicalProviderEvaluation{
			ExecutionValidity: eca.ExecutionValid,
			IdentityValidity:  eca.IdentityValid,
			UsageConfirmed:    true,
		}
		if got := eca.EvaluateTaskStatisticalEligibility(validEval, false); got != eca.StatExcludedOutcomeMissing {
			t.Fatalf("missing outcome must return EXCLUDED_OUTCOME_MISSING, got %s", got)
		}
	})

	// Scenario 12: Ledger persistence + identical protocol interpretation parity between normal Agent and Cognitive.
	t.Run("12_ledger_persistence_and_agent_cognitive_parity", func(t *testing.T) {
		now := time.Now().UTC()
		manifest := eca.BuildPhase3CorpusSpec()
		hintText := "parity-hint-payload"
		placeboText := "parity-placebo-payload"
		wireChunk := `{"id":"parity-id-12","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"parity-ok"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":1},"total_tokens":140,"cost":0.00001}}`

		// Path A: Normal Agent Runtime via provider.FromModel directly.
		_, resolvedAgent := setupMockProviderModel(t, "openai-compatible", eca.StageAModelDeepSeekV41Flash, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", wireChunk)
		})
		agentProv, err := provider.FromModel(resolvedAgent, provider.Options{})
		if err != nil {
			t.Fatalf("agent FromModel: %v", err)
		}
		agentResp, err := agentProv.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: hintText}}, MaxTokens: 1})
		if err != nil {
			t.Fatalf("agent Complete: %v", err)
		}

		// Path B: Cognitive Stage A runner consuming the exact same wire payload via StageAStore.ExecuteStageAHandshake.
		cogModelRef, resolvedCog := setupMockProviderModel(t, "openai-compatible", eca.StageAModelDeepSeekV41Flash, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", wireChunk)
		})
		dbPath := filepath.Join(t.TempDir(), "parity-ledger.db")
		preregReq := eca.StageAPreregistrationRequest{
			JobID:                  "parity-12",
			CoreCandidateSHA:       "fe213c2e90d2399953eebb73269adbb543fc52f8",
			PrecedentLibrarySHA256: eca.ComputeStageASHA256Digest([]byte("frozen-stage-a-precedent-library-v1")),
			ModelID:                eca.StageAModelDeepSeekV41Flash,
			RouteID:                eca.StageARouteID(resolvedCog),
			ThinkingMode:           "default_unweakened",
			InitialTemplates: eca.StageATemplateBinding{
				Revision:              1,
				PromptTemplateID:      "aci-locator-v1",
				PromptTemplateSHA256:  eca.ComputeStageASHA256Digest([]byte(hintText)),
				PlaceboTemplateID:     "aci-placebo-v1",
				PlaceboTemplateSHA256: eca.ComputeStageASHA256Digest([]byte(placeboText)),
				TokenizerSHA256:       eca.ComputeStageASHA256Digest([]byte("deepseek-v4.1-flash-bpe-tokenizer-v1")),
			},
			Now: now,
		}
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
		if _, err := store.ExecuteStageAHandshake(ctx, auth, hs.AttemptID, cogModelRef, hintText, placeboText); err != nil {
			t.Fatalf("ExecuteStageAHandshake: %v", err)
		}

		// Prove Cognitive persisted ledger matches normal Agent's Core ProviderResponse bit-for-bit on every canonical counter & identity field.
		reqs, err := store.ListRequests(ctx)
		if err != nil || len(reqs) != 2 {
			t.Fatalf("ListRequests: len=%d err=%v", len(reqs), err)
		}
		evalFromAgent := eca.EvaluateCanonicalProviderResponse(eca.CanonicalProviderRequestContext{
			RequestID: reqs[0].RequestID, RouteID: eca.StageARouteID(resolvedCog), ExpectedModelID: eca.StageAModelDeepSeekV41Flash,
			HTTPStatus: http.StatusOK, RoundTrips: 1, CacheInclusiveInPrompt: true, OutcomeRecorded: true,
		}, agentResp, nil)
		evAgent := evalFromAgent.ToStageAWireUsageEvidence()
		if !reflect.DeepEqual(evAgent, reqs[0].WireUsageEvidence) {
			t.Fatalf("Agent vs Cognitive canonical wire evidence diverged!\nagent: %+v\ncog:   %+v", evAgent, reqs[0].WireUsageEvidence)
		}
		if *reqs[0].PromptTokens != agentResp.Usage.PromptTokens ||
			*reqs[0].CompletionTokens != agentResp.Usage.CompletionTokens ||
			*reqs[0].TotalTokens != agentResp.Usage.InputUsage.RawWireTotal.Tokens ||
			reqs[0].ExtraTokens != agentResp.Usage.InputUsage.PositiveTotalDiscrepancyTokens ||
			*reqs[0].ReasoningTokens != agentResp.Usage.OutputUsage.Reasoning.Tokens ||
			reqs[0].UpstreamResponseModel != agentResp.Meta.Model ||
			reqs[0].Sub2APIActualCostUSD != nil {
			t.Fatalf("Agent vs Cognitive persisted ledger mismatch: req=%+v agentResp=%+v", reqs[0], agentResp)
		}
		// Ensure reopen preserves exact ledger state.
		if err := store.Close(); err != nil {
			t.Fatalf("store.Close: %v", err)
		}
		reopened, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
		if err != nil {
			t.Fatalf("OpenStageAStore: %v", err)
		}
		defer func() { _ = reopened.Close() }()
		reopenedReqs, err := reopened.ListRequests(ctx)
		if err != nil || len(reopenedReqs) != 2 || !reflect.DeepEqual(reopenedReqs[0].WireUsageEvidence, evAgent) {
			t.Fatalf("reopened ledger mismatch: err=%v reqs=%+v", err, reopenedReqs)
		}
	})
}

// BenchmarkProviderConsumerConvergence compares the converged zero-body-parse canonical consumer
// against the legacy duplicate SSE line-splitting + JSON re-decoding overhead on the same payload.
func BenchmarkProviderConsumerConvergence(b *testing.B) {
	wirePayload := []byte("data: {\"id\":\"bench-resp-01\",\"model\":\"deepseek-v4.1-flash\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"thinking...\",\"content\":\"ok\"},\"finish_reason\":\"length\"}],\"usage\":{\"prompt_tokens\":80,\"completion_tokens\":1,\"completion_tokens_details\":{\"reasoning_tokens\":1},\"total_tokens\":140,\"cost\":0.00001}}\n\ndata: [DONE]\n\n")
	resp := protocol.ProviderResponse{
		Message:      protocol.Message{Role: "assistant", Content: "ok"},
		FinishReason: "length",
		Usage: protocol.Usage{
			PromptTokens:     80,
			CompletionTokens: 1,
			TotalTokens:      140,
			InputUsage: &protocol.InputUsage{
				CompleteInputs:                 1,
				CompleteOutputs:                1,
				WriteNotApplicable:             1,
				InvalidTotals:                  1,
				RawWireTotal:                   protocol.TokenBucket{Tokens: 140, Known: 1},
				PositiveTotalDiscrepancyCount:  1,
				PositiveTotalDiscrepancyTokens: 59,
			},
			OutputUsage: &protocol.OutputUsage{
				Reasoning: protocol.TokenBucket{Tokens: 1, Known: 1},
			},
		},
		Meta: &protocol.ResponseMeta{
			Model:            eca.StageAModelDeepSeekV41Flash,
			ResponseIDSHA256: eca.ComputeStageASHA256Digest([]byte("bench-resp-01")),
			RawFinishReason:  "length",
			Termination:      protocol.TerminationDoneSentinel,
			DrainStatus:      protocol.DrainStatusEOFClean,
			Diagnostics:      []string{protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed},
		},
	}
	reqCtx := eca.CanonicalProviderRequestContext{
		RequestID:              "bench-req-1",
		RouteID:                "sha256:route-bench",
		ExpectedModelID:        eca.StageAModelDeepSeekV41Flash,
		HTTPStatus:             http.StatusOK,
		RoundTrips:             1,
		CacheInclusiveInPrompt: true,
		OutcomeRecorded:        true,
	}

	b.Run("ConvergedCanonicalConsumer", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			ev := eca.EvaluateCanonicalProviderResponse(reqCtx, resp, nil)
			if !ev.UsageConfirmed {
				b.Fatal("expected confirmed")
			}
		}
	})

	b.Run("LegacyDuplicateSSEAndJSONReparseBaseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			// Simulates the removed duplicate body-tee SSE line scan + json.Unmarshal pass.
			lines := bytes.Split(wirePayload, []byte{'\n'})
			var parsed struct {
				ID    string `json:"id"`
				Model string `json:"model"`
				Usage struct {
					Prompt     int64 `json:"prompt_tokens"`
					Completion int64 `json:"completion_tokens"`
					Total      int64 `json:"total_tokens"`
				} `json:"usage"`
			}
			for _, ln := range lines {
				ln = bytes.TrimSpace(ln)
				if bytes.HasPrefix(ln, []byte("data:")) {
					payload := bytes.TrimSpace(bytes.TrimPrefix(ln, []byte("data:")))
					if len(payload) > 0 && !bytes.Equal(payload, []byte("[DONE]")) {
						if err := json.Unmarshal(payload, &parsed); err != nil {
							b.Fatal(err)
						}
					}
				}
			}
			ev := eca.EvaluateCanonicalProviderResponse(reqCtx, resp, nil)
			if !ev.UsageConfirmed || parsed.Usage.Total != 140 {
				b.Fatal("expected confirmed")
			}
		}
	})
}

var _ = errors.Is
