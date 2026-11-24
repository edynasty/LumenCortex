package protocol

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestStage2CacheUsageAccumulatesCoverageAndRoundTrips(t *testing.T) {
	total := Usage{
		PromptTokens: 10, CompletionTokens: 7, TotalTokens: 17, Requests: 2,
		InputUsage: &InputUsage{
			Ordinary:           TokenBucket{Tokens: 2, Known: 1, Derived: 1},
			Read:               TokenBucket{Tokens: 8, Known: 1},
			WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1,
			ReadCoveredInput: 10, ReadCoveredTokens: 8,
		},
	}
	total.AccumulateTokens(Usage{
		PromptTokens: 5, CompletionTokens: 1, TotalTokens: 6, Requests: 1,
		InputUsage: &InputUsage{
			Ordinary: TokenBucket{Invalid: 1}, Read: TokenBucket{Invalid: 1},
			WriteNotApplicable: 1, CompleteOutputs: 1,
		},
	})
	if total.PromptTokens != 15 || total.CompletionTokens != 8 || total.TotalTokens != 23 ||
		total.Requests != 2 {
		t.Fatalf("inclusive totals or request ownership changed: %+v", total)
	}
	wantInput := &InputUsage{
		Ordinary:           TokenBucket{Tokens: 2, Known: 1, Derived: 1, Invalid: 1},
		Read:               TokenBucket{Tokens: 8, Known: 1, Invalid: 1},
		WriteNotApplicable: 2, CompleteInputs: 1, CompleteOutputs: 2,
		ReadCoveredInput: 10, ReadCoveredTokens: 8,
	}
	if !reflect.DeepEqual(total.InputUsage, wantInput) {
		t.Fatalf("input coverage=%+v, want %+v", total.InputUsage, wantInput)
	}
	raw, err := json.Marshal(total)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip Usage
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roundTrip, total) {
		t.Fatalf("round trip=%+v, want %+v", roundTrip, total)
	}
}
