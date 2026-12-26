package toolset

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type mcpImageKey struct{}
type mcpImageGrant struct {
	owner string
	limit int
}

// WithMCPImages permits the current top-level call to use the remaining image
// slots of its group. A nested callback has no image-bearing transcript row.
func WithMCPImages(ctx context.Context, limit int) context.Context {
	return context.WithValue(ctx, mcpImageKey{}, mcpImageGrant{protocol.ToolCallID(ctx), min(protocol.MaxImages, max(0, limit))})
}

// Reserve enough text for the complete paging receipt (including both handles,
// byte counts, error and omission notices) before spending the share on tiles.
const mcpReceiptTokens = 320

func mcpAttachments(ctx context.Context, images []protocol.Image, tokens, reserve int) ([]protocol.Image, int) {
	grant, _ := ctx.Value(mcpImageKey{}).(mcpImageGrant)
	if len(images) == 0 || grant.limit == 0 || grant.owner != protocol.ToolCallID(ctx) {
		return nil, tokens
	}
	// Charge the exact synthetic user message once, including the escaped call
	// id. A large first screenshot must not crowd out a later small one.
	label := window.Estimate(protocol.MCPImageMessage(grant.owner, nil))
	base := window.Estimate(protocol.Message{})
	var selected []protocol.Image
	for i := range images {
		cost := label + window.Estimate(protocol.Message{Images: images[i : i+1]}) - base
		if cost > tokens-reserve {
			continue
		}
		tokens -= cost
		label = 0
		selected = append(selected, images[i])
		if len(selected) == grant.limit {
			break
		}
	}
	return selected, tokens
}

func (s *Set) mcpResult(ctx context.Context, binding mcp.AgentTool, result mcp.CallToolResult) protocol.ToolResult {
	// Sanitize before creating *any* text copy, including errors, hook input,
	// output captures and results consumed directly by nested callbacks.
	images := result.ExtractImages()
	raw, err := json.Marshal(result)
	if err != nil {
		return protocol.ToolResult{Content: mcpErrorContent(ctx, binding, err)}
	}
	out := protocol.ToolResult{OK: !result.IsError}
	tokens := resultBudget(ctx)
	var content, notice string
	if len(raw) <= shell.DefaultInlineBytes {
		content = string(raw)
	}
	if out.OK && len(images) != 0 {
		reserve := mcpReceiptTokens
		if content != "" && len(content) < 3*reserve {
			reserve = min(reserve, window.Estimate(content))
		}
		out.Images, tokens = mcpAttachments(ctx, images, tokens, reserve)
	}
	if n := len(images) - len(out.Images); n > 0 {
		notice = fmt.Sprintf("%d image(s) omitted: vision unavailable or image budget exceeded.", n)
		if result.IsError {
			notice = "Images omitted from failed MCP result."
		}
		if content != "" {
			result.Content = append(result.Content, mcp.ToolContent{Type: "text", Text: notice})
			raw, err = json.Marshal(result)
			if err != nil {
				return protocol.ToolResult{Content: mcpErrorContent(ctx, binding, err)}
			}
			content = string(raw)
		}
	}
	if content != "" && len(raw) <= shell.DefaultInlineBytes && fitsResult(content, tokens) {
		out.Content = content
		return out
	}
	preview := s.mcpPreview(ctx, raw, tokens, result.IsError, notice)
	out.Content = splitReceipt(ctx, raw, preview)
	return out
}

func (s *Set) mcpPreview(ctx context.Context, raw []byte, tokens int, failed bool, notice string) string {
	// Only this host-generated envelope has top-level outputId and read_output
	// fields. Never merge server-supplied structuredContent into the receipt.
	view := map[string]any{"truncated": true, "total": len(raw), "kept": 0}
	if failed {
		view["isError"] = true
	}
	if notice != "" {
		view["imageNotice"] = notice
	}
	owner, offered := ctx.Value(outputReaderKey{}).(string)
	if offered && owner == protocol.ToolCallID(ctx) && s.outputs != nil && tokens >= mcpReceiptTokens &&
		(s.policyAllows(s.tools[ToolReadOutput].spec) || s.RequiresExecApproval(ToolReadOutput) && ctx.Value(withoutExecApprovalKey{}) == nil) {
		capture := s.outputs.Capture()
		_, _ = capture.Writer("mcp").Write(raw)
		handle, kept := capture.Publish("mcp", int64(len(raw)), 0)
		if err := capture.Close(); err != nil {
			s.log.Warn("MCP output was not kept whole", "error", err)
		}
		if handle != "" {
			view["outputId"], view["kept"] = handle, kept
			view[ToolReadOutput] = map[string]any{"handle": handle, "offset": 0}
		}
	}
	// Charge both layers of JSON escaping. Keep the 1:3 split even when the
	// per-call share, not the native byte limit, was what cut this result.
	head := string(raw[:min(shell.DefaultHeadBytes, len(raw))])
	tail := string(raw[max(0, len(raw)-shell.DefaultTailBytes):])
	limit := min(shell.DefaultInlineBytes, len(raw)-1)
	if tokens < limit {
		limit = min(limit, 3*tokens) // even plain ASCII costs at least one token per three bytes
	}
	for n := limit; n > 0; {
		view["head"], view["tail"] = receiptPrefix(head, n/4), receiptSuffix(tail, n-n/4)
		content := string(textJSON(view))
		if excess := len(content) - shell.DefaultInlineBytes; excess > 0 {
			// Include the paging receipt and JSON escaping in the byte budget.
			n = max(n/2, n-excess)
		} else if fitsResult(content, tokens) {
			return content
		} else {
			n /= 2
		}
	}
	delete(view, "head")
	delete(view, "tail")
	if content := string(textJSON(view)); fitsResult(content, tokens) {
		return content
	}
	const cut = `{"truncated":true}`
	if fitsResult(cut, tokens) {
		return cut
	}
	return ""
}
