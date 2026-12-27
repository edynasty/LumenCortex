package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestSeparateResponsesMessagesDoNotShareThinkingState(t *testing.T) {
	const doc = `{"output":[{"type":"message","content":[{"type":"output_text","text":"public"}]},{"type":"message","content":[{"type":"output_text","text":"<think>private</think>ok"},{"type":"output_text","text":"<think>other</think>!"}]}]}`
	for _, stream := range []bool{false, true} {
		payload := doc
		if stream {
			payload = `data: {"type":"response.output_text.delta","delta":"public"}

data: {"type":"response.output_text.delta","output_index":1,"delta":"<think>private</think>ok"}

data: {"type":"response.completed","response":` + doc + "}\n\n"
		}
		var text, thought strings.Builder
		out, err := wireResponsesClient(t, stream).readResponses(strings.NewReader(payload), protocol.ProviderRequest{OnDelta: func(d protocol.StreamDelta) { text.WriteString(d.Text); thought.WriteString(d.Thought) }})
		raw, _ := json.Marshal(out)
		if err != nil || text.String() != "publicok!" || text.String() != out.Message.Content || thought.String() != "privateother" || containsAny(string(raw), []string{"private", "other"}) {
			t.Fatalf("stream=%t: wrong public or private output: %v", stream, err)
		}
	}
}

func TestResponsesRejectUnfinishedToolEvents(t *testing.T) {
	const start = `data: {"type":"response.output_item.added","item":{"type":"function_call","name":"write","call_id":"c"}}` + "\n\n"
	for _, delta := range []string{"", `data: {"type":"response.function_call_arguments.delta","delta":"{}"}` + "\n\n"} {
		out, err := wireResponsesClient(t, true).readResponses(strings.NewReader(start+delta+`data: {"type":"response.completed","response":{"output":[]}}`+"\n\n"), protocol.ProviderRequest{})
		if err == nil || len(out.Message.ToolCalls) != 0 {
			t.Fatal("a partial call became executable")
		}
	}
}

func TestResponsesPositionalReplayWithoutReasoning(t *testing.T) {
	const doc = `{"output":[{"type":"function_call","call_id":"a","name":"read","arguments":"{}"},{"type":"message","content":[{"type":"output_text","text":"next"}]},{"type":"function_call","call_id":"b","name":"read","arguments":"{}"}]}`
	out, err := wireResponsesClient(t, false).readResponses(strings.NewReader(doc), protocol.ProviderRequest{})
	if err != nil {
		t.Fatal(err)
	}
	req := responsesRequest{Model: "model-a"}
	if err = req.assistant(out.Message, out.Echo); err != nil || len(req.Input) != 3 {
		t.Fatalf("replay: %v", err)
	}
	if req.Input[0].(responsesCall).CallID != "a" || req.Input[1].(responsesMessage).Content[0].Text != "next" || req.Input[2].(responsesCall).CallID != "b" {
		t.Fatal("interleaved calls moved")
	}
}

func TestUnmeteredResponsesSnapshotsIncludeDiscardedOutput(t *testing.T) {
	for _, item := range []string{`{"type":"reasoning","encrypted_content":"`, `{"type":"function_call","name":"write","arguments":"`} {
		doc := `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[` + item + strings.Repeat("a", 32000) + `"}]}`
		for _, stream := range []bool{false, true} {
			payload := doc
			if stream {
				payload = `data: {"type":"response.incomplete","response":` + doc + "}\n\n"
			}
			out, err := wireResponsesClient(t, stream).readResponses(strings.NewReader(payload), protocol.ProviderRequest{})
			if err != nil || out.ObservedOutputTokensEstimate < 8000 || len(out.Message.ToolCalls) > 0 || out.Message.Content != "" {
				t.Fatalf("unmetered snapshot: estimate %d, %v", out.ObservedOutputTokensEstimate, err)
			}
		}
	}
}

func TestResponsesContextViewPreservesCurrentTurn(t *testing.T) {
	client := wireResponsesClient(t, false)
	req := protocol.ProviderRequest{ReasoningEffort: "high", Messages: []protocol.Message{{Role: "user", Content: "inspect"}}, Echo: []protocol.Echo{{}}}
	for _, id := range []string{"a", "b"} {
		doc := `{"output":[{"type":"reasoning","encrypted_content":"opaque-` + id + `"},{"type":"function_call","call_id":"` + id + `","name":"read","arguments":"{}"}]}`
		out, err := client.readResponses(strings.NewReader(doc), protocol.ProviderRequest{})
		if err != nil {
			t.Fatal(err)
		}
		req.Messages = append(req.Messages, out.Message, protocol.Message{Role: "tool", ToolCallID: id, Content: "ok"})
		req.Echo = append(req.Echo, out.Echo, protocol.Echo{})
		if id == "a" {
			req.Messages = append(req.Messages, protocol.Message{Role: "user", Content: "evidence changed"})
			req.Echo = append(req.Echo, protocol.Echo{})
		}
	}
	for _, origin := range []string{protocol.OriginContextView, protocol.OriginSteer, ""} {
		req.Messages[3].Origin = origin
		body, err := client.marshalResponses(req, cacheFields{})
		if err != nil {
			t.Fatal(err)
		}
		wire := string(body)
		want := 1
		if origin == protocol.OriginContextView {
			want = 2
		}
		if strings.Count(wire, `"encrypted_content":"opaque-`) != want || !strings.Contains(wire, `"encrypted_content":"opaque-b"`) ||
			strings.Count(wire, `"type":"function_call_output"`) != 2 || strings.Contains(wire, protocol.OriginContextView) {
			t.Fatalf("wrong reasoning replay or tool pairing across origin %q", origin)
		}
	}
}

func TestOpenAIBaseWithQuery(t *testing.T) {
	for native, path := range map[bool]string{false: "chat/completions", true: "responses"} {
		c, err := New(Config{Model: "m", Responses: native, BaseURL: "https://example.test/v1/?api-version=1/"})
		if err != nil || c.endpoint != "https://example.test/v1/"+path+"?api-version=1/" {
			t.Fatalf("query-bearing endpoint (%v): %v", native, err)
		}
	}
}
