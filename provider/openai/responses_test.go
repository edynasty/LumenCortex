package openai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func wireResponsesClient(t *testing.T, stream bool) *Client {
	t.Helper()
	c, err := New(Config{Responses: true, Endpoint: "https://example.invalid/v1/responses", Model: "model-a", DisableStreaming: !stream})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const responsesPrivateItem = `{"type":"reasoning","id":"rs_private","encrypted_content":"opaque-private","summary":[{"type":"summary_text","text":"summary-private"}],"future":{"n":9007199254740993}}`

func TestResponsesWireReplay(t *testing.T) {
	const doc = `{"id":"resp_private","status":"completed","model":"revision","output":[` + responsesPrivateItem + `,
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"one"}]},
		{"type":"function_call","id":"fc_1","call_id":"a","name":"read","arguments":"{\"n\":1}"},
		{"type":"reasoning","id":"rs_second","summary":[]},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"two"}]},
		{"type":"function_call","id":"fc_2","call_id":"b","name":"read","arguments":"{}"}],
		"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":64},"output_tokens":12,"output_tokens_details":{"reasoning_tokens":5},"total_tokens":112}}`
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			c := wireResponsesClient(t, stream)
			body := doc
			if stream {
				body = "event: response.completed\ndata: {\"response\":" + strings.ReplaceAll(doc, "\n", "") + "}\n\n"
			}
			got, err := c.readResponses(strings.NewReader(body), protocol.ProviderRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if got.FinishReason != "tool_calls" || got.Message.Content != "onetwo" || len(got.Message.ToolCalls) != 2 ||
				got.Message.ToolCalls[0].ID != "a" || got.Message.ToolCalls[1].ID != "b" || string(got.Message.ToolCalls[0].Arguments) != `{"n":1}` || got.Echo.Tokens() <= 0 {
				t.Fatal("lost text, call_id, arguments, or reasoning state")
			}
			if got.Usage.TotalTokens != 112 || got.Usage.InputUsage.Read.Tokens != 64 || got.Usage.InputUsage.Ordinary.Tokens != 36 ||
				got.Usage.OutputUsage.Reasoning.Tokens != 5 || got.Meta.Model != "revision" || got.Meta.ResponseIDSHA256 != hashResponseID("resp_private") {
				t.Fatal("wrong inclusive usage or provenance")
			}
			req := protocol.ProviderRequest{Messages: []protocol.Message{
				{Role: "user", Content: "go"}, got.Message, {Role: "tool", ToolCallID: "a"}, {Role: "tool", ToolCallID: "b", Content: "ok"},
			}, Echo: []protocol.Echo{got.Echo, got.Echo, got.Echo, {}}}
			for _, v := range []any{got, got.Message, req} {
				raw, err := json.Marshal(v)
				if err != nil || containsAny(string(raw)+fmt.Sprintf("%#v", v), []string{"rs_private", "summary-private", "opaque-private", "resp_private", "rs_second"}) {
					t.Fatal("private wire state leaked to a transcript or diagnostic")
				}
			}
			raw, err := c.marshalResponses(req, cacheFields{})
			if err != nil {
				t.Fatal(err)
			}
			var sent struct{ Input []json.RawMessage }
			if json.Unmarshal(raw, &sent) != nil || len(sent.Input) != 9 || string(sent.Input[1]) != responsesPrivateItem ||
				!bytes.Contains(sent.Input[2], []byte(`"text":"one"`)) || !bytes.Contains(sent.Input[3], []byte(`"call_id":"a"`)) ||
				!bytes.Contains(sent.Input[4], []byte(`"rs_second"`)) || !bytes.Contains(sent.Input[5], []byte(`"text":"two"`)) ||
				!bytes.Contains(sent.Input[6], []byte(`"call_id":"b"`)) || !bytes.Contains(sent.Input[7], []byte(`"output":""`)) ||
				!bytes.Contains(sent.Input[8], []byte(`"output":"ok"`)) {
				t.Fatal("reasoning items were changed, reordered, or sent on a non-assistant row")
			}
			// The runtime keeps only a prefix of a parallel batch at its step limit.
			limited := req
			limited.Messages = slices.Clone(req.Messages[:3])
			limited.Messages[1].ToolCalls = limited.Messages[1].ToolCalls[:1]
			raw, err = c.marshalResponses(limited, cacheFields{})
			if err != nil || bytes.Contains(raw, []byte(`"call_id":"b"`)) || !bytes.Contains(raw, []byte(`"call_id":"a"`)) {
				t.Fatal("echo resurrected a deferred call or broke its sibling")
			}
			other := *c
			other.model = "model-b"
			raw, err = other.marshalResponses(req, cacheFields{})
			if err != nil || bytes.Contains(raw, []byte("rs_private")) {
				t.Fatal("reasoning crossed models")
			}
			req.Messages = append(req.Messages, protocol.Message{Role: "user", Origin: protocol.OriginDeadline, Content: "finish soon"})
			raw, err = c.marshalResponses(req, cacheFields{})
			if err != nil || !bytes.Contains(raw, []byte("rs_private")) {
				t.Fatal("runtime notice interrupted same-turn reasoning")
			}
			req.Messages = append(req.Messages, protocol.Message{Role: "user", Content: "new turn"})
			raw, err = c.marshalResponses(req, cacheFields{})
			if err != nil || bytes.Contains(raw, []byte("rs_private")) {
				t.Fatal("reasoning crossed a turn boundary")
			}
		})
	}
}

