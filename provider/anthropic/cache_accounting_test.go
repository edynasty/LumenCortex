package anthropic

import (
	"encoding/json"
	"testing"
)

// Synthetic public usage counters only. Core's normalized input must include
// all three disjoint Anthropic input buckets; delta output counts are cumulative.
func TestStage2AnthropicTotal(t *testing.T) {
	const usage = `{"input_tokens":10,"cache_read_input_tokens":800,"cache_creation_input_tokens":100,"output_tokens":7}`
	t.Run("message", func(t *testing.T) {
		var u responseUsage
		if err := json.Unmarshal([]byte(usage), &u); err != nil {
			t.Fatal(err)
		}
		got := u.toProtocol()
		if got.PromptTokens != 910 || got.CompletionTokens != 7 || got.TotalTokens != 917 {
			t.Fatalf("normalized input/output/total=%d/%d/%d; want 910/7/917", got.PromptTokens, got.CompletionTokens, got.TotalTokens)
		}
	})
	t.Run("stream", func(t *testing.T) {
		var b streamBuilder
		for _, fixture := range []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":800,"cache_creation_input_tokens":100,"output_tokens":1}}}`,
			`{"type":"message_delta","usage":{"output_tokens":3}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`,
			`{"type":"message_stop"}`,
		} {
			var event streamEvent
			if err := json.Unmarshal([]byte(fixture), &event); err != nil {
				t.Fatal(err)
			}
			if err := b.apply(event); err != nil {
				t.Fatal(err)
			}
		}
		reply, err := b.result()
		if err != nil {
			t.Fatal(err)
		}
		got := reply.Usage
		if got.PromptTokens != 910 || got.CompletionTokens != 7 || got.TotalTokens != 917 {
			t.Fatalf("normalized input/output/total=%d/%d/%d; want 910/7/917", got.PromptTokens, got.CompletionTokens, got.TotalTokens)
		}
	})
}

func TestStage2AnthropicStreamUsageMergesCacheBuckets(t *testing.T) {
	var b streamBuilder
	for _, fixture := range []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_creation_input_tokens":100,"output_tokens":1}}}`,
		`{"type":"message_delta","usage":{"cache_read_input_tokens":800,"output_tokens":3}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`,
	} {
		var event streamEvent
		if err := json.Unmarshal([]byte(fixture), &event); err != nil {
			t.Fatal(err)
		}
		if err := b.apply(event); err != nil {
			t.Fatal(err)
		}
	}
	got, err := b.result()
	if err != nil {
		t.Fatal(err)
	}
	if got.Usage.PromptTokens != 910 || got.Usage.CompletionTokens != 7 || got.Usage.TotalTokens != 917 {
		t.Fatalf("merged stream usage=%+v", got.Usage)
	}
}
