package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/protocol"
)

// session builds an OMP-like session whose calls all fail with the given error lines.
func session(id string, created time.Time, calls map[string]string) *corpus.Session {
	s := &corpus.Session{ID: id, Harness: corpus.HarnessOMP, Created: created, Calls: map[string]corpus.CallOutcome{}}
	s.Msgs = append(s.Msgs, protocol.Message{Role: "user", Content: "fix the build"})
	for _, callID := range []string{"c1", "c2", "c3"} {
		line, ok := calls[callID]
		if !ok {
			continue
		}
		s.Msgs = append(s.Msgs,
			protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: callID, Name: "bash", Arguments: json.RawMessage(`{"command":"make"}`)}}},
			protocol.Message{Role: "tool", ToolCallID: callID, Content: "[error]\n" + line})
		s.Calls[callID] = corpus.CallOutcome{Known: true, OK: false}
	}
	for i := range s.Msgs {
		s.Seqs = append(s.Seqs, int64(i))
	}
	s.Finish()
	return s
}

// EXP-008 §9 T1: a session resumed into a new file holds its source's calls with their ids. Its source
// is not an earlier experience of another session: search must leave out every unit of the trigger's
// lineage and still return the unrelated session that failed the same way.
func TestSearchLeavesOutTheTriggersOwnLineage(t *testing.T) {
	t0 := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	const errLine = "error: undefined reference to frobnicate_widget"
	src := session("src", t0, map[string]string{"c1": errLine})
	other := session("other", t0.Add(time.Hour), map[string]string{"c3": errLine})
	copied := session("copy", t0.Add(2*time.Hour), map[string]string{"c1": errLine, "c2": errLine})
	lin := corpus.NewLineage(corpus.Refs([]*corpus.Session{src, other, copied}))
	if !lin.Copied("copy", "c1") || lin.Copied("copy", "c2") {
		t.Fatal("c1 of copy must be a copy of src's call and c2 a new call")
	}
	h := attention.NewHistory()
	h.AddCalls(src, nil)
	h.AddCalls(other, nil)
	hits := search(h, lin, "copy", errLine)
	if len(hits) == 0 {
		t.Fatal("the unrelated session's failure must remain a candidate")
	}
	for _, hit := range hits {
		if got := h.Index.Units[hit.Unit].SessionID; got == "src" {
			t.Fatalf("search returned a unit of the trigger's own lineage (%s)", got)
		}
	}
	if all := h.Index.Search(errLine, attention.Candidates); len(all) <= len(hits) {
		t.Fatalf("the source's units were not candidates before the filter (%d vs %d)", len(all), len(hits))
	}
}
