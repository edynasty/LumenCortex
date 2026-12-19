package runtime

import (
	"context"
	"path/filepath"

	"github.com/edynasty/LumenCortex/internal/lsp"
)

// Host disk-LSP management (CORE-P4-SubWP1): one exact-generation, reference-counted host service
// per Engine and canonical checkout root identity. Keys never cross worktrees and never derive
// from a view: the root is the real checkout path resolved exactly as a run resolves it.

// HostLSPService returns the disk-LSP host service of the canonical checkout root this scope
// resolves to. The root is symlink-resolved so two spellings of one checkout share one instance
// and two distinct checkouts never do.
func (e *Engine) HostLSPService(ctx context.Context, sessionID string) (*lsp.HostService, string, error) {
	root, err := e.hostLSPRoot(ctx, sessionID)
	if err != nil {
		return nil, "", err
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", err
	}
	// The host adapter wraps the SAME manager the tool access of this checkout uses: one server
	// per language per checkout, shared between runs and the host, never a second process.
	manager, err := e.lspManagerFor(real)
	if err != nil {
		return nil, "", err
	}
	return manager.HostService(), real, nil
}

// hostLSPRoot resolves the canonical workspace root of the scope without any view derivation.
func (e *Engine) hostLSPRoot(ctx context.Context, sessionID string) (string, error) {
	if sessionID == "" {
		return e.workspace, nil
	}
	return e.agentWorkspace(ctx, sessionID)
}
