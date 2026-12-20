package host

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func validV17GitPath(path string) bool {
	if len(path) > 4096 || !fs.ValidPath(path) || path == "." || strings.TrimSpace(path) != path ||
		strings.HasPrefix(path, "-") || strings.ContainsAny(path, `\:*?[]`) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".lumencortex") {
			return false
		}
	}
	return true
}

func validV17A(req any) bool {
	switch r := req.(type) {
	case *hostapi.GitStageRequest:
		return validV17GitPath(r.Path)
	case *hostapi.GitUnstageRequest:
		return validV17GitPath(r.Path)
	case *hostapi.GitRevertRequest:
		return validV17GitPath(r.Path)
	case *hostapi.GitCommitRequest:
		return len(r.Message) <= 64<<10 && utf8.ValidString(r.Message) && !strings.ContainsRune(r.Message, 0) && strings.TrimSpace(r.Message) != ""
	case *hostapi.GitPushRequest:
		return true
	}
	return false
}

// Only a checkout root can authorize repository-wide commit and push. A registered
// borrowed worktree is readable through WP8 but is never a mutation target.
func authorizeV17Git(ctx context.Context, h *callEnv, sid, path string) error {
	// Do not let a daemon started from a hook or another repository inherit
	// a different worktree, index, object store or ref namespace.
	for _, key := range [...]string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"} {
		if value := os.Getenv(key); value != "" && !(key == "GIT_CONFIG_COUNT" && value == "0") {
			return hostapi.NewError(hostapi.CodePreconditionFailed, "Git checkout overrides are not supported")
		}
	}
	root := h.WorkspacePath()
	if sid != "" {
		binding, err := h.engine.SessionRuntime(ctx, sid)
		if err != nil {
			return hostapi.NewError(hostapi.CodeNotFound, "")
		}
		if binding.Kind == runtime.RuntimeWorktree {
			role, owner, err := h.engine.WP8SubagentRole(ctx, sid, binding)
			if err != nil || role != runtime.WorktreeOwner || owner != sid {
				return hostapi.NewError(hostapi.CodeNotFound, "")
			}
			root = binding.Path
		}
	}
	if err := h.engine.WP8RequireWorktreeRoot(ctx); err != nil {
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if path == "" {
		return nil
	}
	checkout, err := h.engine.WP8OpenCheckout(ctx, sid)
	if err != nil {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	if rel, err := checkout.Authorize(path, true); err != nil || rel != path {
		return hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	// A directory is a recursive pathspec even with Git's literal mode. Reject
	// it and symlinks, allowing missing files so deletions can be staged.
	parts := strings.Split(path, "/")
	for i, part := range parts {
		root = filepath.Join(root, part)
		info, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil || (i < len(parts)-1 && !info.IsDir()) || (i == len(parts)-1 && !info.Mode().IsRegular()) {
			return hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
	}
	return nil
}

func handleV17A(ctx context.Context, h *callEnv, req any) (any, error) {
	var sid, path, arg string
	var workspace func(context.Context, string) (runtime.GitActionResult, error)
	var scoped func(context.Context, string, string) (runtime.GitActionResult, error)
	switch r := req.(type) {
	case *hostapi.GitStageRequest:
		sid, path, arg = r.Scope.SessionID, r.Path, r.Path
		workspace, scoped = h.engine.GitStage, h.engine.SessionGitStage
	case *hostapi.GitUnstageRequest:
		sid, path, arg = r.Scope.SessionID, r.Path, r.Path
		workspace, scoped = h.engine.GitUnstage, h.engine.SessionGitUnstage
	case *hostapi.GitRevertRequest:
		sid, path, arg = r.Scope.SessionID, r.Path, r.Path
		workspace, scoped = h.engine.GitRevert, h.engine.SessionGitRevert
	case *hostapi.GitCommitRequest:
		sid, arg = r.Scope.SessionID, r.Message
		workspace, scoped = h.engine.GitCommit, h.engine.SessionGitCommit
	case *hostapi.GitPushRequest:
		sid = r.Scope.SessionID
	default:
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	if err := authorizeV17Git(ctx, h, sid, path); err != nil {
		return nil, err
	}
	var err error
	h.markEffectInProgress()
	switch {
	case scoped != nil && sid != "":
		_, err = scoped(ctx, sid, arg)
	case workspace != nil:
		_, err = workspace(ctx, arg)
	case sid != "":
		_, err = h.engine.SessionGitPush(ctx, sid)
	default:
		_, err = h.engine.GitPush(ctx)
	}
	// Git diagnostics may echo the subject, checkout root or credentialed URLs.
	// Neither a success projection nor a rejection interpolates any Git text.
	switch {
	case err == nil:
		return hostapi.GitActionView{Completed: true}, nil
	case errors.Is(err, runtime.ErrWorktreeBusy):
		return nil, hostapi.NewError(hostapi.CodeLeaseConflict, "")
	case errors.Is(err, runtime.ErrWorktreeMissing), errors.Is(err, runtime.ErrWorktreeBorrowed), errors.Is(err, runtime.ErrWorktreeOwnership):
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, runtime.ErrGitDiffPairForbiddenPath):
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	case errors.Is(err, runtime.ErrNotGitRepository):
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	default:
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "Git operation failed")
	}
}
