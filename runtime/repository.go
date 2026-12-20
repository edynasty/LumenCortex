package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

type SearchMatch = repository.SearchMatch
type SearchResult = repository.SearchResult
type FileResult = repository.FileResult
type DirEntry = repository.DirEntry
type DirListing = repository.DirListing
type GitFileStatus = repository.GitFileStatus
type GitStatus = repository.GitStatus
type GitDiff = repository.GitDiff
type GitActionResult = repository.GitActionResult
type GitDiffPairMode = repository.GitDiffPairMode
type GitDiffPairSideKind = repository.GitDiffPairSideKind
type GitDiffPairSideState = repository.GitDiffPairSideState
type GitDiffPairSide = repository.GitDiffPairSide
type GitDiffPair = repository.GitDiffPair
type GitDiffPairRequest = repository.GitDiffPairRequest

var (
	ErrInvalidGitDiffPairRequest = repository.ErrInvalidGitDiffPairRequest
	ErrNotGitRepository          = repository.ErrNotGitRepository
	ErrGitSnapshotConflict       = repository.ErrGitSnapshotConflict
	ErrGitDiffPairForbiddenPath  = repository.ErrGitDiffPairForbiddenPath
)

type runtimeDiffPairGuard struct {
	workspace string
	protected toolset.Protected
}

func (g runtimeDiffPairGuard) CheckPath(relPath string) error {
	_, _, err := toolset.ResolveHostPath(g.workspace, g.protected, relPath, true)
	return err
}

func (g runtimeDiffPairGuard) ReadWorktree(ctx context.Context, relPath string, maxBytes int) ([]byte, int64, bool, error) {
	raw, _, size, tooLarge, err := toolset.ReadHostFileBounded(ctx, g.workspace, g.protected, relPath, maxBytes)
	return raw, size, tooLarge, err
}

func (e *Engine) SearchText(ctx context.Context, query, path string, limit int) (SearchResult, error) {
	return e.repo.SearchText(ctx, query, path, limit)
}

func (e *Engine) FindFiles(ctx context.Context, pattern, path string, limit int) (FileResult, error) {
	return e.repo.FindFiles(ctx, pattern, path, limit)
}

func (e *Engine) ListDir(ctx context.Context, path string) (DirListing, error) {
	return e.repo.ListDir(ctx, path)
}

func (e *Engine) GitStatus(ctx context.Context) (GitStatus, error) {
	return e.repo.GitStatus(ctx)
}

func (e *Engine) GitDiff(ctx context.Context, path string, staged bool) (GitDiff, error) {
	return e.repo.GitDiff(ctx, path, staged)
}

// GitDiffPair captures one read-only, bounded two-sided Git diff pair for the workspace checkout
// under the file tools' workspace confinement and protected-state guard (CORE-REQ-18).
func (e *Engine) GitDiffPair(ctx context.Context, req GitDiffPairRequest) (GitDiffPair, error) {
	req.Guard = runtimeDiffPairGuard{workspace: e.workspace, protected: e.protected}
	return e.repo.GitDiffPair(ctx, req)
}

func (e *Engine) GitStage(ctx context.Context, path string) (GitActionResult, error) {
	return e.repo.GitStage(ctx, path)
}

func (e *Engine) GitUnstage(ctx context.Context, path string) (GitActionResult, error) {
	return e.repo.GitUnstage(ctx, path)
}

func (e *Engine) GitRevert(ctx context.Context, path string) (GitActionResult, error) {
	return e.repo.GitRevert(ctx, path)
}

func (e *Engine) GitCommit(ctx context.Context, message string) (GitActionResult, error) {
	return e.repo.GitCommit(ctx, message)
}

func (e *Engine) GitPush(ctx context.Context) (GitActionResult, error) {
	return e.repo.GitPush(ctx)
}

