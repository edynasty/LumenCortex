package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func completePricedUsage(prompt, read, completion int64) protocol.Usage {
	return protocol.Usage{
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      prompt + completion,
		InputUsage: &protocol.InputUsage{
			Ordinary:           protocol.TokenBucket{Tokens: prompt - read, Known: 1},
			Read:               protocol.TokenBucket{Tokens: read, Known: 1},
			WriteNotApplicable: 1,
			CompleteInputs:     1,
			CompleteOutputs:    1,
			ReportedTotals:     1,
		},
	}
}

func TestHardBudgetAdmissionGates(t *testing.T) {
	readRate := 0.1
	priced := &config.Cost{Input: 1.0, Output: 3.0, CacheRead: &readRate}
	model := Model{Ref: "test/m", Price: priced}

	t.Run("HBG-03_errant_r1_r2_usage_blocks_subsequent_admission_under_each_limit", func(t *testing.T) {
		r12Usage := protocol.Usage{
			PromptTokens:     80,
			CompletionTokens: 1,
			TotalTokens:      140,
			InputUsage: &protocol.InputUsage{
				Ordinary:           protocol.TokenBucket{Tokens: 20, Known: 1},
				Read:               protocol.TokenBucket{Tokens: 60, Known: 1},
				WriteNotApplicable: 1,
				CompleteInputs:     1,
				CompleteOutputs:    1,
				InvalidTotals:      1,
			},
		}
		var s Spend
		s.record(model, r12Usage, 80, 1)
		if s.KnownCostUSD != 0 || s.EstimatedCostUSD <= 0 || s.UncertainUsageRequests != 1 {
			t.Fatalf("HBG-03: expected conservative EstimatedCostUSD and UncertainUsageRequests=1, got %+v", s)
		}
		if cause := s.admitRequest(config.Budget{CostLimitUSD: 10.0}, model, 10); cause == nil || cause.Kind != KindBudgetCost {
			t.Fatalf("HBG-03: CostLimitUSD alone must block subsequent admission after errant usage, got %v", cause)
		}
		if cause := s.admitRequest(config.Budget{TokenBudget: 100_000}, model, 10); cause == nil || cause.Kind != KindBudgetTokens {
			t.Fatalf("HBG-03: TokenBudget alone must block subsequent admission after errant usage, got %v", cause)
		}
		if cause := s.admitRequest(config.Budget{}, model, 10); cause != nil {
			t.Fatalf("HBG-03: uncapped run must remain unaffected, got %v", cause)
		}
	})

	t.Run("HBG-04_absent_usage_charges_local_estimate_and_blocks_next_admission", func(t *testing.T) {
		var s Spend
		s.record(model, protocol.Usage{}, 1000, 200)
		if s.EstimatedTokens != 1200 || s.EstimatedCostUSD <= 0 || s.KnownCostUSD != 0 || s.UncertainUsageRequests != 1 {
			t.Fatalf("HBG-04: expected EstimatedTokens=1200, positive EstimatedCostUSD, UncertainUsageRequests=1, got %+v", s)
		}
		if cause := s.admitRequest(config.Budget{CostLimitUSD: 10.0}, model, 10); cause == nil || cause.Kind != KindBudgetCost {
			t.Fatalf("HBG-04: CostLimitUSD must block after absent usage, got %v", cause)
		}
		if cause := s.admitRequest(config.Budget{TokenBudget: 100_000}, model, 10); cause == nil || cause.Kind != KindBudgetTokens {
			t.Fatalf("HBG-04: TokenBudget must block after absent usage, got %v", cause)
		}
	})

	t.Run("HBG-05_reported_total_only_preserves_counter_and_blocks_hard_limits", func(t *testing.T) {
		// Case A: pure total-only shortfall (TotalTokens=20 < local 100+20).
		u := protocol.Usage{
			TotalTokens: 20,
			InputUsage:  &protocol.InputUsage{ReportedTotals: 1},
		}
		var s Spend
		s.record(model, u, 100, 20)
		if s.KnownTokens != 20 || s.EstimatedTokens != 0 || s.UncertainUsageRequests != 1 {
			t.Fatalf("HBG-05 Case A: pure total-only counters or uncertainty regressed: %+v", s)
		}
		if cause := s.admitRequest(config.Budget{TokenBudget: 100_000}, model, 10); cause == nil || cause.Kind != KindBudgetTokens {
			t.Fatalf("HBG-05 Case A: TokenBudget must block after pure total-only shortfall, got %v", cause)
		}
		if cause := s.admitRequest(config.Budget{CostLimitUSD: 10.0}, model, 10); cause == nil || cause.Kind != KindBudgetCost {
			t.Fatalf("HBG-05 Case A: CostLimitUSD must block after pure total-only shortfall, got %v", cause)
		}

		// Case B (HB-GAP-02): BOTH sides of former threshold — TotalTokens=600 >= local 250+300
		// with omitted prompt_tokens (CompleteInputs==0) MUST STILL fence both hard limits.
		uAbove := protocol.Usage{
			CompletionTokens: 600,
			TotalTokens:      600,
			InputUsage: &protocol.InputUsage{
				CompleteInputs:  0,
				CompleteOutputs: 1,
				ReportedTotals:  1,
			},
		}
		var sAbove Spend
		sAbove.record(model, uAbove, 250, 300)
		if sAbove.UncertainUsageRequests != 1 || sAbove.KnownTokens != 600 || sAbove.EstimatedTokens != 250 {
			t.Fatalf("HBG-05 Case B: expected UncertainUsageRequests=1, Known=600, Estimated=250, got %+v", sAbove)
		}
		if cause := sAbove.admitRequest(config.Budget{TokenBudget: 100_000}, model, 10); cause == nil || cause.Kind != KindBudgetTokens {
			t.Fatalf("HBG-05 Case B: TokenBudget must block even when TotalTokens >= local in+out, got %v", cause)
		}
		if cause := sAbove.admitRequest(config.Budget{CostLimitUSD: 10.0}, model, 10); cause == nil || cause.Kind != KindBudgetCost {
			t.Fatalf("HBG-05 Case B: CostLimitUSD must block even when TotalTokens >= local in+out, got %v", cause)
		}
	})

	t.Run("BUD-03_price_only_uncertainty_and_conservative_cache_tariff_semantics", func(t *testing.T) {
		// 1) Missing CacheWrite tariff when WriteNotApplicable==0 && Write.Known==0: price-only fence!
		uWriteUnknown := protocol.Usage{
			PromptTokens:     100,
			CompletionTokens: 20,
			TotalTokens:      120,
			InputUsage: &protocol.InputUsage{
				Ordinary:        protocol.TokenBucket{Tokens: 20, Known: 1},
				Read:            protocol.TokenBucket{Tokens: 80, Known: 1},
				Write:           protocol.TokenBucket{Known: 0},
				CompleteInputs:  1,
				CompleteOutputs: 1,
				ReportedTotals:  1,
			},
		}
		var s1 Spend
		s1.record(model, uWriteUnknown, 100, 20)
		if s1.UnknownCostRequests != 1 || s1.UncertainUsageRequests != 0 {
			t.Fatalf("BUD-03: expected UnknownCostRequests=1, UncertainUsageRequests=0, got %+v", s1)
		}
		if cause := s1.admitRequest(config.Budget{CostLimitUSD: 10.0}, model, 10); cause == nil || cause.Kind != KindBudgetCost {
			t.Fatalf("BUD-03: CostLimitUSD must block with KindBudgetCost, got %v", cause)
		}
		if cause := s1.admitRequest(config.Budget{TokenBudget: 100_000}, model, 10); cause != nil {
			t.Fatalf("BUD-03: price-only uncertainty must NOT manufacture a TokenBudget stop, got %v", cause)
		}

		// 2) Missing CacheRead tariff when Read.Known==0 (even if WriteNotApplicable==1): price-only fence!
		flatModel := Model{Ref: "test/flat", Price: &config.Cost{Input: 1.0, Output: 3.0}}
		uReadUnknown := protocol.Usage{
			PromptTokens:     100,
			CompletionTokens: 20,
			TotalTokens:      120,
			InputUsage: &protocol.InputUsage{
				WriteNotApplicable: 1,
				CompleteInputs:     1,
				CompleteOutputs:    1,
				ReportedTotals:     1,
			},
		}
		var s2 Spend
		s2.record(flatModel, uReadUnknown, 100, 20)
		if s2.UnknownCostRequests != 1 || s2.UncertainUsageRequests != 0 {
			t.Fatalf("BUD-03 read unknown: got %+v", s2)
		}
		if cause := s2.admitRequest(config.Budget{CostLimitUSD: 10.0}, flatModel, 10); cause == nil || cause.Kind != KindBudgetCost {
			t.Fatalf("BUD-03 read unknown must block CostLimitUSD, got %v", cause)
		}
		if cause := s2.admitRequest(config.Budget{TokenBudget: 100_000}, flatModel, 10); cause != nil {
			t.Fatalf("BUD-03 read unknown must NOT block TokenBudget, got %v", cause)
		}

		// 3) Valid WriteNotApplicable==1 with provided CacheRead tariff and Read.Known==0:
		// defensibly conservative estimate at MaxInputRate without setting UnknownCostRequests or UncertainUsageRequests.
		var s3 Spend
		s3.record(model, uReadUnknown, 100, 20)
		if s3.UnknownCostRequests != 0 || s3.UncertainUsageRequests != 0 || s3.KnownCostUSD != 0 || s3.EstimatedCostUSD <= 0 {
			t.Fatalf("BUD-03 conservative cache tariff: got %+v", s3)
		}
		if cause := s3.admitRequest(config.Budget{CostLimitUSD: 10.0, TokenBudget: 100_000}, model, 10); cause != nil {
			t.Fatalf("BUD-03 conservative cache tariff should admit next request within limits, got %v", cause)
		}

		// 4) Half-reported split with ReportedTotals=1 adds missing-side token floor in Spend.
		uHalf := protocol.Usage{
			PromptTokens:     0,
			CompletionTokens: 50,
			TotalTokens:      50,
			InputUsage: &protocol.InputUsage{
				CompleteInputs:  0,
				CompleteOutputs: 1,
				ReportedTotals:  1,
			},
		}
		var s4 Spend
		s4.record(model, uHalf, 100, 50)
		if s4.KnownTokens != 50 || s4.EstimatedTokens != 100 || s4.UncertainUsageRequests != 1 {
			t.Fatalf("BUD-02 spend half-split floor: got %+v", s4)
		}
	})

	t.Run("HBG-06_failed_sent_attempt_blocks_failover_under_hard_limit_but_allows_uncapped", func(t *testing.T) {
		const a, b = config.ModelRef("test/a"), config.ModelRef("test/b")
		for _, tc := range []struct {
			name     string
			budget   config.Budget
			wantKind string
			wantA    int
			wantB    int
		}{
			{"cost_limit_blocks_failover", config.Budget{CostLimitUSD: 10.0}, KindBudgetCost, 1, 0},
			{"token_budget_blocks_failover", config.Budget{TokenBudget: 100_000}, KindBudgetTokens, 1, 0},
			{"uncapped_allows_failover", config.Budget{}, "", 1, 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				pa := &sequenceProvider{errs: []error{&protocol.ProviderError{
					Class:                        protocol.ClassAvailability,
					Reason:                       protocol.ReasonStreamIncomplete,
					ObservedOutputTokensEstimate: 45,
					Err:                          errors.New("stream cut"),
				}}}
				pb := &scriptedProvider{responses: []protocol.ProviderResponse{{
					Message: protocol.Message{Role: "assistant", Content: "done"},
					Usage:   completePricedUsage(10, 0, 5),
				}}}
				ma := testModel(a, pa)
				ma.Price = priced
				mb := testModel(b, pb)
				mb.Price = priced
				store := newState("hbg06-" + tc.name)
				loop := Loop{Models: map[config.ModelRef]Model{a: ma, b: mb}, Store: store, Tools: fakeTools{}}
				res, err := loop.Run(context.Background(), "hbg06-"+tc.name, Options{
					Session: a, Failover: []config.ModelRef{b}, MaxSteps: 3, Budget: tc.budget,
				})
				if tc.wantKind != "" {
					assertBudgetExit(t, store, res, err, tc.wantKind)
				} else if err != nil || res.Status != StatusCompleted {
					t.Fatalf("uncapped failover failed: res=%+v err=%v", res, err)
				}
				if pa.calls != tc.wantA || len(pb.seen) != tc.wantB {
					t.Fatalf("calls a=%d b=%d want a=%d b=%d", pa.calls, len(pb.seen), tc.wantA, tc.wantB)
				}
				if res.Spend.EstimatedTokens < 45 || res.Spend.UncertainUsageRequests != 1 {
					t.Fatalf("expected ObservedOutputTokens>=45 and UncertainUsageRequests=1, got %+v", res.Spend)
				}
			})
		}
	})

	t.Run("HBG-07_http_429_does_not_certify_non_transmission_vs_proven_pre_send_refusal", func(t *testing.T) {
		const a, b = config.ModelRef("test/a"), config.ModelRef("test/b")
		// 1) Gateway HTTP 429 blocks subsequent admission under CostLimitUSD and under TokenBudget alone.
		for _, tc := range []struct {
			name     string
			budget   config.Budget
			wantKind string
		}{
			{"429_cost_limit", config.Budget{CostLimitUSD: 10.0}, KindBudgetCost},
			{"429_token_budget", config.Budget{TokenBudget: 100_000}, KindBudgetTokens},
		} {
			t.Run(tc.name, func(t *testing.T) {
				pa := &sequenceProvider{errs: []error{&protocol.ProviderError{
					Class:  protocol.ClassAvailability,
					Status: 429,
					Reason: protocol.ReasonRateLimited,
					Err:    errors.New("rate limited"),
				}}}
				pb := &scriptedProvider{responses: []protocol.ProviderResponse{{
					Message: protocol.Message{Role: "assistant", Content: "done"},
					Usage:   completePricedUsage(10, 0, 5),
				}}}
				ma := testModel(a, pa)
				ma.Price = priced
				mb := testModel(b, pb)
				mb.Price = priced
				store := newState("hbg07-" + tc.name)
				loop := Loop{Models: map[config.ModelRef]Model{a: ma, b: mb}, Store: store, Tools: fakeTools{}}
				res, err := loop.Run(context.Background(), "hbg07-"+tc.name, Options{
					Session: a, Failover: []config.ModelRef{b}, MaxSteps: 3, Budget: tc.budget,
				})
				assertBudgetExit(t, store, res, err, tc.wantKind)
				if pa.calls != 1 || len(pb.seen) != 0 || res.Spend.UncertainUsageRequests != 1 {
					t.Fatalf("HBG-07: HTTP 429 must not certify non-transmission: calls a=%d b=%d spend=%+v", pa.calls, len(pb.seen), res.Spend)
				}
			})
		}

		// 2) Proven local pre-send refusal (PreSend: true) does not consume spend/uncertainty and allows failover.
		t.Run("proven_pre_send_refusal_does_not_fence_failover", func(t *testing.T) {
			pa := &sequenceProvider{errs: []error{&protocol.ProviderError{
				Class:   protocol.ClassAvailability,
				PreSend: true,
				Err:     errors.New("local request build failed before network write"),
			}}}
			pb := &scriptedProvider{responses: []protocol.ProviderResponse{{
				Message: protocol.Message{Role: "assistant", Content: "done"},
				Usage:   completePricedUsage(10, 0, 5),
			}}}
			ma := testModel(a, pa)
			ma.Price = priced
			mb := testModel(b, pb)
			mb.Price = priced
			store := newState("hbg07-presend")
			loop := Loop{Models: map[config.ModelRef]Model{a: ma, b: mb}, Store: store, Tools: fakeTools{}}
			res, err := loop.Run(context.Background(), "hbg07-presend", Options{
				Session: a, Failover: []config.ModelRef{b}, MaxSteps: 3,
				Budget: config.Budget{CostLimitUSD: 10.0, TokenBudget: 100_000},
			})
			if err != nil || res.Status != StatusCompleted || res.Final != "done" {
				t.Fatalf("proven PreSend refusal must allow failover: res=%+v err=%v", res, err)
			}
			if pa.calls != 1 || len(pb.seen) != 1 || res.Spend.ModelRequests != 1 || res.Spend.UncertainUsageRequests != 0 {
				t.Fatalf("proven PreSend refusal fabricated spend: a=%d b=%d spend=%+v", pa.calls, len(pb.seen), res.Spend)
			}
		})
	})

	t.Run("HBG-08_three_way_separation_valid_itt_answer_preserved_and_next_step_blocked", func(t *testing.T) {
		inlineCost := 0.00001
		r12Usage := protocol.Usage{
			PromptTokens:     80,
			CompletionTokens: 1,
			TotalTokens:      140,
			InputUsage: &protocol.InputUsage{
				Ordinary:           protocol.TokenBucket{Tokens: 20, Known: 1},
				Read:               protocol.TokenBucket{Tokens: 60, Known: 1},
				WriteNotApplicable: 1,
				CompleteInputs:     1,
				CompleteOutputs:    1,
				InvalidTotals:      1,
			},
		}
		pFinal := &scriptedProvider{responses: []protocol.ProviderResponse{{
			Message:      protocol.Message{Role: "assistant", Content: "final answer"},
			FinishReason: "stop",
			Usage:        r12Usage,
			Meta:         &protocol.ResponseMeta{ProviderInlineCostHintUSD: &inlineCost},
		}}}
		mFinal := testModel(testRef, pFinal)
		mFinal.Price = priced
		store1 := newState("hbg08-final")
		res1, err1 := (&Loop{Models: map[config.ModelRef]Model{testRef: mFinal}, Store: store1, Tools: fakeTools{}}).Run(
			context.Background(), "hbg08-final", Options{Session: testRef, MaxSteps: 3, Budget: config.Budget{CostLimitUSD: 10.0}},
		)
		if err1 != nil || res1.Status != StatusCompleted || res1.Final != "final answer" {
			t.Fatalf("HBG-08: valid Step 1 answer must not be erased by telemetry anomaly: res=%+v err=%v", res1, err1)
		}
		if res1.Spend.KnownCostUSD != 0 || res1.Spend.EstimatedCostUSD <= inlineCost || res1.Spend.UncertainUsageRequests != 1 {
			t.Fatalf("HBG-08: inline cost hint must never replace catalog estimate: spend=%+v", res1.Spend)
		}

		pTool := &scriptedProvider{responses: []protocol.ProviderResponse{
			{
				Message:      protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", "bash", `{"command":"echo hi"}`)}},
				FinishReason: "tool_calls",
				Usage:        r12Usage,
				Meta:         &protocol.ResponseMeta{ProviderInlineCostHintUSD: &inlineCost},
			},
			{
				Message: protocol.Message{Role: "assistant", Content: "should never run"},
				Usage:   completePricedUsage(10, 0, 5),
			},
		}}
		mTool := testModel(testRef, pTool)
		mTool.Price = priced
		store2 := newState("hbg08-step2")
		res2, err2 := (&Loop{Models: map[config.ModelRef]Model{testRef: mTool}, Store: store2, Tools: okTools()}).Run(
			context.Background(), "hbg08-step2", Options{Session: testRef, MaxSteps: 3, Budget: config.Budget{CostLimitUSD: 10.0}},
		)
		assertBudgetExit(t, store2, res2, err2, KindBudgetCost)
		if len(pTool.seen) != 1 {
			t.Fatalf("HBG-08: Step 2 must be blocked after uncertain Step 1 usage, got %d calls", len(pTool.seen))
		}
	})

	t.Run("HBG-09_reviewer_to_repair_admission_matrix", func(t *testing.T) {
		blockingFindings := []verify.ReviewFinding{{Severity: verify.SeverityMajor, Issue: "missing check"}}
		errantUsage := protocol.Usage{
			PromptTokens: 40, CompletionTokens: 10, TotalTokens: 90,
			InputUsage: &protocol.InputUsage{
				Ordinary: protocol.TokenBucket{Tokens: 40, Known: 1}, Read: protocol.TokenBucket{Known: 1},
				WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1, InvalidTotals: 1,
			},
		}
		costOnlyUnknownUsage := protocol.Usage{
			PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50,
			InputUsage: &protocol.InputUsage{
				Ordinary: protocol.TokenBucket{Tokens: 10, Known: 1}, Read: protocol.TokenBucket{Tokens: 30, Known: 1},
				Write:          protocol.TokenBucket{Known: 0}, // WriteNotApplicable==0 && CacheWrite==nil -> cost-only unknown!
				CompleteInputs: 1, CompleteOutputs: 1, ReportedTotals: 1,
			},
		}

		cases := []struct {
			name                     string
			review                   verify.ReviewResult
			reviewErr                error
			budget                   config.Budget
			wantBudgetKind           string
			wantRepairCalls          int
			checkIdentityConflictAck bool
		}{
			{
				name: "sent_failure_blocks_repair_on_token_budget",
				review: verify.ReviewResult{
					Source: verify.SourceIndependent, RequestID: "rq-sent", Model: "test/rev",
					AttemptState: verify.ReviewAttemptSent, ObservedOutputTokens: 25,
					ModelPrice: priced, ModelResolved: true,
				},
				reviewErr:       errors.New("stream cut"),
				budget:          config.Budget{TokenBudget: 100_000},
				wantBudgetKind:  KindBudgetTokens,
				wantRepairCalls: 1,
			},
			{
				name: "sent_failure_blocks_repair_on_cost_limit",
				review: verify.ReviewResult{
					Source: verify.SourceIndependent, RequestID: "rq-sent", Model: "test/rev",
					AttemptState: verify.ReviewAttemptSent, ObservedOutputTokens: 25,
					ModelPrice: priced, ModelResolved: true,
				},
				reviewErr:       errors.New("stream cut"),
				budget:          config.Budget{CostLimitUSD: 10.0},
				wantBudgetKind:  KindBudgetCost,
				wantRepairCalls: 1,
			},
			{
				name:            "ambiguous_empty_request_id_blocks_repair_on_token_budget",
				review:          verify.ReviewResult{}, // zero AttemptState == ReviewAttemptAmbiguous, RequestID == ""
				reviewErr:       errors.New("ambiguous dispatch failure"),
				budget:          config.Budget{TokenBudget: 100_000},
				wantBudgetKind:  KindBudgetTokens,
				wantRepairCalls: 1,
			},
			{
				name:            "ambiguous_empty_request_id_blocks_repair_on_cost_limit",
				review:          verify.ReviewResult{},
				reviewErr:       errors.New("ambiguous dispatch failure"),
				budget:          config.Budget{CostLimitUSD: 10.0},
				wantBudgetKind:  KindBudgetCost,
				wantRepairCalls: 1,
			},
			{
				name: "errant_usage_blocks_repair_on_token_budget",
				review: verify.ReviewResult{
					Passed: false, Source: verify.SourceIndependent, RequestID: "rq-err", Model: "test/rev",
					Findings: blockingFindings, Usage: errantUsage,
					AttemptState: verify.ReviewAttemptAnswered, ModelPrice: priced, ModelResolved: true,
				},
				budget:          config.Budget{TokenBudget: 100_000},
				wantBudgetKind:  KindBudgetTokens,
				wantRepairCalls: 1,
			},
			{
				name: "errant_usage_blocks_repair_on_cost_limit",
				review: verify.ReviewResult{
					Passed: false, Source: verify.SourceIndependent, RequestID: "rq-err", Model: "test/rev",
					Findings: blockingFindings, Usage: errantUsage,
					AttemptState: verify.ReviewAttemptAnswered, ModelPrice: priced, ModelResolved: true,
				},
				budget:          config.Budget{CostLimitUSD: 10.0},
				wantBudgetKind:  KindBudgetCost,
				wantRepairCalls: 1,
			},
			{
				name: "cost_only_unknown_blocks_repair_on_cost_limit",
				review: verify.ReviewResult{
					Passed: false, Source: verify.SourceIndependent, RequestID: "rq-cost", Model: "test/rev",
					Findings: blockingFindings, Usage: costOnlyUnknownUsage,
					AttemptState: verify.ReviewAttemptAnswered, ModelPrice: priced, ModelResolved: true,
				},
				budget:          config.Budget{CostLimitUSD: 10.0},
				wantBudgetKind:  KindBudgetCost,
				wantRepairCalls: 1,
			},
			{
				name: "cost_only_unknown_admits_repair_on_token_budget_alone",
				review: verify.ReviewResult{
					Passed: false, Source: verify.SourceIndependent, RequestID: "rq-cost", Model: "test/rev",
					Findings: blockingFindings, Usage: costOnlyUnknownUsage,
					AttemptState: verify.ReviewAttemptAnswered, ModelPrice: priced, ModelResolved: true,
				},
				budget:          config.Budget{TokenBudget: 100_000},
				wantBudgetKind:  "",
				wantRepairCalls: 2,
			},
			{
				name: "complete_priced_review_admits_repair_under_both_limits",
				review: verify.ReviewResult{
					Passed: false, Source: verify.SourceIndependent, RequestID: "rq-ok", Model: "test/rev",
					Findings: blockingFindings, Usage: completePricedUsage(40, 10, 10),
					AttemptState: verify.ReviewAttemptAnswered, ModelPrice: priced, ModelResolved: true,
				},
				budget:          config.Budget{TokenBudget: 100_000, CostLimitUSD: 10.0},
				wantBudgetKind:  "",
				wantRepairCalls: 2,
			},
			{
				name: "proven_pre_send_refusal_admits_repair_without_fabricated_spend",
				review: verify.ReviewResult{
					AttemptState: verify.ReviewAttemptPreSendRefused,
				},
				reviewErr:       errors.New("reviewer model missing before dispatch"),
				budget:          config.Budget{TokenBudget: 100_000, CostLimitUSD: 10.0},
				wantBudgetKind:  "",
				wantRepairCalls: 2,
			},
			{
				name: "uncapped_repair_remains_admitted_after_errant_or_failed_review",
				review: verify.ReviewResult{
					Source: verify.SourceIndependent, RequestID: "rq-uncapped", Model: "test/rev",
					AttemptState: verify.ReviewAttemptSent, ObservedOutputTokens: 25,
					ModelPrice: priced, ModelResolved: true,
				},
				reviewErr:       errors.New("stream cut on uncapped run"),
				budget:          config.Budget{},
				wantBudgetKind:  "",
				wantRepairCalls: 2,
			},
			{
				name: "composite_identity_conflict_blocks_repair_on_cost_limit",
				review: verify.ReviewResult{
					Source: verify.SourceIndependent, RequestID: "rq-conflict-cost", Model: "test/rev",
					AttemptState: verify.ReviewAttemptSent, ObservedOutputTokens: 25,
					CostUnpriced: true, ModelPrice: priced, ModelResolved: true,
				},
				reviewErr: &protocol.ProviderError{
					Class:                        protocol.ClassAvailability,
					Reason:                       protocol.ReasonMalformedResponse,
					Diagnostic:                   protocol.DiagnosticConflictingResponseModel,
					ObservedOutputTokensEstimate: 25,
					Err:                          errors.New("provider response identity conflict (CONFLICTING_RESPONSE_MODEL): review response unusable"),
				},
				budget:                   config.Budget{CostLimitUSD: 10.0},
				wantBudgetKind:           KindBudgetCost,
				wantRepairCalls:          1,
				checkIdentityConflictAck: true,
			},
			{
				name: "composite_identity_conflict_blocks_repair_on_token_budget",
				review: verify.ReviewResult{
					Source: verify.SourceIndependent, RequestID: "rq-conflict-tok", Model: "test/rev",
					AttemptState: verify.ReviewAttemptSent, ObservedOutputTokens: 25,
					CostUnpriced: true, ModelPrice: priced, ModelResolved: true,
				},
				reviewErr: &protocol.ProviderError{
					Class:                        protocol.ClassAvailability,
					Reason:                       protocol.ReasonMalformedResponse,
					Diagnostic:                   protocol.DiagnosticConflictingResponseID,
					ObservedOutputTokensEstimate: 25,
					Err:                          errors.New("provider response identity conflict (CONFLICTING_RESPONSE_ID): review response unusable"),
				},
				budget:                   config.Budget{TokenBudget: 100_000},
				wantBudgetKind:           KindBudgetTokens,
				wantRepairCalls:          1,
				checkIdentityConflictAck: true,
			},
			{
				name: "composite_identity_conflict_uncapped_admits_repair_and_counts_uncertainty_once",
				review: verify.ReviewResult{
					Source: verify.SourceIndependent, RequestID: "rq-conflict-uncapped", Model: "test/rev",
					AttemptState: verify.ReviewAttemptSent, ObservedOutputTokens: 25,
					CostUnpriced: true, ModelPrice: priced, ModelResolved: true,
				},
				reviewErr: &protocol.ProviderError{
					Class:                        protocol.ClassAvailability,
					Reason:                       protocol.ReasonMalformedResponse,
					Diagnostic:                   protocol.DiagnosticConflictingResponseModel,
					ObservedOutputTokensEstimate: 25,
					Err:                          errors.New("provider response identity conflict (CONFLICTING_RESPONSE_MODEL): review response unusable"),
				},
				budget:                   config.Budget{},
				wantBudgetKind:           "",
				wantRepairCalls:          2,
				checkIdentityConflictAck: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				store := newRunningStore("hbg09-" + tc.name)
				provider := &scriptedProvider{responses: []protocol.ProviderResponse{
					{Message: protocol.Message{Role: "assistant", Content: "done"}, Usage: completePricedUsage(10, 0, 5)},
					{Message: protocol.Message{Role: "assistant", Content: "repaired"}, Usage: completePricedUsage(10, 0, 5)},
				}}
				m := testModel(testRef, provider)
				m.Price = priced
				reviewer := &resultReviewer{result: tc.review, err: tc.reviewErr}
				res, err := (&Loop{
					Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: fakeTools{}, Reviewer: reviewer,
				}).Run(context.Background(), "hbg09-"+tc.name, Options{
					Session: testRef, MaxSteps: 5, Budget: tc.budget,
					Verification: VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
				})
				if tc.wantBudgetKind != "" {
					assertBudgetExit(t, store, res, err, tc.wantBudgetKind)
				} else {
					if !errors.Is(err, ErrSemanticUnverified) {
						t.Fatalf("%s: expected repair step to run and hit ErrSemanticUnverified, got res=%+v err=%v", tc.name, res, err)
					}
				}
				if len(provider.seen) != tc.wantRepairCalls {
					t.Fatalf("%s: provider calls=%d want %d (spend=%+v)", tc.name, len(provider.seen), tc.wantRepairCalls, res.Spend)
				}
				if tc.review.AttemptState == verify.ReviewAttemptPreSendRefused && res.Spend.ModelRequests != 2 {
					t.Fatalf("%s: pre-send refusal must not count as a model request (want 2 main calls only, got %+v)", tc.name, res.Spend)
				}
				if tc.checkIdentityConflictAck {
					wantKnownTokens := int64(tc.wantRepairCalls * 15)
					if res.Spend.KnownTokens != wantKnownTokens ||
						res.Spend.UnknownCostRequests != 1 ||
						res.Spend.UncertainUsageRequests != 1 ||
						res.Spend.EstimatedTokens < 25 ||
						res.Spend.EstimatedCostUSD <= 0 {
						t.Fatalf("%s: composite identity conflict accounting mismatch: want KnownTokens=%d UnknownCost=1 Uncertain=1, got %+v",
							tc.name, wantKnownTokens, res.Spend)
					}
				}
			})
		}
	})

	t.Run("CAP-TC-03_invalid_tool_call_args_feedback_without_dispatch", func(t *testing.T) {
		store := newState("cap-tc-03")
		tools := okTools()
		provider := &scriptedProvider{responses: []protocol.ProviderResponse{
			{
				Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
					call("bad1", "bash", `{"command":`),
				}},
				FinishReason: "tool_calls",
				Usage:        completePricedUsage(10, 0, 5),
			},
			{
				Message:      protocol.Message{Role: "assistant", Content: "fixed"},
				FinishReason: "stop",
				Usage:        completePricedUsage(10, 0, 5),
			},
		}}
		m := testModel(testRef, provider)
		m.Price = priced
		res, err := (&Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: tools}).Run(
			context.Background(), "cap-tc-03", Options{Session: testRef, MaxSteps: 4},
		)
		if err != nil || res.Status != StatusCompleted || res.Final != "fixed" {
			t.Fatalf("CAP-TC-03: res=%+v err=%v", res, err)
		}
		if tools.executed != 0 {
			t.Fatalf("CAP-TC-03: malformed tool call must never be executed, got %d", tools.executed)
		}
		foundFeedback := false
		for _, msg := range store.messages {
			if msg.Role == "tool" && msg.ToolCallID == "bad1" && strings.Contains(strings.ToLower(msg.Content), "invalid") {
				foundFeedback = true
			}
		}
		if !foundFeedback {
			t.Fatalf("CAP-TC-03: missing structured invalid-argument feedback in transcript: %+v", store.messages)
		}
	})

	t.Run("HBG-10_identity_drift_defense_in_depth_and_hard_budget_fencing", func(t *testing.T) {
		const a, b = config.ModelRef("test/a"), config.ModelRef("test/b")
		for _, tc := range []struct {
			name        string
			diag        string
			viaMeta     bool
			preSend     bool
			budget      config.Budget
			wantKind    string
			wantA       int
			wantB       int
			wantSuccess bool
		}{
			{
				name:     "meta_conflict_overrides_presend",
				diag:     protocol.DiagnosticConflictingResponseModel,
				viaMeta:  true,
				preSend:  true,
				budget:   config.Budget{TokenBudget: 100_000},
				wantKind: KindBudgetTokens,
				wantA:    1,
			},
			{
				name:     "error_diagnostic_overrides_presend",
				diag:     protocol.DiagnosticConflictingResponseID,
				preSend:  true,
				budget:   config.Budget{CostLimitUSD: 10},
				wantKind: KindBudgetCost,
				wantA:    1,
			},
			{
				name:     "adapter_model_drift_blocks_cost_limit_alone",
				diag:     protocol.DiagnosticConflictingResponseModel,
				budget:   config.Budget{CostLimitUSD: 10.0},
				wantKind: KindBudgetCost,
				wantA:    1, wantB: 0,
			},
			{
				name:     "adapter_model_drift_blocks_token_budget_alone",
				diag:     protocol.DiagnosticConflictingResponseModel,
				budget:   config.Budget{TokenBudget: 100_000},
				wantKind: KindBudgetTokens,
				wantA:    1, wantB: 0,
			},
			{
				name:     "adapter_id_drift_blocks_cost_limit_alone",
				diag:     protocol.DiagnosticConflictingResponseID,
				budget:   config.Budget{CostLimitUSD: 10.0},
				wantKind: KindBudgetCost,
				wantA:    1, wantB: 0,
			},
			{
				name:   "adapter_model_drift_uncapped_allows_failover",
				diag:   protocol.DiagnosticConflictingResponseModel,
				budget: config.Budget{},
				wantA:  1, wantB: 1,
				wantSuccess: true,
			},
			{
				name:     "custom_provider_meta_conflict_rejected_and_blocks_cost_limit",
				diag:     protocol.DiagnosticConflictingResponseModel,
				viaMeta:  true,
				budget:   config.Budget{CostLimitUSD: 10.0},
				wantKind: KindBudgetCost,
				wantA:    1, wantB: 0,
			},
			{
				name:     "custom_provider_meta_id_conflict_rejected_and_blocks_token_budget",
				diag:     protocol.DiagnosticConflictingResponseID,
				viaMeta:  true,
				budget:   config.Budget{TokenBudget: 100_000},
				wantKind: KindBudgetTokens,
				wantA:    1, wantB: 0,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tools := okTools()
				pa := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					var resp protocol.ProviderResponse
					pe := &protocol.ProviderError{
						Class:                        protocol.ClassAvailability,
						Reason:                       protocol.ReasonMalformedResponse,
						Diagnostic:                   tc.diag,
						PreSend:                      tc.preSend,
						ObservedOutputTokensEstimate: 25,
						Err:                          errors.New("identity drifted"),
					}
					if tc.viaMeta {
						resp = protocol.ProviderResponse{
							Message:      protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", "bash", `{"command":"echo bad"}`)}},
							FinishReason: "tool_calls",
							Usage:        completePricedUsage(100, 0, 20),
							Meta:         &protocol.ResponseMeta{Model: "cheap-model", Diagnostics: []string{tc.diag}},
						}
						if !tc.preSend {
							return resp, nil
						}
						pe.Diagnostic = ""
					}
					return resp, pe
				}}
				pb := &scriptedProvider{responses: []protocol.ProviderResponse{{
					Message: protocol.Message{Role: "assistant", Content: "failover ok"},
					Usage:   completePricedUsage(10, 0, 5),
				}}}
				ma := testModel(a, pa)
				ma.Price = priced
				mb := testModel(b, pb)
				mb.Price = priced
				store := newState("hbg10-" + tc.name)
				loop := Loop{Models: map[config.ModelRef]Model{a: ma, b: mb}, Store: store, Tools: tools}
				res, err := loop.Run(context.Background(), "hbg10-"+tc.name, Options{
					Session: a, Failover: []config.ModelRef{b}, MaxSteps: 3, Budget: tc.budget,
				})
				if tc.wantSuccess {
					if err != nil || res.Status != StatusCompleted || res.Final != "failover ok" {
						t.Fatalf("%s: uncapped failover failed: res=%+v err=%v", tc.name, res, err)
					}
				} else {
					assertBudgetExit(t, store, res, err, tc.wantKind)
					if res.Spend.KnownCostUSD != 0 {
						t.Fatalf("%s: identity conflict must never record KnownCostUSD: %+v", tc.name, res.Spend)
					}
				}
				if pa.n != tc.wantA {
					t.Fatalf("%s: callsA=%d want %d", tc.name, pa.n, tc.wantA)
				}
				if envs := store.envelopes(); len(envs) != tc.wantA+tc.wantB || envs[0].State != session.RequestUnknown {
					t.Fatalf("identity conflict must settle unknown: %+v", envs)
				}
				if res.Spend.ModelRequests != tc.wantA+tc.wantB || res.Spend.KnownTokens != int64(tc.wantB*15) {
					t.Fatalf("identity conflict lost a dispatch or trusted contaminated usage: %+v", res.Spend)
				}
				if len(pb.seen) != tc.wantB {
					t.Fatalf("%s: callsB=%d want %d", tc.name, len(pb.seen), tc.wantB)
				}
				if tools.executed != 0 {
					t.Fatalf("%s: tool calls from conflicting response must never execute, got %d", tc.name, tools.executed)
				}
				if res.Spend.UncertainUsageRequests != 1 || res.Spend.UnknownCostRequests != 1 {
					t.Fatalf("%s: expected UncertainUsageRequests=1 and UnknownCostRequests=1, got %+v", tc.name, res.Spend)
				}
			})
		}
	})
}
