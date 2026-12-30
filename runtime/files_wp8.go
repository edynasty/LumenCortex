package runtime

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	slashpath "path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

var (
	ErrWP8CheckoutNotReady    = errors.New("checkout not ready")
	ErrWP8CheckoutUnavailable = errors.New("checkout identity unavailable")
)

type WP8Checkout struct {
	root      string
	identity  string
	protected toolset.Protected
	repo      *repository.Service
	sessionID string
	branch    string
	worktree  bool
}

func (c WP8Checkout) Identity() string { return c.identity }

func (e *Engine) WP8OpenCheckout(ctx context.Context, id string) (WP8Checkout, error) {
	if err := ctx.Err(); err != nil {
		return WP8Checkout{}, err
	}
	root := e.workspace
	binding := SessionRuntime{Kind: RuntimeLocal, Path: e.workspace}
	if id != "" {
		r, err := e.recordedRuntime(ctx, id)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return WP8Checkout{}, ctxErr
			}
			if errors.Is(err, session.ErrNotFound) {
				return WP8Checkout{}, err
			}
			return WP8Checkout{}, ErrWP8CheckoutUnavailable
		}
		binding = r
		if r.Provisioning {
			return WP8Checkout{}, ErrWP8CheckoutNotReady
		}
		if r.Kind == RuntimeWorktree {
			role, owner, _, roleErr := e.worktreeRole(ctx, id, r)
			if roleErr != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return WP8Checkout{}, ctxErr
				}
				return WP8Checkout{}, ErrWP8CheckoutUnavailable
			}
			if role == WorktreeUncertain {
				return WP8Checkout{}, ErrWP8CheckoutUnavailable
			}
			if owner != "" && owner != id {
				if err := e.HostSessionAccess(ctx, owner); err != nil {
					return WP8Checkout{}, err
				}
				if _, err := e.store.Get(ctx, owner); err != nil {
					return WP8Checkout{}, err
				}
			}
		}
		root, err = e.agentWorkspace(ctx, id)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return WP8Checkout{}, ctxErr
			}
			var missing *WorktreeMissingError
			if errors.As(err, &missing) {
				return WP8Checkout{}, err
			}
			if errors.Is(err, ErrWorktreeMissing) {
				return WP8Checkout{}, ErrWP8CheckoutNotReady
			}
			return WP8Checkout{}, ErrWP8CheckoutUnavailable
		}
		if r.Kind == RuntimeWorktree {
			list, err := e.repo.GitWorktrees(ctx)
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return WP8Checkout{}, ctxErr
				}
				return WP8Checkout{}, ErrWP8CheckoutUnavailable
			}
			found := false
			for _, item := range list {
				if sameDirectory(item.Path, root) && !item.Detached && !item.Prunable && item.Branch == r.Branch {
					found = true
					break
				}
			}
			if !found {
				return WP8Checkout{}, ErrWP8CheckoutUnavailable
			}
			if fi, err := os.Lstat(filepath.Join(root, ".git")); err != nil || !fi.Mode().IsRegular() {
				return WP8Checkout{}, ErrWP8CheckoutUnavailable
			}
		}
	}
	key := wp8CheckoutRootIdentity(root)
	if key == "" {
		return WP8Checkout{}, ErrWP8CheckoutUnavailable
	}
	repo, err := repository.New(root)
	if err != nil {
		return WP8Checkout{}, ErrWP8CheckoutUnavailable
	}
	if binding.Kind == RuntimeWorktree && !e.repo.OwnsGitCheckout(ctx, repo, binding.Branch) {
		if err := ctx.Err(); err != nil {
			return WP8Checkout{}, err
		}
		return WP8Checkout{}, ErrWP8CheckoutUnavailable
	}
	protected := e.protected
	protected.WP8 = true
	return WP8Checkout{root: root, identity: key, protected: protected, repo: repo, sessionID: id, branch: binding.Branch, worktree: binding.Kind == RuntimeWorktree}, nil
}

func (c WP8Checkout) Authorize(path string, missing bool) (string, error) {
	if !utf8.ValidString(path) || strings.IndexByte(path, 0) >= 0 {
		return "", ErrProtectedPath
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".lumencortex") {
			return "", ErrProtectedPath
		}
	}
	_, rel, err := toolset.ResolveHostPath(c.root, c.protected, path, missing)
	if errors.Is(err, fs.ErrNotExist) {
		if rootErr := c.verifyCheckoutAfterMissing(); rootErr != nil {
			return "", rootErr
		}
	}
	return rel, err
}

