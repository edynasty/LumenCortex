package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

type cacheableBlock struct {
	Type         string        `json:"type"`
	Text         string        `json:"text,omitempty"`
	ToolUseID    string        `json:"tool_use_id,omitempty"`
	Content      string        `json:"content,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

func hasCacheControl(raw json.RawMessage) bool {
	var block struct {
		CacheControl json.RawMessage `json:"cache_control"`
	}
	if json.Unmarshal(raw, &block) != nil {
		return false
	}
	return len(block.CacheControl) > 0 && !bytes.Equal(bytes.TrimSpace(block.CacheControl), []byte("null"))
}

func TestStage2CachePolicyMarksOnlyEligibleWireBlocks(t *testing.T) {
	request := protocol.ProviderRequest{
		Messages: []protocol.Message{
			{Role: "system", Content: "system first"},
			{Role: "system", Content: "system last"},
			{Role: "system", Content: ""},
			{Role: "user", Content: "question"},
			{Role: "assistant", Content: "tool call", ToolCalls: []protocol.ToolCall{
				{ID: "call-1", Name: "one"}, {ID: "call-2", Name: "two"},
			}},
			{Role: "tool", ToolCallID: "call-1", Content: "first result"},
			{Role: "tool", ToolCallID: "call-2", Content: "last result"},
			{Role: "assistant", Content: "answer"},
			{Role: "user", Content: "latest"},
		},
		Tools: []protocol.ToolSpec{
			{Name: "first", Parameters: map[string]any{"type": "object"}},
			{Name: "last", Parameters: map[string]any{"type": "object"}},
		},
	}
	before, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := requestFromProtocol("m", request, false, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	opaque := json.RawMessage(`{"type":"thinking","thinking":"opaque","signature":"unchanged"}`)
	wire.Messages[1].Content = append(wire.Messages[1].Content, opaque)
	assistant := make([][]json.RawMessage, 0, 2)
	for _, message := range wire.Messages {
		if message.Role == "assistant" {
			assistant = append(assistant, append([]json.RawMessage(nil), message.Content...))
		}
	}
	if !markCache(&wire, "5m") {
		t.Fatal("eligible wire blocks were not marked")
	}
	after, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("cache projection mutated the protocol request")
	}
	var system []systemBlock
	if err := json.Unmarshal(wire.System, &system); err != nil {
		t.Fatal(err)
	}
	if len(system) != 3 || system[0].Text != "system first" || system[1].Text != "system last" ||
		system[2].Text != "" || system[0].CacheControl != nil ||
		system[1].CacheControl == nil || system[2].CacheControl != nil ||
		system[1].CacheControl.TTL != "" {
		t.Fatalf("system projection=%+v", system)
	}
	if wire.Tools[0].Name != "first" || wire.Tools[0].CacheControl != nil ||
		wire.Tools[1].Name != "last" || wire.Tools[1].CacheControl == nil ||
		wire.Tools[1].CacheControl.TTL != "" {
		t.Fatalf("tool projection=%+v", wire.Tools)
	}
	if len(wire.Messages) != 5 || wire.Messages[0].Content[0] == nil ||
		hasCacheControl(wire.Messages[0].Content[0]) {
		t.Fatalf("older user message or role merge changed: %+v", wire.Messages)
	}
	var result cacheableBlock
	if err := json.Unmarshal(wire.Messages[2].Content[1], &result); err != nil {
		t.Fatal(err)
	}
	if result.Type != "tool_result" || result.ToolUseID != "call-2" ||
		result.Content != "last result" || result.CacheControl == nil {
		t.Fatalf("merged tool result=%+v", result)
	}
	var latest cacheableBlock
	if err := json.Unmarshal(wire.Messages[4].Content[0], &latest); err != nil {
		t.Fatal(err)
	}
	if latest.Type != "text" || latest.Text != "latest" || latest.CacheControl == nil {
		t.Fatalf("latest user text=%+v", latest)
	}
	var firstResult cacheableBlock
	if err := json.Unmarshal(wire.Messages[2].Content[0], &firstResult); err != nil {
		t.Fatal(err)
	}
	if firstResult.ToolUseID != "call-1" || firstResult.CacheControl != nil {
		t.Fatalf("first result=%+v", firstResult)
	}
	var assistantAfter [][]json.RawMessage
	for _, message := range wire.Messages {
		if message.Role == "assistant" {
			assistantAfter = append(assistantAfter, message.Content)
		}
	}
	if !reflect.DeepEqual(assistant, assistantAfter) {
		t.Fatal("assistant or opaque blocks changed")
	}
	if markers := cacheMarkerCount(&wire); markers != 4 {
		t.Fatalf("fixture marker count=%d", markers)
	}
}

func TestCacheBreakpointPrecedesReplaceableToolPage(t *testing.T) {
	var fixed []byte
	for _, page := range [][]string{nil, {"lookup", "fetch"}, {"export"}, nil} {
		req := protocol.ProviderRequest{
			Messages: []protocol.Message{{Role: "system", Content: "policy"}, {Role: "user", Content: "question"},
				{Role: "assistant", Content: "ok"}, {Role: "user", Content: "next"}},
			Tools: []protocol.ToolSpec{{Name: "read"}, {Name: "select"}},
		}
		if len(page) != 0 {
			req.CacheToolPrefix = len(req.Tools)
		}
		for _, name := range page {
			req.Tools = append(req.Tools, protocol.ToolSpec{Name: name})
		}
		wire, err := requestFromProtocol("m", req, false, 0, "")
		if err != nil || !markCache(&wire, "1h") || len(wire.Tools) != len(req.Tools) || cacheMarkerCount(&wire) != 4 {
			t.Fatalf("invalid page %v: %v", page, err)
		}
		prefix, err := json.Marshal(wire.Tools[:2])
		if err != nil || fixed != nil && !bytes.Equal(prefix, fixed) || !wire.sentCacheField("tools.1.cache_control.ttl", "1h") || wire.sentCacheField("tools.2.cache_control", "1h") {
			t.Fatalf("tool cache boundary drifted on page %v", page)
		}
		fixed = prefix
	}
}

func TestStage2CachePolicySingleSystemString(t *testing.T) {
	wire := messagesRequest{
		System:   mustJSON("one system string"),
		Messages: []wireMessage{{Role: "user", Content: []json.RawMessage{mustJSON(textBlock{Type: "text", Text: "first"})}}},
	}
	if !markCache(&wire, "1h") {
		t.Fatal("single system/user request was not marked")
	}
	if markers := cacheMarkerCount(&wire); markers != 2 {
		t.Fatalf("single system/user marker count=%d", markers)
	}
	var system []systemBlock
	if err := json.Unmarshal(wire.System, &system); err != nil {
		t.Fatal(err)
	}
	if len(system) != 1 || system[0].Text != "one system string" ||
		system[0].CacheControl == nil || system[0].CacheControl.TTL != "1h" {
		t.Fatalf("single system block=%+v", system)
	}
}

func TestStage2CachePolicyRebuildsStableMarkersForAppendedToolResult(t *testing.T) {
	base := protocol.ProviderRequest{Messages: []protocol.Message{
		{Role: "user", Content: "question"},
		{Role: "assistant", Content: "prior answer"},
		{Role: "user", Content: "prior user end"},
	}}
	first, err := requestFromProtocol("m", base, false, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if !markCache(&first, "1h") {
		t.Fatal("initial request was not marked")
	}
	var firstPrior cacheableBlock
	if err := json.Unmarshal(first.Messages[2].Content[0], &firstPrior); err != nil {
		t.Fatal(err)
	}
	if firstPrior.CacheControl == nil || firstPrior.CacheControl.TTL != "1h" {
		t.Fatalf("initial user-end block=%+v", firstPrior)
	}

	appended := base
	appended.Messages = append(append([]protocol.Message(nil), base.Messages...),
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "call-3", Name: "write"}}},
		protocol.Message{Role: "tool", ToolCallID: "call-3", Content: "written"})
	second, err := requestFromProtocol("m", appended, false, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if !markCache(&second, "1h") {
		t.Fatal("appended request was not marked")
	}
	if !bytes.Equal(first.Messages[2].Content[0], second.Messages[2].Content[0]) || hasCacheControl(second.Messages[0].Content[0]) {
		t.Fatal("appending a result must preserve the prior breakpoint bytes and retire only the oldest marker")
	}
	var retained, next cacheableBlock
	if err := json.Unmarshal(second.Messages[2].Content[0], &retained); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(second.Messages[4].Content[0], &next); err != nil {
		t.Fatal(err)
	}
	if retained.Text != "prior user end" || retained.CacheControl == nil ||
		retained.CacheControl.TTL != "1h" || next.Type != "tool_result" ||
		next.ToolUseID != "call-3" || next.CacheControl == nil || next.CacheControl.TTL != "1h" {
		t.Fatalf("prior/new markers=%+v/%+v", retained, next)
	}
	if markers := cacheMarkerCount(&second); markers != 2 {
		t.Fatalf("appended request marker count=%d", markers)
	}
}

func TestStage2CachePolicyPreservesFutureUserBlockFields(t *testing.T) {
	raw := json.RawMessage(`{"type":"tool_result","tool_use_id":"call-4","content":"result","future":{"value":1}}`)
	wire := messagesRequest{Messages: []wireMessage{{Role: "user", Content: []json.RawMessage{raw}}}}
	if !markCache(&wire, "1h") {
		t.Fatal("user tool result was not marked")
	}
	want := append(append([]byte(nil), raw[:len(raw)-1]...),
		[]byte(`,"cache_control":{"type":"ephemeral","ttl":"1h"}}`)...)
	if !bytes.Equal(wire.Messages[0].Content[0], want) {
		t.Fatalf("user block changed:\n got %s\nwant %s", wire.Messages[0].Content[0], want)
	}
}

func TestStage2CachePolicyDoesNotCreateMarkersWhenOffOrEmpty(t *testing.T) {
	for _, ttl := range []string{"", "off"} {
		wire := messagesRequest{Messages: []wireMessage{{
			Role: "user", Content: []json.RawMessage{mustJSON(textBlock{Type: "text", Text: "hello"})},
		}}}
		before, _ := json.Marshal(wire)
		if markCache(&wire, ttl) {
			t.Fatalf("TTL %q unexpectedly marked request", ttl)
		}
		after, _ := json.Marshal(wire)
		if !bytes.Equal(before, after) || len(wire.Messages[0].Content) != 1 {
			t.Fatalf("TTL %q changed wire request: %s", ttl, after)
		}
		if markers := cacheMarkerCount(&wire); markers != 0 {
			t.Fatalf("TTL %q marker count=%d", ttl, markers)
		}
	}
}

func cacheMarkerCount(req *messagesRequest) int {
	count := 0
	for _, tool := range req.Tools {
		if tool.CacheControl != nil {
			count++
		}
	}
	var system []systemBlock
	if json.Unmarshal(req.System, &system) == nil {
		for _, block := range system {
			if block.CacheControl != nil {
				count++
			}
		}
	}
	for _, message := range req.Messages {
		if message.Role != "user" {
			continue
		}
		for _, block := range message.Content {
			if hasCacheControl(block) {
				count++
			}
		}
	}
	return count
}

func TestStage2CacheUnsupportedBodyRequiresExactStructuredMessage(t *testing.T) {
	for _, message := range []string{
		"tools.0.cache_control: Extra inputs are not permitted",
		"system.0.cache_control: Extra inputs are not permitted",
		"system.2.cache_control: unknown field",
		"messages.1.content.0.cache_control.ttl: field not supported",
		"Cache_Control is not supported",
		"Unknown field: 'cache_control'",
		"Unrecognized request argument supplied: cache_control.",
		"Parameter `cache_control` is not supported with this model.",
		"messages[0].content[1].cache_control.ttl: Input should be '5m'",
		"system[1].cache_control: Unsupported parameter",
		"Unsupported parameter: 'cache_control.ttl' is not supported with this model.",
		"cache_control.ttl: '1h' is not supported",
		"tools[0].cache_control.ttl: not allowed",
		"cache_control: ttl is not supported",
		"cache_control.ttl: extra fields not permitted",
	} {
		body := fmt.Sprintf(`{"type":"error","error":{"type":"invalid_request_error","message":%q}}`, message)
		if rejectedCacheField([]byte(body)) == "" {
			t.Errorf("did not recognize %q", message)
		}
	}
	for _, body := range []string{
		`{"type":"error","error":{"type":"invalid_request_error","message":"prefix tools.0.cache_control: Extra inputs are not permitted"}}`,
		`{"type":"error","error":{"type":"invalid_request_error","message":"tools.0.cache_control.ttl: invalid value"}}`,
		`{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0.cache_control: too many breakpoints"}}`,
		`{"type":"error","error":{"type":"invalid_request_error","message":"tools.0.input_schema: unknown field"}}`,
		`{"type":"error","error":{"type":"api_error","message":"cache_control is not supported"}}`,
		`{"type":"error","error":{"type":"invalid_request_error","message":"cache_control is not supported; retry"}}`,
		`upstream says cache_control is not supported`,
		`{"error":{"type":"invalid_request_error","message":"Unknown field: cache_control in prompt"}}`,
		`{"error":{"type":"invalid_request_error","param":"model","message":"Unknown parameter: cache_control"}}`,
		`{"error":{"type":"invalid_request_error","message":"Unsupported parameter: cache_control_suffix"}}`,
		`{"error":{"type":"invalid_request_error","message":"messages[0].content[0].text: 'cache_control is not supported'"}}`,
		`{"error":{"type":"invalid_request_error","param":"cache_control","message":"prompt is too long"}}`,
		`{"error":{"type":"invalid_request_error","message":"invalid schema","input":"cache_control is not supported"}}`,
	} {
		if rejectedCacheField([]byte(body)) != "" {
			t.Errorf("incorrectly recognized %s", body)
		}
	}
}

