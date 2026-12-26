package wireusage

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestResponsesAccounting(t *testing.T) {
	merge := func(t *testing.T, snapshots ...string) Result {
		t.Helper()
		var merged OpenAI
		for _, snapshot := range snapshots {
			var u Responses
			if err := json.Unmarshal([]byte(snapshot), &u); err != nil {
				t.Fatal(err)
			}
			merged.Update(u.OpenAI())
		}
		return merged.Summary()
	}
	first := `{"input_tokens":100,"input_tokens_details":{"cached_tokens":80},"output_tokens":2,"output_tokens_details":{"reasoning_tokens":1}}`
	last := `{"input_tokens":null,"input_tokens_details":null,"output_tokens":9,"output_tokens_details":{"reasoning_tokens":6},"total_tokens":109,"cost":0.001}`
	got := merge(t, first, last, last)
	u := got.Usage
	if u.PromptTokens != 100 || u.CompletionTokens != 9 || u.TotalTokens != 109 || u.InputUsage == nil ||
		u.InputUsage.Read != (protocol.TokenBucket{Known: 1, Tokens: 80}) || u.InputUsage.Ordinary != (protocol.TokenBucket{Known: 1, Derived: 1, Tokens: 20}) ||
		u.InputUsage.CompleteInputs != 1 || u.InputUsage.CompleteOutputs != 1 || u.InputUsage.ReportedTotals != 1 ||
		u.OutputUsage == nil || u.OutputUsage.Reasoning != (protocol.TokenBucket{Known: 1, Tokens: 6}) ||
		got.InlineCostHintUSD == nil || *got.InlineCostHintUSD != 0.001 || !slices.Contains(got.Diagnostics, protocol.DiagnosticUnverifiedInlineCostPresent) {
		t.Fatalf("inclusive cumulative accounting: %+v input=%+v output=%+v", got, u.InputUsage, u.OutputUsage)
	}
	zero := merge(t, `{"input_tokens":3,"input_tokens_details":{"cached_tokens":0}}`)
	absent := merge(t, `{"input_tokens":3}`)
	if zero.Usage.InputUsage.Read.Known != 1 || zero.Usage.InputUsage.Ordinary.Tokens != 3 || absent.Usage.InputUsage.Read.Known != 0 || !slices.Contains(absent.Diagnostics, protocol.DiagnosticCacheFieldsAbsent) {
		t.Fatal("lost distinction between missing cached_tokens and a measured miss")
	}
	for _, bad := range []string{
		`{"input_tokens_details":{"cached_tokens":101},"output_tokens_details":{"reasoning_tokens":3}}`,
		`{"input_tokens_details":false,"output_tokens_details":{"reasoning_tokens":"2"}}`,
		`{"input_tokens_details":{"cached_tokens":1,"cached_tokens":2},"output_tokens_details":{"reasoning_tokens":0}}`,
	} {
		invalid := merge(t, first, bad)
		if invalid.Usage.TotalTokens != 102 || invalid.Usage.InputUsage.Read.Invalid != 1 || invalid.Usage.OutputUsage.Reasoning.Invalid != 1 ||
			!slices.Contains(invalid.Diagnostics, protocol.DiagnosticInvalidCacheCounters) || !slices.Contains(invalid.Diagnostics, protocol.DiagnosticInvalidReasoningTokens) {
			t.Fatalf("bad sub-buckets changed valid totals or were silently trusted: %+v", invalid)
		}
	}
}
