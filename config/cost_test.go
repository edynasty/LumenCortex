package config

import (
	"math"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func floatPtr(v float64) *float64 { return &v }

func TestPriceUsageHardBudgetAndConservativeFloors(t *testing.T) {
	t.Run("HBG-01_errant_total_never_applies_cache_read_discount", func(t *testing.T) {
		cost := Cost{Input: 1.0, Output: 3.0, CacheRead: floatPtr(0.1)}
		u := protocol.Usage{
			PromptTokens:     910,
			CompletionTokens: 10,
			TotalTokens:      980,
			InputUsage: &protocol.InputUsage{
				Ordinary:           protocol.TokenBucket{Tokens: 110, Known: 1},
				Read:               protocol.TokenBucket{Tokens: 800, Known: 1},
				WriteNotApplicable: 1,
				CompleteInputs:     1,
				CompleteOutputs:    1,
				InvalidTotals:      1,
			},
		}
		usd, exact := cost.PriceUsage(u, 910, 10)
		if exact {
			t.Fatalf("HBG-01: errant total must not be priced exact (usd=%v)", usd)
		}
		// All 910 prompt tokens at MaxInputRate (1.0), 10 output at 3.0, 60 unattributed at max(1.0,3.0)=3.0.
		wantMin := (910*1.0 + 10*3.0 + 60*3.0) / 1e6
		discounted := (800*0.1 + 110*1.0 + 10*3.0 + 60*3.0) / 1e6
		if usd+1e-12 < wantMin {
			t.Fatalf("HBG-01: errant usage received cache discount: got %.9f, want >= %.9f (discounted leak would be %.9f)", usd, wantMin, discounted)
		}
	})

	t.Run("HBG-02_errant_write_bucket_blocks_cache_read_discount", func(t *testing.T) {
		cost := Cost{Input: 1.0, Output: 3.0, CacheRead: floatPtr(0.1), CacheWrite: floatPtr(2.0)}
		u := protocol.Usage{
			PromptTokens:     910,
			CompletionTokens: 10,
			TotalTokens:      920,
			InputUsage: &protocol.InputUsage{
				Ordinary:        protocol.TokenBucket{Tokens: 110, Known: 1},
				Read:            protocol.TokenBucket{Tokens: 800, Known: 1},
				Write:           protocol.TokenBucket{Invalid: 1},
				CompleteInputs:  1,
				CompleteOutputs: 1,
			},
		}
		usd, exact := cost.PriceUsage(u, 910, 10)
		if exact {
			t.Fatalf("HBG-02: errant write bucket must not be exact")
		}
		// MaxInputRate is 2.0 (CacheWrite); all 910 prompt tokens charged at 2.0, 10 output at 3.0.
		want := (910*2.0 + 10*3.0) / 1e6
		if math.Abs(usd-want) > 1e-12 {
			t.Fatalf("HBG-02: got %.9f, want %.9f (all input at MaxInputRate)", usd, want)
		}
	})

	t.Run("BUD-01_malformed_prompt_preserves_completion_and_floors_input", func(t *testing.T) {
		cost := Cost{Input: 1.0, Output: 3.0, CacheRead: floatPtr(0.1)}
		u := protocol.Usage{
			PromptTokens:     0,
			CompletionTokens: 10,
			TotalTokens:      10,
			InputUsage: &protocol.InputUsage{
				CompleteInputs:  0,
				CompleteOutputs: 1,
				InvalidTotals:   1,
				ReportedTotals:  0,
			},
		}
		usd, exact := cost.PriceUsage(u, 100, 10)
		if exact {
			t.Fatalf("BUD-01: expected provisional estimate")
		}
		want := (100*1.0 + 10*3.0) / 1e6
		if math.Abs(usd-want) > 1e-12 {
			t.Fatalf("BUD-01: got %.9f, want %.9f", usd, want)
		}
	})

	t.Run("BUD-02_half_reported_split_with_reported_total_still_floors_missing_side", func(t *testing.T) {
		cost := Cost{Input: 1.0, Output: 3.0}
		u := protocol.Usage{
			PromptTokens:     0,
			CompletionTokens: 50,
			TotalTokens:      50,
			InputUsage: &protocol.InputUsage{
				CompleteInputs:  0,
				CompleteOutputs: 1,
				ReportedTotals:  1,
			},
		}
		usd, exact := cost.PriceUsage(u, 100, 50)
		if exact {
			t.Fatalf("BUD-02: half-reported split must not be exact")
		}
		want := (100*1.0 + 50*3.0) / 1e6
		if math.Abs(usd-want) > 1e-12 {
			t.Fatalf("BUD-02: ReportedTotals>0 suppressed missing input floor: got %.9f, want %.9f", usd, want)
		}
	})

	t.Run("R12-02_r1_r2_80_plus_1_eq_140_shape_conservative_estimate", func(t *testing.T) {
		cost := Cost{Input: 1.0, Output: 3.0, CacheRead: floatPtr(0.1)}
		u := protocol.Usage{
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
		usd, exact := cost.PriceUsage(u, 80, 1)
		if exact {
			t.Fatalf("R12-02: r1/r2 discrepancy must not be exact")
		}
		// 80*1.0 + 1*3.0 + (140-81)*3.0 = (80 + 3 + 177)/1e6 = 260/1e6
		want := (80*1.0 + 1*3.0 + 59*3.0) / 1e6
		if math.Abs(usd-want) > 1e-12 {
			t.Fatalf("R12-02: got %.9f, want %.9f", usd, want)
		}
	})

	t.Run("pure_total_only_retains_max_rate_without_double_counting", func(t *testing.T) {
		cost := Cost{Input: 1.0, Output: 3.0}
		u := protocol.Usage{
			TotalTokens: 20,
			InputUsage:  &protocol.InputUsage{ReportedTotals: 1},
		}
		usd, exact := cost.PriceUsage(u, 100, 20)
		if exact {
			t.Fatalf("pure total-only must not be exact")
		}
		want := 20 * 3.0 / 1e6
		if math.Abs(usd-want) > 1e-12 {
			t.Fatalf("pure total-only got %.9f, want %.9f", usd, want)
		}
	})

	t.Run("BIL-01_BIL-02_BIL-03_catalog_pricing_ignores_inline_cost_and_respects_cache_tariff", func(t *testing.T) {
		// With valid explicit zero/not-applicable write and configured CacheRead, unreported read
		// still yields a defensibly conservative catalog estimate without claiming exact billing.
		cost := Cost{Input: 1.0, Output: 3.0, CacheRead: floatPtr(0.1)}
		u := protocol.Usage{
			PromptTokens:     100,
			CompletionTokens: 10,
			TotalTokens:      110,
			InputUsage: &protocol.InputUsage{
				WriteNotApplicable: 1,
				CompleteInputs:     1,
				CompleteOutputs:    1,
			},
		}
		usd, exact := cost.PriceUsage(u, 100, 10)
		if exact {
			t.Fatalf("unreported read bucket must not claim exact catalog price")
		}
		want := (100*1.0 + 10*3.0) / 1e6
		if math.Abs(usd-want) > 1e-12 {
			t.Fatalf("conservative catalog estimate got %.9f, want %.9f", usd, want)
		}
	})
}
