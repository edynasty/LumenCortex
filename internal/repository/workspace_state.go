package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	workspaceTreeEntries = 4096
	workspaceTreeTimeout = 100 * time.Millisecond
)

// WithWorkspaceExcludes skips private trees in non-Git observations. The
// legacy directory can also contain project files; filter only its state names.
func (s *Service) WithWorkspaceExcludes(dirs []string, legacy string, isState func(string) bool) *Service {
	c := *s
	c.workspaceExcludes = slices.Clone(dirs)
	c.legacyDir, c.legacyState = legacy, isState
	return &c
}

// Exit 128 alone can also mean corruption, permissions or a bad configuration.
// Accept only Git's C-locale discovery failure, never an unborn HEAD or an exec error.
func gitReportedNoRepository(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 128 {
		return false
	}
	msg := strings.TrimSpace(string(exit.Stderr))
	return msg == "fatal: not a git repository (or any of the parent directories): .git" ||
		(strings.HasPrefix(msg, "fatal: not a git repository (or any parent up to mount point ") &&
			strings.HasSuffix(msg, ")\nStopping at filesystem boundary (GIT_DISCOVERY_ACROSS_FILESYSTEM not set)."))
}

// Unix LookPath also returns ErrNotFound for a non-executable git. Only
// fall back if every candidate is absent, not inaccessible or broken.
func gitMissing(err error) bool {
	if !errors.Is(err, exec.ErrNotFound) {
		return false
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Lstat(filepath.Join(dir, "git")); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func (s *Service) workspaceTreeState(ctx context.Context, limit int, timeout time.Duration) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if ctx.Err() != nil {
		return "", false
	}
	root, err := filepath.EvalSymlinks(s.workspace)
	if err != nil {
		return "", false
	}
	// Git can give the same diagnostic for a damaged .git directory. Check
	// physical ancestors too, including a workspace opened through a symlink.
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) || ctx.Err() != nil {
			return "", false
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	walk := workspaceTreeWalk{remaining: limit}
	if !walk.exclude(root, s.stateDir) {
		return "", false
	}
	for _, path := range s.workspaceExcludes {
		if ctx.Err() != nil || !walk.exclude(root, path) {
			return "", false
		}
	}
	if s.legacyDir != "" {
		// Match the physical directory, including a symlink into this workspace.
		walk.legacy, err = os.Stat(s.legacyDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", false
		}
		walk.legacyState = s.legacyState
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", false
	}
	defer dir.Close()
	h := sha256.New()
	walk.digest = h
	if !walk.directory(ctx, dir, nil, "", 0) || ctx.Err() != nil {
		return "", false
	}
	return "tree:" + hex.EncodeToString(h.Sum(nil)), true
}

type workspaceTreeWalk struct {
	remaining   int
	private     []string
	legacy      os.FileInfo
	legacyState func(string) bool
	digest      io.Writer
}

// Resolve each configured tree only once. A workspace inside one cannot be
// inspected. Remember nested exclusions even if they do not yet exist.
func (w *workspaceTreeWalk) exclude(root, path string) bool {
	if path == "" {
		return true
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err == nil {
		path = real
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	root, path = strings.ToLower(root), strings.ToLower(path)
	if rel, err := filepath.Rel(path, root); err == nil && filepath.IsLocal(rel) {
		return false
	}
	if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
		w.private = append(w.private, filepath.ToSlash(rel))
	}
	return true
}

func (w *workspaceTreeWalk) directory(ctx context.Context, dir *os.Root, expected os.FileInfo, prefix string, depth int) bool {
	if depth >= maxSearchDepth || ctx.Err() != nil {
		return false
	}
	opened, err := dir.Stat(".")
	if err != nil || expected != nil && !os.SameFile(expected, opened) {
		return false
	}
	// Record every directory including the root, without timestamps that can
	// change just because an excluded child appeared.
	fmt.Fprintf(w.digest, "%s\x00%o\x00", prefix, opened.Mode())
	legacy := w.legacy != nil && os.SameFile(opened, w.legacy)
	// Limit enumeration itself: WalkDir would allocate and sort a whole wide
	// directory before the first callback. Even skipped names cost budget.
	f, err := dir.Open(".")
	if err != nil {
		return false
	}
	names, err := f.Readdirnames(w.remaining + 1)
	f.Close()
	if (err != nil && err != io.EOF) || len(names) > w.remaining || ctx.Err() != nil {
		return false
	}
	w.remaining -= len(names)
	slices.Sort(names)
	for _, name := range names {
		if ctx.Err() != nil {
			return false
		}
		if strings.EqualFold(name, ".git") || strings.EqualFold(name, ".lumencortex") || legacy && w.legacyState(name) {
			continue
		}
		rel := prefix + name
		if len(w.private) != 0 && slices.Contains(w.private, strings.ToLower(rel)) {
			continue
		}
		info, err := dir.Lstat(name)
		if err != nil {
			return false
		}
		if !info.IsDir() {
			fmt.Fprintf(w.digest, "%s\x00%o:%d:%d\x00", rel, info.Mode(), info.Size(), info.ModTime().UnixNano())
			continue
		}
		if name == "node_modules" || name == "dist" || name == "build" {
			continue
		}
		child, err := dir.OpenRoot(name)
		if err != nil {
			return false
		}
		ok := w.directory(ctx, child, info, rel+"/", depth+1)
		child.Close()
		if !ok {
			return false
		}
	}
	return true
}
