package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
	"github.com/edynasty/LumenCortex/provider/anthropic"
	"github.com/edynasty/LumenCortex/provider/openai"
)

func completeRuntimeUsage(prompt, completion int64) protocol.Usage {
	return protocol.Usage{
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      prompt + completion,
		InputUsage: &protocol.InputUsage{
			Ordinary:           protocol.TokenBucket{Tokens: prompt, Known: 1},
			Read:               protocol.TokenBucket{Tokens: 0, Known: 1},
			WriteNotApplicable: 1,
			CompleteInputs:     1,
			CompleteOutputs:    1,
			ReportedTotals:     1,
		},
	}
}

func TestProviderReviewerKeepsUsageOnRejectedResponse(t *testing.T) {
	const pass = `{"passed":true,"findings":[]}`
	for _, tc := range []struct {
		name, content, finish string
		calls                 []protocol.ToolCall
		failedCall            bool
	}{
		{name: "unparsable", content: "not JSON"},
		{name: "provider error", content: pass, failedCall: true},
		{name: "cut after object", content: pass, finish: protocol.FinishLength},
		{name: "provisional tool turn", content: pass, calls: []protocol.ToolCall{{ID: "read", Name: "read_file"}}},
		{name: "missing findings", content: `{"passed":true}`},
		{name: "conflicting verdict", content: `{"passed":false,"passed":true,"findings":[]}`},
		{name: "case folded verdict", content: `{"passed":false,"Passed":true,"findings":[]}`},
		{name: "erased blocker", content: `{"passed":true,"findings":[{"severity":"blocker","issue":"wrong answer"}],"find\u0069ngs":[]}`},
		{name: "downgraded blocker", content: `{"passed":true,"findings":[{"severity":"major","severity":"note","issue":"wrong answer"}]}`},
		{name: "unknown field", content: `{"passed":true,"findings":[],"blockers":["data loss"]}`},
		{name: "second object", content: pass + ` {"passed":false,"findings":[]}`},
		{name: "retracted verdict", content: pass + " actually, this is incorrect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := openTestEngine(t)
			p := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				response := protocol.ProviderResponse{Message: protocol.Message{Content: tc.content, ToolCalls: tc.calls}, FinishReason: tc.finish,
					Usage: protocol.Usage{PromptTokens: 23, CompletionTokens: 7, TotalTokens: 30}}
				if tc.failedCall {
					return response, errors.New("broken response")
				}
				return response, nil
			}}
			id := newParentSession(t, engine, completingProvider("unused"))
			ref := bind(engine, p)
			reviewer := providerReviewer{engine: engine, sessionID: id, model: ref}
			result, err := reviewer.Review(context.Background(), verify.ReviewRequest{SessionID: id, Goal: "check file", Final: "done"})
			if err == nil {
				t.Fatal("invalid response accepted")
			}
			if result.Model != string(ref) || result.RequestID == "" || result.Usage.TotalTokens != 30 || result.Usage.PromptTokens != 23 {
				t.Fatalf("lost admitted request evidence: %+v", result)
			}
			if result.CostKnown || result.CostUSD != 0 {
				t.Fatalf("failed/unpriced review cost was treated as known: %+v", result)
			}
			wantState := verify.ReviewAttemptAnswered
			if tc.failedCall {
				wantState = verify.ReviewAttemptSent
			}
			if result.AttemptState != wantState || !result.ModelResolved {
				t.Fatalf("attemptState=%v modelResolved=%v want %v true", result.AttemptState, result.ModelResolved, wantState)
			}
		})
	}
}

func TestProviderReviewerAttemptStateAndEndToEndRepairAdmission(t *testing.T) {
	pricedCfg := `{
		"model": "test/main",
		"providers": {"test": {"settings": {"baseURL": "http://127.0.0.1:9/v1"}, "models": {
			"main": {
				"modelID": "main",
				"limit": {"context": 128000, "output": 4096},
				"cost": {"input": 1.0, "output": 2.0, "cacheRead": 0.1}
			},
			"reviewer": {
				"modelID": "reviewer",
				"limit": {"context": 128000, "output": 4096},
				"cost": {"input": 5.0, "output": 10.0, "cacheRead": 0.5}
			}
		}}}
	}`

	t.Run("proven_pre_send_refusal_reports_pre_send_and_admits_repair", func(t *testing.T) {
		useGlobalConfig(t, pricedCfg)
		engine := openTestEngine(t)
		mainCalls := 0
		pMain := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mainCalls++
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", Content: "done"},
				Usage:   completeRuntimeUsage(100, 20),
			}, nil
		}}
		pRev := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{}, &protocol.ProviderError{
				Class:   protocol.ClassBadRequest,
				PreSend: true,
				Err:     errors.New("local body marshal failed before send"),
			}
		}}
		bindRef(engine, "main", pMain)
		bindRef(engine, "reviewer", pRev)
		h := newTestSession(t, engine, "rev-presend")
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
			MaxSteps:     4,
			Budget:       &config.Budget{CostLimitUSD: 10.0, TokenBudget: 100_000},
			Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
			Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
		})
		if !errors.Is(err, agent.ErrSemanticUnverified) {
			t.Fatalf("expected ErrSemanticUnverified after repair admitted, got res=%+v err=%v", res, err)
		}
		if mainCalls != 2 || res.Spend.ModelRequests != 2 || res.Spend.UncertainUsageRequests != 0 {
			t.Fatalf("pre-send refusal must not block repair or fabricate spend: mainCalls=%d spend=%+v", mainCalls, res.Spend)
		}
	})

	t.Run("sent_transport_failure_blocks_repair_and_retains_observed_output", func(t *testing.T) {
		useGlobalConfig(t, pricedCfg)
		engine := openTestEngine(t)
		mainCalls := 0
		pMain := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mainCalls++
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", Content: "done"},
				Usage:   completeRuntimeUsage(100, 20),
			}, nil
		}}
		pRev := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{}, &protocol.ProviderError{
				Class:                        protocol.ClassAvailability,
				Reason:                       protocol.ReasonStreamIncomplete,
				ObservedOutputTokensEstimate: 35,
				Err:                          errors.New("stream cut mid-review"),
			}
		}}
		bindRef(engine, "main", pMain)
		bindRef(engine, "reviewer", pRev)
		h := newTestSession(t, engine, "rev-sent-fail")
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
			MaxSteps:     4,
			Budget:       &config.Budget{CostLimitUSD: 10.0},
			Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
			Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
		})
		if !errors.Is(err, agent.ErrBudgetExhausted) {
			t.Fatalf("expected ErrBudgetExhausted blocking repair after sent reviewer failure, got res=%+v err=%v", res, err)
		}
		if mainCalls != 1 || res.Spend.ModelRequests != 2 || res.Spend.UncertainUsageRequests != 1 || res.Spend.EstimatedTokens < 35 {
			t.Fatalf("unexpected spend after sent reviewer failure: mainCalls=%d spend=%+v", mainCalls, res.Spend)
		}
	})

	t.Run("unparsable_reply_with_complete_priced_usage_preserves_actual_reviewer_price_and_admits_repair", func(t *testing.T) {
		useGlobalConfig(t, pricedCfg)
		engine := openTestEngine(t)
		mainCalls := 0
		pMain := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mainCalls++
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", Content: "done"},
				Usage:   completeRuntimeUsage(100, 20),
			}, nil
		}}
		// Reviewer replies with valid complete priced usage, then fails JSON parsing.
		// Reviewer tariff is {Input: 5.0, Output: 10.0}; 200 in + 50 out = (1000+500)/1e6 = $0.0015.
		pRev := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", Content: "not valid json"},
				Usage:   completeRuntimeUsage(200, 50),
			}, nil
		}}
		bindRef(engine, "main", pMain)
		bindRef(engine, "reviewer", pRev)
		h := newTestSession(t, engine, "rev-parse-err")
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
			MaxSteps:     4,
			Budget:       &config.Budget{CostLimitUSD: 10.0, TokenBudget: 100_000},
			Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
			Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
		})
		if !errors.Is(err, agent.ErrSemanticUnverified) {
			t.Fatalf("parse failure after known reply must admit repair, got res=%+v err=%v", res, err)
		}
		if mainCalls != 2 || res.Spend.ModelRequests != 3 || res.Spend.UncertainUsageRequests != 0 || res.Spend.UnknownCostRequests != 0 {
			t.Fatalf("known usage from unparsable review reply was lost or treated as transport failure: mainCalls=%d spend=%+v", mainCalls, res.Spend)
		}
		// 2 main calls * (100*1 + 20*2)/1e6 = 0.00028; 1 review call * (200*5 + 50*10)/1e6 = 0.0015 -> total 0.00178
		wantKnownCost := (2*(100*1.0+20*2.0) + (200*5.0 + 50*10.0)) / 1e6
		if math.Abs(res.Spend.KnownCostUSD-wantKnownCost) > 1e-12 {
			t.Fatalf("reviewer must be priced at actual reviewer tariff: got %.9f want %.9f", res.Spend.KnownCostUSD, wantKnownCost)
		}
	})

	t.Run("errant_usage_on_reviewer_reply_blocks_repair_admission", func(t *testing.T) {
		useGlobalConfig(t, pricedCfg)
		engine := openTestEngine(t)
		mainCalls := 0
		pMain := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mainCalls++
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", Content: "done"},
				Usage:   completeRuntimeUsage(100, 20),
			}, nil
		}}
		pRev := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", Content: `{"passed":false,"findings":[{"severity":"major","issue":"fix it"}]}`},
				Usage: protocol.Usage{
					PromptTokens: 80, CompletionTokens: 1, TotalTokens: 140,
					InputUsage: &protocol.InputUsage{
						Ordinary: protocol.TokenBucket{Tokens: 80, Known: 1}, Read: protocol.TokenBucket{Known: 1},
						WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1, InvalidTotals: 1,
					},
				},
			}, nil
		}}
		bindRef(engine, "main", pMain)
		bindRef(engine, "reviewer", pRev)
		h := newTestSession(t, engine, "rev-errant")
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
			MaxSteps:     4,
			Budget:       &config.Budget{TokenBudget: 100_000},
			Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
			Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
		})
		if !errors.Is(err, agent.ErrBudgetExhausted) {
			t.Fatalf("expected ErrBudgetExhausted after errant reviewer usage, got res=%+v err=%v", res, err)
		}
		if mainCalls != 1 || res.Spend.UncertainUsageRequests != 1 {
			t.Fatalf("repair must be blocked after errant reviewer usage: mainCalls=%d spend=%+v", mainCalls, res.Spend)
		}
	})
}

