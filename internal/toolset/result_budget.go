package toolset

import (
	"context"
	"errors"
	"math"

	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type resultBudgetKey struct{}

type callBudget struct {
	owner   string
	tokens  int
	preview **string // nil preview versus an explicitly empty display
}

// WithResultBudget gives a top-level tool its share of a new assistant group's
// content tokens. This is a view limit, not permission to discard receipts or
// to change the source limits. Direct callers retain the native tool limits.
func WithResultBudget(ctx context.Context, tokens int) context.Context {
	return WithTranscriptBudget(ctx, tokens, nil)
}

// WithTranscriptBudget separates the display copy of a receipt from its native
// result. Only the owning synchronous Execute call may populate preview. When
// nil, the caller is the consumer of the view and gets it directly instead.
func WithTranscriptBudget(ctx context.Context, tokens int, preview **string) context.Context {
	return context.WithValue(ctx, resultBudgetKey{}, callBudget{protocol.ToolCallID(ctx), max(0, tokens), preview})
}

func resultBudget(ctx context.Context) int {
	// Eval and Experience callbacks inherit the context but have their own IDs.
	// Their inputs are not transcript rows; the worker's own limits apply.
	if b, ok := ctx.Value(resultBudgetKey{}).(callBudget); ok && b.owner == protocol.ToolCallID(ctx) {
		return b.tokens
	}
	return math.MaxInt
}

// Content is itself a string in protocol.Message. Count the outer escaping too
// (notably HTML, quotes and backslashes). Small views need no second encoding.
func fitsResult(content string, tokens int) bool {
	return window.ReserveTokensForBytes(6*len(content)+2) <= tokens || window.Estimate(content) <= tokens
}

var errResultBudget = errors.New("step result limit; request fewer items or a smaller range")

// Keep only complete rows, including their metadata and any surrounding context.
// Geometric reduction bounds the re-encoding work and never repeats the search.
func lookupRows(ctx context.Context, n int, encode func(int) []byte) (protocol.ToolResult, error) {
	limit := resultBudget(ctx)
	for {
		content := string(encode(n))
		if fitsResult(content, limit) {
			return protocol.ToolResult{OK: true, Content: content}, nil
		}
		if n == 0 {
			return protocol.ToolResult{}, errResultBudget
		}
		n /= 2
	}
}
