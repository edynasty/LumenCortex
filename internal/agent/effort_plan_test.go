package agent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// legacyPlanner reports the output a budget-encoded effort needs, as the anthropic adapter does.
type legacyPlanner struct{}

func (legacyPlanner) MinimumOutputForEffort(effort string) (int, bool) {
	switch effort {
	case "", "none":
		return 1, true
	case "minimal", "low":
		return 2048, true
	case "medium":
		return 5120, true
	case "high":
		return 9216, true
	case "xhigh":
		return 13312, true
	case "max":
		return 17408, true
	}
	return 0, false
}

// adaptivePlanner reports no output requirement: its efforts are not budgets.
type adaptivePlanner struct{}

func (adaptivePlanner) MinimumOutputForEffort(string) (int, bool) { return 0, false }

func legacyPlanInput(override, ceiling config.Effort, reserve int) effortPlanInput {
	return effortPlanInput{
		ref: "m/x", def: config.EffortHigh, override: override, ceiling: ceiling,
		efforts: config.EffortLevels(), planner: legacyPlanner{}, reserve: reserve, maxTokens: reserve, spend: &Spend{},
	}
}

func TestPlanEffortOutputForLegacyBudgets(t *testing.T) {
	cases := []struct {
		name       string
		in         effortPlanInput
		wantEffort config.Effort
		wantMax    int
		wantKind   string
	}{
		{name: "auto high at 4096 lowers to low", in: legacyPlanInput("", config.EffortHigh, 4096), wantEffort: config.EffortLow, wantMax: 4096},
		{name: "auto high at 9216 keeps high", in: legacyPlanInput("", config.EffortHigh, 9216), wantEffort: config.EffortHigh, wantMax: 9216},
		{name: "explicit high at 4096 is refused", in: legacyPlanInput(config.EffortHigh, "", 4096), wantKind: KindProviderBadRequest},
		{name: "explicit high at 9216 is kept", in: legacyPlanInput(config.EffortHigh, "", 9216), wantEffort: config.EffortHigh, wantMax: 9216},
		{name: "explicit max_tokens above the configured limit is refused", in: withExplicit(legacyPlanInput(config.EffortLow, "", 4096), 8192, 4096, true), wantKind: KindProviderBadRequest},
		{name: "sparse auto without a legal level is refused", in: withEfforts(legacyPlanInput("", config.EffortHigh, 4096), []config.Effort{config.EffortHigh}), wantKind: KindProviderBadRequest},
		{name: "run tokens limit auto", in: withRunTokens(legacyPlanInput("", config.EffortHigh, 9216), 3000, 1000), wantEffort: config.EffortNone, wantMax: 2000},
		{name: "exhausted run tokens refuse without output", in: withRunTokens(legacyPlanInput("", config.EffortHigh, 9216), 1000, 1000), wantKind: KindBudgetTokens},
		{name: "run cost limits auto", in: withRunCost(legacyPlanInput("", config.EffortHigh, 9216), 0.0031, 1000), wantEffort: config.EffortNone, wantMax: 1049},
		// The model's output holds the effort and only the run's remaining budget does not.
		{name: "run tokens cannot hold explicit high", in: withRunTokens(legacyPlanInput(config.EffortHigh, "", 16384), 9000, 1000), wantKind: KindBudgetTokens},
		{name: "run cost cannot hold explicit high", in: withRunCost(legacyPlanInput(config.EffortHigh, "", 16384), 0.011, 1000), wantKind: KindBudgetCost},
		{name: "the tighter run limit names the stop: cost", in: withRunTokensAndCost(legacyPlanInput(config.EffortHigh, "", 16384), 9000, 0.011, 1000), wantKind: KindBudgetCost},
		{name: "the tighter run limit names the stop: tokens", in: withRunTokensAndCost(legacyPlanInput(config.EffortHigh, "", 16384), 4000, 0.011, 1000), wantKind: KindBudgetTokens},
		{name: "run tokens cannot hold any listed auto level", in: withEfforts(withRunTokens(legacyPlanInput("", config.EffortHigh, 9216), 2500, 1000), []config.Effort{config.EffortLow, config.EffortHigh}), wantKind: KindBudgetTokens},
		{name: "neither the output nor the run tokens hold explicit high", in: withRunTokens(legacyPlanInput(config.EffortHigh, "", 4096), 3000, 1000), wantKind: KindProviderBadRequest},
		// A configured default the model does not list is lowered to the highest listed level at or below it; an explicit
		// level the list does not carry is refused.
		{name: "explicit max above the list is refused", in: withEfforts(legacyPlanInput(config.EffortMax, "", 16384), []config.Effort{config.EffortLow, config.EffortMedium, config.EffortHigh}), wantKind: KindProviderBadRequest},
		{name: "explicit minimal below the list is refused", in: withEfforts(legacyPlanInput(config.EffortMinimal, "", 16384), []config.Effort{config.EffortLow, config.EffortMedium, config.EffortHigh}), wantKind: KindProviderBadRequest},
		{name: "explicit medium between the listed levels is refused", in: withEfforts(legacyPlanInput(config.EffortMedium, "", 16384), []config.Effort{config.EffortLow, config.EffortHigh}), wantKind: KindProviderBadRequest},
		{name: "default max above the list is fitted to high", in: withDefault(withEfforts(legacyPlanInput("", "", 16384), []config.Effort{config.EffortLow, config.EffortMedium, config.EffortHigh}), config.EffortMax), wantEffort: config.EffortHigh, wantMax: 16384},
		{name: "explicit max above the list is refused at an output that holds high", in: withEfforts(legacyPlanInput(config.EffortMax, "", 9216), []config.Effort{config.EffortLow, config.EffortHigh}), wantKind: KindProviderBadRequest},
		{name: "a listed explicit level the output cannot hold is refused", in: withEfforts(legacyPlanInput(config.EffortHigh, "", 4096), []config.Effort{config.EffortLow, config.EffortHigh}), wantKind: KindProviderBadRequest},
		{name: "a listed explicit level only the run tokens cannot hold is a budget stop", in: withRunTokens(withEfforts(legacyPlanInput(config.EffortHigh, "", 16384), []config.Effort{config.EffortLow, config.EffortHigh}), 9000, 1000), wantKind: KindBudgetTokens},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sent, reserved, decision, cause := planEffortOutput(c.in)
			if c.wantKind != "" {
				if cause == nil || cause.Kind != c.wantKind {
					t.Fatalf("cause = %+v, want kind %s", cause, c.wantKind)
				}
				return
			}
			if cause != nil {
				t.Fatalf("cause = %+v, want a plan", cause)
			}
			if sent != c.wantEffort {
				t.Fatalf("effort = %q, want %q", sent, c.wantEffort)
			}
			if c.name == "run cost limits auto" {
				if reserved < 1040 || reserved > 1050 {
					t.Fatalf("reserved = %d, want about 1050 from the cost room", reserved)
				}
			} else if reserved != c.wantMax {
				t.Fatalf("reserved = %d, want %d", reserved, c.wantMax)
			}
			if decision.Kind != DecisionEffort {
				t.Fatalf("decision kind = %q", decision.Kind)
			}
		})
	}
}

