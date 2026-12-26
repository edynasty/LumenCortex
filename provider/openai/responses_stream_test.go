package openai

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestResponsesStreamDeltasAndTerminal(t *testing.T) {
	const stream = ": keepalive\r\n\r\n" + `event: response.created
` + `data: {"response":{"id":"resp_1","model":"revision","usage":{"input_tokens":12,"input_tokens_details":{"cached_tokens":8}}}}

data: {"type":"response.output_text.delta","delta":""}

data: {"type":"response.reasoning_summary_text.delta","delta":"private-"}

data: {"type":"response.reasoning_text.delta","delta":"live"}

data: {"type":"response.output_text.delta","output_index":1,"delta":"<thi"}

data: {"type":"response.output_text.delta","output_index":1,"delta":"nk>hidden</think>ok"}

data: {"type":"response.output_text.done","output_index":1,"text":"<think>hidden</think>ok"}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_1","status":"completed",
data: "output":[` + responsesPrivateItem + `,{"type":"message","content":[{"type":"output_text","text":"<think>hidden</think>ok!"}]}],"usage":{"output_tokens":9,"output_tokens_details":{"reasoning_tokens":4},"total_tokens":21}}}`
	var text, thought, display strings.Builder
	c := wireResponsesClient(t, true)
	out, err := c.readResponses(strings.NewReader(stream), protocol.ProviderRequest{OnDelta: func(d protocol.StreamDelta) {
		if (d.Text == "") == (d.Thought == "") {
			t.Fatal("empty or mixed-channel delta")
		}
		text.WriteString(d.Text)
		thought.WriteString(d.Thought)
		if !d.LiveOnly {
			display.WriteString(d.Thought)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if display.String() != "private-" {
		t.Fatal("only the summary delta may enter display history")
	}
	if text.String() != "ok!" || out.Message.Content != "ok!" || out.FinishReason != "stop" || thought.String() != "private-livehidden" ||
		!slices.Contains(out.Meta.Diagnostics, protocol.DiagnosticEOFWithoutTrailingBlankLine) || out.Echo.IsZero() ||
		out.Usage.TotalTokens != 21 || out.Usage.InputUsage.Read.Tokens != 8 || out.Usage.OutputUsage.Reasoning.Tokens != 4 {
		t.Fatal("deltas duplicated, private text escaped, or terminal accounting lost")
	}
	if raw, err := json.Marshal(out); err != nil || containsAny(string(raw), []string{"hidden", "private", "resp_1"}) {
		t.Fatal("private stream state escaped")
	}
}

func TestResponsesStreamEventOnlyOutput(t *testing.T) {
	const events = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_private","summary":[]}}

data: {"type":"response.output_item.done","output_index":0,"item":` + responsesPrivateItem + `}

data: {"type":"response.output_text.delta","output_index":1,"content_index":0,"delta":"using "}

data: {"type":"response.output_text.delta","output_index":1,"content_index":1,"delta":"tools"}

data: {"type":"response.output_text.done","output_index":1,"content_index":1,"text":"tools"}

data: {"type":"response.output_item.added","output_index":3,"item":{"type":"function_call","name":"second","call_id":"call_b","id":"fc_b","arguments":""}}

data: {"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","name":"first","call_id":"call_a","id":"fc_a","arguments":"","status":"in_progress"}}

data: {"type":"response.function_call_arguments.delta","output_index":2,"item_id":"fc_a","delta":"{\"n\":"}

data: {"type":"response.function_call_arguments.delta","output_index":3,"item_id":"fc_b","delta":"{}"}

data: {"type":"response.function_call_arguments.delta","output_index":2,"item_id":"fc_a","delta":"42}"}

data: {"type":"response.function_call_arguments.done","output_index":2,"item_id":"fc_a","arguments":"{\"n\":42}"}

data: {"type":"response.output_item.done","output_index":3,"item":{"type":"function_call","name":"second","call_id":"call_b","id":"fc_b","arguments":"{}","status":"completed"}}

data: {"type":"response.completed","response":{"output":[],"usage":{"input_tokens":10,"output_tokens":4,"total_tokens":14}}}

data: [DONE]

`
	var text strings.Builder
	got, err := wireResponsesClient(t, true).readResponses(strings.NewReader(events), protocol.ProviderRequest{OnDelta: func(d protocol.StreamDelta) { text.WriteString(d.Text) }})
	if err != nil {
		t.Fatal(err)
	}
	calls := got.Message.ToolCalls
	if text.String() != "using tools" || got.Message.Content != text.String() || len(calls) != 2 || calls[0].ID != "call_a" || calls[0].Name != "first" ||
		string(calls[0].Arguments) != `{"n":42}` || calls[1].ID != "call_b" || string(calls[1].Arguments) != `{}` || got.Usage.TotalTokens != 14 ||
		!strings.Contains(string(got.Echo.Data()), responsesPrivateItem) {
		t.Fatal("gateway event-only output was lost, reordered or duplicated")
	}
}

func TestResponsesWireOutputLimitNeverDispatchesPartialBatch(t *testing.T) {
	const doc = `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","content":[{"type":"output_text","text":"partial"}]},{"type":"function_call","status":"incomplete","name":"write","call_id":"a","arguments":"{}"},{"type":"function_call","name":"write","call_id":"b","arguments":"{"}],"usage":{"output_tokens":42}}`
	for _, stream := range []bool{true, false} {
		payload := doc
		if stream {
			payload = `data: {"type":"response.incomplete","response":` + doc + "}\n\n"
		}
		out, err := wireResponsesClient(t, stream).readResponses(strings.NewReader(payload), protocol.ProviderRequest{})
		if err != nil || out.FinishReason != protocol.FinishLength || out.Message.Content != "partial" || len(out.Message.ToolCalls) != 0 || out.Usage.CompletionTokens != 42 {
			t.Fatalf("stream=%v: token cut lost or partial call eligible for execution: %v", stream, err)
		}
	}
}

func TestResponsesWireFailureBoundaries(t *testing.T) {
	const partial = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"speculative\"}\n\n"
	for _, tc := range []struct {
		name    string
		stream  bool
		payload string
		class   protocol.ErrorClass
		reason  protocol.Reason
	}{
		{"error", true, `event: error
data: {"type":"error","code":"rate_limit_exceeded","message":"private-body"}`, protocol.ClassAvailability, protocol.ReasonRateLimited},
		{"failed", true, `data: {"type":"response.failed","response":{"error":{"code":"invalid_api_key","message":"private-body"}}}`, protocol.ClassAuth, ""},
		{"interrupted", true, `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"private-body"}}}`, protocol.ClassAvailability, protocol.ReasonStreamIncomplete},
		{"cut", true, `data: [DONE]`, protocol.ClassAvailability, protocol.ReasonStreamIncomplete},
		{"bad json", true, "data: {private-body\n\n", protocol.ClassAvailability, protocol.ReasonMalformedResponse},
		{"id changed", true, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"private-body\"}}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"other\"}}", protocol.ClassAvailability, protocol.ReasonMalformedResponse},
		{"bad index", true, `data: {"type":"response.function_call_arguments.delta","output_index":-1,"delta":"private-body"}`, protocol.ClassAvailability, protocol.ReasonMalformedResponse},
		{"capacity", false, `{"status":"failed","error":{"code":"context_length_exceeded","message":"private-body"}}`, protocol.ClassCapacity, ""},
		{"malformed document", false, `{"status":"completed","output":123,"msg":"private-body"}`, protocol.ClassAvailability, protocol.ReasonMalformedResponse},
		{"in progress", false, `{"status":"in_progress","output":[{"type":"function_call","call_id":"c","name":"write","arguments":"{}"}]}`, protocol.ClassAvailability, protocol.ReasonMalformedResponse},
		{"withheld", false, `{"status":"incomplete","incomplete_details":{"reason":"content_filter"}}`, protocol.ClassBadRequest, ""},
		{"nameless", false, `{"status":"completed","output":[{"type":"function_call","call_id":"a","arguments":"private-body"}]}`, protocol.ClassAvailability, protocol.ReasonMalformedResponse},
		{"duplicate call", false, `{"output":[{"type":"function_call","call_id":"a","name":"x"},{"type":"function_call","call_id":"a","name":"y"}]}`, protocol.ClassAvailability, protocol.ReasonMalformedResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := tc.payload
			if tc.stream {
				payload = partial + payload
			}
			got, err := wireResponsesClient(t, tc.stream).readResponses(strings.NewReader(payload), protocol.ProviderRequest{})
			if err == nil || got.Message.Content != "" || len(got.Message.ToolCalls) != 0 || !got.Echo.IsZero() {
				t.Fatal("failed response released output")
			}
			pe := classify(t.Context(), err)
			if pe.Class != tc.class || pe.Reason != tc.reason || tc.stream && pe.ObservedOutputTokensEstimate == 0 {
				t.Fatalf("classification=%s/%s observed=%d", pe.Class, pe.Reason, pe.ObservedOutputTokensEstimate)
			}
			for e := error(pe); e != nil; e = errors.Unwrap(e) {
				if containsAny(e.Error(), []string{"private-body", "speculative"}) {
					t.Fatal("unsafe provider error")
				}
			}
		})
	}
	for _, stream := range []bool{false, true} {
		c := wireResponsesClient(t, stream)
		c.maxResponseBytes = 16
		if _, err := c.readResponses(strings.NewReader(strings.Repeat(" ", 17)), protocol.ProviderRequest{}); err == nil || classify(t.Context(), err).Reason != protocol.ReasonMalformedResponse {
			t.Fatalf("response limit ignored for stream=%v", stream)
		}
	}
}
