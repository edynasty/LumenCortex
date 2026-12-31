package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/session"
)

const (
	RuntimeLocal    = "local"
	RuntimeWorktree = "worktree"
	// runtimeWorktreeProvisioning is the persisted kind of a planned binding whose worktree is not confirmed. Older
	// readers do not recognize it and fail closed, so the pending state can never be read as an ordinary worktree.
	runtimeWorktreeProvisioning = "worktree_provisioning"
)

type SessionRuntime struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
	Head   string `json:"head,omitempty"`
	// Owner is the session that created the worktree and alone may remove, discard or
	// apply it. A read-only subagent shares its parent's worktree as a borrower. Rows
	// written before W1 have none; worktreeRole derives it (ADR-0005 §1).
	Owner string `json:"owner,omitempty"`
	// Provisioning marks a planned binding whose Git worktree and its confirmation are not committed yet. A pending
	// binding is never usable: it is not a worktree for any tool, lease or conventional cleanup.
	Provisioning bool `json:"provisioning,omitempty"`
}

// SessionRuntime is the operational reader. Pending provisioning, aborted
// children and unresolved first launches block ordinary use of the binding.
// Descriptive and guarded-cleanup readers use recordedRuntime.
func (e *Engine) SessionRuntime(ctx context.Context, sessionID string) (SessionRuntime, error) {
	r, err := e.recordedRuntime(ctx, sessionID)
	if err != nil {
		return SessionRuntime{}, err
	}
	if r.Provisioning {
		return SessionRuntime{}, fmt.Errorf("%w: worktree for %s is not ready", ErrWorktreeMissing, sessionID)
	}
	if err := e.store.CheckChildLaunch(ctx, sessionID, firstChildLaunchFrom(ctx)); err != nil {
		return SessionRuntime{}, err
	}
	return r, nil
}

// recordedRuntime decodes the binding the session row records, including a planned one. Only descriptive or guarded
// cleanup readers may use it.
func (e *Engine) recordedRuntime(ctx context.Context, sessionID string) (SessionRuntime, error) {
	if wp8Marked(ctx) {
		binding, large, err := e.store.RuntimeBindingBounded(ctx, sessionID, MaxHostTaskStateBytes)
		if err != nil {
			return SessionRuntime{}, err
		}
		if large {
			return SessionRuntime{}, ErrContextProjectionTooLarge
		}
		return e.decodeRuntime(binding)
	}
	current, err := e.store.Get(ctx, sessionID)
	if err != nil {
		return SessionRuntime{}, err
	}
	return e.runtimeFromSession(&current)
}

func (e *Engine) runtimeFromSession(current *session.Session) (SessionRuntime, error) {
	raw, err := current.RuntimeBinding()
	if err != nil {
		return SessionRuntime{}, err
	}
	return e.decodeRuntime(raw)
}

func (e *Engine) decodeRuntime(raw json.RawMessage) (SessionRuntime, error) {
	var identity SessionRuntime
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &identity); err != nil {
			return SessionRuntime{}, err
		}
	}
	pending := identity.Kind == runtimeWorktreeProvisioning
	if pending != identity.Provisioning {
		return SessionRuntime{}, errors.New("ambiguous session worktree binding")
	}
	if pending {
		identity.Kind = RuntimeWorktree
	}
	if identity.Kind == "" || identity.Kind == RuntimeLocal {
		return SessionRuntime{Kind: RuntimeLocal, Path: e.workspace}, nil
	}
	if identity.Kind != RuntimeWorktree {
		return SessionRuntime{}, errors.New("unsupported session runtime kind")
	}
	if err := e.validateManagedWorktreePath(identity.Path); err != nil {
		return SessionRuntime{}, err
	}
	return identity, nil
}

// AttachWorktree creates the session's own worktree and binds the session to it. It
// takes the session's run lock (ErrRunHeld while a run holds it).
func (e *Engine) AttachWorktree(ctx context.Context, sessionID, base string) (SessionRuntime, error) {
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		return SessionRuntime{}, err
	}
	defer lock.Release()
	existing, err := e.SessionRuntime(ctx, sessionID)
	if err != nil {
		return SessionRuntime{}, err
	}
	if existing.Kind == RuntimeWorktree {
		return existing, nil
	}
	planned, err := e.plannedWorktree(sessionID, base)
	if err != nil {
		return SessionRuntime{}, err
	}
	identity, receipt, err := e.provisionWorktree(ctx, sessionID, planned)
	if err != nil {
		if receipt.created.Path != "" {
			// DT04-CR-19 Sol Option A: Core never invokes automated directory removal/move as a rollback
			// compensation because POSIX cannot prove atomic source-identity authorization. Leave the
			// created checkout intact on disk for trusted local disposal.
			return SessionRuntime{}, fmt.Errorf("%w (created checkout preserved at %s for manual local disposal; %w)", err, receipt.created.Path, ErrWorktreeAutoMoveUnsupported)
		}
		return SessionRuntime{}, err
	}
	e.announceWorktree(sessionID, identity)
	return identity, nil
}

