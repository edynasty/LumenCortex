package corpus

import (
	"testing"
	"time"
)

// TestAmbiguousMultiProducerLineage verifies CE-06: when two independent earlier sessions A and B
// both actually executed the exact same call key (Ran=true), a later session C holding a non-Ran
// copy is flagged Ambiguous rather than silently attributed to A.
func TestAmbiguousMultiProducerLineage(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	refs := []CallRef{
		{Session: "A", Created: t0, Calls: []CallKey{{ID: "call_0", Key: "k1", Ran: true}}},
		{Session: "B", Created: t0.Add(time.Minute), Calls: []CallKey{{ID: "call_0", Key: "k1", Ran: true}}},
		{Session: "C", Created: t0.Add(2 * time.Minute), Calls: []CallKey{{ID: "call_0", Key: "k1", Ran: false}}},
	}
	lin := NewStrictLineage(refs)
	if !lin.Ambiguous("C", "call_0") {
		t.Fatalf("CE-06 regression: expected C/call_0 to be flagged Ambiguous")
	}
	if lin.Related("A", "C") {
		t.Fatalf("CE-06 regression: C must not be silently unioned onto A under strict lineage")
	}
	if got := lin.Owner("C", "call_0"); got != "" {
		t.Fatalf("CE-06 regression: expected empty owner for ambiguous call, got %q", got)
	}
	// Legacy NewLineage also surfaces Ambiguous for auditing while preserving EXP-008 parity.
	legacy := NewLineage(refs)
	if !legacy.Ambiguous("C", "call_0") {
		t.Fatalf("expected legacy NewLineage to also record Ambiguous(C, call_0)")
	}
}
