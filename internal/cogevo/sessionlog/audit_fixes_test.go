package sessionlog

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// TestLosslessLargeIntegerIdentifiers verifies CE-15: adjacent >53-bit integers stay distinct.
func TestLosslessLargeIntegerIdentifiers(t *testing.T) {
	a := ArgsText(json.RawMessage(`{"id":9007199254740992}`))
	b := ArgsText(json.RawMessage(`{"id":9007199254740993}`))
	if a == b {
		t.Fatalf("CE-15 regression: float64 rounding collapsed distinct integers: %q == %q", a, b)
	}
	if !strings.Contains(a, "9007199254740992") || !strings.Contains(b, "9007199254740993") {
		t.Fatalf("unexpected lossless formatting: a=%q b=%q", a, b)
	}
	ra := ResultText(`{"traceId":9007199254740992}`)
	rb := ResultText(`{"traceId":9007199254740993}`)
	if ra == rb {
		t.Fatalf("CE-15 regression in ResultText: %q == %q", ra, rb)
	}
}

// TestParallelCallExactLocatorAndSessionMaxSeq verifies CE-03: parallel tool calls on one assistant
// message get distinct ExactLocator values and GranularitySession tracks true maximum seq even
// when tool results arrive out of call order.
func TestParallelCallExactLocatorAndSessionMaxSeq(t *testing.T) {
	msgs := []protocol.Message{
		{Role: "assistant", ToolCalls: []protocol.ToolCall{
			{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo one"}`)},
			{ID: "c2", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo two"}`)},
		}},
		// Out-of-order results: c2 arrives at seq 2, c1 arrives at seq 3.
		{Role: "tool", ToolCallID: "c2", Name: "bash", Content: "two"},
		{Role: "tool", ToolCallID: "c1", Name: "bash", Content: "one"},
	}
	seqs := []int64{1, 2, 3}
	ex := Extract("s1", msgs, seqs, GranularityExchange)
	if len(ex) != 2 {
		t.Fatalf("expected 2 exchange units, got %d", len(ex))
	}
	if ex[0].ExactLocator() == ex[1].ExactLocator() {
		t.Fatalf("CE-03 regression: parallel calls shared ExactLocator %q", ex[0].ExactLocator())
	}
	if ex[0].Ordinal != 1 || ex[1].Ordinal != 2 {
		t.Fatalf("expected ordinals 1,2 got %d,%d", ex[0].Ordinal, ex[1].Ordinal)
	}
	sess := Extract("s1", msgs, seqs, GranularitySession)
	if len(sess) != 1 || sess[0].LastSeq != 3 {
		t.Fatalf("CE-03 regression: session unit LastSeq=%d, want 3", sess[0].LastSeq)
	}
}
