package acp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Simulate the backwards-only MessagePage contract with a static transcript:
// the live reader can be arbitrarily far behind the writer.
func transcriptProjection(rows []lcx.Message, updates *[]map[string]any) *projection {
	return &projection{
		id: "s", seq: -1,
		emit: func(update map[string]any) { *updates = append(*updates, update) },
		page: func(ctx context.Context, id string, before int64, limit int) (lcx.MessagePage, error) {
			end := len(rows)
			for end > 0 && before >= 0 && rows[end-1].Seq >= before {
				end--
			}
			return lcx.MessagePage{Messages: rows[max(0, end-limit):end], HasMore: end > limit}, ctx.Err()
		},
	}
}

func projectedSequence(updates []map[string]any) []string {
	var out []string
	for _, u := range updates {
		kind := u["sessionUpdate"].(string)
		switch kind {
		case "user_message_chunk", "agent_message_chunk":
			kind += ":" + u["content"].(map[string]any)["text"].(string)
		case "tool_call", "tool_call_update":
			kind += ":" + u["toolCallId"].(string) + ":" + u["status"].(string)
		}
		out = append(out, kind)
	}
	return out
}

func TestReplaySparsePagesAndPrivateFields(t *testing.T) {
	var updates []map[string]any
	p := transcriptProjection([]lcx.Message{
		{Seq: 0, JSON: json.RawMessage(`{"role":"user","content":"first"}`)},
		{Seq: 1, JSON: json.RawMessage(`{"role":"user","origin":"runtime_notice","content":"PRIVATE notice"}`)},
		{Seq: 2, JSON: json.RawMessage(`{"role":"assistant","origin":"future_origin","content":"PRIVATE unknown"}`)},
		{Seq: 3, JSON: json.RawMessage(`{"role":"assistant","content":"PRIVATE revoked"}`), Withheld: true},
		{Seq: 4, JSON: json.RawMessage(`{"role":"system","content":"PRIVATE instructions"}`)},
		{Seq: 63, JSON: json.RawMessage(`{"role":"assistant","content":"look","reasoning":"PRIVATE thought","tool_calls":[{"id":"x","name":"read_file","arguments":{"path":"a","thinking":"PRIVATE args"}}]}`)},
		{Seq: 66, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"x","content":"{\"error\":\"missing\"}"}`)},
		{Seq: 140, JSON: json.RawMessage(`{"role":"user","content":"second"}`)},
		{Seq: 141, JSON: json.RawMessage(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"command":"pwd"}}]}`)},
		{Seq: 142, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"x","content":"output"}`)},
		{Seq: 201, JSON: json.RawMessage(`{"role":"assistant","content":"done","echo":"PRIVATE echo"}`)},
	}, &updates)
	p.history = true
	if err := p.advance(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"user_message_chunk:first", "agent_message_chunk:look", "tool_call:x:in_progress", "tool_call_update:x:failed",
		"user_message_chunk:second", "tool_call:x:in_progress", "tool_call_update:x:completed", "agent_message_chunk:done"}
	if got := projectedSequence(updates); !slices.Equal(got, want) {
		t.Fatalf("replay: %q, want %q", got, want)
	}
	wire, err := json.Marshal(updates)
	if err != nil || strings.Contains(string(wire), "PRIVATE") || updates[2]["kind"] != "read" || updates[5]["kind"] != "execute" {
		t.Fatalf("unsafe or incomplete replay: %s (%v)", wire, err)
	}
}

func TestStreamBoundariesUsageAndEventGaps(t *testing.T) {
	var updates []map[string]any
	p := transcriptProjection([]lcx.Message{
		{Seq: 12, JSON: json.RawMessage(`{"role":"assistant","content":"previous turn"}`)},
		{Seq: 13, JSON: json.RawMessage(`{"role":"user","content":"new turn"}`)},
		{Seq: 15, JSON: json.RawMessage(`{"role":"assistant","content":"plan","tool_calls":[{"id":"x","name":"bash","arguments":{"command":"before hook"}},{"id":"y","name":"read_file","arguments":{"path":"a"}}]}`)},
		{Seq: 16, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"x","content":"stopped"}`)},
		{Seq: 17, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"y","content":"file"}`)},
		{Seq: 18, JSON: json.RawMessage(`{"role":"assistant","content":"again","tool_calls":[{"id":"x","name":"bash","arguments":{"command":"pwd"}}]}`)},
		{Seq: 19, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"x","content":"here"}`)},
		{Seq: 20, JSON: json.RawMessage(`{"role":"assistant","content":"answer"}`)},
	}, &updates)
	p.seq = 12
	events := make(chan lcx.Event, 10)
	events <- lcx.Event{SessionID: "other", Type: "tool.output", Data: json.RawMessage(`{"toolCallId":"x","chunk":"foreign"}`)}
	send := func(kind, data string) { events <- lcx.Event{SessionID: "s", Type: kind, Data: json.RawMessage(data)} }
	send("llm.request", `{"modelRef":"a","windowTokens":10}`)
	send("llm.complete", `{"modelRef":"a","usage":{"promptTokens":31,"totalTokens":44}}`)
	send("tool.start", `{"toolCallId":"x","name":"bash","args":{"command":"after hook"}}`)
	send("tool.output", `{"toolCallId":"x","chunk":"partial"}`)
	send("tool.end", `{"toolCallId":"x","ok":false}`)
	// Both events for y and the second start for x have been lost.
	send("llm.request", `{"modelRef":"b","windowTokens":17}`)
	send("llm.complete", `{"modelRef":"b","usage":{}}`)
	send("tool.end", `{"toolCallId":"x","ok":true}`)
	close(events)
	b := &binding{selection: selection{catalog: []catalogModel{{ref: "a", context: 128}, {ref: "b", context: 256}}}}
	if err := p.stream(t.Context(), events, b, &config.Config{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"usage_update", "agent_message_chunk:plan", "tool_call:x:in_progress", "tool_call_update:x:in_progress", "tool_call_update:x:failed",
		"usage_update", "tool_call:y:in_progress", "tool_call_update:y:completed", "agent_message_chunk:again", "tool_call:x:in_progress", "tool_call_update:x:completed", "agent_message_chunk:answer"}
	if got := projectedSequence(updates); !slices.Equal(got, want) {
		t.Fatalf("stream: %q, want %q", got, want)
	}
	if updates[0]["used"] != int64(31) || updates[0]["size"] != 128 || updates[5]["used"] != int64(17) || updates[5]["size"] != 256 {
		t.Fatalf("usage must be per request: %#v, %#v", updates[0], updates[5])
	}
	chunk := updates[3]["content"].([]map[string]any)[0]["content"].(map[string]any)
	if chunk["text"] != "partial" || updates[2]["rawInput"].(map[string]any)["command"] != "after hook" || updates[4]["rawOutput"] != "stopped" || updates[10]["rawOutput"] != "here" {
		t.Fatalf("wrong tool data: %#v", updates)
	}
}

