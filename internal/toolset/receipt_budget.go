package toolset

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/protocol"
)

// A job read or inspection may already have recorded a disposition. Reduce only
// the returned view, never repeat the read or replace its receipt with an error.
// Limit the largest fields first, measuring the actual escaped result each time.
type receiptPreview struct {
	largest int
	cuts    []func(int)
}

func (p *receiptPreview) fit(view any, tokens int) string {
	for n := p.largest / 2; ; n /= 2 {
		for _, cut := range p.cuts {
			cut(n)
		}
		content := string(textJSON(view))
		if n == 0 || fitsResult(content, tokens) {
			return content // the identities and status alone may exceed the share
		}
	}
}

func (p *receiptPreview) text(obj map[string]any, key string) {
	value, _ := obj[key].(string)
	if value == "" {
		return
	}
	p.largest = max(p.largest, len(value))
	p.cuts = append(p.cuts, func(n int) {
		if len(value) > n {
			obj[key], obj["truncated"] = receiptPrefix(value, n), true
		}
	})
}

// A raw capture may already end mid-rune, so check the retained bytes,
// not just whether the next byte starts a character.
func receiptPrefix(s string, n int) string {
	for i := n - 1; i >= max(0, n-utf8.UTFMax+1); i-- {
		if !utf8.FullRuneInString(s[i:n]) {
			return s[:i]
		}
	}
	return s[:n]
}

func receiptSuffix(s string, n int) string {
	start := len(s) - n
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// Never let a preview decide a workflow condition, change provenance or
// replace the original receipt observed by a post hook.
func splitReceipt[T string | []byte](ctx context.Context, original T, preview string) string {
	if b, ok := ctx.Value(resultBudgetKey{}).(callBudget); ok && b.preview != nil && b.owner == protocol.ToolCallID(ctx) {
		*b.preview = &preview
		return string(original) // Only a transcript owner needs a full copy of a large MCP result.
	}
	return preview
}

func jobReceipt(ctx context.Context, view map[string]any) string {
	content, tokens := string(textJSON(view)), resultBudget(ctx)
	if fitsResult(content, tokens) {
		return content
	}
	var p receiptPreview
	p.text(view, "command")
	p.text(view, "error")
	if states, ok := view["jobs"].([]map[string]any); ok {
		for _, state := range states {
			p.details(state, "leaseExpiresAt", "leaseRenewals", "leaseEscalated", "recentOutputBytes", "interactivePrompt")
		}
	}
	for _, name := range []string{"stdout", "stderr"} {
		if stream, ok := view[name].(map[string]any); ok {
			p.jobStream(stream)
		}
	}
	return splitReceipt(ctx, content, p.fit(view, tokens))
}

func (p *receiptPreview) jobStream(stream map[string]any) {
	head, tail := stream["head"].(string), stream["tail"].(string)
	kept, omitted := len(head)+len(tail), stream["omitted"].(int64)
	if kept == 0 {
		return
	}
	// streamView merges overlapping captures. On the first cut, recover
	// the suffix from that complete output, never from a partial head.
	if tail == "" && int64(kept) == stream["total"] && omitted == 0 {
		tail = head
	}
	p.largest = max(p.largest, kept)
	p.cuts = append(p.cuts, func(n int) {
		if n >= kept {
			return
		}
		// Match the job reader's 1:3 head/tail split. Jobs have no foreground
		// read_output handles; both the old and new gap count as omitted.
		h := min(len(head), max(n/4, n-len(tail)))
		left, right := receiptPrefix(head, h), receiptSuffix(tail, n-h)
		stream["head"], stream["tail"] = left, right
		stream["omitted"] = omitted + int64(kept-len(left)-len(right))
		stream["truncated"] = true
	})
}

func childReceipt(ctx context.Context, value any) (protocol.ToolResult, error) {
	result, err := jsonResult(value)
	tokens := resultBudget(ctx)
	if err != nil || fitsResult(result.Content, tokens) {
		return result, err
	}
	// The runtime owns the typed wait/tree/plan structs. Only unpack oversized
	// views, preserving exact epochs and generations and leaving the source intact.
	var view any
	dec := json.NewDecoder(strings.NewReader(result.Content))
	dec.UseNumber()
	if err := dec.Decode(&view); err != nil {
		return protocol.ToolResult{}, err
	}
	var p receiptPreview
	p.children(view)
	result.Content = splitReceipt(ctx, result.Content, p.fit(view, tokens))
	return result, nil
}

// resultSessions reads sessionId and withdrawn at every depth. Keep the entire
// tree (or recovery page), the wait envelope, and every completion verdict.
func (p *receiptPreview) children(view any) {
	switch v := view.(type) {
	case []any:
		for _, node := range v {
			p.children(node)
		}
	case map[string]any:
		p.children(v["node"])
		p.children(v["children"])
		p.text(v, "goal")
		p.text(v, "final")
		p.details(v, "usage", "createdAt", "updatedAt", "remainingBudget")
		if runtime, ok := v["runtime"].(map[string]any); ok {
			p.details(runtime, "path", "branch", "base", "head")
		}
		if delivery, ok := v["delivery"].(map[string]any); ok {
			p.details(delivery, "files", "issues", "missing")
		}
		if review, ok := v["review"].(map[string]any); ok {
			p.details(review, "findings")
		}
	}
}

// Opaque values (paths, evidence, usage) must remain whole or be explicitly omitted.
func (p *receiptPreview) details(obj map[string]any, keys ...string) {
	for _, key := range keys {
		value, ok := obj[key]
		if !ok {
			continue
		}
		size := len(textJSON(value))
		p.largest = max(p.largest, size)
		p.cuts = append(p.cuts, func(n int) {
			if size > n {
				delete(obj, key)
				obj["truncated"] = true
			}
		})
	}
}