// TestAgentRuntimeProviderTelemetryE2E verifies all 11 offline Agent Runtime end-to-end
// invariants through real Engine.RunAgent, real loopback HTTP/SSE Provider adapters,
// real SQLite session persistence, real tool execution, and real budget/review gates.
func TestAgentRuntimeProviderTelemetryE2E(t *testing.T) {
	t.Run("S01_S05_valid_answer_with_r1_r2_anomalous_usage_separates_execution_usage_billing", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"id":"chatcmpl-e2e-r2","model":"deepseek-v4.1-flash","choices":[{"delta":{"reasoning_content":"private-think-never-persist","content":"verified answer"},"finish_reason":null}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"chatcmpl-e2e-r2","model":"deepseek-v4.1-flash","choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"chatcmpl-e2e-r2","model":"deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":1},"total_tokens":140,"cost":0.00001}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		useGlobalConfig(t, fmt.Sprintf(`{
			"model": "test/ds",
			"providers": {"test": {"settings": {"baseURL": %q}, "models": {
				"ds": {
					"modelID": "deepseek-v4.1-flash",
					"limit": {"context": 128000, "output": 4096},
					"cost": {"input": 1.0, "output": 3.0, "cacheRead": 0.1},
					"reasoning": {"format": "deepseek", "efforts": ["low", "high"], "echo": "reasoning_content"}
				}
			}}}
		}`, srv.URL))
		engine := openTestEngine(t)
		h := newTestSession(t, engine, "e2e-s01")
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
			MaxSteps: 3,
			Budget:   &config.Budget{CostLimitUSD: 10.0, TokenBudget: 100_000},
		})
		if err != nil || res.Status != agent.StatusCompleted || res.Final != "verified answer" {
			t.Fatalf("S01 execution must succeed despite anomalous usage: res=%+v err=%v", res, err)
		}
		if res.Usage.PromptTokens != 80 || res.Usage.CompletionTokens != 1 || res.Usage.TotalTokens != 140 ||
			res.Usage.InputUsage == nil || res.Usage.InputUsage.InvalidTotals != 1 ||
			res.Usage.InputUsage.RawWireTotal.Tokens != 140 || res.Usage.InputUsage.PositiveTotalDiscrepancyTokens != 59 {
			t.Fatalf("S05 usage separation failed: usage=%+v input=%+v", res.Usage, res.Usage.InputUsage)
		}
		if res.Spend.KnownCostUSD != 0 || res.Spend.EstimatedCostUSD <= 0.00001 || res.Spend.UncertainUsageRequests != 1 {
			t.Fatalf("S05 billing separation failed (inline cost hint must never replace catalog estimate): spend=%+v", res.Spend)
		}
		// Privacy: hidden reasoning must never be persisted to SQLite.
		dbPath := engine.store.Path()
		for _, suffix := range []string{"", "-wal", "-shm"} {
			raw, readErr := os.ReadFile(dbPath + suffix)
			if readErr != nil {
				continue
			}
			if strings.Contains(string(raw), "private-think-never-persist") {
				t.Fatalf("S10 hidden reasoning leaked into %s", filepath.Base(dbPath+suffix))
			}
		}
	})

	t.Run("S02_S03_multi_turn_tool_calls_unaffected_by_telemetry_anomaly_when_uncapped", func(t *testing.T) {
		var turn atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			switch turn.Add(1) {
			case 1:
				fmt.Fprint(w, `data: {"id":"chatcmpl-t1","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				// Anomalous usage (80+1 != 140) on turn 1 must NOT disrupt tool execution on uncapped run.
				fmt.Fprint(w, `data: {"id":"chatcmpl-t1","model":"m","choices":[],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			case 2:
				fmt.Fprint(w, `data: {"id":"chatcmpl-t2","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_2","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"chatcmpl-t2","model":"m","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":10,"total_tokens":130,"prompt_tokens_details":{"cached_tokens":40}}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			default:
				fmt.Fprint(w, `data: {"id":"chatcmpl-t3","model":"m","choices":[{"delta":{"content":"read hello-e2e"},"finish_reason":"stop"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"chatcmpl-t3","model":"m","choices":[],"usage":{"prompt_tokens":150,"completion_tokens":15,"total_tokens":165,"prompt_tokens_details":{"cached_tokens":60}}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}
		}))
		defer srv.Close()

		engine := openTestEngine(t)
		if err := os.WriteFile(filepath.Join(engine.workspace, "note.txt"), []byte("hello-e2e"), 0o644); err != nil {
			t.Fatal(err)
		}
		client, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		h := newTestSession(t, engine, "e2e-s02-s03")
		res, err := engine.runAgentWith(context.Background(), h.ID, client, AgentOptions{MaxSteps: 5})
		if err != nil || res.Status != agent.StatusCompleted || res.Final != "read hello-e2e" {
			t.Fatalf("S02/S03 multi-turn tool run failed: res=%+v err=%v", res, err)
		}
		if turn.Load() != 3 || res.Spend.ToolCalls != 2 || res.Usage.InputUsage.InvalidTotals != 1 {
			t.Fatalf("S02/S03 unexpected counts: turns=%d spend=%+v usage=%+v", turn.Load(), res.Spend, res.Usage)
		}
	})

	t.Run("S04_malformed_tool_call_rejected_without_dispatch_and_recovers_via_feedback", func(t *testing.T) {
		var turn atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			if turn.Add(1) == 1 {
				// Truncated invalid JSON args for write_file — file must NOT be created!
				fmt.Fprint(w, `data: {"id":"chatcmpl-bad","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"bad_1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"should_not_exist.txt\",\"content\":"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"chatcmpl-bad","model":"m","choices":[],"usage":{"prompt_tokens":50,"completion_tokens":10,"total_tokens":60,"prompt_tokens_details":{"cached_tokens":0}}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `data: {"id":"chatcmpl-ok","model":"m","choices":[{"delta":{"content":"recovered cleanly"},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"chatcmpl-ok","model":"m","choices":[],"usage":{"prompt_tokens":70,"completion_tokens":5,"total_tokens":75,"prompt_tokens_details":{"cached_tokens":0}}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		engine := openTestEngine(t)
		client, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		h := newTestSession(t, engine, "e2e-s04")
		res, err := engine.runAgentWith(context.Background(), h.ID, client, AgentOptions{MaxSteps: 4})
		if err != nil || res.Status != agent.StatusCompleted || res.Final != "recovered cleanly" {
			t.Fatalf("S04 malformed tool recovery failed: res=%+v err=%v", res, err)
		}
		if _, statErr := os.Stat(filepath.Join(engine.workspace, "should_not_exist.txt")); !os.IsNotExist(statErr) {
			t.Fatalf("S04 malformed tool call unexpectedly executed and created file")
		}
		if res.Spend.ToolCalls != 0 {
			t.Fatalf("S04 malformed tool call must not count as dispatched tool call: %+v", res.Spend)
		}
	})

	t.Run("S06_S07_S08_hard_token_cost_and_unknown_usage_fences_enforced_independently", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			usage    string
			budget   config.Budget
			wantKind string
		}{
			{
				name:     "token_budget_blocks_after_unknown_absent_usage",
				usage:    `{}`,
				budget:   config.Budget{TokenBudget: 100_000},
				wantKind: agent.KindBudgetTokens,
			},
			{
				name:     "cost_limit_blocks_after_unknown_absent_usage",
				usage:    `{}`,
				budget:   config.Budget{CostLimitUSD: 10.0},
				wantKind: agent.KindBudgetCost,
			},
			{
				name:     "token_budget_blocks_after_duplicate_cache_details",
				usage:    `{"prompt_tokens":80,"completion_tokens":1,"total_tokens":81,"prompt_tokens_details":false,"prompt_tokens_details":{"cached_tokens":40}}`,
				budget:   config.Budget{TokenBudget: 100_000},
				wantKind: agent.KindBudgetTokens,
			},
			{
				name:     "token_budget_blocks_after_anomalous_80_1_140",
				usage:    `{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}`,
				budget:   config.Budget{TokenBudget: 100_000},
				wantKind: agent.KindBudgetTokens,
			},
			{
				name:     "cost_limit_blocks_after_anomalous_80_1_140",
				usage:    `{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}`,
				budget:   config.Budget{CostLimitUSD: 10.0},
				wantKind: agent.KindBudgetCost,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var calls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					calls.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, `data: {"id":"chatcmpl-b","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
					fmt.Fprintf(w, `data: {"id":"chatcmpl-b","model":"m","choices":[],"usage":%s}`+"\n\n", tc.usage)
					fmt.Fprint(w, "data: [DONE]\n\n")
				}))
				defer srv.Close()

				useGlobalConfig(t, fmt.Sprintf(`{
					"model": "test/m",
					"providers": {"test": {"settings": {"baseURL": %q}, "models": {
						"m": {"modelID": "m", "limit": {"context": 128000, "output": 4096}, "cost": {"input": 1.0, "output": 2.0, "cacheRead": 0.1}}
					}}}
				}`, srv.URL))
				engine := openTestEngine(t)
				h := newTestSession(t, engine, "e2e-"+tc.name)
				res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
					MaxSteps: 4,
					Budget:   &tc.budget,
				})
				if !errors.Is(err, agent.ErrBudgetExhausted) || res.Status != agent.StatusInterrupted {
					t.Fatalf("%s: expected ErrBudgetExhausted, got res=%+v err=%v", tc.name, res, err)
				}
				_, cause := sessionState(t, engine, h.ID)
				if cause == nil || cause.Kind != tc.wantKind {
					t.Fatalf("%s: cause=%+v want kind=%s", tc.name, cause, tc.wantKind)
				}
				if calls.Load() != 1 || res.Spend.UncertainUsageRequests != 1 {
					t.Fatalf("%s: step 2 must be blocked after uncertain step 1: calls=%d spend=%+v", tc.name, calls.Load(), res.Spend)
				}
			})
		}
	})

	t.Run("S09_ledger_persistence_failure_does_not_forge_settled_state", func(t *testing.T) {
		engine := openTestEngine(t)
		p := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			// Close the backing store right before returning so r.settle(RequestAnswered) fails.
			_ = engine.store.Close()
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", Content: `{"passed":true,"findings":[]}`},
				Usage:   completeRuntimeUsage(100, 20),
			}, nil
		}}
		id := newParentSession(t, engine, completingProvider("unused"))
		ref := bind(engine, p)
		reviewer := providerReviewer{engine: engine, sessionID: id, model: ref}
		res, err := reviewer.Review(context.Background(), verify.ReviewRequest{SessionID: id, Goal: "g", Final: "f"})
		if err == nil {
			t.Fatal("S09 expected storage settlement error, got nil")
		}
		if res.Passed {
			t.Fatalf("S09 storage failure forged Passed=true: %+v", res)
		}
		if res.AttemptState != verify.ReviewAttemptAnswered || res.Usage.TotalTokens != 120 || res.RequestID == "" {
			t.Fatalf("S09 lost known metering on storage settlement failure: %+v", res)
		}
	})

	t.Run("S10_S11_cancel_privacy_correlation_and_shared_adapter_path", func(t *testing.T) {
		const secretKey = "sk-e2e-cancel-secret-42"
		entered := make(chan struct{}, 1)
		cancelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"id":"chatcmpl-c","model":"m","choices":[{"delta":{"content":"partial"}}]}`+"\n\n")
			w.(http.Flusher).Flush()
			select {
			case entered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		}))
		defer cancelSrv.Close()

		engine := openTestEngine(t)
		client, err := openai.New(openai.Config{BaseURL: cancelSrv.URL, Model: "m", APIKey: secretKey})
		if err != nil {
			t.Fatal(err)
		}
		h := newTestSession(t, engine, "e2e-s10-cancel")
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-entered
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()
		res, runErr := engine.runAgentWith(ctx, h.ID, client, AgentOptions{MaxSteps: 2})
		if runErr == nil || res.Status != agent.StatusInterrupted {
			t.Fatalf("S10 expected interrupted cancellation, got res=%+v err=%v", res, runErr)
		}
		if strings.Contains(runErr.Error(), secretKey) {
			t.Fatalf("S10 secret leaked in error: %v", runErr)
		}
		_, cause := sessionState(t, engine, h.ID)
		if cause == nil || cause.Kind != agent.KindCancelled {
			t.Fatalf("S10 cause=%+v want KindCancelled", cause)
		}

		// S11: verify Anthropic & OpenAI both go through provider.FromModel -> shared sse + wireusage.
		antSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_s11\",\"model\":\"claude-sonnet-4-6\",\"usage\":{\"input_tokens\":30,\"cache_read_input_tokens\":10,\"cache_creation_input_tokens\":0,\"output_tokens\":1}}}\n\n")
			fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"shared-adapter-ok\"}}\n\n")
			fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\n")
			fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
		}))
		defer antSrv.Close()
		t.Setenv("E2E_ANT_KEY", "ant-test-key")
		antProvider, err := provider.FromModel(config.ResolvedModel{
			Ref: "p/a", ProviderID: "p", Package: config.PackageAnthropicMessages,
			ModelID: "claude-sonnet-4-6", BaseURL: antSrv.URL, APIKeyRef: "{env:E2E_ANT_KEY}", Output: 512,
		}, provider.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := antProvider.(*anthropic.Client); !ok {
			t.Fatalf("S11 expected *anthropic.Client from provider.FromModel, got %T", antProvider)
		}
		h2 := newTestSession(t, engine, "e2e-s11-ant")
		res2, err2 := engine.runAgentWith(context.Background(), h2.ID, antProvider, AgentOptions{MaxSteps: 2})
		if err2 != nil || res2.Status != agent.StatusCompleted || res2.Final != "shared-adapter-ok" ||
			res2.Usage.PromptTokens != 40 || res2.Usage.CompletionTokens != 4 || res2.Usage.TotalTokens != 44 {
			t.Fatalf("S11 shared Anthropic adapter E2E failed: res=%+v err=%v", res2, err2)
		}
	})
}

// TestSolProv01PostFinishChoicesRuntimeE2E verifies SOL-PROV-01 end-to-end through a real
// runtime.Engine and OpenAI SSE server: late choices after finish_reason (including tool_calls)
// are rejected completely, neither the late tool nor earlier partial tool calls execute, and
// trailing usage-only choices:[] remains accepted.
func TestSolProv01PostFinishChoicesRuntimeE2E(t *testing.T) {
	t.Run("late_tool_after_finish_reason_rejected_and_never_executes_uncapped", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			if calls.Add(1) == 1 {
				fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"valid","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":1,"id":"late","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"late.txt\",\"content\":\"executed-after-finish\"}"}}]},"finish_reason":null}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `data: {"id":"r2","model":"m","choices":[{"delta":{"content":"recovered cleanly"},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"r2","model":"m","choices":[],"usage":{"prompt_tokens":20,"completion_tokens":2,"total_tokens":22}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		engine := openTestEngine(t)
		defer engine.Close()
		client, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		h := newTestSession(t, engine, "sol-prov-01-uncapped")
		res, err := engine.runAgentWith(context.Background(), h.ID, client, AgentOptions{Policy: "workspace", MaxSteps: 3})
		if err != nil || res.Status != agent.StatusCompleted || res.Final != "recovered cleanly" {
			t.Fatalf("expected clean retry recovery on uncapped run: res=%+v err=%v", res, err)
		}
		if _, statErr := os.Stat(filepath.Join(engine.workspace, "late.txt")); !os.IsNotExist(statErr) {
			t.Fatalf("late tool call after finish_reason unexpectedly created late.txt")
		}
		if res.Spend.ToolCalls != 0 {
			t.Fatalf("prior partial tool call from rejected post-finish response must not execute: spend=%+v", res.Spend)
		}
		if calls.Load() != 2 || res.Spend.UncertainUsageRequests != 1 {
			t.Fatalf("expected 2 calls and UncertainUsageRequests=1 from rejected attempt: calls=%d spend=%+v", calls.Load(), res.Spend)
		}
	})

	t.Run("late_tool_after_finish_reason_under_hard_budget_blocks_retry_and_runs_zero_tools", func(t *testing.T) {
		useGlobalConfig(t, `{"model":"test/main","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"main":{"modelID":"main","limit":{"context":128000,"output":4096},"cost":{"input":1.0,"output":2.0,"cacheRead":0.1}}}}}}`)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			calls.Add(1)
			fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"valid","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":1,"id":"late","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"late.txt\",\"content\":\"bad\"}"}}]},"finish_reason":null}]}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		engine := openTestEngine(t)
		defer engine.Close()
		client, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "main"})
		if err != nil {
			t.Fatal(err)
		}
		bindRef(engine, "main", client)
		h := newTestSession(t, engine, "sol-prov-01-hard-budget")
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
			ModelRef: config.ModelRef("test/main"),
			Policy:   "workspace",
			MaxSteps: 3,
			Budget:   &config.Budget{CostLimitUSD: 10.0},
		})
		if !errors.Is(err, agent.ErrBudgetExhausted) || res.Status != agent.StatusInterrupted {
			t.Fatalf("expected budget fence blocking retry after post-finish violation: res=%+v err=%v", res, err)
		}
		_, cause := sessionState(t, engine, h.ID)
		if cause == nil || cause.Kind != agent.KindBudgetCost {
			t.Fatalf("expected KindBudgetCost, got cause=%+v", cause)
		}
		if calls.Load() != 1 || res.Spend.ToolCalls != 0 || res.Spend.UncertainUsageRequests != 1 || res.Spend.KnownCostUSD != 0 {
			t.Fatalf("unexpected calls/spend: calls=%d spend=%+v", calls.Load(), res.Spend)
		}
		if _, statErr := os.Stat(filepath.Join(engine.workspace, "late.txt")); !os.IsNotExist(statErr) {
			t.Fatalf("late.txt must never exist")
		}
	})
}

