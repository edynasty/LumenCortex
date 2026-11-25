package wireusage

import (
	"encoding/json"
	"testing"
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
