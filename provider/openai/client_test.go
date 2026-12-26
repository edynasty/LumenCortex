package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// There is no default URL: a client without an endpoint or baseURL is refused at construction, so
// its key and the transcript can never reach a host nobody configured.
func TestNewRequiresEndpointOrBaseURL(t *testing.T) {
	for name, cfg := range map[string]Config{
		"empty":      {Model: "m", APIKey: "sk-secret"},
		"blank":      {Model: "m", APIKey: "sk-secret", BaseURL: "  /", Endpoint: " "},
		"only-trail": {Model: "m", APIKey: "sk-secret", BaseURL: "///"},
	} {
		client, err := New(cfg)
		if !errors.Is(err, ErrNoEndpoint) || client != nil {
			t.Fatalf("%s: client=%v err=%v", name, client, err)
		}
		if strings.Contains(err.Error(), "sk-secret") {
			t.Fatalf("%s: error leaks the key: %v", name, err)
		}
	}
	for name, cfg := range map[string]Config{
		"baseURL":  {Model: "m", BaseURL: "http://127.0.0.1:1/v1"},
		"endpoint": {Model: "m", Endpoint: "http://127.0.0.1:1/x"},
	} {
		if _, err := New(cfg); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestStreamingToolCallAssembly(t *testing.T) {
	var sawAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request["model"] != "deepseek-test" || request["stream"] != true {
			t.Fatalf("request=%#v", request)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"she","arguments":"{\"command\":\""}}]},"finish_reason":null}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"ll","arguments":"go test ./...\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":7,"total_tokens":19}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client, err := New(Config{Endpoint: server.URL, APIKey: "secret", Model: "deepseek-test"})
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Complete(context.Background(), protocol.ProviderRequest{
		Messages:   []protocol.Message{{Role: "user", Content: "fix it"}},
		Tools:      []protocol.ToolSpec{{Name: "shell", Parameters: map[string]any{"type": "object"}}},
		ToolChoice: "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sawAuth != "Bearer secret" {
		t.Fatalf("auth=%q", sawAuth)
	}
	if len(response.Message.ToolCalls) != 1 {
		t.Fatalf("tool calls=%#v", response.Message.ToolCalls)
	}
	call := response.Message.ToolCalls[0]
	if call.Name != "shell" || string(call.Arguments) != `{"command":"go test ./..."}` {
		t.Fatalf("call=%#v", call)
	}
	if response.Usage.TotalTokens != 19 || response.FinishReason != "tool_calls" {
		t.Fatalf("response=%#v", response)
	}
}

func TestNonStreamingResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
	}))
	defer server.Close()

	client, err := New(Config{Endpoint: server.URL, Model: "test", DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Complete(context.Background(), protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if response.Message.Content != "done" || response.Usage.TotalTokens != 4 {
		t.Fatalf("response=%#v", response)
	}
}

func TestResponseBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, strings.Repeat("x", 2048))
	}))
	defer server.Close()

	client, err := New(Config{Endpoint: server.URL, Model: "test", DisableStreaming: true, MaxResponseBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Complete(context.Background(), protocol.ProviderRequest{})
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("err=%v", err)
	}
}