// An adaptive model is planned as before: no output is reserved or lowered, whatever the run's limits are.
func TestPlanEffortOutputAdaptiveUnchanged(t *testing.T) {
	in := legacyPlanInput(config.EffortHigh, "", 4096)
	in.planner = adaptivePlanner{}
	in.budget = config.Budget{TokenBudget: 1000}
	in.input = 1000
	sent, reserved, _, cause := planEffortOutput(in)
	if cause != nil {
		t.Fatalf("adaptive plan refused: %+v", cause)
	}
	if sent != config.EffortHigh || reserved != 4096 {
		t.Fatalf("adaptive plan = %q at %d, want high at 4096", sent, reserved)
	}
}

// A configured limit.output still rejects explicit max_tokens above it on an adaptive model before admission,
// while an unconfigured DefaultOutput (limitSet=false) imposes no cap.
func TestPlanEffortOutputAdaptiveConfiguredOutputLimitRefusal(t *testing.T) {
	capped := withExplicit(legacyPlanInput(config.EffortHigh, "", 4096), 8192, 4096, true)
	capped.planner = adaptivePlanner{}
	capped.maxTokens = 8192
	if _, _, _, cause := planEffortOutput(capped); cause == nil || cause.Kind != KindProviderBadRequest {
		t.Fatalf("adaptive capped cause = %+v, want %s", cause, KindProviderBadRequest)
	}

	unset := withExplicit(legacyPlanInput(config.EffortHigh, "", 4096), 8192, config.DefaultOutput, false)
	unset.planner = adaptivePlanner{}
	unset.maxTokens = 8192
	sent, reserved, _, cause := planEffortOutput(unset)
	if cause != nil || sent != config.EffortHigh || reserved != 8192 {
		t.Fatalf("adaptive unconfigured = (%q, %d, %+v), want (high, 8192, nil)", sent, reserved, cause)
	}
}

