package agent

import (
	"context"
	"math"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestStage2CacheBudgetPricesAndReservesHighestInputRate(t *testing.T) {
	readRate, writeRate := 0.1, 2.0
	price := &config.Cost{Input: 1, Output: 3, CacheRead: &readRate, CacheWrite: &writeRate}
	usage := protocol.Usage{
		PromptTokens: 910, CompletionTokens: 7, TotalTokens: 917,
		InputUsage: &protocol.InputUsage{
			Ordinary:       protocol.TokenBucket{Tokens: 10, Known: 1},
			Read:           protocol.TokenBucket{Tokens: 800, Known: 1},
			Write:          protocol.TokenBucket{Tokens: 100, Known: 1},
			CompleteInputs: 1, CompleteOutputs: 1,
			ReadCoveredInput: 910, ReadCoveredTokens: 800,
		},
	}
	model := Model{Ref: "test/cache", Price: price}
	spend := Spend{}
	spend.record(model, usage, 910, 7)
	if spend.KnownTokens != 917 || spend.EstimatedTokens != 0 ||
		math.Abs(spend.KnownCostUSD-0.000311) > 1e-12 || spend.EstimatedCostUSD != 0 {
		t.Fatalf("cache spend=%+v", spend)
	}
	if cause := (&Spend{}).admitRequest(config.Budget{CostLimitUSD: 0.0015}, model, 1000); cause == nil ||
		cause.Kind != KindBudgetCost {
		t.Fatalf("the input guard did not reserve at the highest configured rate: %v", cause)
	}
}

func TestStage2CacheBudgetEstimatesIncompleteUsageAndFencesUnpricedTariff(t *testing.T) {
	readRate := 0.1
	usage := protocol.Usage{
		PromptTokens: 910, CompletionTokens: 7, TotalTokens: 917,
		InputUsage: &protocol.InputUsage{
			Ordinary:       protocol.TokenBucket{Tokens: 10, Known: 1},
			Read:           protocol.TokenBucket{Tokens: 800, Known: 1},
			Write:          protocol.TokenBucket{Tokens: 100, Known: 1},
			CompleteInputs: 1, CompleteOutputs: 1,
		},
	}
	model := Model{Ref: "test/cache", Price: &config.Cost{Input: 1, Output: 3, CacheRead: &readRate}}
	spend := Spend{}
	spend.record(model, usage, 910, 7)
	if spend.KnownTokens != 917 || spend.EstimatedCostUSD <= 0 || spend.UnknownCostRequests != 1 {
		t.Fatalf("unpriced write tariff lost usage or cost coverage: %+v", spend)
	}
	if cause := spend.admitRequest(config.Budget{CostLimitUSD: 1}, model, 1); cause == nil ||
		cause.Kind != KindBudgetCost {
		t.Fatalf("unknown prior cost did not fence the next request: %v", cause)
	}

	partial := protocol.Usage{
		PromptTokens: 4, CompletionTokens: 3, TotalTokens: 7,
		InputUsage: &protocol.InputUsage{Ordinary: protocol.TokenBucket{Tokens: 4, Known: 1}, CompleteOutputs: 1},
	}
	partialSpend := Spend{}
	partialSpend.record(Model{Price: &config.Cost{Input: 1, Output: 3}}, partial, 10, 500)
	if partialSpend.KnownTokens != 7 || partialSpend.EstimatedTokens != 6 {
		t.Fatalf("incomplete input/output remainder=%+v", partialSpend)
	}
}

func TestStage2ExplicitFreeCacheRateIsNotUnknown(t *testing.T) {
	zero := 0.0
	usage := protocol.Usage{
		PromptTokens: 10, TotalTokens: 10,
		InputUsage: &protocol.InputUsage{
			Ordinary:           protocol.TokenBucket{Tokens: 2, Known: 1},
			Read:               protocol.TokenBucket{Tokens: 8, Known: 1},
			WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1,
		},
	}
	free := Spend{}
	free.record(Model{Price: &config.Cost{CacheRead: &zero}}, usage, 10, 0)
	if free.KnownCostUSD != 0 || free.EstimatedCostUSD != 0 || free.UnknownCostRequests != 0 {
		t.Fatalf("explicit free rate=%+v", free)
	}
	unpriced := Spend{}
	unpriced.record(Model{Price: &config.Cost{}}, usage, 10, 0)
	if unpriced.KnownCostUSD != 0 || unpriced.UnknownCostRequests != 1 {
		t.Fatalf("missing cache tariff was treated as free: %+v", unpriced)
	}
}

func TestStage2LegacyUsageTotalsRemainSingleCounted(t *testing.T) {
	model := Model{Price: &config.Cost{Input: 1, Output: 2}}
	for _, tc := range []struct {
		name             string
		usage            protocol.Usage
		input, output    int
		known, estimated int64
	}{
		{"prompt-and-completion", protocol.Usage{PromptTokens: 10, CompletionTokens: 5}, 100, 50, 15, 0},
		{"reported-total", protocol.Usage{TotalTokens: 20}, 10, 10, 20, 0},
		{"missing-usage", protocol.Usage{}, 10, 5, 0, 15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spend := Spend{}
			spend.record(model, tc.usage, tc.input, tc.output)
			if spend.KnownTokens != tc.known || spend.EstimatedTokens != tc.estimated {
				t.Fatalf("legacy spend=%+v", spend)
			}
		})
	}
}

