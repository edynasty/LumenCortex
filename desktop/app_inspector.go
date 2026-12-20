package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// Inspector surfaces that are Desktop integration rather than Core runtime: the workspace tree
// and the Finder reveal go through Core's listing; the terminal is a local pty.

func (a *App) ListDir(path string) (backend.DirListing, error) {
	return a.backend.ListDir(context.Background(), path)
}

func (a *App) SessionListDir(sessionID, path string) (backend.DirListing, error) {
	return a.backend.SessionListDir(context.Background(), sessionID, path)
}

// ReadWorkspaceFile reads one file of the project checkout for the IDE's editor (CORE-REQ-02).
func (a *App) ReadWorkspaceFile(path string) (backend.FileRead, error) {
	return a.backend.ReadWorkspaceFile(context.Background(), path)
}

// SessionReadWorkspaceFile reads one file of the session's checkout (the IDE tethered to a worktree).
func (a *App) SessionReadWorkspaceFile(sessionID, path string) (backend.FileRead, error) {
	return a.backend.SessionReadWorkspaceFile(context.Background(), sessionID, path)
}

func (a *App) RevealInFinder(path string) error {
	return a.backend.RevealInFinder(context.Background(), path)
}

func (a *App) SessionRevealInFinder(sessionID, path string) error {
	return a.backend.SessionRevealInFinder(context.Background(), sessionID, path)
}

// TerminalStart opens a shell in the workspace (or in cwd, a workspace-relative directory) and
// returns its id. Output and exit arrive as terminal:output / terminal:exit events.
func (a *App) TerminalStart(cwd string, cols, rows int) (string, error) {
	if a.isClosed() {
		return "", errAppClosing
	}
	owner := a.backend.Owner()
	if owner.Workspace == "" {
		return "", backend.ErrNoWorkspace
	}
	target := owner.Workspace
	if trimmed := strings.TrimSpace(cwd); trimmed != "" {
		target = trimmed
		if !filepath.IsAbs(target) {
			target = filepath.Join(owner.Workspace, filepath.FromSlash(target))
		}
	}
	realRoot, err := filepath.EvalSymlinks(owner.Workspace)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("terminal directory is outside the workspace")
	}
	if a.isClosed() || a.backend.Generation() != owner.Generation {
		return "", errAppClosing
	}
	if a.backend.InDaemonSession() {
		// Host 1.6 accepts a workspace or session scope, not an arbitrary cwd.
		if rel != "." {
			return "", hostapi.NewError(hostapi.CodeNotSupported, "managed terminals must start at the workspace root")
		}
		return a.startManagedTerminal(owner.Generation, "", cols, rows)
	}
	id, err := a.terminals.StartOwned(owner.Generation, owner.Workspace, real, cols, rows)
	if err != nil {
		return "", err
	}
	if a.isClosed() || a.backend.Generation() != owner.Generation {
		_ = a.terminals.Close(id)
		return "", errAppClosing
	}
	return id, nil
}

// SessionTerminalStart opens a shell at the root of the session's checkout: its worktree, or the
// workspace for a local session (the IDE tethered to that checkout). The directory comes from
// Core's session record, never from the page.
func (a *App) SessionTerminalStart(sessionID string, cols, rows int) (string, error) {
	if a.isClosed() {
		return "", errAppClosing
	}
	owner := a.backend.Owner()
	if owner.Workspace == "" {
		return "", backend.ErrNoWorkspace
	}
	if a.backend.InDaemonSession() {
		if sessionID == "" {
			return "", hostapi.NewError(hostapi.CodeInvalidArgument, "a session ID is required")
		}
		return a.startManagedTerminal(owner.Generation, sessionID, cols, rows)
	}
	root, err := a.backend.SessionCheckoutRoot(context.Background(), sessionID)
	if err != nil {
		return "", err
	}
	if a.isClosed() || a.backend.Generation() != owner.Generation {
		return "", errAppClosing
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	id, err := a.terminals.StartOwned(owner.Generation, owner.Workspace, real, cols, rows)
	if err != nil {
		return "", err
	}
	if a.isClosed() || a.backend.Generation() != owner.Generation {
		_ = a.terminals.Close(id)
		return "", errAppClosing
	}
	return id, nil
}

func (a *App) TerminalWrite(id, data string) error {
	if a.backend.InDaemonSession() {
		return a.withTerminalObserver(id, func(ctx context.Context, observer *backend.ManagedTerminalObserver) error {
			return observer.Write(ctx, data)
		})
	}
	return a.terminals.Write(id, data)
}

func (a *App) TerminalResize(id string, cols, rows int) error {
	if a.backend.InDaemonSession() {
		return a.withTerminalObserver(id, func(ctx context.Context, observer *backend.ManagedTerminalObserver) error {
			return observer.Resize(ctx, cols, rows)
		})
	}
	return a.terminals.Resize(id, cols, rows)
}

func (a *App) TerminalClose(id string) error {
	if a.backend.InDaemonSession() {
		return a.withTerminalObserver(id, func(ctx context.Context, observer *backend.ManagedTerminalObserver) error {
			return observer.Close(ctx)
		})
	}
	return a.terminals.Close(id)
}

func (a *App) emitTerminal(event string, payload any) {
	if a.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(a.ctx, event, payload)
}
