package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func (c *Client) Hover(ctx context.Context, path string, line, character int) (json.RawMessage, error) {
	doc, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = c.Request(ctx, "textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": doc.uri},
		"position":     Position{Line: max(0, line), Character: max(0, character)},
	}, &result)
	return result, err
}

func (c *Client) Definition(ctx context.Context, path string, line, character int) (json.RawMessage, error) {
	doc, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = c.Request(ctx, "textDocument/definition", map[string]any{
		"textDocument": map[string]any{"uri": doc.uri},
		"position":     Position{Line: max(0, line), Character: max(0, character)},
	}, &result)
	return result, err
}

func (c *Client) References(ctx context.Context, path string, line, character int, includeDeclaration bool) (json.RawMessage, error) {
	doc, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = c.Request(ctx, "textDocument/references", map[string]any{
		"textDocument": map[string]any{"uri": doc.uri},
		"position":     Position{Line: max(0, line), Character: max(0, character)},
		"context":      map[string]any{"includeDeclaration": includeDeclaration},
	}, &result)
	return result, err
}

func (c *Client) DocumentSymbols(ctx context.Context, path string) (json.RawMessage, error) {
	doc, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = c.Request(ctx, "textDocument/documentSymbol", map[string]any{
		"textDocument": map[string]any{"uri": doc.uri},
	}, &result)
	return result, err
}

func (c *Client) WorkspaceSymbols(ctx context.Context, query string) (json.RawMessage, error) {
	var result json.RawMessage
	err := c.Request(ctx, "workspace/symbol", map[string]any{"query": query}, &result)
	return result, err
}

func (c *Client) Rename(ctx context.Context, path string, line, character int, newName string) (json.RawMessage, error) {
	if strings.TrimSpace(newName) == "" {
		return nil, errors.New("rename new name is required")
	}
	doc, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = c.Request(ctx, "textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": doc.uri},
		"position":     Position{Line: max(0, line), Character: max(0, character)},
		"newName":      newName,
	}, &result)
	return result, err
}

type documentReaderKey struct{}

// WithDocumentReader binds the caller's file authority to just this request.
// Managers share clients across runs and hosts; never install a run's guard on
// the client or re-open a validated document with a less restrictive reader.
func WithDocumentReader(ctx context.Context, read func(context.Context, string) ([]byte, error)) context.Context {
	return context.WithValue(ctx, documentReaderKey{}, read)
}

type syncedDocument struct {
	uri string
}

func (c *Client) syncDocument(ctx context.Context, path string) (syncedDocument, error) {
	if err := ctx.Err(); err != nil {
		return syncedDocument{}, err
	}
	abs, err := c.resolvePath(path)
	if err != nil {
		return syncedDocument{}, err
	}
	var raw []byte
	if read, ok := ctx.Value(documentReaderKey{}).(func(context.Context, string) ([]byte, error)); ok {
		raw, err = read(ctx, abs)
	} else {
		raw, err = os.ReadFile(abs)
	}
	if err != nil {
		return syncedDocument{}, err
	}
	uri, _, err := c.syncResolvedDocument(ctx, abs, raw)
	return syncedDocument{uri: uri}, err
}

func (c *Client) resolvePath(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", errors.New("lsp path is required")
	}
	candidate := input
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(c.cfg.Workspace, candidate)
	}
	candidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(c.cfg.Workspace, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("lsp path escapes workspace")
	}
	realWorkspace, err := filepath.EvalSymlinks(c.cfg.Workspace)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	realRel, err := filepath.Rel(realWorkspace, real)
	if err != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
		return "", errors.New("lsp path escapes workspace through symlink")
	}
	return candidate, nil
}

func (c *Client) languageID(path string) string {
	if strings.TrimSpace(c.cfg.LanguageID) != "" {
		return c.cfg.LanguageID
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".java":
		return "java"
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	default:
		return "plaintext"
	}
}
