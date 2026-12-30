package backend

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

const gitWorktreePageSize = 200 // Host API 1.5 maximum

type GitStatus struct {
	Files      []lcx.GitFileStatus `json:"files"`
	Incomplete bool                `json:"incomplete,omitempty"`
}

func appendGitStatusPage(result *GitStatus, page hostapi.WP8GitStatusResponse) {
	for _, file := range page.Files {
		result.Files = append(result.Files, lcx.GitFileStatus(file))
	}
	// Earlier pages also report complete:false while more pages are available.
	result.Incomplete = !page.Complete
}

func (r *Runtime) gitReadScope(sessionID string, sessionScoped bool) (*hostAdapter, hostapi.Scope, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return nil, hostapi.Scope{}, err
	}
	if !sessionScoped {
		return h, h.client.Workspace(), nil
	}
	if sessionID == "" {
		return nil, hostapi.Scope{}, hostapi.NewError(hostapi.CodeInvalidArgument, "session is required")
	}
	return h, h.client.Session(sessionID), nil
}

type GitHistory = hostapi.GitHistory
type GitCommitDetail = hostapi.GitCommitDetail

// Wails only transports Error(), not the Host's structured details. Preserve
// the distinction between an ordinary folder and an older/unsupported host.
func gitHistoryError(err error) error {
	var details struct {
		Reason string `json:"reason"`
	}
	if he, ok := hostapi.AsError(err); ok && he.Code == hostapi.CodePreconditionFailed && json.Unmarshal(he.Details, &details) == nil && details.Reason == "not_git_repository" {
		return errors.New("NOT_GIT_REPOSITORY")
	}
	return err
}

func (r *Runtime) GitHistory(ctx context.Context, sessionID, ref string, limit int) (GitHistory, error) {
	h, scope, err := r.gitReadScope(sessionID, sessionID != "")
	if err != nil {
		return GitHistory{}, err
	}
	v, err := h.client.GitHistory(ctx, hostapi.GitHistoryRequest{Scope: scope, Ref: ref, Limit: limit})
	return v, gitHistoryError(err)
}

func (r *Runtime) GitCommitDetail(ctx context.Context, sessionID, hash string) (GitCommitDetail, error) {
	h, scope, err := r.gitReadScope(sessionID, sessionID != "")
	if err != nil {
		return GitCommitDetail{}, err
	}
	v, err := h.client.GitCommitDetail(ctx, hostapi.GitCommitDetailRequest{Scope: scope, Hash: hash})
	return v, gitHistoryError(err)
}

func (r *Runtime) GitStatus(ctx context.Context) (GitStatus, error) {
	return r.gitStatus(ctx, "", false)
}

func (r *Runtime) SessionGitStatus(ctx context.Context, sessionID string) (GitStatus, error) {
	return r.gitStatus(ctx, sessionID, true)
}

func (r *Runtime) gitStatus(ctx context.Context, sessionID string, sessionScoped bool) (GitStatus, error) {
	h, scope, err := r.gitReadScope(sessionID, sessionScoped)
	if err != nil {
		return GitStatus{}, err
	}
	req := hostapi.WP8GitStatusRequest{Scope: scope, Limit: gitWorktreePageSize}
	var result GitStatus
	for {
		page, err := h.client.WP8GitStatus(ctx, req)
		if err != nil {
			return GitStatus{}, err
		}
		if result.Files == nil {
			result.Files = make([]lcx.GitFileStatus, 0, len(page.Files))
		}
		appendGitStatusPage(&result, page)
		if !page.HasMore {
			return result, nil
		}
		req.Cursor = page.Next
	}
}

func (r *Runtime) GitDiff(ctx context.Context, file string, staged bool) (GitDiff, error) {
	return r.gitDiff(ctx, "", file, false, staged)
}

func (r *Runtime) SessionGitDiff(ctx context.Context, sessionID, file string, staged bool) (GitDiff, error) {
	return r.gitDiff(ctx, sessionID, file, true, staged)
}

func (r *Runtime) gitDiff(ctx context.Context, sessionID, file string, sessionScoped, staged bool) (GitDiff, error) {
	h, scope, err := r.gitReadScope(sessionID, sessionScoped)
	if err != nil {
		return GitDiff{}, err
	}
	v, err := h.client.WP8GitPatch(ctx, hostapi.WP8GitPatchRequest{Scope: scope, Path: file, Staged: staged})
	if err != nil {
		return GitDiff{}, err
	}
	return GitDiff{Path: v.Path, Content: v.Content, Bytes: v.Bytes, Truncated: v.Truncated, Staged: v.Staged}, nil
}

func (h *hostAdapter) inspectWorktree(ctx context.Context, sessionID, kind string) (hostapi.WP8WorktreesInspectResponse, error) {
	if sessionID == "" {
		return hostapi.WP8WorktreesInspectResponse{}, hostapi.NewError(hostapi.CodeInvalidArgument, "session is required")
	}
	return h.client.WP8WorktreesInspect(ctx, hostapi.WP8WorktreesInspectRequest{Scope: h.client.Session(sessionID), Kind: kind})
}

