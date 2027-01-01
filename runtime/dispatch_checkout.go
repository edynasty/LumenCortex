package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

func (e *Engine) createDispatchCheckout(ctx context.Context, planned SessionRuntime) (SessionRuntime, error) {
	root, err := repository.DispatchGit(ctx, e.workspace, "rev-parse", "--show-toplevel").Output()
	if err != nil || !sameDirectory(strings.TrimSuffix(string(root), "\n"), e.workspace) {
		return SessionRuntime{}, ErrWorktreeMissing
	}
	if err := repository.CheckDispatchGit(ctx, e.workspace); err != nil {
		return SessionRuntime{}, ErrHostIntentUnsupported
	}
	head, err := repository.DispatchGit(ctx, e.workspace, "rev-parse", "--verify", planned.Base+"^{commit}").Output()
	if err != nil {
		return SessionRuntime{}, ErrWorktreeMissing
	}
	if err := os.MkdirAll(e.worktreeRoot, 0o700); err != nil {
		return SessionRuntime{}, err
	}
	if err := e.validateManagedWorktreePath(planned.Path); err != nil {
		return SessionRuntime{}, err
	}
	if _, err := os.Lstat(planned.Path); !errors.Is(err, os.ErrNotExist) {
		return SessionRuntime{}, ErrWorktreeBusy
	}
	if planned.Base != "HEAD" && planned.Base != strings.TrimSpace(string(head)) {
		return SessionRuntime{}, ErrWorktreeMissing
	}
	planned.Head = strings.TrimSpace(string(head))
	if err := repository.DispatchGit(ctx, e.workspace, "worktree", "add", "-b", planned.Branch, "--", planned.Path, planned.Head).Run(); err != nil {
		return SessionRuntime{}, err
	}
	// Never remove a checkout on a partial or ambiguous return. The planned
	// identity remains attached to the ticket and session for inspection.
	actual, err := repository.DispatchGit(ctx, planned.Path, "rev-parse", "--verify", "HEAD^{commit}").Output()
	if err != nil || !bytes.Equal(head, actual) || filepath.Dir(planned.Path) != e.worktreeRoot {
		return SessionRuntime{}, ErrWorktreeMissing
	}
	return planned, e.validateManagedWorktreePath(planned.Path)
}

// Register a non-operational binding before Git touches disk. There is never
// a moment when an unfinished dispatch session points to the main checkout.
func (e *Engine) createDispatchSession(ctx context.Context, t dispatch.Ticket, planned SessionRuntime) error {
	planned.Kind, planned.Provisioning = runtimeWorktreeProvisioning, true
	metadata, err := json.Marshal(map[string]SessionRuntime{session.MetadataKeyRuntime: planned})
	if err != nil {
		return err
	}
	return e.store.Create(ctx, session.Session{ID: t.Target.SessionID, Goal: "Managed dispatch", Status: "created",
		Metadata: metadata, Executor: session.HarnessBinding{Harness: t.Harness}})
}

// The issuing marker, not a post-hoc observation, is the last cancellable
// admission. Never hold a Home transaction or authority lock over Git I/O.
func (e *Engine) dispatchEffect(ctx context.Context, hooks dispatch.Hooks, t dispatch.Ticket, name string, apply func() error) error {
	if err := e.store.DispatchEffect(ctx, t, name, "planned"); err != nil {
		return err
	}
	if err := hooks.Guard(ctx, func() error {
		return e.store.DispatchEffect(ctx, t, name, "issuing")
	}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := apply(); err != nil {
		return err
	}
	return e.store.DispatchEffect(ctx, t, name, "confirmed")
}