func TestResponsesWireStablePrefixAndImages(t *testing.T) {
	const tool = "mcp__browser__capture"
	png := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
	c := wireResponsesClient(t, true)
	temp := 0.0
	req := protocol.ProviderRequest{
		Messages: []protocol.Message{
			{Role: "system", Content: "prefix"}, {Role: "user", Content: "see", Images: []protocol.Image{png}}, {Role: "system", Content: "later"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "x", Name: tool}, {ID: "y", Name: "read_file", Arguments: json.RawMessage(`"broken"`)}}},
			{Role: "tool", Name: tool, ToolCallID: "x", Content: "capture", Images: []protocol.Image{png}}, {Role: "tool", Name: "read_file", ToolCallID: "y", Content: "file", Images: []protocol.Image{png}},
		}, Tools: []protocol.ToolSpec{{Name: tool, Description: "capture", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}},
		ToolChoice: "required", Temperature: &temp, MaxTokens: 1234, ReasoningEffort: "xhigh",
	}
	cache := cacheFields{PromptCacheKey: "pc_test", PromptCacheRetention: "24h"}
	first, err := c.marshalResponses(req, cache)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.marshalResponses(req, cache)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatal("repeated requests drifted")
	}
	for _, fragment := range []string{`"store":false`, `"stream":true`, `"tool_choice":"required"`, `"temperature":0`, `"max_output_tokens":1234`,
		`"reasoning":{"effort":"xhigh"}`, `"include":["reasoning.encrypted_content"]`, `"prompt_cache_key":"pc_test"`, `"prompt_cache_retention":"24h"`,
		`"type":"function","name":"` + tool + `"`, `"strict":false`, `"arguments":"broken"`} {
		if !bytes.Contains(first, []byte(fragment)) {
			t.Fatalf("missing request field %s", fragment)
		}
	}
	var sent struct {
		Input []struct {
			Type, Role, Output string
			Content            []responsesPart
		}
	}
	if json.Unmarshal(first, &sent) != nil || len(sent.Input) != 8 {
		t.Fatal("invalid input projection")
	}
	i := sent.Input
	if i[0].Role != "developer" || i[0].Content[0].Text != "prefix" || i[1].Role != "user" || i[1].Content[0].Type != "input_text" ||
		i[1].Content[1].Type != "input_image" || i[1].Content[1].ImageURL != "data:image/png;base64,"+png.Data || i[2].Role != "developer" || i[2].Content[0].Text != "later" ||
		i[3].Type != "function_call" || i[4].Type != "function_call" || i[5].Type != "function_call_output" || i[5].Output != "capture" || i[6].Output != "file" ||
		i[7].Role != "user" || len(i[7].Content) != 4 || !strings.Contains(i[7].Content[0].Text, `toolCallId="x"`) || i[7].Content[1] != i[1].Content[1] ||
		!strings.Contains(i[7].Content[2].Text, `read_file images, toolCallId="y"`) || i[7].Content[3] != i[1].Content[1] {
		t.Fatal("system prefix moved, image lost, or tool results split")
	}
	req.ReasoningEffort = ""
	plain, err := c.marshalResponses(req, cacheFields{})
	if err != nil || containsAny(string(plain), []string{`"reasoning":`, `"reasoning_effort":`, `"prompt_cache_key":`, `"messages":`, `"stream_options":`, `"max_tokens":`}) {
		t.Fatal("implicit effort or Chat field sent")
	}
	req.Messages[4].ToolCallID = "unpaired"
	if _, err := c.marshalResponses(req, cacheFields{}); err == nil || strings.Contains(err.Error(), png.Data) {
		t.Fatal("unpaired MCP image admitted or exposed")
	}
}