func TestStage2CacheUnsupportedRequiresMarkedHTTP400AndNeverRetriesInAdapter(t *testing.T) {
	const body = `{"type":"error","error":{"type":"invalid_request_error","message":"tools.0.cache_control: Extra inputs are not permitted"}}`
	var hits int
	var bodies []map[string]any
	statuses := []int{http.StatusBadRequest, http.StatusBadRequest, http.StatusTooManyRequests}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := statuses[hits]
		hits++
		var request map[string]any
		_ = json.NewDecoder(r.Body).Decode(&request)
		bodies = append(bodies, request)
		http.Error(w, body, status)
	}))
	defer server.Close()
	client, err := New(Config{Model: "m", BaseURL: server.URL, DisableStreaming: true, PromptCache: "5m"})
	if err != nil {
		t.Fatal(err)
	}
	for i, disabled := range []bool{false, true, false} {
		req := request()
		req.Tools = []protocol.ToolSpec{{Name: "read"}}
		req.DisablePromptCache = disabled
		_, err := client.Complete(context.Background(), req)
		var providerErr *protocol.ProviderError
		wantClass := protocol.ClassBadRequest
		if statuses[i] == http.StatusTooManyRequests {
			wantClass = protocol.ClassAvailability
		}
		if !errors.As(err, &providerErr) || providerErr.Class != wantClass ||
			providerErr.Status != statuses[i] {
			t.Fatalf("disabled=%v error=%v", disabled, err)
		}
		wantReason := protocol.Reason("")
		if statuses[i] == http.StatusTooManyRequests {
			wantReason = protocol.ReasonRateLimited
		} else if !disabled {
			wantReason = protocol.ReasonCacheUnsupported
		}
		if providerErr.Reason != wantReason {
			t.Fatalf("disabled=%v reason=%q, want %q", disabled, providerErr.Reason, wantReason)
		}
	}
	if hits != len(statuses) {
		t.Fatalf("Complete sent %d HTTP requests for %d calls", hits, len(statuses))
	}
	if _, ok := bodies[0]["tools"].([]any)[0].(map[string]any)["cache_control"]; !ok {
		t.Fatal("gateway rejection fixture did not send tools.0.cache_control")
	}
	firstMessages := bodies[0]["messages"].([]any)
	firstContent := firstMessages[0].(map[string]any)["content"].([]any)
	if _, ok := firstContent[0].(map[string]any)["cache_control"]; !ok {
		t.Fatal("enabled cache policy sent no marker")
	}
	secondMessages := bodies[1]["messages"].([]any)
	secondContent := secondMessages[0].(map[string]any)["content"].([]any)
	if _, ok := secondContent[0].(map[string]any)["cache_control"]; ok {
		t.Fatal("DisablePromptCache sent cache markers")
	}
	thirdMessages := bodies[2]["messages"].([]any)
	thirdContent := thirdMessages[0].(map[string]any)["content"].([]any)
	if _, ok := thirdContent[0].(map[string]any)["cache_control"]; !ok {
		t.Fatal("enabled 429 fixture did not send cache markers")
	}
}

