package backend

import (
	"context"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type DirEntry = lcx.DirEntry
type DirListing = lcx.DirListing

// Keep the existing Desktop bounds. The Host has its own, independent page and scan bounds.
const (
	fileInventoryPageLimit = 200
	dirListingLimit        = 2000
	defaultFileSearchLimit = 200
	maxFileSearchLimit     = 1000
)

func (r *Runtime) ListDir(ctx context.Context, path string) (DirListing, error) {
	return r.listDir(ctx, nil, path)
}

// SessionListDir lists the workspace for a local session or the worktree for an isolated session.
func (r *Runtime) SessionListDir(ctx context.Context, sessionID, path string) (DirListing, error) {
	return r.listDir(ctx, &sessionID, path)
}

func (r *Runtime) listDir(ctx context.Context, sessionID *string, path string) (DirListing, error) {
	if path == "." {
		path = ""
	}
	entries, truncated, _, err := fileInventory(ctx, r, sessionID, "list", path, "", dirListingLimit, func(item hostapi.WP8InventoryItem) DirEntry {
		entry := DirEntry{Name: item.Name, Path: item.Path, Kind: item.Kind}
		if item.Size != nil {
			entry.Size = *item.Size
		}
		return entry
	})
	if err != nil {
		return DirListing{}, err
	}
	return DirListing{Path: path, Entries: entries, Truncated: truncated}, nil
}

func (r *Runtime) SearchText(ctx context.Context, query, path string, limit int) (SearchResult, error) {
	return r.searchText(ctx, nil, query, path, limit)
}

func (r *Runtime) SessionSearchText(ctx context.Context, sessionID, query, path string, limit int) (SearchResult, error) {
	return r.searchText(ctx, &sessionID, query, path, limit)
}

func (r *Runtime) searchText(ctx context.Context, sessionID *string, query, path string, limit int) (SearchResult, error) {
	matches, truncated, engine, err := fileInventory(ctx, r, sessionID, "searchText", path, strings.TrimSpace(query), fileSearchLimit(limit), func(item hostapi.WP8InventoryItem) lcx.SearchMatch {
		return lcx.SearchMatch{Path: item.Path, Line: item.Line, Column: item.Column, Text: item.Text}
	})
	if err != nil {
		return SearchResult{}, err
	}
	return SearchResult{Matches: matches, Truncated: truncated, Engine: engine}, nil
}

func (r *Runtime) FindFiles(ctx context.Context, pattern, path string, limit int) (FileResult, error) {
	return r.findFiles(ctx, nil, pattern, path, limit)
}

func (r *Runtime) SessionFindFiles(ctx context.Context, sessionID, pattern, path string, limit int) (FileResult, error) {
	return r.findFiles(ctx, &sessionID, pattern, path, limit)
}

func (r *Runtime) findFiles(ctx context.Context, sessionID *string, pattern, path string, limit int) (FileResult, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		pattern = "*"
	}
	paths, truncated, _, err := fileInventory(ctx, r, sessionID, "find", path, pattern, fileSearchLimit(limit), func(item hostapi.WP8InventoryItem) string {
		return item.Path
	})
	if err != nil {
		return FileResult{}, err
	}
	return FileResult{Paths: paths, Truncated: truncated}, nil
}

func fileSearchLimit(limit int) int {
	if limit <= 0 {
		return defaultFileSearchLimit
	}
	return min(limit, maxFileSearchLimit)
}

func fileInventory[T any](ctx context.Context, r *Runtime, sessionID *string, operation, path, query string, limit int, project func(hostapi.WP8InventoryItem) T) ([]T, bool, string, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, false, "", err
	}
	scope := h.client.Workspace()
	if sessionID != nil {
		if strings.TrimSpace(*sessionID) == "" {
			return nil, false, "", hostapi.NewError(hostapi.CodeInvalidArgument, "session ID is required")
		}
		scope = h.client.Session(*sessionID)
	}
	// The Host binds cursors to the page size. Keep Limit fixed, including the last page.
	req := hostapi.WP8FilesInventoryRequest{Scope: scope, Operation: operation, Path: path, Query: query, Limit: min(limit, fileInventoryPageLimit)}
	rows := []T{}
	incomplete := false
	for {
		page, err := h.client.WP8FilesInventory(ctx, req)
		if err != nil {
			return nil, false, "", err
		}
		count := min(len(page.Items), limit-len(rows))
		for _, item := range page.Items[:count] {
			rows = append(rows, project(item))
		}
		incomplete = incomplete || page.IncompleteReason != "" || count < len(page.Items)
		if !page.HasMore || len(rows) == limit {
			return rows, incomplete || page.HasMore, page.Engine, nil
		}
		req.Cursor = page.Next
	}
}