func TestInterruptedToolWithoutCommittedResult(t *testing.T) {
	var updates []map[string]any
	p := transcriptProjection([]lcx.Message{
		{Seq: 0, JSON: json.RawMessage(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)},
	}, &updates)
	events := make(chan lcx.Event, 2)
	events <- lcx.Event{SessionID: "s", Type: "tool.start", Data: json.RawMessage(`{"toolCallId":"x","args":{}}`)}
	events <- lcx.Event{SessionID: "s", Type: "tool.end", Data: json.RawMessage(`{"toolCallId":"x","ok":false,"stopped":true,"error":"PRIVATE storage failure"}`)}
	close(events)
	if err := p.stream(t.Context(), events, &binding{}, &config.Config{}); err != nil {
		t.Fatal(err)
	}
	if got := projectedSequence(updates); !slices.Equal(got, []string{"tool_call:x:in_progress", "tool_call_update:x:failed"}) || updates[1]["rawOutput"] != "" {
		t.Fatalf("unexpected failure projection: %#v", updates)
	}
}

func TestToolCallBatchLocations(t *testing.T) {
	cwd := t.TempDir()
	for _, tc := range []struct{ name, key, kind string }{{"read_file", "files", "read"}, {"apply_patch", "patches", "edit"}} {
		args := map[string]any{tc.key: []any{map[string]any{"path": "sub/../a"}, map[string]any{"path": filepath.Join(cwd, "b")}}}
		call := toolCall(cwd, "id", tc.name, args)
		paths := call["locations"].([]map[string]any)
		if call["kind"] != tc.kind || len(paths) != 2 || paths[0]["path"] != filepath.Join(cwd, "a") || paths[1]["path"] != filepath.Join(cwd, "b") {
			t.Fatalf("%s: %#v", tc.name, call)
		}
	}
}
