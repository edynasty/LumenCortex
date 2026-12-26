package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/lsp"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

type LSPConfig = lsp.Config
type LSPStatus = lsp.Status
type LSPDiagnostic = lsp.Diagnostic
type LSPServerStatus = lsp.ServerStatus

// LSPStatus reports every language server of the session's workspace: its language, root, state
// (running, idle, stopped, unavailable), pid, when it started and was last used, and the last error.
// It starts nothing; a manager and its catalog exist as objects, not as processes.
func (e *Engine) LSPStatus(ctx context.Context, sessionID string) ([]LSPServerStatus, error) {
	workspace, err := e.lspWorkspace(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	manager, err := e.lspManagerFor(workspace)
	if err == lsp.ErrUnavailable {
		return []LSPServerStatus{}, nil
	}
	if err != nil {
		return nil, err
	}
	return manager.Servers(), nil
}

// LSPStart starts the language server of cfg's language now, rather than on the first lsp_* call. It
// is the host's explicit start; a run does not need it.
func (e *Engine) LSPStart(ctx context.Context, sessionID string, cfg LSPConfig) (LSPStatus, error) {
	workspace, err := e.lspWorkspace(ctx, sessionID)
	if err != nil {
		return LSPStatus{}, err
	}
	manager, err := e.lspManagerFor(workspace)
	if err != nil {
		return LSPStatus{}, err
	}
	cfg.Workspace = workspace
	return manager.Start(ctx, cfg)
}

// LSPStop stops every language server of the session's workspace and forgets the manager: no process
// is left, and the next request starts one again.
func (e *Engine) LSPStop(ctx context.Context, sessionID string) error {
	workspace, err := e.lspWorkspace(ctx, sessionID)
	if err != nil {
		return err
	}
	return e.retireLSPManager(context.Background(), workspace, nil)
}

func (e *Engine) LSPHover(ctx context.Context, sessionID, path string, line, character int) (json.RawMessage, error) {
	manager, ctx, err := e.lspFor(ctx, sessionID, path)
	if err != nil {
		return nil, err
	}
	return manager.Hover(ctx, path, normalizeLSPPosition(line), normalizeLSPPosition(character))
}

func (e *Engine) LSPDefinition(ctx context.Context, sessionID, path string, line, character int) (json.RawMessage, error) {
	manager, ctx, err := e.lspFor(ctx, sessionID, path)
	if err != nil {
		return nil, err
	}
	return manager.Definition(ctx, path, normalizeLSPPosition(line), normalizeLSPPosition(character))
}

func (e *Engine) LSPReferences(ctx context.Context, sessionID, path string, line, character int, includeDeclaration bool) (json.RawMessage, error) {
	manager, ctx, err := e.lspFor(ctx, sessionID, path)
	if err != nil {
		return nil, err
	}
	return manager.References(ctx, path, normalizeLSPPosition(line), normalizeLSPPosition(character), includeDeclaration)
}

func (e *Engine) LSPDocumentSymbols(ctx context.Context, sessionID, path string) (json.RawMessage, error) {
	manager, ctx, err := e.lspFor(ctx, sessionID, path)
	if err != nil {
		return nil, err
	}
	return manager.DocumentSymbols(ctx, path)
}

func (e *Engine) LSPWorkspaceSymbols(ctx context.Context, sessionID, query string) (json.RawMessage, error) {
	manager, ctx, err := e.lspFor(ctx, sessionID, "")
	if err != nil {
		return nil, err
	}
	return manager.WorkspaceSymbols(ctx, query)
}

func (e *Engine) LSPDiagnostics(ctx context.Context, sessionID, path string) ([]LSPDiagnostic, error) {
	manager, ctx, err := e.lspFor(ctx, sessionID, path)
	if err != nil {
		return nil, err
	}
	return manager.Diagnostics(ctx, path)
}

// LSPRename returns the workspace edit of a rename without applying it. The agent tool lsp_rename
// applies it through the file tools' guard; a host that applies the edit itself owns the same rules.
func (e *Engine) LSPRename(ctx context.Context, sessionID, path string, line, character int, newName string) (json.RawMessage, error) {
	manager, ctx, err := e.lspFor(ctx, sessionID, path)
	if err != nil {
		return nil, err
	}
	return manager.Rename(ctx, path, normalizeLSPPosition(line), normalizeLSPPosition(character), newName)
}

// lspFor checks the document before a host request can start a server that
// untrusted runs could attach to. The reader rechecks the opened file at sync.
// Workspace symbol queries have no document path.
func (e *Engine) lspFor(ctx context.Context, sessionID, path string) (*lsp.Manager, context.Context, error) {
	workspace, err := e.lspWorkspace(ctx, sessionID)
	if err != nil {
		return nil, ctx, err
	}
	if path != "" {
		if err := ctx.Err(); err != nil {
			return nil, ctx, err
		}
		if _, _, err := toolset.ResolveHostPath(workspace, e.protected, strings.TrimSpace(path), false); err != nil {
			return nil, ctx, err
		}
	}
	manager, err := e.lspManagerFor(workspace)
	if err != nil {
		return nil, ctx, err
	}
	if !manager.Available() {
		return nil, ctx, fmt.Errorf("%w: no language server is configured for a file in %s", lsp.ErrUnavailable, workspace)
	}
	return manager, toolset.WithLSPReadGuard(ctx, workspace, e.protected), nil
}

// lspManagerFor returns the manager of a workspace, creating it with the configuration in force. The
// manager holds no process until a request needs one.
func (e *Engine) lspManagerFor(workspace string) (*lsp.Manager, error) {
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return nil, err
	}
	eff := cfg.Effective()
	if !config.Enabled(eff.Features.LSP, true) {
		return nil, lsp.ErrUnavailable
	}
	return e.lspManager(workspace, eff.LSP, eff.Execution)
}

