package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func okTools() *scriptTools {
	return &scriptTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
		return protocol.ToolResult{OK: true, Content: "ok"}, nil
	}}
}

// toolCallsWith answers every request with one bash call that reports usage.
func toolCallsWith(usage protocol.Usage) *funcProvider {
	return &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		r := shellCall(fmt.Sprintf("t%d", n))
		r.Usage = usage
		return r, nil
	}}
}

func assertBudgetExit(t *testing.T, store *memoryStore, result Result, err error, kind string) {
	t.Helper()
	assertExit(t, store, result, StatusInterrupted, kind)
	if !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("err = %v, want ErrBudgetExhausted", err)
	}
}

// A reply asking for more calls than the budget has left runs only the calls that fit, stores only
// those (the transcript stays paired), and the run ends before its next request.
func TestBudgetToolCallsEndsTheRunBeforeTheNextRequest(t *testing.T) {
	store := newState("bt")
	tools := okTools()
	provider := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			call(fmt.Sprintf("s%d-a", n), "bash", `{"command":"x"}`),
			call(fmt.Sprintf("s%d-b", n), "bash", `{"command":"y"}`),
		}}}, nil
	}}
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(context.Background(), "bt",
		Options{Session: testRef, MaxSteps: 10, Budget: config.Budget{MaxToolCalls: 3}})
	assertBudgetExit(t, store, result, err, KindBudgetToolCalls)
	if provider.n != 2 || tools.executed != 3 || result.Spend.ToolCalls != 3 || result.Spend.ModelRequests != 2 {
		t.Fatalf("requests=%d executed=%d spend=%+v, want 2 requests and 3 tool calls", provider.n, tools.executed, result.Spend)
	}
	stored, answered := map[string]bool{}, map[string]bool{}
	for _, m := range store.messages {
		for _, c := range m.ToolCalls {
			stored[c.ID] = true
		}
		if m.Role == "tool" {
			answered[m.ToolCallID] = true
		}
	}
	if stored["s2-b"] || answered["s2-b"] {
		t.Fatal("the call past the budget was stored or answered")
	}
	for id := range stored {
		if !answered[id] {
			t.Fatalf("call %s is stored without a result: the transcript is unpaired", id)
		}
	}
}

// Every attempt is a request: a failover is refused once the request limit is reached, and the failed
// attempt's input is spent as an estimate (a sent request may be billed).
func TestBudgetModelRequestsCountsFailoverAttempts(t *testing.T) {
	const a, b = config.ModelRef("test/a"), config.ModelRef("test/b")
	pa := &sequenceProvider{errs: []error{&protocol.ProviderError{Class: protocol.ClassAvailability, Err: errors.New("overloaded")}}}
	pb := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
	store := newState("bm")
	loop := Loop{Models: map[config.ModelRef]Model{a: testModel(a, pa), b: testModel(b, pb)}, Store: store, Tools: fakeTools{}}
	result, err := loop.Run(context.Background(), "bm", Options{Session: a, Failover: []config.ModelRef{b}, MaxSteps: 3,
		Budget: config.Budget{MaxModelRequests: 1}})
	assertBudgetExit(t, store, result, err, KindBudgetModelRequests)
	if pa.calls != 1 || len(pb.seen) != 0 {
		t.Fatalf("calls a=%d b=%d, want the failover refused", pa.calls, len(pb.seen))
	}
	s := result.Spend
	if s.ModelRequests != 1 || s.KnownTokens != 0 || s.EstimatedTokens <= 0 || s.UnknownCostRequests != 1 {
		t.Fatalf("spend = %+v, want one request with estimated tokens and an unknown cost", s)
	}
}

