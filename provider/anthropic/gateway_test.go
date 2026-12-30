package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestAnthropicCacheAffinityOnWire(t *testing.T) {
	const key = "session-digest"
	for _, tc := range []struct {
		name, policy    string
		raw, disabled   bool
		headers         map[string]string
		claude, session string
		markers         int
	}{
		{"catalog default", "", false, false, nil, key, key, 4},
		{"caller override", "1h", false, false, map[string]string{"x-CLAUDE-code-session-ID": "operator"}, "operator", key, 4},
		{"empty override", "5m", false, false, map[string]string{"x-session-id": ""}, key, "", 4},
		{"disabled", "off", false, false, nil, "", "", 0},
		{"hard cost guard", "1h", false, true, nil, "", "", 0},
		{"raw marker opt-in only", "", true, false, nil, key, key, 0},
		{"explicit header without cache", "off", true, false, map[string]string{"X-Session-Id": "operator"}, "", "operator", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Claude-Code-Session-Id") != tc.claude || r.Header.Get("X-Session-ID") != tc.session {
					t.Error("incorrect session affinity headers")
				}
				raw, err := io.ReadAll(r.Body)
				var wire messagesRequest
				if err != nil || json.Unmarshal(raw, &wire) != nil || bytes.Contains(raw, []byte(key)) {
					t.Error("invalid body or session header copied into JSON")
				} else if n := cacheMarkerCount(&wire); n != tc.markers {
					t.Errorf("sent %d markers, want %d", n, tc.markers)
				} else if n != 0 {
					marker := `"cache_control":{"type":"ephemeral"}`
					if tc.policy == "1h" {
						marker = `"cache_control":{"type":"ephemeral","ttl":"1h"}`
					}
					if bytes.Count(raw, []byte(marker)) != n || len(wire.Messages) != 3 ||
						len(wire.Messages[0].Content) != 2 || !hasCacheControl(wire.Messages[0].Content[1]) ||
						len(wire.Messages[2].Content) != 2 || !hasCacheControl(wire.Messages[2].Content[1]) ||
						!bytes.Contains(wire.System, []byte(marker)) || wire.Tools[0].CacheControl == nil {
						t.Error("expected uniform cache markers at system/tool/image/merged-result tails")
					}
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
			}))
			defer server.Close()
			var c *Client
			var err error
			if tc.raw {
				c, err = New(Config{Model: "m", BaseURL: server.URL, Headers: tc.headers, PromptCache: tc.policy, DisableStreaming: true})
			} else {
				c, err = FromModel(config.ResolvedModel{ModelID: "m", Package: config.PackageAnthropicMessages, BaseURL: server.URL, Headers: tc.headers, PromptCache: tc.policy}, Options{DisableStreaming: true})
			}
			if err != nil {
				t.Fatal(err)
			}
			png := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
			req := protocol.ProviderRequest{CacheAffinity: key, DisablePromptCache: tc.disabled, Tools: []protocol.ToolSpec{{Name: "read"}}, Messages: []protocol.Message{
				{Role: "system", Content: "policy"},
				{Role: "user", Content: "inspect", Images: []protocol.Image{png}},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "a", Name: "read"}, {ID: "b", Name: "read"}}},
				{Role: "tool", ToolCallID: "a", Content: "first"},
				{Role: "tool", ToolCallID: "b", Content: "last"},
			}}
			if _, err = c.Complete(t.Context(), req); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCacheRejectionMatchesOnlyTheSentMarker(t *testing.T) {
	for _, tc := range []struct {
		ttl, field string
		retry      bool
	}{
		{"5m", "cache_control", true},
		{"5m", "cache_control.ttl", false},
		{"5m", "ttl", false},
		{"1h", "ttl", true},
		{"1h", "cache_control.ttl", true},
		{"1h", "tools[0].cache_control", false},
		{"1h", "tools[1].cache_control.ttl", true},
		{"1h", "tools.2.cache_control.ttl", false},
		{"1h", "system.0.cache_control", true},
		{"1h", "system.1.cache_control", false},
		{"1h", "messages.0.content.0.cache_control", false},
		{"1h", "messages.1.content.0.cache_control", false},
		{"1h", "messages.2.content.0.cache_control", true},
		{"5m", "messages[4].content[0].cache_control.ttl", false},
		{"1h", "messages[4].content[0].cache_control.ttl", true},
		{"1h", "messages.99999999999999999999999999.content.0.cache_control", false},
	} {
		t.Run(tc.ttl+"/"+tc.field, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, `{"error":{"type":"invalid_request_error","message":"Unknown field","param":%q}}`, tc.field)
			}))
			defer server.Close()
			c, err := New(Config{Model: "m", BaseURL: server.URL, PromptCache: tc.ttl, APIKey: "k"})
			if err != nil {
				t.Fatal(err)
			}
			req := protocol.ProviderRequest{Tools: []protocol.ToolSpec{{Name: "read"}, {Name: "write"}}, Messages: []protocol.Message{
				{Role: "system", Content: "policy"}, {Role: "user", Content: "start"}, {Role: "assistant", Content: "answer"},
				{Role: "user", Content: "second"}, {Role: "assistant", Content: "answer"}, {Role: "user", Content: "last"},
			}}
			_, err = c.Complete(t.Context(), req)
			pe := providerError(t, err)
			want := protocol.ReasonCacheUnsupported
			if tc.field == "ttl" || strings.HasSuffix(tc.field, ".ttl") {
				want = protocol.ReasonRetentionUnsupported
			}
			if pe.Class != protocol.ClassBadRequest || tc.retry && pe.Reason != want ||
				!tc.retry && (pe.Reason == protocol.ReasonCacheUnsupported || pe.Reason == protocol.ReasonRetentionUnsupported) {
				t.Fatalf("class=%v reason=%v, cache rejection wanted=%t", pe.Class, pe.Reason, tc.retry)
			}
		})
	}
}

