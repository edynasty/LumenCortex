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

func TestTOT06RawWireTotalCoverageAcrossMixedRequests(t *testing.T) {
	// TOT-06: Fold TOT-02 (80/1/140 valid wire total with +59 discrepancy),
	// TOT-04 (malformed total_tokens), and Anthropic (no wire total_tokens).
	var agg Usage
	agg.Requests = 3
	agg.AccumulateTokens(Usage{
		PromptTokens: 80, CompletionTokens: 1, TotalTokens: 140,
		InputUsage: &InputUsage{
			CompleteInputs: 1, CompleteOutputs: 1, InvalidTotals: 1, WriteNotApplicable: 1,
			RawWireTotal:                   TokenBucket{Tokens: 140, Known: 1},
			PositiveTotalDiscrepancyCount:  1,
			PositiveTotalDiscrepancyTokens: 59,
		},
		OutputUsage: &OutputUsage{
			Reasoning: TokenBucket{Tokens: 1, Known: 1},
		},
	})
	agg.AccumulateTokens(Usage{
		PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15,
		InputUsage: &InputUsage{
			CompleteInputs: 1, CompleteOutputs: 1, InvalidTotals: 1, WriteNotApplicable: 1,
			RawWireTotal:        TokenBucket{Invalid: 1},
			MalformedTotalCount: 1,
		},
	})
	agg.AccumulateTokens(Usage{
		PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30,
		InputUsage: &InputUsage{
			Ordinary: TokenBucket{Tokens: 20, Known: 1}, Read: TokenBucket{Known: 1}, Write: TokenBucket{Known: 1},
			CompleteInputs: 1, CompleteOutputs: 1,
		},
	})

	if agg.Requests != 3 {
		t.Fatalf("Requests=%d, want 3", agg.Requests)
	}
	if agg.InputUsage.RawWireTotal.Tokens != 140 || agg.InputUsage.RawWireTotal.Known != 1 || agg.InputUsage.RawWireTotal.Invalid != 1 {
		t.Fatalf("RawWireTotal=%+v, want Tokens=140 Known=1 Invalid=1", agg.InputUsage.RawWireTotal)
	}
	if agg.HasFullWireTotalCoverage() {
		t.Fatalf("mixed coverage must not report full wire-total coverage")
	}
	if agg.InputUsage.PositiveTotalDiscrepancyCount != 1 || agg.InputUsage.PositiveTotalDiscrepancyTokens != 59 || agg.InputUsage.MalformedTotalCount != 1 {
		t.Fatalf("discrepancy counters=%+v", agg.InputUsage)
	}
	if agg.OutputUsage == nil || agg.OutputUsage.Reasoning.Tokens != 1 || agg.OutputUsage.Reasoning.Known != 1 {
		t.Fatalf("OutputUsage=%+v", agg.OutputUsage)
	}

	// Nonempty all-known aggregate has full coverage; empty zero aggregate does not.
	var empty Usage
	if empty.HasFullWireTotalCoverage() {
		t.Fatalf("zero-request usage must not report full wire-total coverage")
	}
	full := Usage{
		Requests: 2,
		InputUsage: &InputUsage{
			RawWireTotal: TokenBucket{Tokens: 240, Known: 2},
		},
	}
	if !full.HasFullWireTotalCoverage() {
		t.Fatalf("expected full wire-total coverage for 2/2 known, 0 invalid")
	}
}

func TestPRV04LegacyUsageAndProviderResponseJSONCompatibility(t *testing.T) {
	legacyUsage := `{"promptTokens":80,"completionTokens":20,"totalTokens":100,"requests":1,"inputUsage":{"ordinary":{"tokens":80,"known":1},"cacheRead":{"tokens":0,"known":1},"cacheWrite":{"tokens":0,"known":0},"writeNotApplicable":1,"completeInputs":1,"completeOutputs":1,"reportedTotals":1,"readCoveredInput":80,"readCoveredTokens":0}}`
	var u Usage
	if err := json.Unmarshal([]byte(legacyUsage), &u); err != nil {
		t.Fatalf("unmarshal legacy usage: %v", err)
	}
	if u.PromptTokens != 80 || u.OutputUsage != nil || u.InputUsage.RawWireTotal.Known != 0 {
		t.Fatalf("unexpected decoded legacy usage: %+v", u)
	}
	raw, err := json.Marshal(ProviderResponse{
		Message: Message{Role: "assistant", Content: "ok"},
		Usage:   Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if _, exists := m["meta"]; exists {
		t.Fatalf("nil Meta should be omitted from ProviderResponse JSON: %s", raw)
	}
	usageMap := m["usage"].(map[string]any)
	if _, exists := usageMap["outputUsage"]; exists {
		t.Fatalf("nil OutputUsage should be omitted from Usage JSON: %s", raw)
	}
	if _, exists := usageMap["providerInlineCostHintUsd"]; exists {
		t.Fatalf("Usage JSON must never contain inline cost hint: %s", raw)
	}
}