func completeFlatUsage(prompt, completion int64) protocol.Usage {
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

func TestEmptyReplyStillConsumesBudget(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		budget config.Budget
	}{
		{KindBudgetModelRequests, config.Budget{MaxModelRequests: 1}},
		{KindBudgetTokens, config.Budget{TokenBudget: 100_000}},
		{KindBudgetCost, config.Budget{CostLimitUSD: 0.1}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			store := envStore("budget")
			empty := answerOf("")
			empty.Usage = completeFlatUsage(80_000, 20_000)
			p := &scriptedProvider{responses: []protocol.ProviderResponse{empty, answerOf("unexpected")}}
			m := testModel(testRef, p)
			m.Price = &config.Cost{Input: 1, Output: 3}
			loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
			res, err := loop.Run(t.Context(), "budget", Options{Session: testRef, MaxSteps: 1, Budget: tc.budget})
			assertBudgetExit(t, store, res, err, tc.kind)
			if len(p.seen) != 1 || len(store.messages) != 1 || len(store.requests) != 1 || store.requests[0].State != session.RequestUnknown ||
				res.Usage.Requests != 1 || res.Usage.CompletionTokens != 20_000 || res.Spend.KnownTokens != 100_000 ||
				math.Abs(res.Spend.KnownCostUSD-0.14) > 1e-10 {
				t.Fatalf("unaccounted or over-budget send: requests=%d usage=%+v spend=%+v", len(p.seen), res.Usage, res.Spend)
			}
		})
	}
}

// Provider usage counts as known tokens; a request is refused when its estimated input would pass
// the budget, so the request that crossed it was the last one sent.
func TestBudgetTokensRefusesTheRequestPastTheBudget(t *testing.T) {
	store := newState("bk")
	provider := toolCallsWith(completeFlatUsage(80_000, 20_000))
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: okTools()}).Run(context.Background(), "bk",
		Options{Session: testRef, MaxSteps: 10, Budget: config.Budget{TokenBudget: 150_000}})
	assertBudgetExit(t, store, result, err, KindBudgetTokens)
	if provider.n != 2 || result.Spend.KnownTokens != 200_000 || result.Spend.EstimatedTokens != 0 {
		t.Fatalf("requests=%d spend=%+v, want 2 requests and 200000 known tokens", provider.n, result.Spend)
	}
}

// A cost limit sends nothing to a model whose cost is unknown: unknown is never zero.
func TestBudgetCostLimitRefusesAModelWithoutAPrice(t *testing.T) {
	store := newState("bu")
	provider := toolCallsWith(protocol.Usage{PromptTokens: 10, CompletionTokens: 10, TotalTokens: 20})
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: okTools()}).Run(context.Background(), "bu",
		Options{Session: testRef, MaxSteps: 5, Budget: config.Budget{CostLimitUSD: 5}})
	assertBudgetExit(t, store, result, err, KindBudgetCost)
	if provider.n != 0 || result.Spend.ModelRequests != 0 || !strings.Contains(err.Error(), "no configured cost") {
		t.Fatalf("requests=%d spend=%+v err=%v, want nothing sent", provider.n, result.Spend, err)
	}
}

// Known cost comes from usage at the model's price. The warning is reported once; the limit refuses
// the request after the one that crossed it, and that one's overshoot is reported, not hidden.
func TestBudgetCostWarningAndLimit(t *testing.T) {
	store := newState("bc")
	// $1 per million input and $2 per million output: 400k in + 100k out is $0.60 a request.
	provider := toolCallsWith(completeFlatUsage(400_000, 100_000))
	model := testModel(testRef, provider)
	model.Price = &config.Cost{Input: 1, Output: 2}
	var warnings, spends int
	emit := func(e Event) {
		switch e.Type {
		case "budget.warning":
			warnings++
		case "budget.spend":
			spends++
		}
	}
	result, err := (&Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: store, Tools: okTools(), Emit: emit}).Run(context.Background(), "bc",
		Options{Session: testRef, MaxSteps: 10, Budget: config.Budget{CostWarningUSD: 0.5, CostLimitUSD: 1}})
	assertBudgetExit(t, store, result, err, KindBudgetCost)
	if provider.n != 2 || math.Abs(result.Spend.KnownCostUSD-1.2) > 1e-9 || result.Spend.EstimatedCostUSD != 0 {
		t.Fatalf("requests=%d spend=%+v, want 2 requests and $1.20 known", provider.n, result.Spend)
	}
	if warnings != 1 || spends != 1 {
		t.Fatalf("budget.warning=%d budget.spend=%d, want 1 each", warnings, spends)
	}
}

