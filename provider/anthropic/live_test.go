package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestAnthropicLiveSSEOrderedBlocks(t *testing.T) {
	// Gate each step on delivery: neither waiting for message_stop nor
	// forwarding later blocks immediately in wire order is correct.
	steps := [][]string{
		{
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"思"}}`,
		},
		{`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"考"}}`},
		{
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"opaque"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"thinking_delta","thinking":"not public"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":3,"content_block":{"type":"text"}}`,
			`{"type":"content_block_delta","index":3,"delta":{"type":"text_delta","text":"later"}}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":"先"}}`,
		},
		{`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"说"}}`},
		{`{"type":"content_block_stop","index":2}`},
		{`{"type":"content_block_delta","index":3,"delta":{"type":"text_delta","text":"."}}`},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ack := make(chan struct{}, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, step := range steps {
			fmt.Fprint(w, sseEvents(step...))
			w.(http.Flusher).Flush()
			select {
			case <-ack:
			case <-ctx.Done():
				return
			}
		}
		fmt.Fprint(w, sseEvents(
			`{"type":"content_block_stop","index":3}`,
			`{"type":"content_block_start","index":4,"content_block":{"type":"tool_use","id":"tc","name":"read"}}`,
			`{"type":"content_block_delta","index":4,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
			`{"type":"content_block_start","index":6,"content_block":{"type":"text"}}`,
			`{"type":"content_block_delta","index":6,"delta":{"type":"text_delta","text":"!"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
			`{"type":"message_stop"}`,
		))
	}))
	defer server.Close()
	client, err := New(Config{BaseURL: server.URL, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	var got []protocol.StreamDelta
	req := request()
	req.OnDelta = func(d protocol.StreamDelta) { got = append(got, d); ack <- struct{}{} }
	out, err := client.Complete(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.StreamDelta{{Thought: "思"}, {Thought: "考"}, {Text: "先"}, {Text: "说"}, {Text: "later"}, {Text: "."}, {Tool: "read"}, {Tool: "read", ToolBytes: 2}, {Text: "!"}}
	if !slices.Equal(got, want) || out.Message.Content != "先说later.!" || len(out.Message.ToolCalls) != 1 || string(out.Message.ToolCalls[0].Arguments) != "{}" {
		t.Fatalf("deltas=%+v response=%+v", got, out.Message)
	}
	var blocks []map[string]string
	if err := json.Unmarshal(out.Echo.Data(), &blocks); err != nil || len(blocks) != 2 || blocks[0]["thinking"] != "思考" || blocks[0]["signature"] != "signed" || blocks[1]["data"] != "opaque" {
		t.Fatalf("thinking and redacted blocks lost from the private echo: %v", err)
	}
}

func TestAnthropicLiveRejectedOrNonStreaming(t *testing.T) {
	prefix := sseEvents(
		`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"first"}}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"pending"}}`,
	)
	for _, tc := range []struct {
		name, body string
		reason     protocol.Reason
	}{
		{"disconnect", prefix, protocol.ReasonStreamIncomplete},
		{"malformed", prefix + sseEvents(`{"type":"content_block_delta","index":-1,"delta":{"type":"text_delta","text":"bad"}}`), protocol.ReasonMalformedResponse},
		{"json", `{"content":[{"type":"thinking","thinking":"thought","signature":"s"},{"type":"text","text":"answer"}],"stop_reason":"end_turn"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jsonOnly := tc.reason == ""
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if jsonOnly {
					w.Header().Set("Content-Type", "application/json")
				}
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			client, err := New(Config{BaseURL: server.URL, Model: "m", DisableStreaming: jsonOnly})
			if err != nil {
				t.Fatal(err)
			}
			var got []protocol.StreamDelta
			req := request()
			req.OnDelta = func(d protocol.StreamDelta) { got = append(got, d) }
			out, err := client.Complete(t.Context(), req)
			if jsonOnly {
				if err != nil || len(got) != 0 || out.Message.Content != "answer" || out.Echo.IsZero() {
					t.Fatalf("err=%v deltas=%+v text=%q", err, got, out.Message.Content)
				}
			} else if providerError(t, err).Reason != tc.reason || !slices.Equal(got, []protocol.StreamDelta{{Text: "first"}}) || out.Message.Content != "" {
				t.Fatalf("err=%v deltas=%+v text=%q", err, got, out.Message.Content)
			}
		})
	}
}