func TestStage2ReportedTotalDoesNotAddSplitTokenEstimates(t *testing.T) {
	usage := protocol.Usage{
		TotalTokens: 20,
		InputUsage:  &protocol.InputUsage{ReportedTotals: 1},
	}
	spend := Spend{}
	spend.record(Model{Price: &config.Cost{Input: 1, Output: 3}}, usage, 100, 20)
	if spend.KnownTokens != 20 || spend.EstimatedTokens != 0 ||
		math.Abs(spend.EstimatedCostUSD-0.00006) > 1e-12 {
		t.Fatalf("reported total was double-counted or priced as zero: %+v", spend)
	}
}

func TestStage2LegacyTotalOnlyPricesAtMaximumRate(t *testing.T) {
	writeRate := 3.0
	spend := Spend{}
	spend.record(Model{Price: &config.Cost{Input: 1, Output: 2, CacheWrite: &writeRate}},
		protocol.Usage{TotalTokens: 20}, 100, 20)
	if spend.KnownTokens != 20 || spend.EstimatedTokens != 0 ||
		math.Abs(spend.EstimatedCostUSD-0.00006) > 1e-12 {
		t.Fatalf("legacy total-only usage=%+v", spend)
	}
}

func TestStage2ReviewEstimateAndRequestCountReachSpend(t *testing.T) {
	store := newRunningStore("review-stage2")
	reviewer := &resultReviewer{result: verify.ReviewResult{
		Source: verify.SourceIndependent, RequestID: "review-stage2",
		Usage: protocol.Usage{
			PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7,
			InputUsage: &protocol.InputUsage{CompleteOutputs: 1},
		},
		CostUSD: 0.00002, CostUnpriced: true,
	}}
	loop := Loop{
		Store: store, Reviewer: reviewer,
		Evidence: func(context.Context) (taskstate.Evidence, error) {
			return taskstate.Evidence{Fingerprint: "stage2"}, nil
		},
	}
	run := &run{ts: store.ts, spend: &Spend{}}
	var usage protocol.Usage
	opts := Options{Verification: VerificationOptions{Review: true, MaxRepairs: 1}}
	_, _ = loop.verificationGate(context.Background(), "review-stage2", run, opts, 1, "done", &usage, nil)
	_, reviewInput := loop.reviewAdmission(context.Background(), opts, reviewer.request)
	if run.spend.ModelRequests != 1 || run.spend.KnownCostUSD != 0 ||
		run.spend.EstimatedCostUSD != 0.00002 || run.spend.UnknownCostRequests != 1 ||
		reviewInput <= 5 || run.spend.EstimatedTokens != int64(reviewInput-5) {
		t.Fatalf("review spend=%+v", run.spend)
	}
	if usage.Requests != 1 || usage.TotalTokens != 7 {
		t.Fatalf("review usage=%+v", usage)
	}
}

func TestStage2LLMCompleteCarriesNormalizedUsage(t *testing.T) {
	want := protocol.Usage{
		PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12,
		InputUsage: &protocol.InputUsage{Read: protocol.TokenBucket{Tokens: 8, Known: 1}},
	}
	provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, Usage: want}, nil
	}}
	var got protocol.Usage
	result, err := (&Loop{
		Models: testModels(provider), Store: newState("cache-telemetry"), Tools: fakeTools{},
		Emit: func(event Event) {
			if event.Type == "llm.complete" {
				got, _ = event.Data["usage"].(protocol.Usage)
			}
		},
	}).Run(context.Background(), "cache-telemetry", Options{Session: testRef, MaxSteps: 3})
	if err != nil || result.Status != StatusCompleted {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if got.TotalTokens != want.TotalTokens || got.InputUsage == nil ||
		got.InputUsage.Read.Tokens != want.InputUsage.Read.Tokens {
		t.Fatalf("llm.complete usage=%+v", got)
	}
}