func (e *Engine) sessionRepository(ctx context.Context, sessionID string) (*repository.Service, error) {
	workspace, err := e.agentWorkspace(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if workspace == e.workspace {
		return e.repo, nil
	}
	return repository.New(workspace)
}

// writeSessionRepository runs fn against the session's repository while holding
// the worktree's shared lease, so removal, discard and apply wait for the write.
func (e *Engine) writeSessionRepository(ctx context.Context, sessionID string, fn func(*repository.Service) (GitActionResult, error)) (GitActionResult, error) {
	workspace, lease, err := e.leaseWorkspace(ctx, sessionID)
	if err != nil {
		return GitActionResult{}, err
	}
	defer lease.Release()
	repoService := e.repo
	if workspace != e.workspace {
		if repoService, err = repository.New(workspace); err != nil {
			return GitActionResult{}, err
		}
		// Registration alone does not prove the checkout's .git file still
		// points at its own branch. Check both sides under the write lease.
		binding, err := e.SessionRuntime(ctx, sessionID)
		if err != nil || binding.Kind != RuntimeWorktree || !sameDirectory(binding.Path, workspace) {
			return GitActionResult{}, ErrWorktreeOwnership
		}
		role, owner, _, err := e.worktreeRole(ctx, sessionID, binding)
		if err != nil || role != WorktreeOwner || owner != sessionID {
			return GitActionResult{}, ErrWorktreeOwnership
		}
		if !e.repo.OwnsGitCheckout(ctx, repoService, binding.Branch) {
			return GitActionResult{}, ErrWorktreeOwnership
		}
	}
	return fn(repoService)
}

func (e *Engine) SessionSearchText(ctx context.Context, sessionID, query, path string, limit int) (SearchResult, error) {
	repoService, err := e.sessionRepository(ctx, sessionID)
	if err != nil {
		return SearchResult{}, err
	}
	return repoService.SearchText(ctx, query, path, limit)
}

func (e *Engine) SessionFindFiles(ctx context.Context, sessionID, pattern, path string, limit int) (FileResult, error) {
	repoService, err := e.sessionRepository(ctx, sessionID)
	if err != nil {
		return FileResult{}, err
	}
	return repoService.FindFiles(ctx, pattern, path, limit)
}

// SessionListDir lists one directory of the session's checkout: the workspace for a local
// session, the session's worktree for an isolated one.
func (e *Engine) SessionListDir(ctx context.Context, sessionID, path string) (DirListing, error) {
	repoService, err := e.sessionRepository(ctx, sessionID)
	if err != nil {
		return DirListing{}, err
	}
	return repoService.ListDir(ctx, path)
}

func (e *Engine) SessionGitStatus(ctx context.Context, sessionID string) (GitStatus, error) {
	repoService, err := e.sessionRepository(ctx, sessionID)
	if err != nil {
		return GitStatus{}, err
	}
	return repoService.GitStatus(ctx)
}

func (e *Engine) SessionGitDiff(ctx context.Context, sessionID, path string, staged bool) (GitDiff, error) {
	repoService, err := e.sessionRepository(ctx, sessionID)
	if err != nil {
		return GitDiff{}, err
	}
	return repoService.GitDiff(ctx, path, staged)
}

// SessionGitDiffPair captures one read-only, bounded two-sided Git diff pair on the session's
// checkout (the workspace for a local session, or the session's isolated worktree) (CORE-REQ-18).
func (e *Engine) SessionGitDiffPair(ctx context.Context, sessionID string, req GitDiffPairRequest) (GitDiffPair, error) {
	workspace, err := e.agentWorkspace(ctx, sessionID)
	if err != nil {
		return GitDiffPair{}, err
	}
	repoService := e.repo
	if workspace != e.workspace {
		repoService, err = repository.New(workspace)
		if err != nil {
			return GitDiffPair{}, err
		}
	}
	req.Guard = runtimeDiffPairGuard{workspace: workspace, protected: e.protected}
	return repoService.GitDiffPair(ctx, req)
}

func (e *Engine) SessionGitStage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	return e.writeSessionRepository(ctx, sessionID, func(r *repository.Service) (GitActionResult, error) { return r.GitStage(ctx, path) })
}

func (e *Engine) SessionGitUnstage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	return e.writeSessionRepository(ctx, sessionID, func(r *repository.Service) (GitActionResult, error) { return r.GitUnstage(ctx, path) })
}

func (e *Engine) SessionGitRevert(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	return e.writeSessionRepository(ctx, sessionID, func(r *repository.Service) (GitActionResult, error) { return r.GitRevert(ctx, path) })
}

func (e *Engine) SessionGitCommit(ctx context.Context, sessionID, message string) (GitActionResult, error) {
	return e.writeSessionRepository(ctx, sessionID, func(r *repository.Service) (GitActionResult, error) { return r.GitCommit(ctx, message) })
}

func (e *Engine) SessionGitPush(ctx context.Context, sessionID string) (GitActionResult, error) {
	return e.writeSessionRepository(ctx, sessionID, func(r *repository.Service) (GitActionResult, error) { return r.GitPush(ctx) })
}
