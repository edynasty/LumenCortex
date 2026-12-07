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
	for _, failedCall := range []bool{false, true} {
		t.Run(map[bool]string{false: "unparsable", true: "provider error"}[failedCall], func(t *testing.T) {
			engine := openTestEngine(t)
			p := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				response := protocol.ProviderResponse{Message: protocol.Message{Content: "not JSON"}, Usage: protocol.Usage{PromptTokens: 23, CompletionTokens: 7, TotalTokens: 30}}
				if failedCall {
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
			if failedCall {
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
