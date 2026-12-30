package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Unlike interactive AttachWorktree, an unattended checkout has no authority
// to inherit Git's process environment, run hooks, contact a promisor remote,
// or execute configured filters. Reject rather than silently skipping a filter.
func dispatchGit(ctx context.Context, root string, args ...string) *exec.Cmd {
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false",
		"-c", "core.attributesFile=" + os.DevNull, "-c", "submodule.recurse=false",
		"-c", "protocol.allow=never", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1"}
	return cmd
}

func (e *Engine) createDispatchCheckout(ctx context.Context, planned SessionRuntime) (SessionRuntime, error) {
	root, err := dispatchGit(ctx, e.workspace, "rev-parse", "--show-toplevel").Output()
	if err != nil || !sameDirectory(strings.TrimSuffix(string(root), "\n"), e.workspace) {
		return SessionRuntime{}, ErrWorktreeMissing
	}
	// Both filter.process and the one-shot forms can execute arbitrary code.
	// Include the effective local/worktree config, including includeIf files.
	err = dispatchGit(ctx, e.workspace, "config", "--name-only", "--get-regexp", `^(filter\..*\.(clean|smudge|process)|extensions\.worktreeconfig|core\.sparsecheckout|core\.worktree|core\.alternaterefscommand)$`).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return SessionRuntime{}, ErrHostIntentUnsupported
	}
	head, err := dispatchGit(ctx, e.workspace, "rev-parse", "--verify", "HEAD^{commit}").Output()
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
	planned.Head = strings.TrimSpace(string(head))
	if err := dispatchGit(ctx, e.workspace, "worktree", "add", "-b", planned.Branch, "--", planned.Path, planned.Head).Run(); err != nil {
		return SessionRuntime{}, err
	}
	// Never remove a checkout on a partial or ambiguous return. The planned
	// identity remains attached to the ticket and session for inspection.
	actual, err := dispatchGit(ctx, planned.Path, "rev-parse", "--verify", "HEAD^{commit}").Output()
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
