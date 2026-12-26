package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// The server withholds the next bytes until the callback runs. An adapter
// replaying a completed response cannot satisfy these handshakes.
func TestOpenAILiveSSE(t *testing.T) {
	for _, tc := range []struct {
		name       string
		steps      [][]string
		want       []protocol.StreamDelta
		text, echo string
	}{
		{
			name: "ordinary prefix diverges, inline tag is literal",
			steps: [][]string{
				{`{"reasoning_content":"first"}`},
				{`{"content":" \ufeff"}`, `{"content":"<Th"}`, `{"content":"is"}`},
				{`{"content":">中文"}`},
				{`{"content":" <think>example"}`},
			},
			want: []protocol.StreamDelta{{Thought: "first", LiveOnly: true}, {Text: " \ufeff<This"}, {Text: ">中文"}, {Text: " <think>example"}},
			text: " \ufeff<This>中文 <think>example", echo: "first",
		},
		{
			name: "tagged no-tool final, nested and repeated",
			steps: [][]string{
				{`{"reasoning_content":"native"}`},
				{`{"content":"\u200b \ufeff<Th"}`, `{"content":"INK"}`, `{"content":"ING>甲<Thi"}`},
				{`{"content":"nk>乙</think>丙</THINKING>maybe"}`},
				{`{"content":" <THINK>丁</THINK> 回答 "}`},
			},
			want: []protocol.StreamDelta{{Thought: "native", LiveOnly: true}, {Thought: "甲", LiveOnly: true}, {Thought: "乙丙", LiveOnly: true}, {Thought: "maybe 丁", LiveOnly: true}, {Text: "回答"}},
			text: "回答", echo: "native\n甲乙丙maybe 丁",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ack := make(chan struct{}, 16)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, step := range tc.steps {
					for _, delta := range step {
						fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":%s}]}\n\n", delta)
					}
					w.(http.Flusher).Flush()
					select {
					case <-ack:
					case <-ctx.Done():
						return
					}
				}
				fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			client, err := New(Config{BaseURL: server.URL, Model: "m", ReasoningEcho: echoReasoningContent})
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
			if !slices.Equal(got, tc.want) || out.Message.Content != tc.text || string(out.Echo.Data()) != tc.echo {
				t.Fatalf("deltas=%+v text=%q echo=%q", got, out.Message.Content, out.Echo.Data())
			}
		})
	}
}

func TestLiveTaggedOutputEstimateIsLocal(t *testing.T) {
	const hidden = "private-prefix"
	original := protocol.Message{Role: "assistant", Content: "<think>" + strings.Repeat(hidden, 200) + "</think>ok"}
	out := protocol.ProviderResponse{Message: original, Meta: &protocol.ResponseMeta{}}
	var output streamOutput
	output.settle(&out, "")
	if out.Message.Content != "ok" || !out.Echo.IsZero() || out.ObservedOutputTokensEstimate != window.Estimate(original) || out.Usage != (protocol.Usage{}) {
		t.Fatalf("content=%q estimate=%d usage=%+v", out.Message.Content, out.ObservedOutputTokensEstimate, out.Usage)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var decoded protocol.ProviderResponse
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.ObservedOutputTokensEstimate != 0 || strings.Contains(string(raw), hidden) {
		t.Fatalf("private output or local estimate escaped: %s err=%v", raw, err)
	}
}

func TestLiveReasoningEveryRuneBoundary(t *testing.T) {
	for _, tc := range []struct{ input, text, thought string }{
		{"\u200b\ufeff<THINK>一</THINK>句子<thinking>二</thinking> 好 ", "好", "一句子二"},
		{"<think>一</think>句子<thinking>二  ", "句子", "一二"},
		{"<thinking>一<think>二</think>三</thinking>好", "好", "一二三"},
		{"<think>一</think>句子</think>二", "", "一句子二"},
		{"<thinking一<THINK>二</THINK>三", "", "一二三"},
		{"<think>一</think\n二</think>三", "", "一\n二三"},
		{"<think>甲</think> 一  二 <think\n乙", "一  二", "甲\n乙"},
		{"<think>一</thinking>二", "", "一二"},
		{"\u200b <thi", "\u200b <thi", ""},
		{" \t", " \t", ""},
	} {
		var text, thought strings.Builder
		output := streamOutput{send: func(d protocol.StreamDelta) {
			if !utf8.ValidString(d.Text) || !utf8.ValidString(d.Thought) || (d.Text == "") == (d.Thought == "") {
				t.Fatalf("invalid fragment: %+v", d)
			}
			if d.LiveOnly != (d.Thought != "") {
				t.Fatal("stripped thought was not isolated from display history")
			}
			text.WriteString(d.Text)
			thought.WriteString(d.Thought)
			if !strings.HasPrefix(tc.text, text.String()) || !strings.HasPrefix(tc.thought, thought.String()) {
				t.Fatalf("%q: unsafe fragment %+v", tc.input, d)
			}
		}}
		for i, r := range tc.input {
			output.consume(tc.input[:i+utf8.RuneLen(r)], false)
		}
		out := protocol.ProviderResponse{Message: protocol.Message{Content: tc.input}, Meta: &protocol.ResponseMeta{}}
		output.settle(&out, "")
		if text.String() != tc.text || thought.String() != tc.thought || out.Message.Content != tc.text || !out.Echo.IsZero() {
			t.Errorf("%q: text=%q thought=%q response=%q", tc.input, text.String(), thought.String(), out.Message.Content)
		}
	}
}

func TestOpenAILiveRejectedOrNonStreaming(t *testing.T) {
	const prefix = `data: {"choices":[{"delta":{"content":"<think>partial</think>unsettled"}}]}` + "\n\n"
	for _, tc := range []struct {
		name, body string
		reason     protocol.Reason
	}{
		{"disconnect", prefix, protocol.ReasonStreamIncomplete},
		{"malformed", prefix + `data: {"choices":[{"delta":{"reasoning_content":"invalid","tool_calls":[{"index":-1}]}}]}` + "\n\n", protocol.ReasonMalformedResponse},
		{"json fallback", `{"choices":[{"message":{"role":"assistant","content":"<think>private</think>answer"},"finish_reason":"stop"}]}`, ""},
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
				if err != nil || len(got) != 0 || out.Message.Content != "answer" || !out.Echo.IsZero() {
					t.Fatalf("err=%v deltas=%+v text=%q", err, got, out.Message.Content)
				}
			} else if providerError(t, err).Reason != tc.reason || !slices.Equal(got, []protocol.StreamDelta{{Thought: "partial", LiveOnly: true}}) || out.Message.Content != "" {
				t.Fatalf("err=%v deltas=%+v text=%q", err, got, out.Message.Content)
			}
		})
	}
}
