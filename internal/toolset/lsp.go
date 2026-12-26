package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/lsp"
	"github.com/edynasty/LumenCortex/protocol"
)

// lspSpecs is the static list of the language-server tools. registerLSPTools binds each spec to its
// handler; the capability registry lists them through LSPSpecs; nothing else defines them.
func lspSpecs() []protocol.ToolSpec {
	positionProps := map[string]any{
		"path":   str(),
		"line":   map[string]any{"type": "integer", "minimum": 1},
		"column": map[string]any{"type": "integer", "minimum": 1},
	}
	return []protocol.ToolSpec{
		{
			Name:        "lsp_hover",
			Description: "Ask the workspace language server for hover/type information at a 1-based file position.",
			Permission:  "read",
			Parameters:  obj(positionProps, "path", "line", "column"),
		},
		{
			Name:        "lsp_definition",
			Description: "Find language-server definition targets for a 1-based file position.",
			Permission:  "read",
			Parameters:  obj(positionProps, "path", "line", "column"),
		},
		{
			Name:        "lsp_references",
			Description: "Find language-server references for a 1-based file position.",
			Permission:  "read",
			Parameters: obj(map[string]any{
				"path":                str(),
				"line":                map[string]any{"type": "integer", "minimum": 1},
				"column":              map[string]any{"type": "integer", "minimum": 1},
				"include_declaration": map[string]any{"type": "boolean"},
			}, "path", "line", "column"),
		},
		{
			Name:        "lsp_document_symbols",
			Description: "List language-server symbols in a document.",
			Permission:  "read",
			Parameters:  obj(map[string]any{"path": str()}, "path"),
		},
		{
			Name:        "lsp_workspace_symbols",
			Description: "Search language-server workspace symbols.",
			Permission:  "read",
			Parameters:  obj(map[string]any{"query": str()}, "query"),
		},
		{
			Name:        "lsp_diagnostics",
			Description: "Read language-server diagnostics for a workspace file.",
			Permission:  "read",
			Parameters:  obj(map[string]any{"path": str()}, "path"),
		},
		{
			Name: "lsp_rename",
			Description: "Rename a symbol through the workspace language server and apply the resulting workspace edit. " +
				"Every edited path passes the same guard as write_file and apply_patch (workspace confinement, " +
				"protected state, symlink escape) before writing. A later commit failure reports each path's state; " +
				"already published edits are not rolled back.",
			Permission:       "write",
			MutatesWorkspace: true,
			Parameters: obj(map[string]any{
				"path":     str(),
				"line":     map[string]any{"type": "integer", "minimum": 1},
				"column":   map[string]any{"type": "integer", "minimum": 1},
				"new_name": str(),
			}, "path", "line", "column", "new_name"),
		},
	}
}

// LSPSpecs returns the specs of the language-server tools.
func LSPSpecs() []protocol.ToolSpec { return lspSpecs() }

// registerLSPTools offers the language-server tools only when a server can really serve this run: in a
// trusted workspace, a server whose command is on PATH and whose language the workspace holds (a file
// or a marker), started by the first call; in an untrusted one, a server the host already started
// (ADR-0013). A run without one gets no lsp_* tool, so the model is never offered a capability that
// cannot answer and falls back to search_text and find_files on its own.
func (s *Set) registerLSPTools() {
	if s.lsp == nil || !s.lsp.Available() {
		return
	}
	handlers := map[string]func(context.Context, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error){
		"lsp_hover":             s.lspHover,
		"lsp_definition":        s.lspDefinition,
		"lsp_references":        s.lspReferences,
		"lsp_document_symbols":  s.lspDocumentSymbols,
		"lsp_workspace_symbols": s.lspWorkspaceSymbols,
		"lsp_diagnostics":       s.lspDiagnostics,
		"lsp_rename":            s.lspRename,
	}
	for _, spec := range lspSpecs() {
		handle := handlers[spec.Name]
		if spec.Name == "lsp_workspace_symbols" {
			s.add(spec, handle)
			continue
		}
		s.add(spec, func(ctx context.Context, args map[string]any, emit func(protocol.ToolOutput)) (protocol.ToolResult, error) {
			// Refuse protected inputs before starting a server, then enforce
			// the same guard on the actual bytes used by didOpen/didChange.
			started := time.Now()
			if _, _, err := s.resolve(strings.TrimSpace(stringArg(args, "path")), false); err != nil {
				return s.lspFailure(ctx, spec.Name, err, started), nil
			}
			return handle(WithLSPReadGuard(ctx, s.workspace, s.protected), args, emit)
		})
	}
}