func TestGatewayStreamKeepsLateUsageAndCompleteToolInput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": heartbeat\n\nevent: message_start\ndata: {\"message\":{\"usage\":{\"input_tokens\":7}}}\n\n")
		fmt.Fprint(w, sseEvents(
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"read","id":"c1","input":{"path":"main.go"}}}`,
			`{"type":"content_block_delta","index":0}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_delta","index":0,"delta":{}}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
			`{"type":"usage","usage":{"cache_read_input_tokens":37,"output_tokens":2}}`,
			`{"type":"message_stop","usage":{"output_tokens":4}}`,
		))
	}))
	defer server.Close()
	c, err := New(Config{Model: "m", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Complete(t.Context(), request())
	if err != nil {
		t.Fatal(err)
	}
	if out.FinishReason != "tool_calls" || len(out.Message.ToolCalls) != 1 || string(out.Message.ToolCalls[0].Arguments) != `{"path":"main.go"}` {
		t.Fatal("lost complete input supplied in content_block_start")
	}
	if out.Usage.PromptTokens != 44 || out.Usage.CompletionTokens != 4 || out.Usage.TotalTokens != 48 || out.Usage.InputUsage == nil || out.Usage.InputUsage.Read.Known != 1 {
		t.Fatalf("late cache or output counters lost: %+v", out.Usage)
	}
}

func TestGatewayInBandErrorsNeverReturnToolCalls(t *testing.T) {
	const errorJSON = `{"error":{"type":"authentication_error","message":"denied operator-session"}}`
	const toolStart = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"read","id":"c1","input":{"path":"main.go"}}}`
	for _, tc := range []struct {
		name, body string
		json       bool
		class      protocol.ErrorClass
	}{
		{"nonstream error", errorJSON, true, protocol.ClassAuth},
		{"missing response", `{}`, true, protocol.ClassAvailability},
		{"missing type", sseEvents(toolStart, errorJSON, `{"type":"message_stop"}`), false, protocol.ClassAuth},
		{"mixed inputs", sseEvents(toolStart, `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}}`, `{"type":"message_stop"}`), false, protocol.ClassAvailability},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.json {
					w.Header().Set("Content-Type", "application/json")
				}
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			c, err := New(Config{Model: "m", BaseURL: server.URL, DisableStreaming: tc.json, Headers: map[string]string{"X-Session-ID": "operator-session"}})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Complete(t.Context(), request())
			if providerError(t, err).Class != tc.class || len(out.Message.ToolCalls) != 0 || strings.Contains(err.Error(), "operator-session") {
				t.Fatal("incorrect error class, leaked header, or returned tool call")
			}
		})
	}
}

func TestAnthropicRejectsRedirectAndRedactsEndpointErrors(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("request replayed to redirect destination") }))
	defer other.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	caller := &http.Client{}
	c, err := New(Config{Model: "m", BaseURL: source.URL, APIKey: "fixture", HTTPClient: caller, PromptCache: "5m"})
	if err != nil {
		t.Fatal(err)
	}
	req := request()
	req.CacheAffinity = "session-digest"
	_, err = c.Complete(t.Context(), req)
	if providerError(t, err).Status != http.StatusTemporaryRedirect || caller.CheckRedirect != nil {
		t.Fatal("redirect followed or shared HTTP client mutated")
	}
	for _, endpoint := range []string{"http://[invalid/path?key=private-query", "http:///path?key=private-query"} {
		c, err = New(Config{Model: "m", Endpoint: endpoint})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.Complete(t.Context(), req); err == nil || strings.Contains(err.Error(), "private-query") {
			t.Fatal("invalid endpoint accepted or exposed in error")
		}
	}
}