// The auto decision records the eligible levels it read, and replays to the same effort.
func TestPlanEffortOutputAutoDecisionReplays(t *testing.T) {
	_, _, decision, cause := planEffortOutput(legacyPlanInput("", config.EffortHigh, 4096))
	if cause != nil {
		t.Fatal(cause)
	}
	var inputs effortInputs
	if err := json.Unmarshal(decision.Inputs, &inputs); err != nil {
		t.Fatal(err)
	}
	if want := []config.Effort{config.EffortNone, config.EffortMinimal, config.EffortLow}; !slices.Equal(inputs.Efforts, want) {
		t.Fatalf("recorded eligible set = %v, want %v", inputs.Efforts, want)
	}
	if err := ReplayDecision(decision); err != nil {
		t.Fatalf("replay: %v", err)
	}
}

// A model whose reasoning.efforts lists no level at or below the auto ceiling has no auto level to send, so
// the request carries no reasoning parameter (rule effort.auto_unavailable, docs/reference/go-provider.md). A legacy
// budget model plans it as the request without thinking that it is: it is sent, and the run's budget still
// reduces what it reserves and still refuses it when nothing is left.
func TestPlanAutoEffortWithNoListedLevelUnderTheCeilingSendsNoReasoning(t *testing.T) {
	above := []config.Effort{config.EffortXHigh, config.EffortMax}
	cases := []struct {
		name     string
		in       effortPlanInput
		wantMax  int
		wantKind string
	}{
		{name: "every listed level is above the ceiling", in: withEfforts(legacyPlanInput("", config.EffortHigh, 20000), above), wantMax: 20000},
		{name: "a low ceiling under a list that starts at medium", in: withDefault(withEfforts(legacyPlanInput("", config.EffortLow, 4096), []config.Effort{config.EffortMedium, config.EffortHigh}), config.EffortLow), wantMax: 4096},
		{name: "the run tokens still reduce the reserve", in: withRunTokens(withEfforts(legacyPlanInput("", config.EffortHigh, 20000), above), 3000, 1000), wantMax: 2000},
		{name: "exhausted run tokens still stop the run", in: withRunTokens(withEfforts(legacyPlanInput("", config.EffortHigh, 20000), above), 1000, 1000), wantKind: KindBudgetTokens},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sent, reserved, decision, cause := planEffortOutput(c.in)
			if c.wantKind != "" {
				if cause == nil || cause.Kind != c.wantKind {
					t.Fatalf("cause = %+v, want kind %s", cause, c.wantKind)
				}
				return
			}
			if cause != nil {
				t.Fatalf("cause = %+v, want a request without a reasoning parameter", cause)
			}
			if sent != "" || reserved != c.wantMax {
				t.Fatalf("plan = %q at %d, want no reasoning parameter at %d", sent, reserved, c.wantMax)
			}
			if decision.Kind != DecisionEffort || decision.Rule != RuleEffortAutoUnavailable {
				t.Fatalf("decision = %s/%s, want %s/%s", decision.Kind, decision.Rule, DecisionEffort, RuleEffortAutoUnavailable)
			}
			if err := ReplayDecision(decision); err != nil {
				t.Fatalf("replay: %v", err)
			}
		})
	}
}

// plannedProvider is a legacy budget-encoded model at the loop: it answers as its funcProvider does and
// reports the output each effort needs.
type plannedProvider struct {
	*funcProvider
	legacyPlanner
}

// EffortEncoding is the budget encoding of the levels this planned fixture declares; other levels are unsupported.
func (plannedProvider) EffortEncoding(level string) string {
	switch level {
	case "low":
		return "budget:1024"
	case "high":
		return "budget:8192"
	}
	return ""
}

func TestProbeBudgetRespectsEffortOutput(t *testing.T) {
	last := attempt{Model: Model{
		Ref: testRef, Client: plannedProvider{}, Efforts: []config.Effort{config.EffortLow, config.EffortHigh},
		Output: 16_384, OutputSet: true, Price: &config.Cost{Input: 1, Output: 10},
	}}
	last.Window.Tokens = 4_000
	spend := Spend{ModelRequests: 1, KnownTokens: 21_000, KnownCostUSD: 0.03}
	for _, tc := range []struct {
		name   string
		budget config.Budget
		auto   bool
		want   bool
	}{
		{"input fits but high does not", config.Budget{TokenBudget: 29_000}, false, false},
		{"high fits exactly", config.Budget{TokenBudget: 34_216}, false, true},
		{"cost cannot hold high", config.Budget{CostLimitUSD: 0.10}, false, false},
		{"auto can lower to low", config.Budget{TokenBudget: 29_000}, true, true},
		{"auto below lowest level", config.Budget{TokenBudget: 27_047}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Budget: tc.budget, Effort: config.EffortHigh}
			if tc.auto {
				opts.Effort = ""
				opts.CandidateEfforts = map[config.ModelRef]CandidateEffort{testRef: {Default: config.EffortHigh, AutoCeiling: config.EffortHigh}}
			}
			if got := spend.probeBudget(&opts, 1, &last, &runClock{}); got != tc.want {
				t.Fatalf("allow optional audit = %t, want %t", got, tc.want)
			}
		})
	}
}