// WithLSPReadGuard makes the agent and direct host LSP methods synchronize only
// regular workspace files, with the document limit applied to the guarded read.
func WithLSPReadGuard(ctx context.Context, workspace string, protected Protected) context.Context {
	return lsp.WithDocumentReader(ctx, func(ctx context.Context, path string) ([]byte, error) {
		raw, _, _, large, err := ReadHostFileBounded(ctx, workspace, protected, path, lsp.MaxDocumentBytes)
		if large {
			return nil, lsp.ErrDocumentTooLarge
		}
		return raw, err
	})
}

func (s *Set) lspHover(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	started := time.Now()
	raw, err := s.lsp.Hover(ctx, stringArg(args, "path"), intArg(args, "line", 1)-1, intArg(args, "column", 1)-1)
	return s.lspResult(ctx, "lsp_hover", raw, err, started), nil
}

func (s *Set) lspDefinition(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	started := time.Now()
	raw, err := s.lsp.Definition(ctx, stringArg(args, "path"), intArg(args, "line", 1)-1, intArg(args, "column", 1)-1)
	return s.lspResult(ctx, "lsp_definition", raw, err, started), nil
}

func (s *Set) lspReferences(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	started := time.Now()
	raw, err := s.lsp.References(
		ctx,
		stringArg(args, "path"),
		intArg(args, "line", 1)-1,
		intArg(args, "column", 1)-1,
		boolArg(args, "include_declaration"),
	)
	return s.lspResult(ctx, "lsp_references", raw, err, started), nil
}

func (s *Set) lspDocumentSymbols(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	started := time.Now()
	raw, err := s.lsp.DocumentSymbols(ctx, stringArg(args, "path"))
	return s.lspResult(ctx, "lsp_document_symbols", raw, err, started), nil
}

func (s *Set) lspWorkspaceSymbols(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	started := time.Now()
	raw, err := s.lsp.WorkspaceSymbols(ctx, stringArg(args, "query"))
	return s.lspResult(ctx, "lsp_workspace_symbols", raw, err, started), nil
}

func (s *Set) lspDiagnostics(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	started := time.Now()
	items, err := s.lsp.Diagnostics(ctx, stringArg(args, "path"))
	if err != nil {
		return s.lspFailure(ctx, "lsp_diagnostics", err, started), nil
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	return s.lspResult(ctx, "lsp_diagnostics", raw, nil, started), nil
}

// lspRename asks the server for the workspace edit and applies it through the file tools' guard and
// commit path: a rename is a file modification like any other. Every path is resolved and
// validated before any write; a failure after publication keeps the published prefix and reports it
// per path (R7 does not roll it back).
func (s *Set) lspRename(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	started := time.Now()
	newName := strings.TrimSpace(stringArg(args, "new_name"))
	if newName == "" {
		return protocol.ToolResult{OK: false, Content: `{"error":"new_name is required"}`}, nil
	}
	raw, err := s.lsp.Rename(
		ctx,
		stringArg(args, "path"),
		intArg(args, "line", 1)-1,
		intArg(args, "column", 1)-1,
		newName,
	)
	if err != nil {
		return s.lspFailure(ctx, "lsp_rename", err, started), nil
	}
	var edit lsp.WorkspaceEdit
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &edit); err != nil {
			return protocol.ToolResult{OK: false, Content: `{"error":"the language server returned an edit that is not a workspace edit","hint":"nothing was written; use search_text and replace_in_file instead"}`}, nil
		}
	}
	applied, result, receipt, err := s.applyWorkspaceEdit(ctx, edit)
	if err != nil {
		return s.lspRenameFailure(result, receipt, err), nil
	}
	content, err := json.Marshal(map[string]any{"applied": applied, "filesChanged": len(applied)})
	if err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	s.log.Info("lsp rename applied", "tool", "lsp_rename", "files", len(applied),
		"duration_ms", time.Since(started).Milliseconds(), "tool_call_id", protocol.ToolCallID(ctx))
	return protocol.ToolResult{OK: true, Content: string(content), MutatesWorkspace: len(applied) > 0}, nil
}