// The independent review is settled like the run's own requests: a cost warning it makes due is
// reported when it is settled, once, because the run may end without settling another request.
func TestBudgetCostWarningIsReportedWhenTheReviewMakesItDue(t *testing.T) {
	// $1 per million input and $2 per million output: 10 in + 10 out is $0.00003, and 400k in + 100k out
	// is $0.60, past the warning by itself.
	small := completeFlatUsage(10, 10)
	large := completeFlatUsage(400_000, 100_000)
	priced := verify.ReviewResult{Passed: true, Source: verify.SourceIndependent, RequestID: "review-1", CostKnown: true, CostUSD: 0.75}
	unpriced := verify.ReviewResult{Passed: true, Source: verify.SourceIndependent, RequestID: "review-1"}
	failed := verify.ReviewResult{Source: verify.SourceIndependent, RequestID: "review-1"}
	for _, test := range []struct {
		name    string
		usage   protocol.Usage
		budget  config.Budget
		review  verify.ReviewResult
		err     error
		unknown int
		kind    string
	}{
		{"its known cost reaches the warning", small, config.Budget{CostWarningUSD: 0.5}, priced, nil, 0, ""},
		{"its cost is unknown", small, config.Budget{CostWarningUSD: 0.5}, unpriced, nil, 1, ""},
		{"it failed after it was sent and the cost limit admits no further request", small, config.Budget{CostWarningUSD: 0.5, CostLimitUSD: 1},
			failed, errors.New("the provider failed after the request was sent"), 1, KindBudgetCost},
		{"the run's own request reported the warning before it", large, config.Budget{CostWarningUSD: 0.5}, priced, nil, 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newRunningStore("review-warning")
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "done"}, Usage: test.usage}}}
			model := testModel(testRef, provider)
			model.Price = &config.Cost{Input: 1, Output: 2}
			reviewer := &resultReviewer{result: test.review, err: test.err}
			var warnings, spends int
			var warned map[string]any
			emit := func(e Event) {
				switch e.Type {
				case "budget.warning":
					warnings++
					warned = e.Data
				case "budget.spend":
					spends++
				}
			}
			result, err := (&Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: store, Tools: fakeTools{}, Reviewer: reviewer, Emit: emit}).Run(
				context.Background(), "review-warning", Options{Session: testRef, MaxSteps: 5, Budget: test.budget,
					Verification: VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1}})
			if test.kind != "" {
				assertBudgetExit(t, store, result, err, test.kind)
			} else if err != nil || result.Status != StatusCompleted {
				t.Fatalf("result=%+v err=%v, want a completed run", result, err)
			}
			if reviewer.calls != 1 || result.Spend.ModelRequests != 2 || result.Spend.UnknownCostRequests != test.unknown {
				t.Fatalf("reviews=%d spend=%+v, want one review settled beside one request", reviewer.calls, result.Spend)
			}
			if warnings != 1 || spends != 1 {
				t.Fatalf("budget.warning=%d budget.spend=%d, want 1 each", warnings, spends)
			}
			if warned["unknownCostRequests"] != test.unknown {
				t.Fatalf("budget.warning reported %v unknown-cost requests, want %d", warned["unknownCostRequests"], test.unknown)
			}
		})
	}
}

// A response without usage is spent as an estimate at the model's price, never as zero; a model with
// no price is counted as an unknown-cost request with no dollars.
func TestBudgetMissingUsageIsEstimatedAndMissingPriceIsUnknown(t *testing.T) {
	for _, priced := range []bool{true, false} {
		store := newState("be")
		provider := toolCallsWith(protocol.Usage{})
		model := testModel(testRef, provider)
		if priced {
			model.Price = &config.Cost{Input: 3, Output: 15}
		}
		result, err := (&Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: store, Tools: okTools()}).Run(context.Background(), "be",
			Options{Session: testRef, MaxSteps: 5, Budget: config.Budget{MaxModelRequests: 1}})
		assertBudgetExit(t, store, result, err, KindBudgetModelRequests)
		s := result.Spend
		if s.KnownTokens != 0 || s.EstimatedTokens <= 0 || s.KnownCostUSD != 0 {
			t.Fatalf("priced=%v spend=%+v, want estimated tokens only", priced, s)
		}
		if priced && (s.EstimatedCostUSD <= 0 || s.UnknownCostRequests != 0) {
			t.Fatalf("priced spend = %+v, want an estimated cost", s)
		}
		if !priced && (s.EstimatedCostUSD != 0 || s.UnknownCostRequests != 1) {
			t.Fatalf("unpriced spend = %+v, want one unknown-cost request and no dollars", s)
		}
	}
}
