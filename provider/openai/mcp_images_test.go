package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestEmptyToolContentIsExplicit(t *testing.T) {
	wire := mustRequest(t, protocol.ProviderRequest{Messages: []protocol.Message{
		{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "x", Name: "mcp__s__read"}}},
		{Role: "tool", ToolCallID: "x", Name: "mcp__s__read"},
	}}, false, "", "")
	raw, err := json.Marshal(wire.Messages[1])
	if err != nil || !strings.Contains(string(raw), `"content":""`) {
		t.Fatalf("missing required tool content: %s %v", raw, err)
	}
}

func TestReadFileImageRejectsDuplicateTextReply(t *testing.T) {
	image := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
	req := protocol.ProviderRequest{Messages: []protocol.Message{
		{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "x", Name: "read_file"}}},
		{Role: "tool", ToolCallID: "x", Name: "read_file", Images: []protocol.Image{image}},
		{Role: "tool", ToolCallID: "x", Name: "read_file", Content: "another receipt"},
	}}
	if _, err := requestFromProtocol("test", req, false, "", ""); err == nil || strings.Contains(err.Error(), image.Data) {
		t.Fatalf("ambiguous image group: %v", err)
	}
}

func TestMCPImagesFollowCompleteToolGroup(t *testing.T) {
	const tool = "mcp__browser__capture"
	png := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
	webp := protocol.Image{MIMEType: "image/webp", Data: "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoMAA8AAgA0JaQAA3AA/vv9UAA="}
	req := protocol.ProviderRequest{Messages: []protocol.Message{
		{Role: "user", Content: "compare"},
		{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "before", Name: tool}, {ID: "after", Name: "read_file"}, {ID: "title", Name: "read"}}},
		{Role: "tool", Name: tool, ToolCallID: "before", Content: "PNG", Images: []protocol.Image{png}},
		{Role: "tool", Name: "read_file", ToolCallID: "after", Content: "WebP", Images: []protocol.Image{webp}},
		{Role: "tool", Name: "read", ToolCallID: "title", Content: "title text"},
		{Role: "assistant", Content: "done"},
	}}
	req.Echo = make([]protocol.Echo, len(req.Messages))
	req.Echo[5] = protocol.NewEcho(echoReasoningContent, []byte("opaque"), 1)
	wire := mustRequest(t, req, true, "", echoReasoningContent)
	raw, err := json.Marshal(wire.Messages)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Role    string
		ID      string `json:"tool_call_id"`
		Content json.RawMessage
		Echo    string `json:"reasoning_content"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 7 {
		t.Fatalf("expected one additional wire message: %v", err)
	}
	for i, msg := range req.Messages[2:5] {
		row := rows[2+i]
		var content string
		if row.Role != "tool" || row.ID != msg.ToolCallID || json.Unmarshal(row.Content, &content) != nil || content != msg.Content {
			t.Fatalf("result %d no longer a contiguous text-only reply", i)
		}
	}
	var parts []contentPart
	if rows[5].Role != "user" || json.Unmarshal(rows[5].Content, &parts) != nil || len(parts) != 4 || rows[6].Role != "assistant" || rows[6].Echo != "opaque" {
		t.Fatal("attachments split the group or displaced the following assistant echo")
	}
	for i, img := range []protocol.Image{png, webp} {
		label, part := parts[i*2], parts[i*2+1]
		source := []string{"MCP", "read_file"}[i]
		if label.Type != "text" || !strings.Contains(label.Text, source) || !strings.Contains(label.Text, req.Messages[2+i].ToolCallID) || strings.Contains(label.Text, img.Data) ||
			part.Type != "image_url" || part.ImageURL == nil || part.ImageURL.URL != "data:"+img.MIMEType+";base64,"+img.Data {
			t.Fatalf("incorrect source or attachment at %d", i)
		}
	}
}