// lspRenameFailure renders a rename refusal as an agent-readable result rather than a bare error,
// matching the other file tools. A preflight refusal names the fallback; a failure after
// publication carries the same per-path receipt and recovery guidance as apply_patch.
func (s *Set) lspRenameFailure(result editing.Result, receipt editing.CommitReceipt, err error) protocol.ToolResult {
	if _, ok := editing.AsError(err); ok {
		return s.editFailure(result, receipt, err)
	}
	dirty := receiptDirtyOrPublished(receipt)
	if dirty || len(result.Files) > 0 || len(receipt.Files) > 0 {
		return protocol.ToolResult{
			OK:               false,
			Content:          s.formatCommitFailurePayload(result, receipt, err, nil),
			MutatesWorkspace: dirty,
		}
	}
	content, marshalErr := json.Marshal(map[string]any{
		"error": s.sanitizeErrorText(err.Error()),
		"code":  "refused",
		"hint":  "the rename was refused before writing; use search_text and replace_in_file instead",
	})
	if marshalErr != nil {
		content = []byte(`{"error":"rename refused"}`)
	}
	return protocol.ToolResult{OK: false, Content: string(content)}
}

// lspResult turns a server answer into a tool result, and a server failure into a result the model
// can act on instead of an opaque error.
func (s *Set) lspResult(ctx context.Context, tool string, raw json.RawMessage, err error, started time.Time) protocol.ToolResult {
	if err != nil {
		return s.lspFailure(ctx, tool, err, started)
	}
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	if err := s.checkLSPResult(ctx, raw); err != nil {
		return s.lspFailure(ctx, tool, err, started)
	}
	return protocol.ToolResult{OK: true, Content: string(raw)}
}

func (s *Set) lspFailure(ctx context.Context, tool string, err error, started time.Time) protocol.ToolResult {
	// An RPC error can carry the same diagnostic (and adjacent source text)
	// as a successful response, even after wrapping or a restart backoff.
	if errors.Is(err, ErrProtectedPath) || errors.Is(err, ErrPathEscape) {
		err = ErrProtectedPath
	} else if guardErr := s.checkLSPMessage(err.Error(), s.lspPathChecker(ctx)); guardErr != nil {
		err = guardErr
	}
	code, hint := lspFailureReason(err)
	content, marshalErr := json.Marshal(map[string]any{"error": s.sanitizeErrorText(err.Error()), "code": code, "hint": hint})
	if marshalErr != nil {
		content = []byte(`{"error":"language server request failed"}`)
	}
	s.log.Warn("lsp tool failed", "tool", tool, "error_code", code,
		"duration_ms", time.Since(started).Milliseconds(), "tool_call_id", protocol.ToolCallID(ctx))
	return protocol.ToolResult{OK: false, Content: string(content)}
}

