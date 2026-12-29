package window

import (
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestShakePreservesReceiptsAndPairing(t *testing.T) {
	body := strings.Repeat("private-body ", 200)
	file := `{"path":"src/x.go","startLine":9,"endLine":23,"content":"` + body + `"}`
	cmd := `{"exitCode":7,"stdout":{"head":"` + body + `","middle":{"handle":"stdout-1","from":128,"to":512}},"outputId":"mcp-1"}`
	rows := []Entry{
		{Seq: 0, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "a"}, {ID: "b"}}}},
		{Seq: 1, Msg: protocol.Message{Role: "tool", ToolCallID: "b", Content: cmd}},
		{Seq: 2, Msg: protocol.Message{Role: "tool", ToolCallID: "a", Content: file}},
		{Seq: 3, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c"}}}},
		{Seq: 4, Msg: protocol.Message{Role: "tool", ToolCallID: "c", Content: body}},
	}
	for i := range rows {
		rows[i].CacheText()
	}
	got, changed := Shake(rows, 3)
	for _, e := range got {
		if e.MessageTokens() != Estimate(e.Msg) {
			t.Fatalf("stale cached receipt at seq %d", e.Seq)
		}
	}
	if _, err := Groups(got); err != nil || !changed || GroupTokens(got) >= GroupTokens(rows) {
		t.Fatalf("invalid reduction: %v; changed=%v", err, changed)
	}
	if rows[1].Msg.Content != cmd || rows[2].Msg.Content != file || got[4].Msg.Content != body {
		t.Fatal("shake rewrote the transcript or an unread tool result")
	}
	if _, again := Shake(got, 3); again {
		t.Fatal("reapplying the same boundary changed receipt metadata")
	}
	joined := got[1].Msg.Content + got[2].Msg.Content
	for _, field := range []string{`"exitCode":7`, `"handle":"stdout-1"`, `"from":128`, "mcp-1", "src/x.go", `"startLine":9`, `"endLine":23`} {
		if !strings.Contains(joined, field) || strings.Contains(joined, "private-body") {
			t.Fatalf("bad projection: %s", joined)
		}
	}
}
