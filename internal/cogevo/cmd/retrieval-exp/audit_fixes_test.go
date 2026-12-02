package main

import (
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/protocol"
)

// TestSeparateRandomStreamsPerQueryType verifies CE-05 / LD-08: adding extra ERR lines must not
// change the sampled CMD queries for the same seed.
func TestSeparateRandomStreamsPerQueryType(t *testing.T) {
	makeCorpus := func(extraErr bool) *corpus.Corpus {
		var ss []*corpus.Session
		for i := 0; i < 12; i++ {
			id := "sess-" + string(rune('a'+i))
			msgs := []protocol.Message{
				{Role: "user", Content: "task goal " + id},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{
					{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 run_pipeline_` + id + `.py --flag alpha beta gamma"}`)},
				}},
				{Role: "tool", ToolCallID: "c1", Name: "bash", Content: "error: initial failure in module_" + id + " token_one token_two"},
			}
			seqs := []int64{1, 2, 3}
			if extraErr {
				msgs = append(msgs,
					protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c2", Name: "bash", Arguments: json.RawMessage(`{"command":"true"}`)}}},
					protocol.Message{Role: "tool", ToolCallID: "c2", Name: "bash", Content: "error: injected extra failure " + id + " unique_x unique_y"},
				)
				seqs = append(seqs, 4, 5)
			}
			s := &corpus.Session{ID: id, Harness: corpus.HarnessLC, Msgs: msgs, Seqs: seqs}
			s.Thread.ID = id
			s.Thread.Goal = "task goal " + id
			s.Finish()
			ss = append(ss, s)
		}
		c, err := corpus.New(ss)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	_, q1, _, err := RealQueries(makeCorpus(false), 77, 5)
	if err != nil {
		t.Fatal(err)
	}
	_, q2, _, err := RealQueries(makeCorpus(true), 77, 5)
	if err != nil {
		t.Fatal(err)
	}
	cmdOf := func(qs []Query) []string {
		var out []string
		for _, q := range qs {
			if q.Type == TypeCmd {
				out = append(out, q.Text)
			}
		}
		return out
	}
	c1, c2 := cmdOf(q1), cmdOf(q2)
	if len(c1) == 0 || len(c1) != len(c2) {
		t.Fatalf("expected non-empty equal CMD draws, got %d vs %d", len(c1), len(c2))
	}
	for i := range c1 {
		if c1[i] != c2[i] {
			t.Fatalf("CE-05 regression: adding ERR lines perturbed CMD query[%d]: %q vs %q", i, c1[i], c2[i])
		}
	}
}