// TestSolProv02IdentityDriftRuntimeE2E verifies SOL-PROV-02 end-to-end across OpenAI and
// Anthropic adapters: intra-stream model or response-ID drift triggers a real ProviderError,
// preserves network-sent uncertainty, fences CostLimitUSD and TokenBudget independently,
// never executes tool calls or prices the response as known cost, never leaks raw response IDs
// into SQLite/WAL/SHM, and preserves uncapped retry and consistent-alias behavior.
func TestSolProv02IdentityDriftRuntimeE2E(t *testing.T) {
	const pricedCfg = `{"model":"test/main","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"main":{"modelID":"main","limit":{"context":128000,"output":4096},"cost":{"input":1.0,"output":2.0,"cacheRead":0.1}}}}}}`

	for _, tc := range []struct {
		name      string
		anthropic bool
		driftID   bool
		budget    config.Budget
		wantKind  string
	}{
		{"openai_model_drift_blocks_cost_limit_alone", false, false, config.Budget{CostLimitUSD: 10}, agent.KindBudgetCost},
		{"openai_model_drift_blocks_token_budget_alone", false, false, config.Budget{TokenBudget: 100_000}, agent.KindBudgetTokens},
		{"openai_id_drift_blocks_cost_limit_alone", false, true, config.Budget{CostLimitUSD: 10}, agent.KindBudgetCost},
		{"openai_id_drift_blocks_token_budget_alone", false, true, config.Budget{TokenBudget: 100_000}, agent.KindBudgetTokens},
		{"anthropic_model_drift_blocks_cost_limit_alone", true, false, config.Budget{CostLimitUSD: 10}, agent.KindBudgetCost},
		{"anthropic_id_drift_blocks_token_budget_alone", true, true, config.Budget{TokenBudget: 100_000}, agent.KindBudgetTokens},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, pricedCfg)
			const rawID1 = "resp-secret-id-alpha-001"
			const rawID2 = "resp-secret-id-beta-002"
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				calls.Add(1)
				if tc.anthropic {
					id2, model2 := rawID1, "expensive-claude"
					if tc.driftID {
						id2, model2 = rawID2, "cheap-claude"
					}
					fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":%q,\"model\":\"cheap-claude\",\"usage\":{\"input_tokens\":100,\"cache_read_input_tokens\":0,\"cache_creation_input_tokens\":0,\"output_tokens\":1}}}\n\n", rawID1)
					fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu1\",\"name\":\"list_dir\"}}\n\n")
					fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\".\\\"}\"}}\n\n")
					fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":%q,\"model\":%q,\"usage\":{\"output_tokens\":20}}}\n\n", id2, model2)
					fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":20}}\n\n")
					fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
					return
				}
				id2, model2 := rawID1, "expensive-model"
				if tc.driftID {
					id2, model2 = rawID2, "cheap-model"
				}
				fmt.Fprintf(w, `data: {"id":%q,"model":"cheap-model","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call1","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n", rawID1)
				fmt.Fprintf(w, `data: {"id":%q,"model":%q,"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":0}}}`+"\n\n", id2, model2)
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()

			engine := openTestEngine(t)
			defer engine.Close()
			var client protocol.Provider
			var err error
			if tc.anthropic {
				client, err = anthropic.New(anthropic.Config{BaseURL: srv.URL, Model: "main"})
			} else {
				client, err = openai.New(openai.Config{BaseURL: srv.URL, Model: "main"})
			}
			if err != nil {
				t.Fatal(err)
			}
			bindRef(engine, "main", client)
			h := newTestSession(t, engine, tc.name)
			res, runErr := engine.RunAgent(context.Background(), h.ID, AgentOptions{
				ModelRef: config.ModelRef("test/main"),
				MaxSteps: 3,
				Budget:   &tc.budget,
			})
			if !errors.Is(runErr, agent.ErrBudgetExhausted) || res.Status != agent.StatusInterrupted {
				t.Fatalf("%s: expected hard-budget exit blocking next request, got res=%+v err=%v", tc.name, res, runErr)
			}
			_, cause := sessionState(t, engine, h.ID)
			if cause == nil || cause.Kind != tc.wantKind {
				t.Fatalf("%s: expected cause kind %s, got %+v", tc.name, tc.wantKind, cause)
			}
			if calls.Load() != 1 {
				t.Fatalf("%s: second request must be blocked by hard budget, got calls=%d", tc.name, calls.Load())
			}
			if res.Spend.ToolCalls != 0 || res.Spend.KnownCostUSD != 0 ||
				res.Spend.UncertainUsageRequests != 1 || res.Spend.UnknownCostRequests != 1 {
				t.Fatalf("%s: unexpected spend after identity drift: %+v", tc.name, res.Spend)
			}
			dbPath := engine.store.Path()
			for _, suffix := range []string{"", "-wal", "-shm"} {
				raw, readErr := os.ReadFile(dbPath + suffix)
				if readErr != nil {
					continue
				}
				if strings.Contains(string(raw), rawID1) || strings.Contains(string(raw), rawID2) {
					t.Fatalf("%s: raw response ID leaked into %s", tc.name, filepath.Base(dbPath+suffix))
				}
			}
		})
	}

	t.Run("uncapped_run_preserves_retry_recovery_without_executing_drifted_tool", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			if calls.Add(1) == 1 {
				fmt.Fprint(w, `data: {"id":"r1","model":"cheap-model","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"drifted.txt\",\"content\":\"no\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"r1","model":"expensive-model","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `data: {"id":"r2","model":"consistent-alias","choices":[{"delta":{"content":"clean retry"},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"r2","model":"consistent-alias","choices":[],"usage":{"prompt_tokens":80,"completion_tokens":10,"total_tokens":90,"prompt_tokens_details":{"cached_tokens":0}}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		engine := openTestEngine(t)
		defer engine.Close()
		client, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "configured-main"})
		if err != nil {
			t.Fatal(err)
		}
		h := newTestSession(t, engine, "sol-prov-02-uncapped")
		res, err := engine.runAgentWith(context.Background(), h.ID, client, AgentOptions{Policy: "workspace", MaxSteps: 3})
		if err != nil || res.Status != agent.StatusCompleted || res.Final != "clean retry" {
			t.Fatalf("uncapped retry after drift failed: res=%+v err=%v", res, err)
		}
		if calls.Load() != 2 || res.Spend.ToolCalls != 0 {
			t.Fatalf("expected 2 calls and 0 executed tools: calls=%d spend=%+v", calls.Load(), res.Spend)
		}
		if _, statErr := os.Stat(filepath.Join(engine.workspace, "drifted.txt")); !os.IsNotExist(statErr) {
			t.Fatalf("drifted response tool call unexpectedly created drifted.txt")
		}
	})

	t.Run("consistent_echoed_model_alias_passes_under_hard_cost_and_token_limits", func(t *testing.T) {
		useGlobalConfig(t, pricedCfg)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"id":"r1","model":"provider-canonical-alias-v2","choices":[{"delta":{"content":"alias ok"},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"r1","model":"provider-canonical-alias-v2","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":0}}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		engine := openTestEngine(t)
		defer engine.Close()
		client, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "main"})
		if err != nil {
			t.Fatal(err)
		}
		bindRef(engine, "main", client)
		h := newTestSession(t, engine, "sol-prov-02-alias-ok")
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
			ModelRef: config.ModelRef("test/main"),
			MaxSteps: 3,
			Budget:   &config.Budget{CostLimitUSD: 10, TokenBudget: 100_000},
		})
		if err != nil || res.Status != agent.StatusCompleted || res.Final != "alias ok" {
			t.Fatalf("consistent echoed model alias must not be treated as drift: res=%+v err=%v", res, err)
		}
		if res.Spend.KnownCostUSD <= 0 || res.Spend.UnknownCostRequests != 0 || res.Spend.UncertainUsageRequests != 0 {
			t.Fatalf("consistent alias should price normally: %+v", res.Spend)
		}
	})
}

// TestSolProv02R1ReviewerIdentityConflictMetering verifies SOL-PROV-02-R1 end-to-end across
// providerReviewer, Engine.RunAgent, Reviewer->Repair budget admission, PreSend precedence,
// non-conflict partial-usage preservation, single uncertainty counting, and SQLite/WAL/SHM privacy.
func TestSolProv02R1ReviewerIdentityConflictMetering(t *testing.T) {
	const pricedCfg = `{
		"model": "test/main",
		"providers": {"test": {"settings": {"baseURL": "http://127.0.0.1:9/v1"}, "models": {
			"main": {
				"modelID": "main",
				"limit": {"context": 128000, "output": 4096},
				"cost": {"input": 1.0, "output": 2.0, "cacheRead": 0.1}
			},
			"reviewer": {
				"modelID": "reviewer",
				"limit": {"context": 128000, "output": 4096},
				"cost": {"input": 5.0, "output": 10.0, "cacheRead": 0.5}
			},
			"unpriced_reviewer": {
				"modelID": "unpriced_reviewer",
				"limit": {"context": 128000, "output": 4096}
			}
		}}}
	}`
	const mainKnownCostUSD = (100*1.0 + 20*2.0) / 1e6 // $0.00014

	// 1-3, 6-8: Composite identity conflict + ordinary error / non-PreSend ProviderError / nil callErr
	// under Cost-only and Token-only hard budgets.
	t.Run("identity_conflict_matrix_excludes_contaminated_usage_and_fences_repair", func(t *testing.T) {
		origErr := errors.New("review response unusable")
		nonPreSendPE := &protocol.ProviderError{
			Class:                        protocol.ClassAvailability,
			Reason:                       protocol.ReasonStreamIncomplete,
			ObservedOutputTokensEstimate: 35,
			Err:                          errors.New("stream truncated after drift"),
		}
		typedConflictPE := &protocol.ProviderError{
			Class:                        protocol.ClassAvailability,
			Reason:                       protocol.ReasonMalformedResponse,
			Diagnostic:                   protocol.DiagnosticConflictingResponseModel,
			ObservedOutputTokensEstimate: 28,
			Err:                          errors.New("adapter detected model drift"),
		}
		for _, tc := range []struct {
			name            string
			budget          config.Budget
			wantKind        string
			meta            *protocol.ResponseMeta
			callErr         error
			content         string
			wantMinObserved int
			wantWrapped     error
		}{
			{
				name:        "meta_model_conflict_with_ordinary_error_cost_only",
				budget:      config.Budget{CostLimitUSD: 10},
				wantKind:    agent.KindBudgetCost,
				meta:        &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseModel}},
				callErr:     origErr,
				content:     `{"passed":true,"findings":[]}`,
				wantWrapped: origErr,
			},
			{
				name:        "meta_id_conflict_with_ordinary_error_token_only",
				budget:      config.Budget{TokenBudget: 100_000},
				wantKind:    agent.KindBudgetTokens,
				meta:        &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseID}},
				callErr:     origErr,
				content:     `{"passed":false,"findings":[{"severity":"major","issue":"repair"}]}`,
				wantWrapped: origErr,
			},
			{
				name:            "meta_conflict_with_non_presend_provider_error_cost_only",
				budget:          config.Budget{CostLimitUSD: 10},
				wantKind:        agent.KindBudgetCost,
				meta:            &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseModel}},
				callErr:         nonPreSendPE,
				content:         `{"passed":true,"findings":[]}`,
				wantMinObserved: 35,
				wantWrapped:     nonPreSendPE,
			},
			{
				name:            "meta_conflict_with_non_presend_provider_error_token_only",
				budget:          config.Budget{TokenBudget: 100_000},
				wantKind:        agent.KindBudgetTokens,
				meta:            &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseID}},
				callErr:         nonPreSendPE,
				content:         `{"passed":false,"findings":[{"severity":"major","issue":"repair"}]}`,
				wantMinObserved: 35,
				wantWrapped:     nonPreSendPE,
			},
			{
				name:            "typed_conflict_provider_error_with_populated_usage_cost_only",
				budget:          config.Budget{CostLimitUSD: 10},
				wantKind:        agent.KindBudgetCost,
				meta:            nil,
				callErr:         typedConflictPE,
				content:         `{"passed":true,"findings":[]}`,
				wantMinObserved: 28,
				wantWrapped:     typedConflictPE,
			},
			{
				name:     "meta_model_conflict_without_call_err_even_with_passing_json_cost_only",
				budget:   config.Budget{CostLimitUSD: 10},
				wantKind: agent.KindBudgetCost,
				meta:     &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseModel}},
				callErr:  nil,
				content:  `{"passed":true,"findings":[]}`,
			},
			{
				name:     "meta_id_conflict_without_call_err_token_only",
				budget:   config.Budget{TokenBudget: 100_000},
				wantKind: agent.KindBudgetTokens,
				meta:     &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseID}},
				callErr:  nil,
				content:  `{"passed":false,"findings":[{"severity":"major","issue":"repair"}]}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				useGlobalConfig(t, pricedCfg)
				engine := openTestEngine(t)
				defer engine.Close()

				pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{
						Message: protocol.Message{Role: "assistant", Content: "done"},
						Usage:   completeRuntimeUsage(100, 20),
					}, nil
				}}
				pRev := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{
						Message: protocol.Message{Role: "assistant", Content: tc.content},
						Usage:   completeRuntimeUsage(200, 50),
						Meta:    tc.meta,
					}, tc.callErr
				}}
				bindRef(engine, "main", pMain)
				bindRef(engine, "reviewer", pRev)

				// Direct providerReviewer check verifies diagnostic wrapping & observed output estimate.
				directID := newParentSession(t, engine, completingProvider("unused"))
				directRes, directErr := (providerReviewer{engine: engine, sessionID: directID, model: "test/reviewer"}).Review(
					context.Background(), verify.ReviewRequest{SessionID: directID, Goal: "g", Final: "f"},
				)
				if directErr == nil {
					t.Fatal("expected error for identity-conflicted review")
				}
				wantDiag := tc.meta.IdentityConflictDiagnostic()
				if wantDiag == "" {
					wantDiag = typedConflictPE.Diagnostic
				}
				var gotPE *protocol.ProviderError
				if !errors.As(directErr, &gotPE) || gotPE.Diagnostic != wantDiag || gotPE.PreSend {
					t.Fatalf("expected non-PreSend identity-conflict ProviderError, got %v", directErr)
				}
				if tc.wantWrapped != nil && !errors.Is(directErr, tc.wantWrapped) {
					t.Fatalf("expected original error %v preserved in chain, got %v", tc.wantWrapped, directErr)
				}
				if directRes.Passed || directRes.AttemptState != verify.ReviewAttemptSent || !directRes.CostUnpriced || directRes.Usage.TotalTokens != 0 || directRes.Usage.PromptTokens != 0 || directRes.Usage.CompletionTokens != 0 {
					t.Fatalf("contaminated usage or false pass survived direct Review: %+v", directRes)
				}
				if directRes.ObservedOutputTokens <= 0 || directRes.ObservedOutputTokens < tc.wantMinObserved {
					t.Fatalf("observed output estimate lost: got %d want >= max(1,%d)", directRes.ObservedOutputTokens, tc.wantMinObserved)
				}

				// End-to-end RunAgent Reviewer -> Repair admission check.
				pMain.n = 0
				pRev.n = 0
				h := newTestSession(t, engine, tc.name)
				res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
					MaxSteps:     4,
					Budget:       &tc.budget,
					Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
					Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
				})
				_, cause := sessionState(t, engine, h.ID)
				if !errors.Is(err, agent.ErrBudgetExhausted) || res.Status != agent.StatusInterrupted || cause == nil || cause.Kind != tc.wantKind {
					t.Fatalf("expected hard-budget fence (%s), got res=%+v cause=%+v err=%v", tc.wantKind, res, cause, err)
				}
				if pMain.n != 1 || pRev.n != 1 {
					t.Fatalf("repair must not run and no extra provider request may occur: main=%d reviewer=%d", pMain.n, pRev.n)
				}
				if res.Spend.ModelRequests != 2 || res.Spend.KnownTokens != 120 ||
					math.Abs(res.Spend.KnownCostUSD-mainKnownCostUSD) > 1e-12 ||
					res.Spend.UnknownCostRequests != 1 || res.Spend.UncertainUsageRequests != 1 ||
					res.Spend.EstimatedTokens <= 0 || res.Spend.EstimatedCostUSD <= 0 {
					t.Fatalf("unexpected spend accounting after conflicted review: %+v", res.Spend)
				}
				state, loadErr := engine.loadTaskState(context.Background(), h.ID)
				if loadErr != nil || state.Verification == nil || state.Verification.Review == nil {
					t.Fatalf("missing persisted review state: %v", loadErr)
				}
				review := state.Verification.Review
				if review.Passed {
					t.Fatalf("conflicted review produced Passed=true: %+v", review)
				}
				env, envErr := engine.store.Request(context.Background(), review.RequestID)
				if envErr != nil || env.State != session.RequestUnknown || env.AnsweredSeq != nil || len(env.Decision) != 0 {
					t.Fatalf("expected persistent RequestUnknown without answered_seq/decision, got env=%+v err=%v", env, envErr)
				}
			})
		}
	})

	// 4: Genuine PreSend refusal vs contradictory PreSend + identity-conflict metadata precedence.
	t.Run("presend_semantics_and_precedence_against_identity_conflict_metadata", func(t *testing.T) {
		t.Run("genuine_presend_without_identity_conflict_remains_pre_send_and_admits_repair", func(t *testing.T) {
			useGlobalConfig(t, pricedCfg)
			engine := openTestEngine(t)
			defer engine.Close()

			pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{
					Message: protocol.Message{Role: "assistant", Content: "done"},
					Usage:   completeRuntimeUsage(100, 20),
				}, nil
			}}
			pRev := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{}, &protocol.ProviderError{
					Class:   protocol.ClassBadRequest,
					PreSend: true,
					Err:     errors.New("local payload validation failed before send"),
				}
			}}
			bindRef(engine, "main", pMain)
			bindRef(engine, "reviewer", pRev)

			// Direct providerReviewer check verifies ReviewAttemptPreSendRefused and RequestFailed/"pre_send".
			directID := newParentSession(t, engine, completingProvider("unused"))
			directRes, directErr := (providerReviewer{engine: engine, sessionID: directID, model: "test/reviewer"}).Review(
				context.Background(), verify.ReviewRequest{SessionID: directID, Goal: "g", Final: "f"},
			)
			if directErr == nil || directRes.AttemptState != verify.ReviewAttemptPreSendRefused || directRes.Usage.TotalTokens != 0 {
				t.Fatalf("expected ReviewAttemptPreSendRefused with zero usage, got res=%+v err=%v", directRes, directErr)
			}
			directEnv, directEnvErr := engine.store.Request(context.Background(), directRes.RequestID)
			if directEnvErr != nil || directEnv.State != session.RequestFailed || directEnv.Reason != "pre_send" {
				t.Fatalf("expected direct RequestFailed/pre_send, got state=%s reason=%q err=%v", directEnv.State, directEnv.Reason, directEnvErr)
			}

			pMain.n = 0
			pRev.n = 0
			h := newTestSession(t, engine, "r1-genuine-presend")
			res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
				MaxSteps:     4,
				Budget:       &config.Budget{CostLimitUSD: 10, TokenBudget: 100_000},
				Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
				Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
			})
			if !errors.Is(err, agent.ErrSemanticUnverified) {
				t.Fatalf("genuine PreSend must admit repair, got res=%+v err=%v", res, err)
			}
			if pMain.n != 2 || pRev.n != 1 || res.Spend.ModelRequests != 2 ||
				res.Spend.KnownTokens != 240 || res.Spend.UncertainUsageRequests != 0 || res.Spend.UnknownCostRequests != 0 {
				t.Fatalf("genuine PreSend fabricated spend or blocked repair: main=%d rev=%d spend=%+v", pMain.n, pRev.n, res.Spend)
			}
			state, loadErr := engine.loadTaskState(context.Background(), h.ID)
			if loadErr != nil || state.Verification == nil || state.Verification.Review == nil {
				t.Fatalf("missing persisted review state: %v", loadErr)
			}
			review := state.Verification.Review
			if review.Passed {
				t.Fatalf("pre-send refusal must not pass: %+v", review)
			}
			env, envErr := engine.store.Request(context.Background(), review.RequestID)
			if envErr != nil || env.State != session.RequestFailed || env.Reason != "pre_send" {
				t.Fatalf("expected persistent RequestFailed/pre_send, got state=%s reason=%q err=%v", env.State, env.Reason, envErr)
			}
		})

		t.Run("contradictory_presend_with_identity_conflict_metadata_fails_closed_as_sent_unknown", func(t *testing.T) {
			for _, tc := range []struct {
				name     string
				budget   config.Budget
				wantKind string
			}{
				{"cost_only", config.Budget{CostLimitUSD: 10}, agent.KindBudgetCost},
				{"token_only", config.Budget{TokenBudget: 100_000}, agent.KindBudgetTokens},
			} {
				t.Run(tc.name, func(t *testing.T) {
					useGlobalConfig(t, pricedCfg)
					engine := openTestEngine(t)
					defer engine.Close()

					pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
						return protocol.ProviderResponse{
							Message: protocol.Message{Role: "assistant", Content: "done"},
							Usage:   completeRuntimeUsage(100, 20),
						}, nil
					}}
					// Contradictory provider sets PreSend: true while returning upstream identity-conflict metadata.
					pRev := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
						return protocol.ProviderResponse{
								Message: protocol.Message{Role: "assistant", Content: `{"passed":true,"findings":[]}`},
								Usage:   completeRuntimeUsage(200, 50),
								Meta:    &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseModel}},
							}, &protocol.ProviderError{
								Class:   protocol.ClassBadRequest,
								PreSend: true,
								Err:     errors.New("contradictory pre-send flag with response conflict"),
							}
					}}
					bindRef(engine, "main", pMain)
					bindRef(engine, "reviewer", pRev)

					// Direct providerReviewer check verifies fail-closed precedence (ReviewAttemptSent, PreSend cleared).
					directID := newParentSession(t, engine, completingProvider("unused"))
					directRes, directErr := (providerReviewer{engine: engine, sessionID: directID, model: "test/reviewer"}).Review(
						context.Background(), verify.ReviewRequest{SessionID: directID, Goal: "g", Final: "f"},
					)
					var gotPE *protocol.ProviderError
					if directErr == nil || !errors.As(directErr, &gotPE) || gotPE.PreSend ||
						directRes.AttemptState != verify.ReviewAttemptSent || !directRes.CostUnpriced || directRes.Usage.TotalTokens != 0 {
						t.Fatalf("contradictory PreSend+conflict must fail closed as ReviewAttemptSent: res=%+v err=%v", directRes, directErr)
					}

					pMain.n = 0
					pRev.n = 0
					h := newTestSession(t, engine, "r1-contradictory-presend-"+tc.name)
					res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
						MaxSteps:     4,
						Budget:       &tc.budget,
						Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
						Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
					})
					_, cause := sessionState(t, engine, h.ID)
					if !errors.Is(err, agent.ErrBudgetExhausted) || cause == nil || cause.Kind != tc.wantKind || pMain.n != 1 || pRev.n != 1 {
						t.Fatalf("identity conflict must override contradictory PreSend and fence repair: cause=%+v main=%d rev=%d err=%v", cause, pMain.n, pRev.n, err)
					}
					if res.Spend.KnownTokens != 120 || res.Spend.UnknownCostRequests != 1 || res.Spend.UncertainUsageRequests != 1 ||
						math.Abs(res.Spend.KnownCostUSD-mainKnownCostUSD) > 1e-12 {
						t.Fatalf("unexpected spend on contradictory PreSend+conflict: %+v", res.Spend)
					}
					state, _ := engine.loadTaskState(context.Background(), h.ID)
					review := state.Verification.Review
					if review.Passed {
						t.Fatalf("expected Passed=false, got %+v", review)
					}
					env, envErr := engine.store.Request(context.Background(), review.RequestID)
					if envErr != nil || env.State != session.RequestUnknown || env.Reason == "pre_send" {
						t.Fatalf("contradictory PreSend+conflict must settle RequestUnknown, got state=%s reason=%q err=%v", env.State, env.Reason, envErr)
					}
				})
			}
		})
	})

	// 5: No identity conflict + ordinary error + trustworthy partial usage preserved.
	t.Run("no_identity_conflict_ordinary_error_preserves_trustworthy_partial_usage", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			budget          *config.Budget
			wantBudgetKind  string
			wantMainCalls   int
			wantKnownTokens int64
		}{
			{"hard_cost_limit_blocks_repair_and_keeps_partial_usage", &config.Budget{CostLimitUSD: 10}, agent.KindBudgetCost, 1, 150},
			{"uncapped_admits_repair_and_keeps_partial_usage", nil, "", 2, 270},
		} {
			t.Run(tc.name, func(t *testing.T) {
				useGlobalConfig(t, pricedCfg)
				engine := openTestEngine(t)
				defer engine.Close()

				pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{
						Message: protocol.Message{Role: "assistant", Content: "done"},
						Usage:   completeRuntimeUsage(100, 20),
					}, nil
				}}
				pRev := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{
						Message: protocol.Message{Role: "assistant", Content: "partial output"},
						Usage:   protocol.Usage{PromptTokens: 23, CompletionTokens: 7, TotalTokens: 30},
					}, errors.New("ordinary mid-stream error without identity conflict")
				}}
				bindRef(engine, "main", pMain)
				bindRef(engine, "reviewer", pRev)

				h := newTestSession(t, engine, tc.name)
				res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
					MaxSteps:     4,
					Budget:       tc.budget,
					Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
					Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
				})
				if tc.wantBudgetKind != "" {
					_, cause := sessionState(t, engine, h.ID)
					if !errors.Is(err, agent.ErrBudgetExhausted) || cause == nil || cause.Kind != tc.wantBudgetKind {
						t.Fatalf("expected budget exit %s, got cause=%+v err=%v", tc.wantBudgetKind, cause, err)
					}
				} else if !errors.Is(err, agent.ErrSemanticUnverified) {
					t.Fatalf("expected uncapped repair to run, got res=%+v err=%v", res, err)
				}
				if pMain.n != tc.wantMainCalls || pRev.n != 1 {
					t.Fatalf("unexpected call counts: main=%d rev=%d", pMain.n, pRev.n)
				}
				if res.Spend.KnownTokens != tc.wantKnownTokens || res.Spend.UncertainUsageRequests != 1 || res.Spend.UnknownCostRequests != 0 {
					t.Fatalf("trustworthy non-conflict partial usage was not preserved accurately: %+v", res.Spend)
				}
				wantMainCost := float64(tc.wantMainCalls) * mainKnownCostUSD
				if math.Abs(res.Spend.KnownCostUSD-wantMainCost) > 1e-12 || res.Spend.EstimatedCostUSD <= 0 {
					t.Fatalf("failed non-conflict partial usage should go to EstimatedCostUSD, not KnownCostUSD: %+v", res.Spend)
				}
				state, _ := engine.loadTaskState(context.Background(), h.ID)
				if state.Verification.Review.Passed {
					t.Fatalf("failed non-conflict review must never be classified as passed")
				}
			})
		}
	})

	// 8 & 9: Repeated execution & combined signals must never double-increment uncertainty counters.
	t.Run("uncertainty_counters_never_double_increment", func(t *testing.T) {
		t.Run("dual_meta_and_provider_error_conflict_signals_count_once", func(t *testing.T) {
			useGlobalConfig(t, pricedCfg)
			engine := openTestEngine(t)
			defer engine.Close()

			pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{
					Message: protocol.Message{Role: "assistant", Content: "done"},
					Usage:   completeRuntimeUsage(100, 20),
				}, nil
			}}
			pRev := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{
						Message: protocol.Message{Role: "assistant", Content: `{"passed":true,"findings":[]}`},
						Usage:   completeRuntimeUsage(200, 50),
						Meta:    &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseModel}},
					}, &protocol.ProviderError{
						Class:                        protocol.ClassAvailability,
						Reason:                       protocol.ReasonMalformedResponse,
						Diagnostic:                   protocol.DiagnosticConflictingResponseModel,
						ObservedOutputTokensEstimate: 20,
						Err:                          errors.New("conflict in both meta and error"),
					}
			}}
			bindRef(engine, "main", pMain)
			bindRef(engine, "reviewer", pRev)
			h := newTestSession(t, engine, "r1-dual-signal")
			res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
				MaxSteps:     4,
				Budget:       &config.Budget{CostLimitUSD: 10},
				Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
				Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
			})
			if !errors.Is(err, agent.ErrBudgetExhausted) {
				t.Fatalf("expected ErrBudgetExhausted, got res=%+v err=%v", res, err)
			}
			if res.Spend.KnownTokens != 120 || res.Spend.UnknownCostRequests != 1 || res.Spend.UncertainUsageRequests != 1 {
				t.Fatalf("dual conflict signals incremented counters more than once: %+v", res.Spend)
			}
		})

		t.Run("unpriced_reviewer_with_identity_conflict_counts_unknown_cost_once", func(t *testing.T) {
			useGlobalConfig(t, pricedCfg)
			engine := openTestEngine(t)
			defer engine.Close()

			pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{
					Message: protocol.Message{Role: "assistant", Content: "done"},
					Usage:   completeRuntimeUsage(100, 20),
				}, nil
			}}
			pRev := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{
					Message: protocol.Message{Role: "assistant", Content: `{"passed":false,"findings":[{"severity":"major","issue":"repair"}]}`},
					Usage:   completeRuntimeUsage(200, 50),
					Meta:    &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseID}},
				}, errors.New("unpriced reviewer composite conflict")
			}}
			bindRef(engine, "main", pMain)
			bindRef(engine, "unpriced_reviewer", pRev)
			h := newTestSession(t, engine, "r1-unpriced-conflict")
			res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
				MaxSteps:     4,
				Budget:       &config.Budget{TokenBudget: 100_000},
				Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
				Review:       &ReviewOptions{Enabled: true, Model: "test/unpriced_reviewer"},
			})
			if !errors.Is(err, agent.ErrBudgetExhausted) {
				t.Fatalf("expected ErrBudgetExhausted, got res=%+v err=%v", res, err)
			}
			if res.Spend.KnownTokens != 120 || res.Spend.UnknownCostRequests != 1 || res.Spend.UncertainUsageRequests != 1 {
				t.Fatalf("unpriced reviewer conflict double-counted UnknownCostRequests: %+v", res.Spend)
			}
		})

		t.Run("uncapped_multi_repair_passes_do_not_double_count_reviewer_uncertainty", func(t *testing.T) {
			useGlobalConfig(t, pricedCfg)
			engine := openTestEngine(t)
			defer engine.Close()

			pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{
					Message: protocol.Message{Role: "assistant", Content: "done"},
					Usage:   completeRuntimeUsage(100, 20),
				}, nil
			}}
			pRev := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return protocol.ProviderResponse{
					Message: protocol.Message{Role: "assistant", Content: `{"passed":false,"findings":[{"severity":"major","issue":"repair"}]}`},
					Usage:   completeRuntimeUsage(200, 50),
					Meta:    &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseModel}},
				}, errors.New("composite conflict on uncapped run")
			}}
			bindRef(engine, "main", pMain)
			bindRef(engine, "reviewer", pRev)
			h := newTestSession(t, engine, "r1-uncapped-multi-repair")
			res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{
				MaxSteps:     6,
				Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 2},
				Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
			})
			if !errors.Is(err, agent.ErrSemanticUnverified) {
				t.Fatalf("expected uncapped run to exhaust repair budget, got res=%+v err=%v", res, err)
			}
			// Initial attempt + 2 repairs = 3 main calls (360 known tokens), 1 single reviewer call.
			if pMain.n != 3 || pRev.n != 1 || res.Spend.ModelRequests != 4 ||
				res.Spend.KnownTokens != 360 ||
				math.Abs(res.Spend.KnownCostUSD-3*mainKnownCostUSD) > 1e-12 ||
				res.Spend.UnknownCostRequests != 1 || res.Spend.UncertainUsageRequests != 1 {
				t.Fatalf("repeated repair passes double-counted reviewer uncertainty or admitted contaminated usage: main=%d rev=%d spend=%+v", pMain.n, pRev.n, res.Spend)
			}
		})
	})

	// 10: Real HTTP/SSE Reviewer drift + SQLite/WAL/SHM privacy and response-ID non-disclosure.
	t.Run("reviewer_sse_identity_drift_privacy_and_response_id_non_disclosure", func(t *testing.T) {
		const rawRevID1 = "resp-reviewer-secret-alpha-901"
		const rawRevID2 = "resp-reviewer-secret-beta-902"

		for _, tc := range []struct {
			name     string
			driftID  bool
			budget   config.Budget
			wantKind string
		}{
			{"sse_reviewer_model_drift_cost_only", false, config.Budget{CostLimitUSD: 10}, agent.KindBudgetCost},
			{"sse_reviewer_id_drift_token_only", true, config.Budget{TokenBudget: 100_000}, agent.KindBudgetTokens},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var revCalls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					revCalls.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					id2, model2 := rawRevID1, "rev-expensive-model"
					if tc.driftID {
						id2, model2 = rawRevID2, "rev-cheap-model"
					}
					fmt.Fprintf(w, `data: {"id":%q,"model":"rev-cheap-model","choices":[{"delta":{"content":"{\"passed\":true,\"findings\":[]}"},"finish_reason":"stop"}]}`+"\n\n", rawRevID1)
					fmt.Fprintf(w, `data: {"id":%q,"model":%q,"choices":[],"usage":{"prompt_tokens":200,"completion_tokens":50,"total_tokens":250,"prompt_tokens_details":{"cached_tokens":0}}}`+"\n\n", id2, model2)
					fmt.Fprint(w, "data: [DONE]\n\n")
				}))
				defer srv.Close()

				useGlobalConfig(t, pricedCfg)
				engine := openTestEngine(t)
				defer engine.Close()

				pMain := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{
						Message: protocol.Message{Role: "assistant", Content: "done"},
						Usage:   completeRuntimeUsage(100, 20),
					}, nil
				}}
				revClient, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "reviewer"})
				if err != nil {
					t.Fatal(err)
				}
				bindRef(engine, "main", pMain)
				bindRef(engine, "reviewer", revClient)

				h := newTestSession(t, engine, tc.name)
				res, runErr := engine.RunAgent(context.Background(), h.ID, AgentOptions{
					MaxSteps:     4,
					Budget:       &tc.budget,
					Verification: &VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
					Review:       &ReviewOptions{Enabled: true, Model: "test/reviewer"},
				})
				_, cause := sessionState(t, engine, h.ID)
				if !errors.Is(runErr, agent.ErrBudgetExhausted) || cause == nil || cause.Kind != tc.wantKind {
					t.Fatalf("expected budget fence (%s), got res=%+v cause=%+v err=%v", tc.wantKind, res, cause, runErr)
				}
				if pMain.n != 1 || revCalls.Load() != 1 || res.Spend.KnownTokens != 120 ||
					math.Abs(res.Spend.KnownCostUSD-mainKnownCostUSD) > 1e-12 ||
					res.Spend.UnknownCostRequests != 1 || res.Spend.UncertainUsageRequests != 1 {
					t.Fatalf("unexpected SSE reviewer drift accounting: main=%d rev=%d spend=%+v", pMain.n, revCalls.Load(), res.Spend)
				}
				state, loadErr := engine.loadTaskState(context.Background(), h.ID)
				if loadErr != nil || state.Verification == nil || state.Verification.Review == nil || state.Verification.Review.Passed {
					t.Fatalf("SSE reviewer drift must not pass: state=%+v err=%v", state, loadErr)
				}
				env, envErr := engine.store.Request(context.Background(), state.Verification.Review.RequestID)
				if envErr != nil || env.State != session.RequestUnknown || env.AnsweredSeq != nil || len(env.Decision) != 0 {
					t.Fatalf("expected persistent RequestUnknown without decision, got env=%+v err=%v", env, envErr)
				}
				dbPath := engine.store.Path()
				for _, suffix := range []string{"", "-wal", "-shm"} {
					raw, readErr := os.ReadFile(dbPath + suffix)
					if readErr != nil {
						continue
					}
					if strings.Contains(string(raw), rawRevID1) || strings.Contains(string(raw), rawRevID2) {
						t.Fatalf("raw reviewer response ID leaked into %s", filepath.Base(dbPath+suffix))
					}
				}
			})
		}
	})
}

func BenchmarkEngineTelemetryOverhead(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"chatcmpl-eb","model":"deepseek-v4.1-flash","choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":10,"total_tokens":90,"prompt_tokens_details":{"cached_tokens":40}}}`+"\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	ws := b.TempDir()
	engine, err := Open(Options{Workspace: ws})
	if err != nil {
		b.Fatal(err)
	}
	defer engine.Close()
	client, err := openai.New(openai.Config{BaseURL: srv.URL, Model: "deepseek-v4.1-flash"})
	if err != nil {
		b.Fatal(err)
	}
	ref := bind(engine, client)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h, err := engine.NewSession(context.Background(), SessionOptions{Goal: "bench"})
		if err != nil {
			b.Fatal(err)
		}
		res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{ModelRef: ref, MaxSteps: 2})
		if err != nil || res.Status != agent.StatusCompleted {
			b.Fatalf("engine bench failed: res=%+v err=%v", res, err)
		}
	}
}
