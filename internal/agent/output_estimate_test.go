package agent

import (
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestFilteredOutputEstimateFillsOnlyMissingUsage(t *testing.T) {
	const estimate = 3200
	for _, tc := range []struct {
		name  string
		usage protocol.Usage
	}{
		{name: "absent"},
		{name: "prompt only", usage: protocol.Usage{PromptTokens: 20, TotalTokens: 20,
			InputUsage: &protocol.InputUsage{CompleteInputs: 1, WriteNotApplicable: 1}}},
		{name: "reported", usage: protocol.Usage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28,
			InputUsage: &protocol.InputUsage{CompleteInputs: 1, CompleteOutputs: 1, WriteNotApplicable: 1,
				Ordinary: protocol.TokenBucket{Known: 1, Tokens: 20}, Read: protocol.TokenBucket{Known: 1}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := envStore("filtered")
			response := answer("ok")
			response.ObservedOutputTokensEstimate = estimate
			response.Usage = tc.usage
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{response}}
			model := testModel(testRef, provider)
			model.Price = &config.Cost{Output: 1e6} // Isolate the output charge at $1/token.
			var input int
			loop := Loop{Store: store, Tools: fakeTools{}, Models: map[config.ModelRef]Model{testRef: model}, Emit: func(e Event) {
				if e.Type == "llm.request" {
					input = e.Data["windowTokens"].(int)
				}
			}}
			res, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 1, Interactive: true})
			if err != nil || res.Final != "ok" || input <= 0 {
				t.Fatalf("result=%+v err=%v input=%d", res, err, input)
			}
			spend := res.Spend
			if spend.KnownTokens != tc.usage.TotalTokens || res.Usage.CompletionTokens != tc.usage.CompletionTokens || res.Usage.TotalTokens != tc.usage.TotalTokens {
				t.Fatalf("estimate changed reported usage: spend=%+v usage=%+v", spend, res.Usage)
			}
			if tc.usage.CompletionTokens != 0 {
				if spend.EstimatedTokens != 0 || spend.EstimatedCostUSD != 0 || spend.KnownCostUSD != 8 || spend.UncertainUsageRequests != 0 {
					t.Fatalf("complete usage must supersede estimate: %+v", spend)
				}
				return
			}
			want := int64(estimate)
			if tc.usage.PromptTokens == 0 {
				want += int64(input)
			}
			if spend.EstimatedTokens != want || spend.EstimatedCostUSD != estimate || spend.UncertainUsageRequests != 1 {
				t.Fatalf("missing usage: spend=%+v want %d estimated tokens", spend, want)
			}
		})
	}
}
