package toolset

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/protocol"
)

func stringArg(args map[string]any, key string) string {
	value, ok := args[key]
	if !ok || value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func intArg(args map[string]any, key string, fallback int) int {
	value, ok := args[key]
	if !ok {
		return fallback
	}
	switch n := value.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return fallback
	}
}

func boolArg(args map[string]any, key string) bool {
	value, _ := args[key].(bool)
	return value
}

func (s *Set) searchRepository(ctx context.Context, args map[string]any) (*repository.Service, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path, exists := args["path"]; exists {
		rel, ok := path.(string)
		if !ok {
			return nil, fmt.Errorf("path must be a string")
		}
		if _, _, err := s.resolve(rel, false); err != nil {
			return nil, err
		}
	}
	limit := repository.MaxSearchBytes
	if evalapi.CallDepth(ctx) > 0 {
		limit = min(limit, evalapi.MaxToolContent)
	} else if s.protected.empty() {
		return s.repository, nil
	}
	entries, err := s.protected.entries()
	if err != nil {
		return nil, err
	}
	return s.repository.WithSearchLimits(entries, limit), nil
}

func (s *Set) searchText(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	query, ok := args["query"].(string)
	if !ok {
		return protocol.ToolResult{}, fmt.Errorf("search query is required and must be a string")
	}
	var opts repository.SearchOptions
	if v, exists := args["regex"]; exists {
		if opts.Regex, ok = v.(bool); !ok {
			return protocol.ToolResult{}, fmt.Errorf("regex must be a boolean")
		}
	}
	if v, exists := args["ignore_case"]; exists {
		if opts.IgnoreCase, ok = v.(bool); !ok {
			return protocol.ToolResult{}, fmt.Errorf("ignore_case must be a boolean")
		}
	}
	if v, exists := args["glob"]; exists {
		if opts.Glob, ok = v.(string); !ok {
			return protocol.ToolResult{}, fmt.Errorf("glob must be a string")
		}
	}
	if v, exists := args["context"]; exists {
		n, ok := wholeArg(v)
		if !ok || n < 0 || n > repository.MaxSearchContext {
			return protocol.ToolResult{}, fmt.Errorf("context must be an integer between 0 and %d", repository.MaxSearchContext)
		}
		opts.Context = int(n)
	}
	repo, err := s.searchRepository(ctx, args)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	result, err := repo.SearchTextWithOptions(ctx, query, stringArg(args, "path"), intArg(args, "limit", repository.DefaultSearchResults), opts)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	out, err := lookupRows(ctx, len(result.Matches), func(n int) []byte {
		result.Truncated = result.Truncated || n < len(result.Matches)
		result.Matches = result.Matches[:n]
		return textJSON(result)
	})
	// Only compress the retained rows, never re-run the search or admit extra
	// evidence. Hooks, workflows and nested tools consume the native result.
	budget := budgetForCall(ctx)
	if err == nil && budget.preview != nil && len(result.Matches) > 0 && evalapi.CallDepth(ctx) == 0 {
		view := searchTranscript(result)
		if len(view) < len(out.Content) && fitsResult(view, budget.tokens) {
			*budget.preview = &view
		}
	}
	return out, err
}

// Search emits one match per line in file order. Keep paths as JSON data,
// and distinguish hits (line:byteColumn|text) from context (line|text).
func searchTranscript(result repository.ToolSearchResult) string {
	type file struct {
		Path  string   `json:"path"`
		Lines []string `json:"lines"`
	}
	var files []file
	last := 0
	for i, m := range result.Matches {
		if i == 0 || m.Path != result.Matches[i-1].Path {
			files = append(files, file{Path: m.Path})
			last = 0
		}
		f := &files[len(files)-1]
		for j, text := range m.Before {
			if n := m.Line - len(m.Before) + j; n > last {
				f.Lines = append(f.Lines, strconv.Itoa(n)+"|"+text)
			}
		}
		f.Lines = append(f.Lines, strconv.Itoa(m.Line)+":"+strconv.Itoa(m.Column)+"|"+m.Text)
		last = m.Line
		for _, text := range m.After {
			// A nearby hit must keep its column, not appear first as context.
			if i+1 < len(result.Matches) && result.Matches[i+1].Path == m.Path && result.Matches[i+1].Line == last+1 {
				break
			}
			last++
			f.Lines = append(f.Lines, strconv.Itoa(last)+"|"+text)
		}
	}
	return string(textJSON(struct {
		Matches   []file `json:"matches"`
		Truncated bool   `json:"truncated"`
		Engine    string `json:"engine"`
	}{files, result.Truncated, result.Engine}))
}

func (s *Set) findFiles(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	repo, err := s.searchRepository(ctx, args)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	result, err := repo.FindFiles(ctx, stringArg(args, "pattern"), stringArg(args, "path"), intArg(args, "limit", repository.DefaultSearchResults))
	if err != nil {
		return protocol.ToolResult{}, err
	}
	return lookupRows(ctx, len(result.Paths), func(n int) []byte {
		result.Truncated = result.Truncated || n < len(result.Paths)
		result.Paths = result.Paths[:n]
		raw, _ := json.Marshal(result)
		return raw
	})
}