func (e *Engine) WP8ReadScoped(ctx context.Context, c WP8Checkout, path string) (WorkspaceFile, error) {
	if _, err := c.Authorize(path, false); err != nil {
		return WorkspaceFile{}, err
	}
	file, err := readWorkspaceFileProtected(ctx, c.root, c.protected, path)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return file, err
	}
	if rootErr := c.verifyCheckoutAfterMissing(); rootErr != nil {
		return WorkspaceFile{}, rootErr
	}
	return WorkspaceFile{}, err
}

func (c WP8Checkout) verifyCheckoutAfterMissing() error {
	if c.sessionID == "" {
		return nil
	}
	info, err := os.Stat(c.root)
	if errors.Is(err, fs.ErrNotExist) {
		return &WorktreeMissingError{SessionID: c.sessionID, Path: c.root, Branch: c.branch}
	}
	if err != nil || !info.IsDir() {
		return ErrWP8CheckoutUnavailable
	}
	if identity := wp8CheckoutRootIdentity(c.root); identity == "" || identity != c.identity {
		return ErrWP8CheckoutUnavailable
	}
	if c.worktree {
		if fi, err := os.Lstat(filepath.Join(c.root, ".git")); err != nil || !fi.Mode().IsRegular() {
			return ErrWP8CheckoutUnavailable
		}
	}
	return nil
}

// WP8Revision is the exact editing revision of the guarded live bytes. An authorized
// missing file has the empty revision; non-regular files are typed read errors.
func (c WP8Checkout) WP8Revision(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	raw, _, err := toolset.ReadHostFile(ctx, c.root, c.protected, path)
	if errors.Is(err, fs.ErrNotExist) {
		if rootErr := c.verifyCheckoutAfterMissing(); rootErr != nil {
			return "", rootErr
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return editing.RevOf(raw), nil
}

// WP8EditDiff diffs editing history with the live endpoint read through this checkout's
// guarded reader, never through the unguarded local editing host.
func (c WP8Checkout) WP8EditDiff(ctx context.Context, e *Engine, path, before, after string) (resolved, patch string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	host, err := toolset.NewHostWriteGuard(c.root, c.protected, nil)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if rootErr := c.verifyCheckoutAfterMissing(); rootErr != nil {
				return "", "", rootErr
			}
		}
		return "", "", err
	}
	if after == "" {
		abs, _, err := host.Resolve(path, true)
		if err != nil {
			return "", "", err
		}
		if fi, statErr := os.Stat(abs); statErr == nil {
			if !fi.Mode().IsRegular() {
				return "", "", toolset.ErrNotRegularFile
			}
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return "", "", statErr
		}
	}
	read := func(abs string) ([]byte, bool, error) {
		raw, _, err := toolset.ReadHostFile(ctx, c.root, c.protected, abs)
		if errors.Is(err, fs.ErrNotExist) {
			if rootErr := c.verifyCheckoutAfterMissing(); rootErr != nil {
				return nil, false, rootErr
			}
			return nil, false, nil
		}
		return raw, err == nil, err
	}
	return e.editing.DiffResolvedWithReader(host, path, before, after, read)
}

type WP8InventoryRow struct {
	Path   string
	Name   string
	Kind   string
	Size   *int64
	Line   int
	Column int
	Text   string
}

func wp8InventoryReason(current, next string) string {
	rank := map[string]int{"": 0, "entries_withheld": 1, "entries_unavailable": 2, "source_cap": 3}
	if rank[next] > rank[current] {
		return next
	}
	return current
}

