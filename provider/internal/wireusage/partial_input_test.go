package wireusage

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestPartialReadIsInputEvenWithoutInclusiveTotal(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"completion_tokens":2,"prompt_cache_hit_tokens":800}`), &wire); err != nil {
		t.Fatal(err)
	}
	got := wire.Usage()
	if got.PromptTokens != 800 || got.TotalTokens != 802 || got.InputUsage.CompleteInputs != 0 ||
		got.InputUsage.ReadCoveredInput != 0 || got.InputUsage.Read.Tokens != 800 ||
		got.InputUsage.Read.Known != 1 || got.InputUsage.Ordinary.Known != 0 ||
		got.InputUsage.WriteNotApplicable != 1 {
		t.Fatalf("observed usage=%+v; want partial read 800, output 2 and unknown inclusive input", got)
	}
}

func TestPartialReadDerivesInputFromBothCacheBuckets(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"prompt_cache_hit_tokens":8,"prompt_cache_miss_tokens":2}`), &wire); err != nil {
		t.Fatal(err)
	}
	got := wire.Usage()
	if got.PromptTokens != 10 || got.TotalTokens != 10 || got.InputUsage.CompleteInputs != 1 ||
		got.InputUsage.Read.Tokens != 8 || got.InputUsage.Read.Known != 1 ||
		got.InputUsage.Ordinary.Tokens != 2 || got.InputUsage.Ordinary.Known != 1 ||
		got.InputUsage.ReadCoveredInput != 10 || got.InputUsage.ReadCoveredTokens != 8 {
		t.Fatalf("derived input usage=%+v", got)
	}
}

func TestPartialReadNullDetailsKeepsNativeHitAndDerivesOrdinary(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"prompt_tokens_details":null,"prompt_cache_hit_tokens":8}`), &wire); err != nil {
		t.Fatal(err)
	}
	got := wire.Usage()
	if got.PromptTokens != 10 || got.InputUsage.CompleteInputs != 1 ||
		got.InputUsage.Read.Tokens != 8 || got.InputUsage.Read.Known != 1 ||
		got.InputUsage.Ordinary.Tokens != 2 || got.InputUsage.Ordinary.Known != 1 ||
		got.InputUsage.Ordinary.Derived != 1 {
		t.Fatalf("null details usage=%+v", got)
	}
}

func TestPartialPriceUsesTariffsForKnownReadAndConservativeRemainder(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"completion_tokens":2,"prompt_cache_hit_tokens":800}`), &wire); err != nil {
		t.Fatal(err)
	}
	usage := wire.Usage()
	read, write := 0.1, 2.0
	price := config.Cost{Input: 1, Output: 3, CacheRead: &read, CacheWrite: &write}
	usd, exact := price.PriceUsage(usage, 810, 2)
	knownSubtotal := (800*read + 2*price.Output) / 1e6
	if exact || math.Abs(usd-0.000106) > 1e-12 || usd < knownSubtotal {
		t.Fatalf("partial cost=%0.9f exact=%v known subtotal=%0.9f", usd, exact, knownSubtotal)
	}
}

func TestPartialPriceTotalOnlyUsesMaximumConfiguredRate(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"total_tokens":20}`), &wire); err != nil {
		t.Fatal(err)
	}
	read, write := 0.1, 2.0
	price := config.Cost{Input: 1, Output: 3, CacheRead: &read, CacheWrite: &write}
	usd, exact := price.PriceUsage(wire.Usage(), 100, 100)
	if exact || math.Abs(usd-0.00006) > 1e-12 {
		t.Fatalf("total-only cost=%0.9f exact=%v, want max-rate estimate 0.000060000", usd, exact)
	}
}