func mustRequest(t *testing.T, req protocol.ProviderRequest, stream bool, format, echo string) chatRequest {
	t.Helper()
	wire, err := requestFromProtocol("m", req, stream, format, echo)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestReasoningWireFormats(t *testing.T) {
	object := mustRequest(t, protocol.ProviderRequest{ReasoningEffort: "high"}, false, "reasoning-object", "")
	if object.Reasoning == nil || object.Reasoning.Effort != "high" || object.ReasoningEffort != "" {
		t.Fatalf("reasoning-object=%#v", object)
	}

	// reasoning-effort sends each concrete level verbatim. none is omitted, not an off signal; an unknown level
	// is not encoded at all.
	for effort, want := range map[string]string{"minimal": "minimal", "high": "high", "xhigh": "xhigh", "max": "max", "none": "", "ultra": ""} {
		got := mustRequest(t, protocol.ProviderRequest{ReasoningEffort: effort}, false, "reasoning-effort", "")
		if got.ReasoningEffort != want || got.Reasoning != nil {
			t.Fatalf("reasoning-effort %s=%#v, want %q", effort, got, want)
		}
	}

	deepseek := mustRequest(t, protocol.ProviderRequest{ReasoningEffort: "none"}, false, "deepseek", "")
	if deepseek.ReasoningEffort != "none" || deepseek.Thinking == nil || deepseek.Thinking.Type != "disabled" {
		t.Fatalf("deepseek none=%#v", deepseek)
	}
	// DeepSeek carries low, high and max verbatim. The aliases minimal, medium and xhigh are not encoded at all.
	for effort, want := range map[string]string{"low": "low", "high": "high", "max": "max"} {
		got := mustRequest(t, protocol.ProviderRequest{ReasoningEffort: effort}, false, "deepseek", "")
		if got.ReasoningEffort != want || got.Thinking == nil || got.Thinking.Type != "enabled" {
			t.Fatalf("deepseek %s=%#v, want %q", effort, got, want)
		}
	}
	for _, effort := range []string{"minimal", "medium", "xhigh"} {
		got := mustRequest(t, protocol.ProviderRequest{ReasoningEffort: effort}, false, "deepseek", "")
		if got.ReasoningEffort != "" || got.Thinking != nil {
			t.Fatalf("deepseek alias %s encoded: %#v", effort, got)
		}
	}

	generic := mustRequest(t, protocol.ProviderRequest{ReasoningEffort: "high"}, false, "", "")
	if generic.Reasoning != nil || generic.ReasoningEffort != "" || generic.Thinking != nil {
		t.Fatalf("generic should not inject reasoning fields: %#v", generic)
	}
}

// Stored arguments are a JSON object, a JSON string holding the model's raw text, or
// another JSON value; the wire sends the object and other values as JSON text and the
// string's text unquoted, so the model sees exactly what it sent.
func TestToolCallArgumentsReturnToModelAsText(t *testing.T) {
	history := []protocol.Message{{Role: "assistant", ToolCalls: []protocol.ToolCall{
		{ID: "ok", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`)},
		{ID: "bad", Name: "read_file", Arguments: json.RawMessage(`"{\"path\":"`)},
		{ID: "quoted", Name: "read_file", Arguments: json.RawMessage(`"\"a.go\""`)},
		{ID: "null", Name: "read_file", Arguments: json.RawMessage(`null`)},
		{ID: "empty", Name: "list_dir"},
	}}}
	wire := mustRequest(t, protocol.ProviderRequest{Messages: history}, false, "", "")
	got := map[string]string{}
	for _, call := range wire.Messages[0].ToolCalls {
		got[call.ID] = call.Function.Arguments
	}
	want := map[string]string{"ok": `{"path":"a.go"}`, "bad": `{"path":`, "quoted": `"a.go"`, "null": `null`, "empty": `{}`}
	for id, args := range want {
		if got[id] != args {
			t.Errorf("call %s arguments = %q, want %q", id, got[id], args)
		}
	}
}

// Origin marks rows the runtime wrote to the transcript. It is stored message
// state, never a provider protocol field: neither the request body nor a message in
// it may carry it.
func TestRuntimeRowOriginIsNotSentToTheProvider(t *testing.T) {
	history := []protocol.Message{
		{Role: "user", Content: "goal"},
		{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "shell", Arguments: json.RawMessage(`{}`)}}},
		{Role: "tool", ToolCallID: "c1", Name: "shell", Content: "interrupted", Origin: protocol.OriginToolInterrupted},
		{Role: "user", Content: "blocked", Origin: protocol.OriginCompletionBlocked},
	}
	for _, stream := range []bool{false, true} {
		raw, err := json.Marshal(mustRequest(t, protocol.ProviderRequest{Messages: history}, stream, "", ""))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "origin") || strings.Contains(string(raw), protocol.OriginToolInterrupted) {
			t.Fatalf("stream=%v: origin reached the wire: %s", stream, raw)
		}
	}
}
