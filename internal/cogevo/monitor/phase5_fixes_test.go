package monitor

import (
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestPhase5ReplayHonorsResetOnOKAndIgnoreDenied(t *testing.T) {
	// Astra CE-07 signature_replay_after_reset: Replay must mirror Monitor.Observe.
	f := Call{Tool: "runner", Args: "parcel", Result: "failed", Outcome: Failed}
	ok := f
	ok.Outcome = OK
	den := f
	den.Outcome = Denied
	rr := Replay([]Call{f, ok, f, den}, Mode{ResetOnOK: true, IgnoreDenied: true})
	if len(rr.Alerts) != 0 || rr.Failed != 2 {
		t.Fatalf("CE-07 Replay regression: want 0 alerts and 2 failed, got alerts=%v failed=%d", rr.Alerts, rr.Failed)
	}
}

func TestPhase5ActionArgsLosslessLargeIntAndOneBasedBatch(t *testing.T) {
	// Astra CE-15 numeric_identity: stripping narration "i" must preserve >53-bit ints.
	seen := map[string]bool{}
	for _, id := range []string{"9007199254740992", "9007199254740993"} {
		raw := json.RawMessage(`{"i":"display","id":` + id + `}`)
		s := &corpus.Session{
			Msgs: []protocol.Message{
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "a", Name: "sample", Arguments: raw}}},
				{Role: "tool", ToolCallID: "a"},
			},
			Seqs: []int64{1, 2},
		}
		cs := Calls(s)
		if len(cs) != 1 {
			t.Fatalf("expected 1 call, got %d", len(cs))
		}
		if cs[0].Batch != 1 {
			t.Fatalf("CE-08 batch_zero: expected 1-based Batch=1 on row 0, got %d", cs[0].Batch)
		}
		seen[cs[0].Args] = true
	}
	if len(seen) != 2 {
		t.Fatalf("CE-15 numeric_identity regression: distinct 2^53 integers collapsed into %d arg string", len(seen))
	}
}