func (e *Engine) lspManager(workspace string, limits config.LSP, execution config.Execution) (*lsp.Manager, error) {
	settings := lsp.Options{
		Workspace: workspace, Logger: e.log,
		Execution:      execution,
		IdleTimeout:    time.Duration(limits.IdleTimeoutSeconds) * time.Second,
		MaxServers:     limits.MaxServers,
		StartTimeout:   time.Duration(limits.StartTimeoutSeconds) * time.Second,
		RequestTimeout: time.Duration(limits.RequestTimeoutSeconds) * time.Second,
		OnEvent:        e.publishLSPEvent,
		Servers:        lspServers(limits.Servers),
	}
	for {
		e.lspMu.Lock()
		if e.lspClosing {
			e.lspMu.Unlock()
			return nil, lsp.ErrClosed
		}
		manager := e.lspManagers[workspace]
		if manager == nil {
			manager, err := lsp.NewManager(settings)
			if err == nil {
				e.lspManagers[workspace] = manager
			}
			e.lspMu.Unlock()
			return manager, err
		}
		if manager.MatchesLaunch(settings) {
			manager.Configure(settings)
			e.lspMu.Unlock()
			return manager, nil
		}
		e.lspMu.Unlock()
		// Reap the old generation outside the registry lock. Another caller may
		// have already replaced it by the time we enter the shutdown fence.
		if err := e.retireLSPManager(context.Background(), workspace, manager); err != nil {
			return nil, err
		}
	}
}

// lspForRun is the workspace's manager as a run reaches it, nil when there is none. A run in a trusted
// workspace starts the server a call needs; a run in an untrusted one uses only a server the host
// started (ADR-0013): a language server loads code from the repository it serves.
func (e *Engine) lspForRun(workspace string, trusted bool, limits config.LSP, execution config.Execution) *lsp.Access {
	manager, err := e.lspManager(workspace, limits, execution)
	if err != nil {
		return nil
	}
	return manager.ForRun(trusted)
}

// lspServers converts the configured catalog into manager entries, in a stable order. An entry
// without extensions or markers keeps the built-in ones of its language.
func lspServers(configured map[string]config.LSPServer) []lsp.LanguageServer {
	if len(configured) == 0 {
		return nil
	}
	languages := make([]string, 0, len(configured))
	for language := range configured {
		languages = append(languages, language)
	}
	sort.Strings(languages)
	out := make([]lsp.LanguageServer, 0, len(languages))
	for _, language := range languages {
		entry := configured[language]
		out = append(out, lsp.LanguageServer{
			Language:   language,
			Command:    entry.Command,
			Args:       entry.Args,
			Extensions: entry.Extensions,
			Markers:    entry.Markers,
		})
	}
	return out
}

// publishLSPEvent puts a language server lifecycle step on the event bus. The manager is shared by
// every session of a workspace, so the event names the workspace rather than a session.
func (e *Engine) publishLSPEvent(event lsp.Event) {
	payload := map[string]any{
		"language":  event.Language,
		"workspace": event.Workspace,
	}
	if event.PID != 0 {
		payload["pid"] = event.PID
	}
	if event.Duration > 0 {
		payload["durationMs"] = event.Duration.Milliseconds()
	}
	if event.ErrorCode != "" {
		payload["errorCode"] = event.ErrorCode
	}
	if event.Message != "" {
		payload["message"] = event.Message
	}
	e.events.publish("lsp."+event.Type, "", payload)
}

func (e *Engine) lspWorkspace(ctx context.Context, sessionID string) (string, error) {
	if sessionID == "" {
		return e.workspace, nil
	}
	return e.agentWorkspace(ctx, sessionID)
}

func normalizeLSPPosition(value int) int {
	if value <= 0 {
		return 0
	}
	return value - 1
}

// stopLSPWorkspace closes the language servers of a workspace that is going away (a deleted
// worktree): the manager and its processes are dropped, and a later manager for the same path starts
// from nothing.
func (e *Engine) stopLSPWorkspace(ctx context.Context, workspace string) {
	_ = e.retireLSPManager(ctx, workspace, nil)
}

func (e *Engine) retireLSPManager(ctx context.Context, workspace string, expected *lsp.Manager) error {
	// The manager leaves lspManagers before the last process is reaped.
	release, admitted := e.beginWorkspaceEffect()
	if !admitted {
		return lsp.ErrClosed
	}
	defer release()
	e.lspMu.Lock()
	if e.lspClosing {
		e.lspMu.Unlock()
		return lsp.ErrClosed
	}
	manager := e.lspManagers[workspace]
	if expected != nil && manager != expected {
		e.lspMu.Unlock()
		return nil
	}
	delete(e.lspManagers, workspace)
	if manager != nil {
		e.lspRetiring.Add(1)
	}
	e.lspMu.Unlock()
	if manager == nil {
		return nil
	}
	defer e.lspRetiring.Done()
	err := manager.CloseContext(ctx)
	if err != nil {
		e.lspMu.Lock()
		if e.lspRetireErr == nil {
			e.lspRetireErr = err
		}
		e.lspMu.Unlock()
	}
	return err
}
