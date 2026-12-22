package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) GetContextGraph(id string) (backend.ContextGraphView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetContextGraph(ctx, id)
}
func (a *App) ExecutionResources(id string) ([]backend.ExecutionResource, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ExecutionResources(ctx, id)
}

func (a *App) GetSessionContextWindow(id string) (hostapi.ContextWindowView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetSessionContextWindow(ctx, id)
}

func (a *App) GetVerification(id string) (hostapi.VerificationView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetVerification(ctx, id)
}

// Inspector surfaces that are Desktop integration rather than Core runtime: the workspace tree
// and the Finder reveal go through Core's listing; the terminal is a daemon-managed shell.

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

// TerminalStart opens a daemon-managed shell at the workspace root and returns its id; cwd may name
// only that root (Host 1.6 accepts a workspace or session scope, not an arbitrary directory). Output
// and exit arrive as terminal:output / terminal:exit events.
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
	if rel != "." {
		return "", hostapi.NewError(hostapi.CodeNotSupported, "managed terminals must start at the workspace root")
	}
	return a.startManagedTerminal(owner.Generation, "", cols, rows)
}

// SessionTerminalStart opens a daemon-managed shell at the root of the session's checkout: its
// worktree, or the workspace for a local session. Core resolves the directory from the session
// record, never from the page.
func (a *App) SessionTerminalStart(sessionID string, cols, rows int) (string, error) {
	if a.isClosed() {
		return "", errAppClosing
	}
	owner := a.backend.Owner()
	if owner.Workspace == "" {
		return "", backend.ErrNoWorkspace
	}
	if sessionID == "" {
		return "", hostapi.NewError(hostapi.CodeInvalidArgument, "a session ID is required")
	}
	return a.startManagedTerminal(owner.Generation, sessionID, cols, rows)
}

func (a *App) TerminalWrite(id, data string) error {
	return a.withTerminalObserver(id, func(ctx context.Context, observer *backend.ManagedTerminalObserver) error {
		return observer.Write(ctx, data)
	})
}

func (a *App) TerminalResize(id string, cols, rows int) error {
	return a.withTerminalObserver(id, func(ctx context.Context, observer *backend.ManagedTerminalObserver) error {
		return observer.Resize(ctx, cols, rows)
	})
}

func (a *App) TerminalClose(id string) error {
	return a.withTerminalObserver(id, func(ctx context.Context, observer *backend.ManagedTerminalObserver) error {
		return observer.Close(ctx)
	})
}

func (a *App) emitTerminal(event string, payload any) {
	if a.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(a.ctx, event, payload)
}

// Editing surfaces for the Desktop inspector: write leases, live edit revisions and the diff of a
// committed change. Core owns the revision store and the leases; these methods only forward.
func (a *App) WriteLeases() ([]backend.WriteLease, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.WriteLeases(ctx)
}

func (a *App) ReleaseWriteLease(request backend.ReleaseWriteLeaseRequest) error {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ReleaseWriteLease(ctx, request)
}

func (a *App) GetFileRevision(path string) (string, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.FileRevision(ctx, path)
}

func (a *App) GetEditDiff(path, beforeRev, afterRev string) (string, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.EditDiff(ctx, path, beforeRev, afterRev)
}
