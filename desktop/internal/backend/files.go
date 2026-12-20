package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// WorkspaceFile is one checkout file as Core read it for the IDE's editor (CORE-REQ-02): its text
// without a BOM, the revision read_file and edit.committed name, its size and shape.
type WorkspaceFile = lcx.WorkspaceFile

// Stable editor states derived from Host codes and details, never from error text.
const (
	FileNotFound            = "not_found"
	FileTooLarge            = "too_large"
	FileNotRegular          = "not_regular"
	FileWorktreeMissing     = "worktree_missing"
	FileWorktreeNotReady    = "worktree_not_ready"
	FileWorktreeUnavailable = "worktree_unavailable"
	// FileRefused is the Host's PERMISSION_DENIED for a read: a protected path, a path out of the
	// checkout and a withheld grant share the code, and the page says one sentence for all of them.
	FileRefused = "refused"
)

// FileRead is the file the editor shows, or a recognized problem from the Host. Other failures
// (such as no project open or an unexpected I/O error) are returned as errors.
type FileRead struct {
	File    *WorkspaceFile `json:"file,omitempty"`
	Problem string         `json:"problem,omitempty"`
	// Size is omitted when unknown. The Host's PAYLOAD_TOO_LARGE does not provide it.
	Size int64 `json:"size,omitempty"`
}

// ReadWorkspaceFile reads one file of the project checkout through the Host (DT-04b, MIGRATED_HOST).
// Core keeps the read inside the checkout and away from LumenCortex's state; the adapter only
// classifies the Host's stable code. Nothing else is asked after the Host answered: no second
// handshake to guess why a read was refused, no listing to learn a refused file's size.
func (r *Runtime) ReadWorkspaceFile(ctx context.Context, path string) (FileRead, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return FileRead{}, err
	}
	if err := h.supported(hostapi.CapFilesRead); err != nil {
		return FileRead{}, err
	}
	view, err := h.client.ReadFile(ctx, hostapi.ReadFileRequest{Scope: h.client.Workspace(), Path: path})
	return hostFileRead(view, err)
}

// SessionReadWorkspaceFile reads only the session's checkout, never the project as a fallback.
func (r *Runtime) SessionReadWorkspaceFile(ctx context.Context, sessionID, path string) (FileRead, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return FileRead{}, err
	}
	if strings.TrimSpace(sessionID) == "" {
		return FileRead{}, hostapi.NewError(hostapi.CodeInvalidArgument, "session ID is required")
	}
	view, err := h.client.WP8ReadScoped(ctx, hostapi.WP8ReadScopedRequest{Scope: h.client.Session(sessionID), Path: path})
	return hostFileRead(view.File, err)
}

func hostFileRead(view hostapi.FileView, err error) (FileRead, error) {
	if err == nil {
		return FileRead{File: &WorkspaceFile{Path: view.Path, Revision: view.Revision, Size: view.Size, Binary: view.Binary, Content: view.Content, BOM: view.BOM, EOL: view.EOL}}, nil
	}
	switch hostapi.CodeOf(err) {
	case hostapi.CodeNotFound:
		return FileRead{Problem: FileNotFound}, nil
	case hostapi.CodeInvalidArgument:
		return FileRead{Problem: FileNotRegular}, nil
	case hostapi.CodePayloadTooLarge:
		return FileRead{Problem: FileTooLarge}, nil
	case hostapi.CodePermissionDenied:
		return FileRead{Problem: FileRefused}, nil
	case hostapi.CodePreconditionFailed:
		var details struct{ Reason string }
		if hostErr, ok := hostapi.AsError(err); ok && json.Unmarshal(hostErr.Details, &details) == nil {
			switch details.Reason {
			case FileWorktreeMissing, FileWorktreeNotReady, FileWorktreeUnavailable:
				return FileRead{Problem: details.Reason}, nil
			}
		}
	}
	return FileRead{}, err
}

// WorkspacePath is the open workspace root, or "" when none is open.
func (r *Runtime) WorkspacePath() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.workspace
}

// RevealInFinder shows path (workspace-relative, forward slashes; "" for the root) in the macOS Finder.
// The local directory comes from the Host (files.localTarget), which authorizes the target against its
// own listing of the main checkout; Desktop joins no path of its own. A Host refusal ends the operation.
func (r *Runtime) RevealInFinder(ctx context.Context, path string) error {
	return r.revealInFinder(ctx, "", path)
}

// SessionRevealInFinder is RevealInFinder in the session's checkout (its worktree, or the workspace for
// a local session).
func (r *Runtime) SessionRevealInFinder(ctx context.Context, sessionID, path string) error {
	if sessionID == "" {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid session reveal target")
	}
	return r.revealInFinder(ctx, sessionID, path)
}

func (r *Runtime) revealInFinder(ctx context.Context, sessionID, path string) error {
	h, att, err := r.v17Host()
	if err != nil {
		return err
	}
	clean := strings.TrimPrefix(strings.TrimSpace(strings.ReplaceAll(path, "\\", "/")), "/")
	if clean == "." {
		clean = ""
	}
	view, err := h.client.FilesLocalTarget(ctx, hostapi.FilesLocalTargetRequest{Scope: v17Scope(h, sessionID), AttachmentID: att, Path: clean})
	if err != nil {
		return err
	}
	return openInFinder(ctx, view.Path, clean != "")
}

// finderOpenHook is nil in production; tests intercept the macOS open command.
var finderOpenHook func(context.Context, string, bool) error

func openInFinder(ctx context.Context, path string, reveal bool) error {
	if finderOpenHook != nil {
		return finderOpenHook(ctx, path, reveal)
	}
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