// plannedWorktree is the binding a session's worktree will have: its base, path and branch. It reads no disk state and
// creates nothing.
func (e *Engine) plannedWorktree(sessionID, base string) (SessionRuntime, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "HEAD"
	}
	short := strings.TrimPrefix(sessionID, "session_")
	if len(short) > 16 {
		short = short[:16]
	}
	path := filepath.Join(e.worktreeRoot, sessionID)
	if err := e.validateManagedWorktreePath(path); err != nil {
		return SessionRuntime{}, err
	}
	return SessionRuntime{Kind: RuntimeWorktree, Path: path, Branch: "lumencortex/" + short, Base: base, Owner: sessionID}, nil
}

// provisionReceipt is what one provisioning invocation proved about its own Git effects. It is ephemeral: the caller
// uses it to compensate exactly what it created, never anything it did not.
type provisionReceipt struct {
	planned   SessionRuntime
	created   SessionRuntime
	attempted bool
}

// provisionWorktree creates the planned Git worktree and commits its binding. The receipt proves only what this
// invocation did: a checkout it did not create is never attributed to it.
func (e *Engine) provisionWorktree(ctx context.Context, sessionID string, planned SessionRuntime) (identity SessionRuntime, receipt provisionReceipt, err error) {
	receipt.planned = planned
	// Creating the parent or a failed git worktree add can leave on-disk state.
	commandeffect.Mark(ctx)
	if err := os.MkdirAll(e.worktreeRoot, 0o755); err != nil {
		return SessionRuntime{}, receipt, err
	}
	receipt.attempted = true
	worktree, err := e.repo.GitCreateWorktree(ctx, planned.Path, planned.Branch, planned.Base)
	if err != nil {
		return SessionRuntime{}, receipt, err
	}
	identity = SessionRuntime{
		Kind:   RuntimeWorktree,
		Path:   filepath.Clean(worktree.Path),
		Branch: worktree.Branch,
		Base:   planned.Base,
		Head:   worktree.Head,
		Owner:  sessionID,
	}
	if identity.Branch == "" {
		identity.Branch = planned.Branch
	}
	receipt.created = identity
	raw, err := json.Marshal(identity)
	if err != nil {
		return identity, receipt, err
	}
	if err := e.store.SetCoreMetadataKey(ctx, sessionID, session.MetadataKeyRuntime, raw); err != nil {
		return identity, receipt, err
	}
	return identity, receipt, nil
}

// announceWorktree publishes a worktree that is bound. It is called only after the binding committed.
func (e *Engine) announceWorktree(sessionID string, identity SessionRuntime) {
	e.events.publish("worktree.created", sessionID, map[string]any{
		"path": identity.Path, "branch": identity.Branch, "base": identity.Base,
	})
}

func (e *Engine) agentWorkspace(ctx context.Context, sessionID string) (string, error) {
	identity, err := e.SessionRuntime(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if identity.Kind == RuntimeLocal {
		return e.workspace, nil
	}
	path := e.worktreeResourcePath(identity.Path)
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		missing := &WorktreeMissingError{SessionID: sessionID, Path: identity.Path, Branch: identity.Branch}
		if identity.Branch != "" {
			head, branchErr := e.repo.GitBranchHead(ctx, identity.Branch)
			missing.BranchExists = branchErr == nil && head != ""
		}
		return "", missing
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("session worktree is not a directory")
	}
	return path, nil
}

// validateManagedWorktreePath allows historical spellings through aliases of the managed
// parent only. A checkout itself cannot alias another directory. Missing checkouts are
// still valid bindings for provisioning, inspection and prune.
func (e *Engine) validateManagedWorktreePath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("worktree path is required")
	}
	root := e.worktreeRoot
	candidate, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if candidate == root || !sameDirectory(filepath.Dir(candidate), root) {
		return errors.New("worktree path is outside the managed worktree root")
	}
	for _, dir := range [...]string{root, e.worktreeResourcePath(candidate)} {
		info, err := os.Lstat(dir)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return err
		case !info.IsDir():
			return fmt.Errorf("managed worktree path is not a directory: %s", dir)
		}
	}
	return nil
}

// worktreeResourcePath is the I/O spelling for a validated binding. Persisted metadata
// and its launch contract retain their original spelling.
func (e *Engine) worktreeResourcePath(path string) string {
	return filepath.Join(e.worktreeRoot, filepath.Base(path))
}
