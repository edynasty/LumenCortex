package backend

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Directory listing for the inspector's file tree: Core owns the confinement, the ordering and the
// bound; the adapter only forwards the call.
type DirEntry = lcx.DirEntry
type DirListing = lcx.DirListing

func (r *Runtime) ListDir(ctx context.Context, path string) (DirListing, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return DirListing{}, ErrNoWorkspace
	}
	return engine.ListDir(ctx, path)
}

// SessionListDir lists the session's checkout: the workspace for a local session, its worktree for
// an isolated one.
func (r *Runtime) SessionListDir(ctx context.Context, sessionID, path string) (DirListing, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return DirListing{}, ErrNoWorkspace
	}
	return engine.SessionListDir(ctx, sessionID, path)
}

// WorkspaceFile is one checkout file as Core read it for the IDE's editor (CORE-REQ-02): its text
// without a BOM, the revision read_file and edit.committed name, its size and shape.
type WorkspaceFile = lcx.WorkspaceFile

// Why Core would not read a file, from Core's own sentinels, so the page says one sentence per case
// instead of matching error text.
const (
	FileNotFound        = "not_found"
	FileTooLarge        = "too_large"
	FileNotRegular      = "not_regular"
	FileProtected       = "protected"
	FileWorktreeMissing = "worktree_missing"
)

// FileRead is the file the editor shows, or the reason Core gave for not reading it. Every other
// failure (no project open, an unknown session, an I/O error) is returned as an error.
type FileRead struct {
	File    *WorkspaceFile `json:"file,omitempty"`
	Problem string         `json:"problem,omitempty"`
	// Size is the size Core lists for a file too large to read; 0 when the listing no longer has it.
	Size int64 `json:"size,omitempty"`
}

// ReadWorkspaceFile reads one file of the project checkout through the Host (DT-04b, MIGRATED_HOST).
// Core keeps the read inside the checkout and away from LumenCortex's state; the adapter only
// classifies the Host's stable code. A refusal the Host gives for the call itself (a withheld grant,
// a draining server) stays an error: the page must not read it as a property of the file.
func (r *Runtime) ReadWorkspaceFile(ctx context.Context, path string) (FileRead, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	engine := r.engine
	r.mu.RUnlock()
	if err != nil {
		return FileRead{}, err
	}
	if err := h.supported(hostapi.CapFilesRead); err != nil {
		return FileRead{}, err
	}
	view, err := h.client.ReadFile(ctx, hostapi.ReadFileRequest{Scope: h.client.Workspace(), Path: path})
	if err == nil {
		return FileRead{File: &WorkspaceFile{Path: view.Path, Revision: view.Revision, Size: view.Size, Binary: view.Binary, Content: view.Content, BOM: view.BOM, EOL: view.EOL}}, nil
	}
	switch hostapi.CodeOf(err) {
	case hostapi.CodeNotFound:
		return FileRead{Problem: FileNotFound}, nil
	case hostapi.CodeInvalidArgument:
		// The request always names a path, so Core's only invalid argument here is a target that is
		// not a regular file (a directory, a device).
		return FileRead{Problem: FileNotRegular}, nil
	case hostapi.CodePayloadTooLarge:
		// The Host does not say the size; the listing of the same checkout does. This listing is a
		// registered Embedded transition read (direct-allowlist.json, "ReadWorkspaceFile/tooLargeSize")
		// that runs only after the Host has answered: it never stands in for the read.
		return FileRead{Problem: FileTooLarge, Size: listedSize(path, func(dir string) (DirListing, error) { return engine.ListDir(ctx, dir) })}, nil
	case hostapi.CodePermissionDenied:
		if h.permittedNow(ctx, hostapi.CapFilesRead) {
			return FileRead{Problem: FileProtected}, nil
		}
	}
	return FileRead{}, err
}

// SessionReadWorkspaceFile reads one file of the session's checkout: the workspace for a local
// session, its worktree for an isolated one.
func (r *Runtime) SessionReadWorkspaceFile(ctx context.Context, sessionID, path string) (FileRead, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return FileRead{}, ErrNoWorkspace
	}
	file, err := engine.SessionReadWorkspaceFile(ctx, sessionID, path)
	return fileRead(path, file, err, func(dir string) (DirListing, error) { return engine.SessionListDir(ctx, sessionID, dir) })
}