// lspFailureReason classifies a language-server failure and names the fallback the model should use.
func lspFailureReason(err error) (code, hint string) {
	switch {
	case errors.Is(err, ErrProtectedPath), errors.Is(err, ErrPathEscape):
		return "refused", "the language server request or result names a restricted path; use another workspace file"
	case errors.Is(err, context.Canceled):
		return "cancelled", "the request was cancelled; nothing was changed"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", "the language server did not answer in time; use search_text or find_files to locate the code instead"
	case errors.Is(err, lsp.ErrServerLimit):
		return "busy", "every language server is busy; retry later, or use search_text or find_files instead"
	case errors.Is(err, lsp.ErrUnavailable), errors.Is(err, lsp.ErrNotRunning), errors.Is(err, lsp.ErrClosed):
		return "unavailable", "no language server is available for this file; use search_text or find_files to locate the code instead"
	}
	return "failed", "the language server failed; use search_text or find_files instead"
}

func (s *Set) lspPathChecker(ctx context.Context) func(string) error {
	seen := make(map[string]bool)
	return func(path string) error {
		if seen[path] {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Bound filesystem work independently of the response byte limit.
		if len(seen) >= 256 {
			return errors.New("too many language server paths to verify; narrow the query")
		}
		seen[path] = true
		if _, _, err := s.resolve(path, true); err != nil {
			return ErrProtectedPath
		}
		return nil
	}
}

// Check diagnostic and RPC error text before display sanitization loses the
// path needed to check symlink and hard-link identity.
func (s *Set) checkLSPMessage(text string, check func(string) error) error {
	const separators = " \t\r\n\"'`()[]{}<>,;="
	for text = strings.TrimLeft(text, separators); text != ""; text = strings.TrimLeft(text, separators) {
		// A workspace root can contain spaces, even in an unquoted error.
		start := 0
		uri := len(text) >= len("file:/") && strings.EqualFold(text[:len("file:/")], "file:/")
		if uri {
			start = len("file:")
			if strings.HasPrefix(text[start:], "//") {
				start += 2
			}
		}
		if strings.HasPrefix(text[start:], s.workspace) {
			start += len(s.workspace)
		}
		end := len(text)
		if n := strings.IndexAny(text[start:], separators); n >= 0 {
			end = start + n
		}
		token := text[:end]
		text = text[end:]
		if uri {
			path, err := lsp.PathFromURI(token)
			if err != nil {
				return ErrProtectedPath
			}
			token = path
		}
		// Compilers commonly suffix paths with :line:column. A basename
		// alone can be a link, but a standalone division operator is not a path.
		volume := len(filepath.VolumeName(token))
		if at := strings.IndexByte(token[volume:], ':'); at >= 0 {
			token = token[:volume+at]
		}
		if !uri && (token == "/" || !strings.ContainsAny(token, `/\`) && filepath.Ext(token) == "") {
			continue
		}
		if err := check(token); err != nil {
			return err
		}
	}
	return nil
}

// LSP Location, LocationLink, SymbolInformation and WorkspaceSymbol can all
// name a different document. Reject the whole result, not just the URI: the
// adjacent symbol name or diagnostic can itself describe protected content.
func (s *Set) checkLSPResult(ctx context.Context, raw json.RawMessage) error {
	var result any
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	check := s.lspPathChecker(ctx)
	var visit func(any) error
	visit = func(value any) error {
		switch v := value.(type) {
		case []any:
			for _, entry := range v {
				if err := visit(entry); err != nil {
					return err
				}
			}
		case map[string]any:
			for key, field := range v {
				text, ok := field.(string)
				if !ok {
					if err := visit(field); err != nil {
						return err
					}
					continue
				}
				switch key {
				case "uri", "targetUri":
					path, err := lsp.PathFromURI(text)
					if err != nil {
						return ErrProtectedPath
					}
					if err := check(path); err != nil {
						return err
					}
				case "path":
					if err := check(text); err != nil {
						return err
					}
				case "message":
					if err := s.checkLSPMessage(text, check); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	return visit(result)
}

// newToolsetLogger keeps a nil logger from turning every log line into a nil dereference.
func newToolsetLogger(logger *slog.Logger) *slog.Logger {
	if logger != nil {
		return logger
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
