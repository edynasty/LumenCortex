package toolset

import (
	"context"
	"encoding/json"
	"fmt"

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
	return lookupRows(ctx, len(result.Matches), func(n int) []byte {
		result.Truncated = result.Truncated || n < len(result.Matches)
		result.Matches = result.Matches[:n]
		return textJSON(result)
	})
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