func (c WP8Checkout) Inventory(ctx context.Context, op, path, query string) ([]WP8InventoryRow, string, string, error) {
	path, err := c.Authorize(path, false)
	if err != nil {
		return nil, "", "", err
	}
	realRoot, err := filepath.EvalSymlinks(c.root)
	if err != nil {
		return nil, "", "", err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(c.root, filepath.FromSlash(path)))
	if err != nil {
		return nil, "", "", err
	}
	targetRel, err := filepath.Rel(realRoot, target)
	if err != nil || !filepath.IsLocal(targetRel) {
		return nil, "", "", toolset.ErrPathEscape
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		return nil, "", "", err
	}
	if op == "list" && !targetInfo.IsDir() {
		return nil, "", "", toolset.ErrNotRegularFile
	}
	rows := make([]WP8InventoryRow, 0)
	reason := ""
	if op == "list" {
		v, err := c.repo.ListDir(ctx, path)
		if err != nil {
			return nil, "", "", err
		}
		for _, entry := range v.Entries {
			if _, err := c.Authorize(entry.Path, false); err != nil {
				reason = wp8InventoryReason(reason, "entries_withheld")
				continue
			}
			row := WP8InventoryRow{Path: entry.Path, Name: entry.Name, Kind: entry.Kind}
			if entry.Kind == repository.DirEntryFile {
				size := entry.Size
				row.Size = &size
			}
			rows = append(rows, row)
		}
		if v.Truncated {
			reason = wp8InventoryReason(reason, "source_cap")
		}
		return rows, reason, "", nil
	}
	engine := ""
	if op == "searchText" {
		engine = "go"
	}
	total, output, visited := 0, 0, 0
	walkErr := filepath.WalkDir(target, func(full string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			reason = wp8InventoryReason(reason, "entries_unavailable")
			return nil
		}
		visited++
		if visited > repository.MaxWalkFiles || len(rows) >= repository.MaxListEntries || total >= 16<<20 || output >= 512<<10 {
			reason = wp8InventoryReason(reason, "source_cap")
			return fs.SkipAll
		}
		underTarget, err := filepath.Rel(target, full)
		if err != nil {
			return err
		}
		rel := path
		if underTarget != "." {
			rel = slashpath.Join(path, filepath.ToSlash(underTarget))
		}
		if path == "" && underTarget == "." {
			rel = "."
		}
		if _, err = c.Authorize(rel, false); err != nil {
			reason = wp8InventoryReason(reason, "entries_withheld")
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if op == "find" {
			candidate := entry.Name()
			if strings.Contains(query, "/") {
				candidate = rel
			}
			ok, err := slashpath.Match(query, candidate)
			if err != nil {
				return err
			}
			if ok {
				rows = append(rows, WP8InventoryRow{Path: rel})
				output += len(rel)
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		raw, _, _, cut, err := toolset.ReadHostFileBounded(ctx, c.root, c.protected, rel, 128<<10)
		if err != nil {
			reason = wp8InventoryReason(reason, "entries_unavailable")
			return nil
		}
		if cut {
			reason = wp8InventoryReason(reason, "source_cap")
			return nil
		}
		total += len(raw)
		if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
			return nil
		}
		for i, line := range bytes.Split(raw, []byte{10}) {
			if n := bytes.Index(line, []byte(query)); n >= 0 {
				if len(rows) >= repository.MaxListEntries || output+len(line)+len(rel) >= 512<<10 {
					reason = wp8InventoryReason(reason, "source_cap")
					return fs.SkipAll
				}
				rows = append(rows, WP8InventoryRow{Path: rel, Line: i + 1, Column: n + 1, Text: string(line)})
				output += len(line) + len(rel)
			}
		}
		return nil
	})
	return rows, reason, engine, walkErr
}

func (c WP8Checkout) Status(ctx context.Context) ([]GitFileStatus, bool, error) {
	rows, cut, err := c.repo.WP8GitStatus(ctx)
	if err != nil {
		return nil, false, err
	}
	kept := make([]GitFileStatus, 0, len(rows))
	for _, row := range rows {
		if _, err := c.Authorize(row.Path, true); err != nil {
			cut = true
			continue
		}
		kept = append(kept, row)
	}
	return kept, !cut, nil
}

type wp8PatchGuard struct {
	runtimeDiffPairGuard
	checkout WP8Checkout
}

func (g wp8PatchGuard) CheckPath(path string) error {
	_, err := g.checkout.Authorize(path, true)
	if err != nil {
		return err
	}
	return nil
}
func (c WP8Checkout) Patch(ctx context.Context, path string, staged bool) (GitDiff, error) {
	return c.repo.WP8GitPatch(ctx, path, staged, wp8PatchGuard{runtimeDiffPairGuard{c.root, c.protected}, c})
}

var ErrGitRevisionUnavailable = repository.ErrGitRevisionUnavailable

func (c WP8Checkout) GitHistory(ctx context.Context, ref string, limit int) (repository.GitHistory, error) {
	return c.repo.WP8GitHistory(ctx, c.branch, ref, limit)
}

func (c WP8Checkout) GitCommitDetail(ctx context.Context, hash string) (repository.GitCommitDetail, error) {
	return c.repo.WP8GitCommitDetail(ctx, c.branch, hash, wp8PatchGuard{runtimeDiffPairGuard{c.root, c.protected}, c})
}

func (e *Engine) WP8EditDiff(ctx context.Context, path, before, after string) (resolved, patch string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	protected := e.protected
	protected.WP8 = true
	c := WP8Checkout{root: e.workspace, protected: protected}
	return c.WP8EditDiff(ctx, e, path, before, after)
}
func WP8UnknownRevision(err error) bool { return editing.CodeOf(err) == editing.CodeUnknownRev }
func (e *Engine) WP8RecordedRuntime(ctx context.Context, id string) (SessionRuntime, error) {
	return e.recordedRuntime(ctx, id)
}
