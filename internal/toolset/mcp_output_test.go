package toolset

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestMCPImageShareIncludesSourceAndOmitsUnsupportedAttachments(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	const gif = "R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="
	const call = `capture"<&>`
	s := &Set{}
	ctx := protocol.WithToolCallID(t.Context(), call)
	result := func() mcp.CallToolResult {
		return mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "image", MimeType: "image/png", Data: png}}}
	}
	binding := mcp.AgentTool{Name: "mcp__camera__capture"}
	address := protocol.ToolCall{ID: call, Name: binding.Name}
	vision := WithToolImages(ctx, address, protocol.MaxImages)
	full := s.mcpResult(vision, binding, result())
	if !full.OK || len(full.Images) != 1 || full.Images[0].Data != png || !strings.Contains(full.Content, "image/png") || !strings.Contains(full.Content, "1x1") {
		t.Fatal("missing native screenshot or its MIME and dimensions")
	}
	recorded, err := json.Marshal(full)
	if err != nil || strings.Contains(string(recorded), png) {
		t.Fatal("a serialized tool result retained image bytes")
	}
	cost := window.Estimate(protocol.ToolImageMessage(binding.Name, call, full.Images)) + window.Estimate(full.Content)
	if exact := s.mcpResult(WithResultBudget(vision, cost), binding, result()); len(exact.Images) != 1 || exact.Content != full.Content {
		t.Fatal("an exactly fitting labelled image was skipped")
	}
	for name, got := range map[string]protocol.ToolResult{
		"no vision":            s.mcpResult(ctx, binding, result()),
		"zero slots":           s.mcpResult(WithToolImages(ctx, address, 0), binding, result()),
		"too little for label": s.mcpResult(WithResultBudget(vision, cost-1), binding, result()),
		"nested callback":      s.mcpResult(protocol.WithToolCallID(vision, "child"), binding, result()),
		"other tool":           s.mcpResult(vision, mcp.AgentTool{Name: "mcp__other__capture"}, result()),
	} {
		if !got.OK || len(got.Images) != 0 || strings.Contains(got.Content, png) || !strings.Contains(got.Content, "omitted") || !strings.Contains(got.Content, "1x1") {
			t.Errorf("%s: expected a text-only disclosure", name)
		}
	}
	multi := result()
	multi.Content = append(multi.Content, mcp.ToolContent{Type: "image", MimeType: "image/gif", Data: gif})
	one := s.mcpResult(WithToolImages(ctx, address, 1), binding, multi)
	if len(one.Images) != 1 || one.Images[0].Data != png || strings.Contains(one.Content, gif) || !strings.Contains(one.Content, "1 image(s) omitted") {
		t.Fatal("the second image exceeded the group grant or was silently dropped")
	}
	failed := result()
	failed.IsError = true
	bad := s.mcpResult(vision, binding, failed)
	if bad.OK || len(bad.Images) > 0 || strings.Contains(bad.Content, png) || !strings.Contains(bad.Content, "omitted") {
		t.Fatal("tool failure projected a screenshot or lost its disclosure")
	}
}

func TestMCPTruncationKeepsNativeWorkflowFacts(t *testing.T) {
	s := &Set{}
	text := strings.Repeat("a", 60_000)
	for _, budget := range []int{0, 5000, 100_000} {
		var preview *string
		ctx := WithTranscriptBudget(t.Context(), budget, &preview)
		result := s.mcpResult(ctx, mcp.AgentTool{}, mcp.CallToolResult{StructuredContent: map[string]any{"passed": true}, Content: []mcp.ToolContent{{Type: "text", Text: text}}})
		var native mcp.CallToolResult
		if json.Unmarshal([]byte(result.Content), &native) != nil || native.StructuredContent["passed"] != true || len(native.Content) != 1 || native.Content[0].Text != text {
			t.Fatal("workflow saw the display receipt")
		}
		if preview == nil || budget == 0 && *preview != "" || budget > 0 && (!strings.Contains(*preview, `"truncated":true`) || window.Estimate(*preview) > budget) {
			t.Fatalf("missing or unbounded preview for %d", budget)
		}
	}
}

func TestMCPPreviewRespectsTinySharesAndKeepsTextWhenUncut(t *testing.T) {
	s := &Set{}
	ctx := t.Context()
	small := mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "text", Text: "<details>"}}, StructuredContent: map[string]any{"count": 42}}
	want, err := json.Marshal(small)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.mcpResult(ctx, mcp.AgentTool{}, small); !got.OK || got.Content != string(want) {
		t.Fatal("ordinary MCP reply changed")
	}
	large := mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "text", Text: strings.Repeat("中\\\"<&>\n", 12000)}}}
	for _, share := range []int{0, 1, 20, 80, 320, 1600, 12000, 100_000} {
		got := s.mcpResult(WithResultBudget(ctx, share), mcp.AgentTool{}, large)
		if !got.OK || len(got.Content) > 50<<10 || got.Content != "" && (window.Estimate(got.Content) > share || !json.Valid([]byte(got.Content))) || strings.Contains(got.Content, "read_output") {
			t.Fatalf("share %d: invalid view or false paging offer (%d tokens)", share, window.Estimate(got.Content))
		}
		if share >= 80 && !strings.Contains(got.Content, `"truncated":true`) {
			t.Fatalf("share %d: missing truncation disclosure", share)
		}
	}
}
