package wireusage

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestCacheUsageNormalizesInclusiveOpenAICounters(t *testing.T) {
	var hit OpenAI
	if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"completion_tokens":7,"total_tokens":17,"prompt_cache_hit_tokens":8,"prompt_cache_miss_tokens":2}`), &hit); err != nil {
		t.Fatal(err)
	}
	got := hit.Usage()
	if got.PromptTokens != 10 || got.CompletionTokens != 7 || got.TotalTokens != 17 {
		t.Fatalf("inclusive totals=%d/%d/%d", got.PromptTokens, got.CompletionTokens, got.TotalTokens)
	}
	if got.InputUsage.Read.Tokens != 8 || got.InputUsage.Read.Known != 1 ||
		got.InputUsage.Ordinary.Tokens != 2 || got.InputUsage.Ordinary.Known != 1 ||
		got.InputUsage.WriteNotApplicable != 1 || got.InputUsage.ReadCoveredInput != 10 ||
		got.InputUsage.ReadCoveredTokens != 8 {
		t.Fatalf("split usage=%+v", got.InputUsage)
	}
}

func TestCacheUsageDerivesMissingOpenAICacheSide(t *testing.T) {
	var miss OpenAI
	if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"prompt_cache_miss_tokens":2}`), &miss); err != nil {
		t.Fatal(err)
	}
	got := miss.Usage().InputUsage
	if got.Ordinary.Tokens != 2 || got.Ordinary.Known != 1 ||
		got.Read.Tokens != 8 || got.Read.Known != 1 || got.Read.Derived != 1 {
		t.Fatalf("derived split=%+v", got)
	}
}

func TestCacheUsageDistinguishesZeroAndInvalidOpenAICounters(t *testing.T) {
	var zero, missing, negative, conflict OpenAI
	for raw, target := range map[string]*OpenAI{
		`{"prompt_tokens":10,"prompt_tokens_details":{"cached_tokens":0}}`: &zero,
		`{"prompt_tokens":10}`:                              &missing,
		`{"prompt_tokens":10,"prompt_cache_hit_tokens":-1}`: &negative,
		`{"prompt_tokens":10,"prompt_cache_hit_tokens":8,"prompt_tokens_details":{"cached_tokens":3}}`: &conflict,
	} {
		if err := json.Unmarshal([]byte(raw), target); err != nil {
			t.Fatal(err)
		}
	}
	z, m := zero.Usage().InputUsage.Read, missing.Usage().InputUsage.Read
	if z.Known != 1 || z.Tokens != 0 || m.Known != 0 {
		t.Fatalf("zero/missing read buckets=%+v/%+v", z, m)
	}
	for name, usage := range map[string]*OpenAI{"negative": &negative, "conflict": &conflict} {
		b := usage.Usage().InputUsage
		if b.Read.Invalid != 1 || b.Ordinary.Invalid != 1 || b.Read.Tokens != 0 {
			t.Errorf("%s was treated as a cache hit: %+v", name, b)
		}
	}
}

func TestCacheUsageAnthropicFieldsMergeCumulatively(t *testing.T) {
	var start, delta Anthropic
	if err := json.Unmarshal([]byte(`{"input_tokens":10,"cache_creation_input_tokens":100,"output_tokens":1}`), &start); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"cache_read_input_tokens":800,"output_tokens":7}`), &delta); err != nil {
		t.Fatal(err)
	}
	start.Update(delta)
	got := start.Usage()
	if got.PromptTokens != 910 || got.CompletionTokens != 7 || got.TotalTokens != 917 ||
		got.InputUsage.CompleteInputs != 1 {
		t.Fatalf("merged usage=%+v", got)
	}
}

func TestCacheUsageReportsOpenAITotalWithoutSplit(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"total_tokens":20}`), &wire); err != nil {
		t.Fatal(err)
	}
	got := wire.Usage()
	if got.TotalTokens != 20 || got.InputUsage.ReportedTotals != 1 ||
		got.InputUsage.InvalidTotals != 0 || got.InputUsage.CompleteInputs != 0 ||
		got.InputUsage.CompleteOutputs != 0 {
		t.Fatalf("reported total=%+v", got)
	}
}