func TestStage2CacheDisabledBodyIsByteIdentical(t *testing.T) {
	var received []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{}}`)
	}))
	defer server.Close()
	req := request()
	wire, err := requestFromProtocol("m", req, false, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(Config{Model: "m", BaseURL: server.URL, DisableStreaming: true, PromptCache: "off"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(received, want) {
		t.Fatalf("cache-off body changed:\n got %s\nwant %s", received, want)
	}
}

func TestStage2FromModelCarriesPromptCacheOptIn(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{}}`)
	}))
	defer server.Close()
	client, err := FromModel(config.ResolvedModel{
		Ref: "p/m", ProviderID: "p", Package: config.PackageAnthropicMessages,
		ModelID: "m", BaseURL: server.URL, PromptCache: "1h",
	}, Options{DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.ProviderRequest{Messages: []protocol.Message{
		{Role: "system", Content: "system instructions"},
		{Role: "user", Content: "hello"},
	}}
	if _, err := client.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	system := body["system"].([]any)
	if system[0].(map[string]any)["cache_control"].(map[string]any)["ttl"] != "1h" {
		t.Fatalf("system cache marker=%v", system)
	}
}

func TestStage2CacheTTLValidation(t *testing.T) {
	for input, want := range map[string]string{
		"": "", "off": "", "OFF": "", "5m": "5m", "1h": "1h",
	} {
		client, err := New(Config{Model: "m", BaseURL: "http://localhost", PromptCache: input})
		if err != nil || client.cacheTTL != want {
			t.Errorf("PromptCache=%q cacheTTL=%q err=%v", input, client.cacheTTL, err)
		}
	}
	if _, err := New(Config{Model: "m", BaseURL: "http://localhost", PromptCache: "2h"}); err == nil {
		t.Fatal("unsupported cache TTL accepted")
	}
}

func TestMarkedWireRequestGolden(t *testing.T) {
	const want = `{"model":"m","max_tokens":64,"system":[{"type":"text","text":"policy","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[{"role":"user","content":[{"type":"text","text":"first","cache_control":{"type":"ephemeral","ttl":"1h"}}]},{"role":"assistant","content":[{"type":"text","text":"seen"}]},{"role":"user","content":[{"type":"text","text":"next","cache_control":{"type":"ephemeral","ttl":"1h"}}]}],"tools":[{"name":"read","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"1h"}}]}`
	body := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		body <- string(b)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{}}`)
	}))
	defer srv.Close()
	c, err := New(Config{Model: "m", BaseURL: srv.URL, DisableStreaming: true, PromptCache: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.ProviderRequest{MaxTokens: 64, Messages: []protocol.Message{{Role: "system", Content: "policy"}, {Role: "user", Content: "first"}, {Role: "assistant", Content: "seen"}, {Role: "user", Content: "next"}}, Tools: []protocol.ToolSpec{{Name: "read", Parameters: map[string]any{"type": "object"}}}}
	if _, err := c.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := <-body; got != want {
		t.Fatalf("marked body changed:\n got %s\nwant %s", got, want)
	}
}
