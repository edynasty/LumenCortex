package openai

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func TestStage2CacheObservationsDoNotCollapse(t *testing.T) {
	// Compare public Usage values; do not assume names/types for future cache fields.
	sample := func(t *testing.T, extra string) any {
		t.Helper()
		body := fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11%s}}`, extra)
		var wire chatResponse
		if err := json.Unmarshal([]byte(body), &wire); err != nil {
			t.Fatal(err)
		}
		r, err := wire.toProtocol("")
		if err != nil {
			t.Fatal(err)
		}
		if r.Usage.PromptTokens != 10 || r.Usage.TotalTokens != 11 {
			t.Fatal("cache read must not be added to the inclusive prompt total")
		}
		return r.Usage
	}
	for _, tc := range []struct{ name, a, b string }{
		{"explicit-zero-vs-missing", `,"prompt_tokens_details":{"cached_tokens":0}`, ""},
		{"positive-vs-zero", `,"prompt_tokens_details":{"cached_tokens":8}`, `,"prompt_tokens_details":{"cached_tokens":0}`},
		{"native-hit-miss-vs-missing", `,"prompt_cache_hit_tokens":8,"prompt_cache_miss_tokens":2`, ""},
		{"contradictory-alias-vs-consistent", `,"prompt_cache_hit_tokens":8,"prompt_tokens_details":{"cached_tokens":3}`, `,"prompt_cache_hit_tokens":8,"prompt_tokens_details":{"cached_tokens":8}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if reflect.DeepEqual(sample(t, tc.a), sample(t, tc.b)) {
				t.Error("distinct cache observations collapsed to identical protocol.Usage")
			}
		})
	}
}

func TestStage2OpenAIStreamUsageMergesCumulativeChunks(t *testing.T) {
	var first, second wireUsage
	if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"prompt_cache_hit_tokens":8}`), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"completion_tokens":7,"total_tokens":17,"prompt_cache_miss_tokens":2}`), &second); err != nil {
		t.Fatal(err)
	}
	var builder streamBuilder
	if err := builder.apply(streamResponse{Usage: &first}); err != nil {
		t.Fatal(err)
	}
	if err := builder.apply(streamResponse{Usage: &second}); err != nil {
		t.Fatal(err)
	}
	got := builder.usage.Usage()
	if got.PromptTokens != 10 || got.CompletionTokens != 7 || got.TotalTokens != 17 ||
		got.InputUsage.Read.Tokens != 8 || got.InputUsage.Ordinary.Tokens != 2 {
		t.Fatalf("merged stream usage=%+v", got)
	}
}

func TestStage2OpenAIStreamReportsTotalWithoutSplit(t *testing.T) {
	var total wireUsage
	if err := json.Unmarshal([]byte(`{"total_tokens":20}`), &total); err != nil {
		t.Fatal(err)
	}
	var builder streamBuilder
	if err := builder.apply(streamResponse{Usage: &total}); err != nil {
		t.Fatal(err)
	}
	got := builder.usage.Usage()
	if got.TotalTokens != 20 || got.InputUsage.ReportedTotals != 1 ||
		got.InputUsage.CompleteInputs != 0 || got.InputUsage.CompleteOutputs != 0 {
		t.Fatalf("stream total-only usage=%+v", got)
	}
}

func TestStage2MalformedOpenAIDetailsDoNotRejectCompletion(t *testing.T) {
	var response chatResponse
	if err := json.Unmarshal([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11,"prompt_tokens_details":false}}`), &response); err != nil {
		t.Fatalf("malformed cache details rejected completion decode: %v", err)
	}
	got, err := response.toProtocol("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Message.Content != "ok" || got.Usage.InputUsage.Read.Invalid != 1 {
		t.Fatalf("response=%+v", got)
	}
}
