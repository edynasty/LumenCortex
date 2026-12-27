package agent

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Disclosure changes the provider working set, never the underlying grant.
// No remote invocation, server schema or binding is encoded in a selector receipt.
const (
	toolSelectMCP  = "select_mcp"
	mcpInlineTools = 16
	mcpInlineUnits = 4096
	mcpPageSize    = 6
)

func mcpSelector(servers string) protocol.ToolSpec {
	return protocol.ToolSpec{
		Name: toolSelectMCP, Permission: "read",
		Description: "Search permitted MCP tools by server, name or description words. Once per step; replaces the selected page for following steps of this run. Call only tools actually offered. Servers: " + servers,
		Parameters: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"query"},
			"properties": map[string]any{
				"query":  map[string]any{"type": "string", "minLength": 1, "maxLength": 256},
				"offset": map[string]any{"type": "integer", "minimum": 0, "description": "Zero-based match offset; use nextOffset for the next page."},
			},
		},
	}
}

// Only inspect admitted names. The count shortcut avoids serializing the very
// catalogs this is intended to keep out of each candidate projection.
func deferMCP(entries []StepTool) bool {
	n := 0
	for _, t := range entries {
		if t.Included && strings.HasPrefix(t.Spec.Name, "mcp__") {
			n++
			if n > mcpInlineTools {
				return true
			}
		}
	}
	if n == 0 {
		return false
	}
	cost := 0
	for _, t := range entries {
		if t.Included && strings.HasPrefix(t.Spec.Name, "mcp__") {
			cost += window.Estimate(t.presentationSpec())
			if cost > mcpInlineUnits {
				return true
			}
		}
	}
	return false
}

// entries are sorted by native name. Use only the model-safe aliases, not
// descriptions, URLs, credentials or arguments, in the constant-size hint.
func discloseMCP(entries []StepTool, in StepToolsInput) []StepTool {
	if in.restriction(toolSelectMCP) != "" || !deferMCP(entries) {
		return entries
	}
	var servers strings.Builder
	var previous string
	for i, t := range entries {
		alias, ok := strings.CutPrefix(t.Spec.Name, "mcp__")
		if !ok || !t.Included {
			continue
		}
		entries[i].Included, entries[i].Reason = false, "deferred"
		server, _, _ := strings.Cut(alias, "__")
		if server != previous && servers.Len() < 128 {
			if servers.Len() > 0 {
				servers.WriteString(", ")
			}
			servers.WriteString(server)
			previous = server
		}
	}
	spec := mcpSelector(capUTF8WithEllipsis(servers.String(), 128))
	i, _ := slices.BinarySearchFunc(entries, spec.Name, func(t StepTool, name string) int { return strings.Compare(t.Spec.Name, name) })
	return slices.Insert(entries, i, StepTool{Spec: spec, Source: "builtin", Included: true})
}

// stepOffer observes visibility once. Selection is a run-local list of names,
// never a permission or an instruction to execute. Resume starts cold, just
// like EffectivePrompt; prior transcript text cannot activate capabilities.
func stepOffer(tools Tools, in StepToolsInput, selected []string) ([]StepTool, []protocol.ToolSpec) {
	entries := StepTools(tools, in)
	var catalog []protocol.ToolSpec
	offer := entries[:0]
	for _, t := range entries {
		if t.Reason == "deferred" {
			if catalog == nil {
				catalog = make([]protocol.ToolSpec, 0, len(entries))
			}
			catalog = append(catalog, t.presentationSpec())
			if slices.Contains(selected, t.Spec.Name) {
				t.Included, t.Reason = true, ""
			}
		}
		if t.Included {
			offer = append(offer, t)
		}
	}
	clear(entries[len(offer):])
	return offer, catalog
}

type mcpPage struct {
	Selected   []string `json:"selected"`
	NextOffset int      `json:"nextOffset,omitempty"`
}

// selectMCP pages by native name, without calling an MCP server. Match all
// words literally; an exact native name selects only that operation. Reserve
// both the receipt and the new schemas against this call's share. The next
// candidate is independently priced using the complete, actually offered set.
func selectMCP(catalog []protocol.ToolSpec, args map[string]any, allowed func(string) bool, share int) (protocol.ToolResult, []string, int) {
	fail := func(reason string) (protocol.ToolResult, []string, int) {
		return protocol.ToolResult{Content: toolErrorContent(reason)}, nil, 0
	}
	if err := toolset.ValidateToolArgs(mcpSelector(""), args); err != nil {
		return fail("select_mcp requires a nonempty query and optional nonnegative integer offset")
	}
	query := strings.TrimSpace(args["query"].(string))
	if query == "" {
		return fail("specify a server, tool name or search words")
	}
	var offset int
	if raw, ok := args["offset"]; ok {
		switch n := raw.(type) {
		case float64:
			if n >= float64(len(catalog)) {
				return fail("no matches at this offset")
			}
			offset = int(n)
		case int:
			if n >= len(catalog) {
				return fail("no matches at this offset")
			}
			offset = n
		default:
			return fail("invalid offset")
		}
	}
	words := strings.Fields(strings.ToLower(query))
	exact := containsTool(catalog, query)
	var page mcpPage
	var costs [mcpPageSize]int
	matched, reserved := 0, 0
	for _, spec := range catalog {
		if allowed != nil && !allowed(spec.Name) {
			continue
		}
		if exact {
			if spec.Name != query {
				continue
			}
		} else if !matchesMCP(spec, words) {
			continue
		}
		matched++
		if matched <= offset {
			continue
		}
		if len(page.Selected) == mcpPageSize {
			page.NextOffset = offset + mcpPageSize
			break
		}
		cost := window.Estimate(spec)
		costs[len(page.Selected)] = cost
		reserved += cost
		page.Selected = append(page.Selected, spec.Name)
	}
	if len(page.Selected) == 0 {
		return fail("no permitted matches at this offset; try a different query")
	}
	for len(page.Selected) != 0 {
		raw, _ := json.Marshal(page)
		content := string(raw)
		if reserved+window.Estimate(content) <= share {
			return protocol.ToolResult{OK: true, Content: content}, page.Selected, reserved
		}
		n := len(page.Selected) - 1
		page.Selected = page.Selected[:n]
		reserved -= costs[n]
		page.NextOffset = offset + n
	}
	return fail("first matching schema exceeds this call's budget; try alone, another offset, or a larger context")
}

func matchesMCP(spec protocol.ToolSpec, words []string) bool {
	name := strings.ToLower(spec.Name)
	var description string
	for _, word := range words {
		if strings.Contains(name, word) {
			continue
		}
		if description == "" {
			description = strings.ToLower(spec.Description)
		}
		if !strings.Contains(description, word) {
			return false
		}
	}
	return true
}
