package agent

import (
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
		planner: legacyPlanner{}, reserve: reserve, maxTokens: reserve, spend: &Spend{},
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

func withExplicit(in effortPlanInput, explicit, limit int, limitSet bool) effortPlanInput {
	in.explicit, in.limit, in.limitSet = explicit, limit, limitSet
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

var _ protocol.EffortOutputPlanner = legacyPlanner{}