// fileRead classifies Core's answer by its sentinels. Core's too-large error carries the size only in
// its text, so the size comes from the same checkout's listing instead of from parsing that text.
func fileRead(path string, file WorkspaceFile, err error, list func(dir string) (DirListing, error)) (FileRead, error) {
	if err == nil {
		return FileRead{File: &file}, nil
	}
	switch {
	case errors.Is(err, lcx.ErrWorktreeMissing):
		return FileRead{Problem: FileWorktreeMissing}, nil
	case errors.Is(err, lcx.ErrProtectedPath):
		return FileRead{Problem: FileProtected}, nil
	case errors.Is(err, lcx.ErrFileTooLarge):
		return FileRead{Problem: FileTooLarge, Size: listedSize(path, list)}, nil
	case errors.Is(err, lcx.ErrNotRegularFile):
		return FileRead{Problem: FileNotRegular}, nil
	case errors.Is(err, fs.ErrNotExist):
		return FileRead{Problem: FileNotFound}, nil
	}
	return FileRead{}, err
}

// listedSize is the size the parent directory's listing gives for path's entry, or 0.
func listedSize(path string, list func(dir string) (DirListing, error)) int64 {
	clean := strings.TrimPrefix(strings.ReplaceAll(path, "\\", "/"), "/")
	parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(clean)))
	if parent == "." {
		parent = ""
	}
	listing, err := list(parent)
	if err != nil {
		return 0
	}
	name := filepath.Base(filepath.FromSlash(clean))
	for _, entry := range listing.Entries {
		if entry.Name == name && entry.Kind == "file" {
			return entry.Size
		}
	}
	return 0
}

// WorkspacePath is the open workspace root, or "" when none is open.
func (r *Runtime) WorkspacePath() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.workspace
}

// RevealInFinder shows path (workspace-relative, forward slashes) in the macOS Finder. The path is
// resolved the way Core resolves a listing: the parent directory must list inside the workspace,
// and the entry must be one of that listing's names, so a crafted path cannot reveal something
// outside the project.
func (r *Runtime) RevealInFinder(ctx context.Context, path string) error {
	workspace := r.WorkspacePath()
	if workspace == "" {
		return ErrNoWorkspace
	}
	return revealListed(ctx, workspace, path, func(dir string) (DirListing, error) { return r.ListDir(ctx, dir) })
}

// SessionRevealInFinder is RevealInFinder in the session's checkout (the IDE tethered to a
// worktree): the same listing rule, through the session's listing.
func (r *Runtime) SessionRevealInFinder(ctx context.Context, sessionID, path string) error {
	root, err := r.SessionCheckoutRoot(ctx, sessionID)
	if err != nil {
		return err
	}
	return revealListed(ctx, root, path, func(dir string) (DirListing, error) { return r.SessionListDir(ctx, sessionID, dir) })
}

// SessionCheckoutRoot is the directory a session works in: its worktree, or the workspace for a
// local session. Core's session record names it; no caller supplies a path.
func (r *Runtime) SessionCheckoutRoot(ctx context.Context, sessionID string) (string, error) {
	identity, err := r.SessionRuntime(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if identity.Kind == RuntimeWorktree {
		// Core writes the path with the worktree. Without one there is no directory Core names, and the
		// project root is not it: a shell or a reveal there would act on another checkout (I3T-IR-O02).
		if identity.Path == "" {
			return "", fmt.Errorf("session %s works in a worktree with no recorded path", sessionID)
		}
		return identity.Path, nil
	}
	workspace := r.WorkspacePath()
	if workspace == "" {
		return "", ErrNoWorkspace
	}
	return workspace, nil
}

// revealListed opens root, or reveals root/path when list (rooted at root) names the entry.
func revealListed(ctx context.Context, root, path string, list func(dir string) (DirListing, error)) error {
	clean := strings.TrimSpace(strings.ReplaceAll(path, "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." {
		return openInFinder(ctx, root, false)
	}
	parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(clean)))
	if parent == "." {
		parent = ""
	}
	name := filepath.Base(filepath.FromSlash(clean))
	listing, err := list(parent)
	if err != nil {
		return err
	}
	found := false
	for _, entry := range listing.Entries {
		if entry.Name == name {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("%s is not in the checkout listing", clean)
	}
	return openInFinder(ctx, filepath.Join(root, filepath.FromSlash(clean)), true)
}

// openInFinder is the macOS reveal call. A test replaces it: actually opening Finder from a test
// run would be a visible side effect of no value.
var openInFinder = func(ctx context.Context, path string, reveal bool) error {
	args := []string{path}
	if reveal {
		args = []string{"-R", path}
	}
	cmd := exec.CommandContext(ctx, "open", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		message := strings.TrimSpace(string(out))
		if message == "" {
			message = err.Error()
		}
		return errors.New(message)
	}
	return nil
}