func TestCacheUsageMarksMismatchedOpenAITotalInvalid(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"completion_tokens":3,"total_tokens":12}`), &wire); err != nil {
		t.Fatal(err)
	}
	got := wire.Usage()
	if got.TotalTokens != 13 || got.InputUsage.InvalidTotals != 1 || got.InputUsage.ReportedTotals != 0 {
		t.Fatalf("mismatched total=%+v", got)
	}
}

func TestCacheUsageMalformedOpenAIDetailsPreserveResponseDecode(t *testing.T) {
	var wire OpenAI
	if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"prompt_tokens_details":false}`), &wire); err != nil {
		t.Fatalf("malformed cache details rejected usage response: %v", err)
	}
	got := wire.Usage().InputUsage
	if got.Read.Invalid != 1 || got.Ordinary.Invalid != 1 {
		t.Fatalf("malformed details were not confined to cache telemetry: %+v", got)
	}
}

func TestOpenAIDuplicateDetailCounters(t *testing.T) {
	for _, fields := range []string{
		`"prompt_tokens_details":false,"prompt_tokens_details":{"cached_tokens":4}`,
		`"prompt_tokens_details":{"cached_tokens":-1},"prompt_tokens_details":null`,
		`"prompt_tokens_details":{"cached_tokens":1},"prompt_tokens_details":{"cached_tokens":4}`,
	} {
		var u OpenAI
		if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"completion_tokens":3,`+fields+`}`), &u); err != nil {
			t.Fatal(err)
		}
		got := u.Summary()
		if got.Usage.TotalTokens != 13 || got.Usage.InputUsage.Read.Invalid != 1 || !slices.Contains(got.Diagnostics, protocol.DiagnosticInvalidCacheCounters) {
			t.Fatalf("%s: masked invalid cache usage: %+v", fields, got)
		}
	}
	var u OpenAI
	if err := json.Unmarshal([]byte(`{"prompt_tokens_details":{"cached_tokens":4},"prompt_tokens_details":{"cached_tokens":4},"completion_tokens_details":false,"completion_tokens_details":{"reasoning_tokens":1}}`), &u); err != nil {
		t.Fatal(err)
	}
	got := u.Summary()
	if got.Usage.InputUsage.Read.Tokens != 4 || got.Usage.OutputUsage == nil || got.Usage.OutputUsage.Reasoning.Invalid != 1 || !slices.Contains(got.Diagnostics, protocol.DiagnosticInvalidReasoningTokens) {
		t.Fatalf("duplicate detail validity crossed counter boundaries: %+v", got)
	}
}

func TestWireUsageNullClobberStickyInvalidAndSnapshots(t *testing.T) {
	t.Run("ANT-01_cumulative_output_not_summed", func(t *testing.T) {
		var u, delta Anthropic
		if err := json.Unmarshal([]byte(`{"input_tokens":25,"cache_creation_input_tokens":100,"cache_read_input_tokens":800,"output_tokens":1}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"output_tokens":42}`), &delta); err != nil {
			t.Fatal(err)
		}
		u.Update(delta)
		got := u.Usage()
		if got.PromptTokens != 925 || got.CompletionTokens != 42 || got.TotalTokens != 967 ||
			got.InputUsage.Ordinary.Tokens != 25 || got.InputUsage.Write.Tokens != 100 || got.InputUsage.Read.Tokens != 800 {
			t.Fatalf("ANT-01 got=%+v input=%+v", got, got.InputUsage)
		}
	})

	t.Run("ANT-02_USG-04_null_in_message_delta_must_not_clobber_prior_known", func(t *testing.T) {
		var u, delta Anthropic
		if err := json.Unmarshal([]byte(`{"input_tokens":25,"cache_creation_input_tokens":100,"cache_read_input_tokens":800,"output_tokens":1}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"input_tokens":null,"cache_creation_input_tokens":null,"cache_read_input_tokens":null,"output_tokens":42}`), &delta); err != nil {
			t.Fatal(err)
		}
		u.Update(delta)
		got := u.Usage()
		if got.PromptTokens != 925 || got.CompletionTokens != 42 || got.InputUsage.CompleteInputs != 1 ||
			got.InputUsage.Ordinary.Tokens != 25 || got.InputUsage.Write.Tokens != 100 || got.InputUsage.Read.Tokens != 800 {
			t.Fatalf("ANT-02 null clobbered prior values: got=%+v input=%+v", got, got.InputUsage)
		}
	})

	t.Run("ANT-03_USG-03_repeated_cumulative_fields_not_double_counted", func(t *testing.T) {
		var u, d1, d2 Anthropic
		if err := json.Unmarshal([]byte(`{"input_tokens":25,"cache_creation_input_tokens":100,"cache_read_input_tokens":800,"output_tokens":1}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"output_tokens":15}`), &d1); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"input_tokens":25,"cache_creation_input_tokens":100,"cache_read_input_tokens":800,"output_tokens":42}`), &d2); err != nil {
			t.Fatal(err)
		}
		u.Update(d1)
		u.Update(d2)
		got := u.Usage()
		if got.PromptTokens != 925 || got.CompletionTokens != 42 || got.TotalTokens != 967 ||
			got.InputUsage.Read.Tokens != 800 || got.InputUsage.Write.Tokens != 100 {
			t.Fatalf("ANT-03 got=%+v input=%+v", got, got.InputUsage)
		}
	})

	t.Run("OAI-SNAP-02_USG-02_null_prompt_tokens_details_must_not_clobber_cached", func(t *testing.T) {
		var u, c2 OpenAI
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"prompt_tokens_details":{"cached_tokens":64}}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":12,"total_tokens":92,"prompt_tokens_details":null}`), &c2); err != nil {
			t.Fatal(err)
		}
		u.Update(c2)
		got := u.Usage()
		if got.InputUsage.Read.Tokens != 64 || got.InputUsage.Read.Known != 1 || got.InputUsage.Ordinary.Tokens != 16 {
			t.Fatalf("OAI-SNAP-02 null details clobbered cached_tokens: got=%+v input=%+v", got, got.InputUsage)
		}
	})

	t.Run("sticky_invalid_cannot_be_masked_by_later_valid_or_null_chunk", func(t *testing.T) {
		var u, c2, c3 OpenAI
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"prompt_tokens_details":{"cached_tokens":-5}}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"prompt_tokens_details":{"cached_tokens":20}}`), &c2); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"prompt_tokens_details":null}`), &c3); err != nil {
			t.Fatal(err)
		}
		u.Update(c2)
		u.Update(c3)
		got := u.Usage()
		if got.InputUsage.Read.Invalid != 1 || got.InputUsage.Ordinary.Invalid != 1 {
			t.Fatalf("sticky invalid was masked by later chunk: %+v", got.InputUsage)
		}
	})

	t.Run("BUD-01_malformed_prompt_clears_ReportedTotals_and_sets_InvalidTotals", func(t *testing.T) {
		var u OpenAI
		if err := json.Unmarshal([]byte(`{"prompt_tokens":"bad","completion_tokens":5,"total_tokens":5}`), &u); err != nil {
			t.Fatal(err)
		}
		got := u.Usage()
		if got.CompletionTokens != 5 || got.InputUsage.CompleteOutputs != 1 || got.InputUsage.CompleteInputs != 0 {
			t.Fatalf("separately valid completion component was damaged: %+v input=%+v", got, got.InputUsage)
		}
		if got.InputUsage.InvalidTotals != 1 || got.InputUsage.ReportedTotals != 0 {
			t.Fatalf("BUD-01 malformed split must set InvalidTotals=1 and ReportedTotals=0: %+v", got.InputUsage)
		}
	})

	t.Run("TOT-01_to_TOT-05_strict_InvalidTotals_and_discrepancies", func(t *testing.T) {
		var t1, t2, t3, t4 OpenAI
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":20,"total_tokens":100}`), &t1)
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}`), &t2)
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":20,"total_tokens":90}`), &t3)
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":20,"total_tokens":"140"}`), &t4)

		u1, u2, u3, u4 := t1.Usage(), t2.Usage(), t3.Usage(), t4.Usage()
		if u1.InputUsage.InvalidTotals != 0 || u1.InputUsage.RawWireTotal.Tokens != 100 || u1.InputUsage.RawWireTotal.Known != 1 {
			t.Fatalf("TOT-01=%+v", u1.InputUsage)
		}
		if u2.InputUsage.InvalidTotals != 1 || u2.TotalTokens != 140 || u2.InputUsage.RawWireTotal.Tokens != 140 || u2.InputUsage.RawWireTotal.Known != 1 ||
			u2.InputUsage.PositiveTotalDiscrepancyCount != 1 || u2.InputUsage.PositiveTotalDiscrepancyTokens != 59 {
			t.Fatalf("TOT-02=%+v input=%+v", u2, u2.InputUsage)
		}
		if u3.InputUsage.InvalidTotals != 1 || u3.TotalTokens != 100 || u3.InputUsage.RawWireTotal.Tokens != 90 || u3.InputUsage.NegativeTotalDiscrepancyCount != 1 {
			t.Fatalf("TOT-03=%+v input=%+v", u3, u3.InputUsage)
		}
		if u4.InputUsage.InvalidTotals != 1 || u4.InputUsage.RawWireTotal.Invalid != 1 || u4.InputUsage.RawWireTotal.Known != 0 || u4.InputUsage.MalformedTotalCount != 1 {
			t.Fatalf("TOT-04=%+v input=%+v", u4, u4.InputUsage)
		}
		u1.AccumulateTokens(u2)
		if u1.InputUsage.InvalidTotals != 1 || u1.InputUsage.PositiveTotalDiscrepancyCount != 1 ||
			u1.InputUsage.PositiveTotalDiscrepancyTokens != 59 || u1.TotalTokens != 240 ||
			u1.InputUsage.RawWireTotal.Tokens != 240 || u1.InputUsage.RawWireTotal.Known != 2 {
			t.Fatalf("TOT-05=%+v input=%+v", u1, u1.InputUsage)
		}
	})

	t.Run("OAI-SNAP-01_cumulative_multi_chunk_snapshot_finalized_once", func(t *testing.T) {
		var u, c2 OpenAI
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":10,"total_tokens":90}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":25,"total_tokens":145,"completion_tokens_details":{"reasoning_tokens":12},"cost":0.00002}`), &c2); err != nil {
			t.Fatal(err)
		}
		u.Update(c2)
		res := u.Summary()
		if res.Usage.PromptTokens != 80 || res.Usage.CompletionTokens != 25 || res.Usage.TotalTokens != 145 {
			t.Fatalf("OAI-SNAP-01 totals=%+v", res.Usage)
		}
		if res.Usage.OutputUsage == nil || res.Usage.OutputUsage.Reasoning.Tokens != 12 || res.Usage.OutputUsage.Reasoning.Known != 1 {
			t.Fatalf("OAI-SNAP-01 reasoning=%+v", res.Usage.OutputUsage)
		}
		if res.Usage.InputUsage.PositiveTotalDiscrepancyCount != 1 || res.Usage.InputUsage.PositiveTotalDiscrepancyTokens != 40 {
			t.Fatalf("OAI-SNAP-01 discrepancy=%+v", res.Usage.InputUsage)
		}
		if res.InlineCostHintUSD == nil || math.Abs(*res.InlineCostHintUSD-0.00002) > 1e-12 {
			t.Fatalf("OAI-SNAP-01 cost hint=%v", res.InlineCostHintUSD)
		}
		if !slices.Contains(res.Diagnostics, protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed) ||
			!slices.Contains(res.Diagnostics, protocol.DiagnosticUnverifiedInlineCostPresent) {
			t.Fatalf("OAI-SNAP-01 diagnostics=%v", res.Diagnostics)
		}
	})

	t.Run("USG-01_omitted_details_on_chunk2_preserves_chunk1_cached", func(t *testing.T) {
		var u, c2 OpenAI
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":20}}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":12,"total_tokens":92}`), &c2); err != nil {
			t.Fatal(err)
		}
		u.Update(c2)
		got := u.Usage()
		if got.PromptTokens != 80 || got.CompletionTokens != 12 || got.TotalTokens != 92 ||
			got.InputUsage.Read.Tokens != 20 || got.InputUsage.Read.Known != 1 ||
			got.InputUsage.Ordinary.Tokens != 60 || got.InputUsage.Ordinary.Known != 1 || got.InputUsage.Ordinary.Derived != 1 {
			t.Fatalf("USG-01 got=%+v input=%+v", got, got.InputUsage)
		}
	})

	t.Run("USG-05_anthropic_missing_cache_and_malformed_output_non_rejecting", func(t *testing.T) {
		var u, delta Anthropic
		if err := json.Unmarshal([]byte(`{"input_tokens":100,"output_tokens":1}`), &u); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(`{"output_tokens":"bad"}`), &delta); err != nil {
			t.Fatal(err)
		}
		u.Update(delta)
		res := u.Summary()
		if res.Usage.InputUsage.Read.Known != 0 || res.Usage.InputUsage.Write.Known != 0 ||
			res.Usage.InputUsage.CompleteInputs != 0 || res.Usage.InputUsage.CompleteOutputs != 0 ||
			res.Usage.InputUsage.InvalidTotals != 1 {
			t.Fatalf("USG-05 usage=%+v input=%+v", res.Usage, res.Usage.InputUsage)
		}
		if len(res.Diagnostics) == 0 || !slices.Contains(res.Diagnostics, protocol.DiagnosticCacheFieldsAbsent) {
			t.Fatalf("USG-05 diagnostics=%v", res.Diagnostics)
		}
	})

	t.Run("PRV-03_reasoning_tokens_valid_zero_absent_malformed_overflow", func(t *testing.T) {
		cases := []struct {
			name        string
			raw         string
			wantNilOut  bool
			wantBucket  protocol.TokenBucket
			wantInvalid bool
		}{
			{"valid_subset", `{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20,"completion_tokens_details":{"reasoning_tokens":4}}`, false, protocol.TokenBucket{Tokens: 4, Known: 1}, false},
			{"explicit_zero", `{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20,"completion_tokens_details":{"reasoning_tokens":0}}`, false, protocol.TokenBucket{Tokens: 0, Known: 1}, false},
			{"omitted", `{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20}`, true, protocol.TokenBucket{}, false},
			{"malformed_string", `{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20,"completion_tokens_details":{"reasoning_tokens":"bad"}}`, false, protocol.TokenBucket{Invalid: 1}, true},
			{"negative", `{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20,"completion_tokens_details":{"reasoning_tokens":-1}}`, false, protocol.TokenBucket{Invalid: 1}, true},
			{"overflow_gt_completion", `{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20,"completion_tokens_details":{"reasoning_tokens":11}}`, false, protocol.TokenBucket{Invalid: 1}, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var u OpenAI
				if err := json.Unmarshal([]byte(tc.raw), &u); err != nil {
					t.Fatalf("unmarshal failed: %v", err)
				}
				res := u.Summary()
				if res.Usage.CompletionTokens != 10 || res.Usage.TotalTokens != 20 {
					t.Fatalf("completion/total double-counted or altered: %+v", res.Usage)
				}
				if tc.wantNilOut {
					if res.Usage.OutputUsage != nil {
						t.Fatalf("expected nil OutputUsage, got %+v", res.Usage.OutputUsage)
					}
				} else if res.Usage.OutputUsage == nil || res.Usage.OutputUsage.Reasoning != tc.wantBucket {
					t.Fatalf("reasoning=%+v, want %+v", res.Usage.OutputUsage, tc.wantBucket)
				}
				hasDiag := slices.Contains(res.Diagnostics, protocol.DiagnosticInvalidReasoningTokens)
				if hasDiag != tc.wantInvalid {
					t.Fatalf("DiagnosticInvalidReasoningTokens=%v, want %v (diags=%v)", hasDiag, tc.wantInvalid, res.Diagnostics)
				}
			})
		}
	})

	t.Run("R12-03_explicit_zero_cached_vs_omitted", func(t *testing.T) {
		var explicitZero, omitted OpenAI
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":10,"total_tokens":90,"prompt_tokens_details":{"cached_tokens":0}}`), &explicitZero)
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":10,"total_tokens":90}`), &omitted)
		rA, rB := explicitZero.Summary(), omitted.Summary()
		if rA.Usage.InputUsage.Read.Known != 1 || rA.Usage.InputUsage.Read.Tokens != 0 || slices.Contains(rA.Diagnostics, protocol.DiagnosticCacheFieldsAbsent) {
			t.Fatalf("R12-03 Case A failed: input=%+v diags=%v", rA.Usage.InputUsage, rA.Diagnostics)
		}
		if rB.Usage.InputUsage.Read.Known != 0 || rB.Usage.InputUsage.Read.Tokens != 0 || !slices.Contains(rB.Diagnostics, protocol.DiagnosticCacheFieldsAbsent) {
			t.Fatalf("R12-03 Case B failed: input=%+v diags=%v", rB.Usage.InputUsage, rB.Diagnostics)
		}
	})

	t.Run("BIL-01_BIL-02_inline_cost_hint_valid_and_malformed_sticky", func(t *testing.T) {
		var valid OpenAI
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140,"cost":0.00001}`), &valid)
		rValid := valid.Summary()
		if rValid.InlineCostHintUSD == nil || math.Abs(*rValid.InlineCostHintUSD-0.00001) > 1e-12 ||
			!slices.Contains(rValid.Diagnostics, protocol.DiagnosticUnverifiedInlineCostPresent) {
			t.Fatalf("BIL-01 valid hint failed: %+v", rValid)
		}
		for _, raw := range []string{
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":-1}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":"free"}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":true}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":{}}`,
		} {
			var bad, laterValid OpenAI
			if err := json.Unmarshal([]byte(raw), &bad); err != nil {
				t.Fatalf("malformed cost broke unmarshal (%s): %v", raw, err)
			}
			_ = json.Unmarshal([]byte(`{"cost":0.00001}`), &laterValid)
			bad.Update(laterValid) // sticky invalid check
			rBad := bad.Summary()
			if rBad.InlineCostHintUSD != nil || !slices.Contains(rBad.Diagnostics, protocol.DiagnosticInvalidInlineCostHint) {
				t.Fatalf("BIL-02 failed for %s: %+v", raw, rBad)
			}
		}
	})

	t.Run("malformed_numbers_overflow_duplicate_keys_rollback_and_cumulative_conflict", func(t *testing.T) {
		// Non-integer float, integer overflow (> MaxInt64/4), negative, conflicting duplicate keys.
		badInputs := []struct {
			name string
			raw  string
		}{
			{"float_prompt", `{"prompt_tokens":12.5,"completion_tokens":5,"total_tokens":17}`},
			{"overflow_total", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":9223372036854775807}`},
			{"huge_overflow", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":99999999999999999999999}`},
			{"negative_completion", `{"prompt_tokens":10,"completion_tokens":-3,"total_tokens":7}`},
			{"duplicate_conflicting_prompt", `{"prompt_tokens":10,"prompt_tokens":20,"completion_tokens":5,"total_tokens":25}`},
			{"duplicate_invalid_then_valid", `{"prompt_tokens":-1,"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}`},
		}
		for _, tc := range badInputs {
			t.Run(tc.name, func(t *testing.T) {
				var u OpenAI
				if err := json.Unmarshal([]byte(tc.raw), &u); err != nil {
					t.Fatalf("%s broke unmarshal: %v", tc.name, err)
				}
				res := u.Summary()
				if res.Usage.InputUsage == nil || res.Usage.InputUsage.InvalidTotals != 1 || res.Usage.InputUsage.ReportedTotals != 0 {
					t.Fatalf("%s expected InvalidTotals=1 and ReportedTotals=0, got %+v", tc.name, res.Usage.InputUsage)
				}
			})
		}

		// Identical duplicate key stays valid (idempotent).
		var dupSame OpenAI
		if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}`), &dupSame); err != nil {
			t.Fatal(err)
		}
		if res := dupSame.Summary(); res.Usage.InputUsage.InvalidTotals != 0 || res.Usage.PromptTokens != 10 {
			t.Fatalf("identical duplicate key falsely rejected: %+v", res.Usage.InputUsage)
		}

		// Counter rollback (completion_tokens 25 -> 10) becomes sticky invalid.
		var rb1, rb2 OpenAI
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":25,"total_tokens":105}`), &rb1)
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":10,"total_tokens":90}`), &rb2)
		rb1.Update(rb2)
		if res := rb1.Summary(); res.Usage.InputUsage.InvalidTotals != 1 || res.Usage.InputUsage.CompleteOutputs != 0 {
			t.Fatalf("counter rollback must mark sticky invalid: %+v", res.Usage.InputUsage)
		}

		// Cumulative input conflict (prompt_tokens 80 -> 120) becomes sticky invalid; 0 -> 80 placeholder stays valid.
		var c1, c2 OpenAI
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":5,"total_tokens":85}`), &c1)
		_ = json.Unmarshal([]byte(`{"prompt_tokens":120,"completion_tokens":10,"total_tokens":130}`), &c2)
		c1.Update(c2)
		if res := c1.Summary(); res.Usage.InputUsage.InvalidTotals != 1 || res.Usage.InputUsage.CompleteInputs != 0 {
			t.Fatalf("cumulative prompt conflict must mark sticky invalid: %+v", res.Usage.InputUsage)
		}
		var z1, z2 OpenAI
		_ = json.Unmarshal([]byte(`{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`), &z1)
		_ = json.Unmarshal([]byte(`{"prompt_tokens":80,"completion_tokens":10,"total_tokens":90}`), &z2)
		z1.Update(z2)
		if res := z1.Summary(); res.Usage.InputUsage.InvalidTotals != 0 || res.Usage.PromptTokens != 80 || res.Usage.CompletionTokens != 10 {
			t.Fatalf("zero placeholder followed by real counts must stay valid: %+v", res.Usage.InputUsage)
		}

		// Anthropic invalid input_tokens sets InvalidTotals=1 and CompleteInputs=0.
		var antBad Anthropic
		_ = json.Unmarshal([]byte(`{"input_tokens":-5,"output_tokens":10}`), &antBad)
		antRes := antBad.Summary()
		if antRes.Usage.InputUsage.Ordinary.Invalid != 1 || antRes.Usage.InputUsage.InvalidTotals != 1 || antRes.Usage.InputUsage.CompleteInputs != 0 {
			t.Fatalf("anthropic invalid input_tokens: %+v", antRes.Usage.InputUsage)
		}
	})
}