// A run budget that leaves less output than the effort needs, on a model whose own output holds that
// effort, stops the run as a budget does (ADR-0019 §6): interrupted with the budget's kind, never a failed
// bad request, and the request that is not sent is not accounted.
func TestRunBudgetThatCannotHoldTheEffortIsABudgetStop(t *testing.T) {
	cacheRate := 1.0
	cases := []struct {
		name    string
		opts    Options
		efforts []config.Effort
		price   *config.Cost
		sent    int
		kind    string
	}{
		// Every request settles 21000 tokens: two leave under 8000 of the 50000, below high's 9216.
		{name: "explicit effort and token budget", opts: Options{Effort: config.EffortHigh, Budget: config.Budget{TokenBudget: 50_000}}, efforts: []config.Effort{config.EffortHigh}, sent: 2, kind: KindBudgetTokens},
		{name: "default effort and token budget", opts: Options{EffortDefault: config.EffortHigh, Budget: config.Budget{TokenBudget: 50_000}}, efforts: []config.Effort{config.EffortHigh}, sent: 2, kind: KindBudgetTokens},
		// Two leave under 2000 of the 44000, below low's 2048, the lowest level the model lists.
		{name: "auto effort and token budget", opts: Options{EffortDefault: config.EffortHigh, EffortAutoCeiling: config.EffortHigh, Budget: config.Budget{TokenBudget: 44_000}},
			efforts: []config.Effort{config.EffortLow, config.EffortHigh}, sent: 2, kind: KindBudgetTokens},
		// $1/M input and $10/M output: a request costs $0.03, and four leave about $0.08 of the $0.20,
		// which buys under 8000 output tokens.
		{name: "explicit effort and cost limit", opts: Options{Effort: config.EffortHigh, Budget: config.Budget{CostLimitUSD: 0.20}},
			efforts: []config.Effort{config.EffortHigh}, price: &config.Cost{Input: 1, Output: 10, CacheRead: &cacheRate, CacheWrite: &cacheRate}, sent: 4, kind: KindBudgetCost},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			provider := plannedProvider{funcProvider: toolCallsWith(completePricedUsage(20_000, 0, 1_000))}
			model := testModel(testRef, provider)
			model.Output, model.OutputSet, model.Price, model.Efforts = 16_384, true, c.price, c.efforts
			store := newState("plan")
			c.opts.Session, c.opts.MaxSteps = testRef, 10
			result, err := (&Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: store, Tools: okTools()}).Run(context.Background(), "plan", c.opts)
			assertBudgetExit(t, store, result, err, c.kind)
			if provider.n != c.sent || result.Spend.ModelRequests != c.sent || int(result.Usage.Requests) != c.sent || len(store.requests) != c.sent {
				t.Fatalf("requests=%d spend=%+v usage.requests=%d envelopes=%d, want %d of each",
					provider.n, result.Spend, result.Usage.Requests, len(store.requests), c.sent)
			}
		})
	}
}

func withExplicit(in effortPlanInput, explicit, limit int, limitSet bool) effortPlanInput {
	in.explicit, in.limit, in.limitSet = explicit, limit, limitSet
	return in
}

func withDefault(in effortPlanInput, def config.Effort) effortPlanInput {
	in.def = def
	return in
}

func withEfforts(in effortPlanInput, efforts []config.Effort) effortPlanInput {
	in.efforts = efforts
	return in
}

func withRunTokens(in effortPlanInput, budget int64, input int) effortPlanInput {
	in.budget = config.Budget{TokenBudget: budget}
	in.input = input
	return in
}

func withRunCost(in effortPlanInput, limit float64, input int) effortPlanInput {
	in.budget = config.Budget{CostLimitUSD: limit}
	in.input = input
	in.price = &config.Cost{Input: 1, Output: 2}
	return in
}

func withRunTokensAndCost(in effortPlanInput, tokens int64, cost float64, input int) effortPlanInput {
	in = withRunCost(in, cost, input)
	in.budget.TokenBudget = tokens
	return in
}

var _ protocol.EffortOutputPlanner = legacyPlanner{}
