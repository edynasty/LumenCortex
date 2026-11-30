package runtime

import (
	"context"
	"os"

	"github.com/edynasty/LumenCortex/internal/session"
)

// ChildWorktreeDrift is returned by RecoverNativeChild when the retained
// checkout changed or has no trustworthy predecessor sample. Only a Host may
// echo its CurrentDigest in a new Resume attempt. It grants no other action.
type ChildWorktreeDrift = session.ChildWorktreeDrift

// ErrWorktreeUnverifiable carries no paths and offers no confirmation token.
var ErrWorktreeUnverifiable = session.ErrWorktreeUnverifiable

// Caller holds the child's run lock and its worktree lease. Git registration
// and ownership are proven before reading files. Never pass file bodies or
// detailed filesystem errors to a caller or into durable state.
func (e *Engine) childWorktreeDigest(ctx context.Context, c *session.ChildLaunchContract) (string, error) {
	bounded, cancel := context.WithTimeout(ctx, inspectionTimeout)
	defer cancel()
	// The configured managed root and its direct child are directories, not
	// aliases to another checkout. Do not resolve an exchanged root and then
	// offer a token for files outside the original worktree.
	for _, path := range [...]string{e.worktreeRoot, c.Workspace.Path} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return "", ErrInspectionBinding
		}
	}
	svc, err := e.inspectionService(bounded, c.ChildID, c)
	if err != nil {
		return "", err
	}
	digest, err := svc.WorktreeWitnessDigest(bounded, c.Workspace.Branch)
	if err != nil {
		return "", ErrWorktreeUnverifiable
	}
	return digest, nil
}
