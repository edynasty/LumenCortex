package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestMCPImagesStayInsideMatchingToolResult(t *testing.T) {
	for _, tool := range []string{"mcp__browser__capture", "read_file"} {
		t.Run(tool, func(t *testing.T) { checkImageToolResult(t, tool) })
	}
}

func checkImageToolResult(t *testing.T, tool string) {
	t.Helper()
	png := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
	req := protocol.ProviderRequest{Messages: []protocol.Message{
		{Role: "user", Content: "inspect"},
		{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "text", Name: "read"}, {ID: "screen", Name: tool}}},
		{Role: "tool", Name: "read", ToolCallID: "text", Content: "title"},
		{Role: "tool", Name: tool, ToolCallID: "screen", Content: "PNG", Images: []protocol.Image{png}},
	}, Echo: []protocol.Echo{{}, protocol.NewEcho(echoThinking, []byte(`[{"type":"redacted_thinking","data":"opaque"}]`), 1)}}
	wire, err := requestFromProtocol("claude-test", req, false, 4096, "")
	if err != nil {
		t.Fatal(err)
	}
	if !markCache(&wire, "1h") || len(wire.Messages) != 3 || wire.Messages[2].Role != "user" || len(wire.Messages[2].Content) != 2 {
		t.Fatal("cache or grouped tool turn lost")
	}
	assistant := wire.Messages[1].Content
	if len(assistant) != 3 || decodeRequest(t, assistant[0])["data"] != "opaque" {
		t.Fatal("assistant echo displaced")
	}
	plain := decodeRequest(t, wire.Messages[2].Content[0])
	if plain["type"] != "tool_result" || plain["tool_use_id"] != "text" || plain["content"] != "title" {
		t.Fatal("changed text-only sibling")
	}
	var screen struct {
		Type    string
		ID      string        `json:"tool_use_id"`
		Cache   *cacheControl `json:"cache_control"`
		Content []json.RawMessage
	}
	if err := json.Unmarshal(wire.Messages[2].Content[1], &screen); err != nil || screen.Type != "tool_result" || screen.ID != "screen" ||
		screen.Cache == nil || screen.Cache.TTL != "1h" || len(screen.Content) != 2 {
		t.Fatalf("invalid nested result: %v", err)
	}
	var img imageBlock
	summary := decodeRequest(t, screen.Content[0])
	if summary["type"] != "text" || summary["text"] != "PNG" || json.Unmarshal(screen.Content[1], &img) != nil ||
		img.Type != "image" || img.Source.Type != "base64" || img.Source.MediaType != png.MIMEType || img.Source.Data != png.Data {
		t.Fatal("expected a text summary followed by the original native image")
	}
}