func mapWorktreeRuntime(v *hostapi.WP8WorktreeRuntime) SessionRuntime {
	return SessionRuntime{Kind: v.Kind, Branch: v.Branch, Base: v.Base, Head: v.Head, Owner: v.Owner, Provisioning: v.Provisioning}
}

func (r *Runtime) SessionRuntime(ctx context.Context, sessionID string) (SessionRuntime, error) {
	h, _, err := r.gitReadScope(sessionID, true)
	if err != nil {
		return SessionRuntime{}, err
	}
	view, err := h.inspectWorktree(ctx, sessionID, "runtime")
	if err != nil {
		return SessionRuntime{}, err
	}
	if view.Runtime == nil {
		return SessionRuntime{}, missingInspection("runtime")
	}
	return mapWorktreeRuntime(view.Runtime), nil
}

func (h *hostAdapter) worktreeInspection(ctx context.Context, sessionID string) (WorktreeInspection, error) {
	view, err := h.inspectWorktree(ctx, sessionID, "inspection")
	if err != nil {
		return WorktreeInspection{}, err
	}
	if view.Inspection == nil {
		return WorktreeInspection{}, missingInspection("inspection")
	}
	return inspectionFromHost(sessionID, view.Inspection, view.Incomplete), nil
}

// inspectionFromHost maps the Host's worktree inspection.
func inspectionFromHost(sessionID string, v *hostapi.WP8WorktreeInspection, incomplete bool) WorktreeInspection {
	return WorktreeInspection{Incomplete: incomplete, WorktreeInspection: lcx.WorktreeInspection{
		SessionID: sessionID, RuntimeKind: v.RuntimeKind, Role: v.Role, Owner: v.Owner,
		Branch: v.Branch, CheckoutIdentity: v.CheckoutIdentity, Exists: wp8True(v.Exists),
		Registered: wp8True(v.Registered), BranchExists: wp8True(v.BranchExists), Head: v.Head,
		TargetHead: v.TargetHead, DirtyFiles: v.DirtyFiles, IgnoredFiles: v.IgnoredFiles,
		StatusDigest: v.StatusDigest, TreeWitness: v.TreeWitness, UnappliedCommits: v.UnappliedCommits,
	}}
}

func wp8True(value *bool) bool { return value != nil && *value }

// missingInspection refuses a worktrees.inspect answer without the member its kind names
// (NEON-SUBWP2-N01). Core 1.5 always sets it; a daemon that does not is a broken peer, not a result.
func missingInspection(kind string) error {
	return hostapi.NewError(hostapi.CodeInternal, "worktrees.inspect answered kind "+kind+" without its "+kind)
}

type WorktreeConflictReport struct {
	Conflicts  []WorktreeConflict `json:"conflicts"`
	Incomplete bool               `json:"incomplete"`
}

func (r *Runtime) WorktreeConflicts(ctx context.Context) (WorktreeConflictReport, error) {
	h, scope, err := r.gitReadScope("", false)
	if err != nil {
		return WorktreeConflictReport{}, err
	}
	req := hostapi.WP8WorktreesInspectRequest{Scope: scope, Kind: "conflicts", Limit: gitWorktreePageSize}
	result := WorktreeConflictReport{Conflicts: []WorktreeConflict{}}
	for {
		page, err := h.client.WP8WorktreesInspect(ctx, req)
		if err != nil {
			return WorktreeConflictReport{}, err
		}
		if page.Conflicts == nil {
			return WorktreeConflictReport{}, missingInspection("conflicts")
		}
		result.Incomplete = result.Incomplete || page.Incomplete
		for _, conflict := range *page.Conflicts {
			owners := make([]RuntimeOwner, len(conflict.Owners))
			for i, owner := range conflict.Owners {
				owners[i] = RuntimeOwner{SessionID: owner.SessionID, Kind: owner.Kind, Branch: owner.Branch}
			}
			result.Conflicts = append(result.Conflicts, WorktreeConflict{Path: conflict.Path, Owners: owners})
		}
		if !page.HasMore {
			return result, nil
		}
		req.Cursor = page.Next
	}
}

func (r *Runtime) WorktreeHandoffPlan(ctx context.Context, sessionID string) (WorktreeHandoffPlan, error) {
	h, _, err := r.gitReadScope(sessionID, true)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	view, err := h.inspectWorktree(ctx, sessionID, "plan")
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	v := view.Plan
	if v == nil {
		return WorktreeHandoffPlan{}, missingInspection("plan")
	}
	return WorktreeHandoffPlan{
		SessionID: sessionID, Runtime: mapWorktreeRuntime(&v.Runtime), TargetBranch: v.TargetBranch,
		TargetHead: v.TargetHead, SourceHead: v.SourceHead, Commits: v.Commits, SourceFiles: v.SourceFiles,
		TargetFiles: v.TargetFiles, OverlappingFiles: v.OverlappingFiles, SourceDirty: wp8True(v.SourceDirty),
		TargetDirty: wp8True(v.TargetDirty), CanApply: v.CanApply, BlockedReason: v.BlockedReason,
	}, nil
}
