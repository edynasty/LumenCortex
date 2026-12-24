package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func serveReply(t *testing.T, body []byte, echo string) protocol.ProviderResponse {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL, Model: "m", ReasoningEcho: echo, DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Complete(context.Background(), protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "q"}}, Tools: []protocol.ToolSpec{{Name: "bash", Parameters: map[string]any{"type": "object"}}}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Reasoning a gateway leaves at the head of a tool-call step's text is reasoning, not text.
func TestLeakedReasoningMovesToTheEcho(t *testing.T) {
	const open, shut = "<thinking>", "</thinking>"
	const open2, shut2 = "<think>", "</think>"
	for name, tc := range map[string]struct {
		content, reasoning string
		calls              bool
		wantText, wantEcho string
	}{
		"closed":               {open + "plan" + shut, "", true, "", "plan"},
		"closed twice":         {open + "plan" + shut + shut, "", true, "", "plan"},
		"unclosed":             {open + "plan", "", true, "", "plan"},
		"damaged opening tag":  {"<thinkingplan", "", true, "", "plan"},
		"short form":           {"<think>plan</think>", "", true, "", "plan"},
		"beside reasoning":     {open + "plan" + shut, "R", true, "", "R\nplan"},
		"text after it":        {open + "plan" + shut + "\nRunning it.", "", true, "Running it.", "plan"},
		"two blocks":           {open + "plan" + shut + "\n" + open + "more" + shut + "Go.", "", true, "Go.", "plan\nmore"},
		"mixed forms":          {"<think>plan</think>" + open + "more" + shut, "", true, "", "planmore"},
		"reopened, unclosed":   {open + "plan" + shut + "Go." + open + "more", "", true, "Go.", "planmore"},
		"text between blocks":  {open + "plan" + shut + "Go." + open + "more" + shut, "", true, "", "planGo.more"},
		"nested, closed":       {open + "A" + open2 + "B" + shut2 + "C" + shut + "Go.", "", true, "Go.", "ABC"},
		"outer unclosed":       {open + "A" + open2 + "B" + shut2 + "OUTER", "", true, "", "ABOUTER"},
		"outer unclosed 2":     {open2 + "A" + open + "B" + shut + "OUTER", "", true, "", "ABOUTER"},
		"same name nested":     {open + "A" + open + "B" + shut + "OUTER", "", true, "", "ABOUTER"},
		"mismatched":           {open + "A" + shut2 + "B", "", true, "", "AB"},
		"crossed":              {open + "A" + open2 + "B" + shut + "C" + shut2 + "D", "", true, "", "ABCD"},
		"second unclosed":      {open + "A" + shut + open + "B" + open2 + "C" + shut2 + "OUTER", "", true, "", "ABCOUTER"},
		"reopened, crossed":    {open + "A" + shut + "Go." + open + "B" + shut2 + "C", "", true, "", "AGo.BC"},
		"surplus closing tag":  {open + "A" + shut + "B" + shut + "C", "", true, "", "ABC"},
		"damaged closing tag":  {open + "A</thinking B", "", true, "", "A B"},
		"damaged and nested":   {"<thinkingA" + open2 + "B" + shut2 + "OUTER", "", true, "", "ABOUTER"},
		"damaged closing 2":    {open2 + "A</think" + "\nHIDDEN" + shut2 + "B", "", true, "", "A\nHIDDENB"},
		"damaged, short":       {open2 + "A" + "<think" + "\nB" + shut2 + "OUTER", "", true, "", "A\nBOUTER"},
		"damaged, reopened":    {open2 + "A" + shut2 + "Go." + "<think" + "\nHIDDEN", "", true, "Go.", "A\nHIDDEN"},
		"damaged, first":       {"<think" + "\nA", "", true, "", "\nA"},
		"format prefix":        {" \ufeff\u200b\t<THINK>A</Think>Go.", "R", true, "Go.", "R\nA"},
		"folded nested":        {open + "A<Think>B" + shut + "C", "", true, "", "ABC"},
		"folded damaged":       {open + "A</THINKING\nB" + shut + "C", "", true, "", "A\nBC"},
		"ordinary tool text":   {"Try <THINK> in a sample.", "", true, "Try <THINK> in a sample.", ""},
		"ordinary deliverable": {"\ufeff<THINK>sample", "", false, "\ufeff<THINK>sample", ""},
		"inside the text":      {"Use the " + open + " tag.", "R", true, "Use the " + open + " tag.", "R"},
		"final answer":         {open + "plan" + shut + "answer", "R", false, open + "plan" + shut + "answer", "R"},
	} {
		msg := map[string]any{"role": "assistant", "content": tc.content}
		finish := "stop"
		if tc.reasoning != "" {
			msg["reasoning_content"] = tc.reasoning
		}
		if tc.calls {
			finish = "tool_calls"
			msg["tool_calls"] = []any{map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "bash", "arguments": "{}"}}}
		}
		body, _ := json.Marshal(map[string]any{"id": "r", "model": "m", "choices": []any{map[string]any{"message": msg, "finish_reason": finish}}, "usage": map[string]any{"prompt_tokens": 9, "completion_tokens": 7, "total_tokens": 16}})
		out := serveReply(t, body, "reasoning_content")
		if out.Message.Content != tc.wantText || string(out.Echo.Data()) != tc.wantEcho || out.Usage.CompletionTokens != 7 {
			t.Errorf("%s: text=%q echo=%q usage=%+v", name, out.Message.Content, out.Echo.Data(), out.Usage)
		}
		// The code counts the relocated steps and says nothing about their text.
		if moved := tc.calls && tc.wantText != tc.content; slices.Contains(out.Meta.Diagnostics, protocol.DiagnosticPrefixThinkingCandidate) != moved || len(out.Meta.Diagnostics) > 2 {
			t.Errorf("%s: diagnostics %q, want the candidate code=%v", name, out.Meta.Diagnostics, moved)
		}
		if none := serveReply(t, body, ""); none.Message.Content != tc.wantText || !none.Echo.IsZero() {
			t.Errorf("%s without echo: text=%q echo=%q", name, none.Message.Content, none.Echo.Data())
		}
	}
}
