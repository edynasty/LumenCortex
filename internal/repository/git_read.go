package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// A normal checkout owns its .git directory. A linked worktree must have
// a reciprocal registration: a gitfile alone can select any foreign index.
// A normal initialized submodule registers through core.worktree instead.
func (r gitRepoInfo) ownsGitDir() bool {
	marker, err := os.Lstat(filepath.Join(r.topLevel, ".git"))
	if err != nil {
		return false
	}
	if index, err := os.Lstat(filepath.Join(r.gitDir, "index")); !errors.Is(err, os.ErrNotExist) && (err != nil || !index.Mode().IsRegular()) {
		return false
	}
	if marker.IsDir() {
		dir, err := os.Stat(r.gitDir)
		if err != nil || !os.SameFile(marker, dir) {
			return false
		}
		_, err = os.Lstat(filepath.Join(r.gitDir, "commondir"))
		return errors.Is(err, os.ErrNotExist)
	}
	if !marker.Mode().IsRegular() {
		return false
	}
	raw, ok := readGitMetadata(filepath.Join(r.gitDir, "gitdir"), 8<<10)
	if !ok {
		return r.registeredSubmodule(marker)
	}
	target := strings.TrimSuffix(string(raw), "\n")
	if !filepath.IsAbs(target) {
		target = filepath.Join(r.gitDir, target)
	}
	linked, err := os.Lstat(target)
	return err == nil && os.SameFile(linked, marker)
}

// Require a physical module directory under an ancestor's .git/modules and
// exactly one reciprocal worktree path in its own config. Do not follow
// configuration includes, redirects or a one-sided pointer to another index.
func (r gitRepoInfo) registeredSubmodule(marker os.FileInfo) bool {
	gitDir, err := filepath.EvalSymlinks(r.gitDir)
	if err != nil || gitDir != filepath.Clean(r.gitDir) {
		return false
	}
	for _, name := range []string{"gitdir", "commondir"} {
		if _, err := os.Lstat(filepath.Join(gitDir, name)); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	for parent := filepath.Dir(r.topLevel); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		modules := filepath.Join(parent, ".git", "modules")
		if !strings.HasPrefix(gitDir, modules+string(filepath.Separator)) {
			continue
		}
		config := filepath.Join(gitDir, "config")
		if f, err := os.Lstat(config); err != nil || !f.Mode().IsRegular() || f.Size() > 64<<10 {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		raw, cut, err := runBoundedExactEnv(ctx, r.topLevel, 8<<10, sanitizedGitEnv(), snapshotGit(), "config", "--no-includes", "--file", config, "--null", "--get-all", "core.worktree")
		target, rest, ok := bytes.Cut(raw, []byte{0})
		if err != nil || cut || !ok || len(target) == 0 || len(rest) != 0 {
			return false
		}
		path := string(target)
		if !filepath.IsAbs(path) {
			path = filepath.Join(gitDir, path)
		}
		linked, err := os.Lstat(filepath.Join(path, ".git"))
		return err == nil && os.SameFile(linked, marker)
	}
	return false
}

func readGitMetadata(path string, limit int64) ([]byte, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	return raw, err == nil && int64(len(raw)) == info.Size()
}

// Keep the one-process snapshot path for plain repos. Only prove absence:
// anything that could declare a driver, include another file or enable a
// worktree config goes through Git's own parser, never a partial INI parser.
var indirectGitConfig = regexp.MustCompile(`(?i)filter|include|worktreeconfig`)

func plainGitConfig(dir string) bool {
	gitDir := filepath.Join(dir, ".git")
	if fi, err := os.Lstat(gitDir); err != nil || !fi.IsDir() {
		return false
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "commondir")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	raw, ok := readGitMetadata(filepath.Join(gitDir, "config"), 64<<10)
	return ok && !indirectGitConfig.Match(raw)
}

// Porcelain paths are relative to the worktree, not the directory Git ran in.
// Bind both status and hash-object to the nearest physical checkout. Never
// skip a broken marker to select a parent repository instead.
func (s *Service) snapshotCheckout() (gitRepoInfo, error) {
	root, err := filepath.EvalSymlinks(s.workspace)
	if err != nil {
		return gitRepoInfo{}, err
	}
	if info, err := os.Stat(root); err != nil || !os.SameFile(info, s.workspaceInfo) {
		return gitRepoInfo{}, ErrGitDiffPairForbiddenPath
	}
	for top := root; ; top = filepath.Dir(top) {
		marker := filepath.Join(top, ".git")
		info, err := os.Lstat(marker)
		if errors.Is(err, os.ErrNotExist) {
			if top == filepath.Dir(top) {
				return gitRepoInfo{}, nil
			}
			continue
		}
		if err != nil {
			return gitRepoInfo{}, err
		}
		repo := gitRepoInfo{topLevel: top, gitDir: marker}
		if top != root {
			rel, err := filepath.Rel(top, root)
			if err != nil || !filepath.IsLocal(rel) {
				return gitRepoInfo{}, ErrGitDiffPairForbiddenPath
			}
			repo.prefix = filepath.ToSlash(rel) + "/"
		}
		if info.Mode().IsRegular() {
			raw, ok := readGitMetadata(marker, 8<<10)
			gitDir, found := strings.CutPrefix(strings.TrimRight(string(raw), "\r\n"), "gitdir: ")
			if !ok || !found || gitDir == "" {
				return gitRepoInfo{}, ErrNotGitRepository
			}
			if !filepath.IsAbs(gitDir) {
				gitDir = filepath.Join(top, gitDir)
			}
			repo.gitDir = gitDir
		}
		if !repo.ownsGitDir() {
			return gitRepoInfo{}, ErrGitDiffPairForbiddenPath
		}
		return repo, nil
	}
}

func (s *Service) runSnapshotRead(ctx context.Context, repo gitRepoInfo, maxBytes int, args ...string) ([]byte, bool, error) {
	if repo.gitDir == "" {
		// hash-object also works outside a repository.
		return s.runWorktreeRead(ctx, nil, maxBytes, args...)
	}
	git, env := snapshotGit(), sanitizedGitEnv()
	env = append(env, "GIT_DIR="+repo.gitDir, "GIT_WORK_TREE="+repo.topLevel)
	if repo.gitDir == filepath.Join(repo.topLevel, ".git") {
		if plainGitConfig(repo.topLevel) {
			return runBoundedExactEnv(ctx, s.workspace, maxBytes, env, git, args...)
		}
	} else if raw, ok := readGitMetadata(filepath.Join(repo.gitDir, "commondir"), 64); ok && string(raw) == "../..\n" {
		// Standard linked worktree. Only skip the filter probe when we can
		// pin the exact common directory whose config was checked. Custom
		// layouts, includes and worktree config still use Git's own parser.
		real, err := filepath.EvalSymlinks(repo.gitDir)
		common := filepath.Dir(filepath.Dir(real))
		if err == nil && filepath.Base(common) == ".git" && plainGitConfig(filepath.Dir(common)) {
			env = append(env, "GIT_COMMON_DIR="+common)
			return runBoundedExactEnv(ctx, s.workspace, maxBytes, env, git, args...)
		}
	}
	return s.runFilteredRead(ctx, git, env, maxBytes, args...)
}

// Even status and hash-object can execute external clean/process filters.
// Probe keys only, with includes and the exact same checkout and environment
// as the read. Override each executable key at command scope; never copy its
// value into argv or logs. Required filters are allowed to fail the read.
func (s *Service) runWorktreeRead(ctx context.Context, repo *gitRepoInfo, maxBytes int, args ...string) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	git, env := snapshotGit(), sanitizedGitEnv()
	if repo != nil {
		env = append(env, "GIT_DIR="+repo.gitDir, "GIT_WORK_TREE="+repo.topLevel)
		args = diffPairGitArgs(args...)
	} else if plainGitConfig(s.workspace) {
		// A damaged .git must not silently fall through to an ancestor.
		env = append(env, "GIT_DIR="+filepath.Join(s.workspace, ".git"), "GIT_WORK_TREE="+s.workspace)
		return runBoundedExactEnv(ctx, s.workspace, maxBytes, env, git, args...)
	}
	return s.runFilteredRead(ctx, git, env, maxBytes, args...)
}

func (s *Service) runFilteredRead(ctx context.Context, git string, env []string, maxBytes int, args ...string) ([]byte, bool, error) {
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	raw, cut, err := runBoundedExactEnv(probe, s.workspace, 64<<10, env, git, "config", "--includes", "--name-only", "--null", "--list")
	cancel()
	if err != nil || cut {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, false, errors.New("cannot verify Git filter configuration")
	}
	var overrides []string
	for len(raw) > 0 {
		key, rest, ok := bytes.Cut(raw, []byte{0})
		if !ok {
			return nil, false, errors.New("incomplete Git filter configuration")
		}
		raw = rest
		// Git canonicalizes the section and variable, but driver names
		// are case-sensitive and can contain dots.
		if bytes.HasPrefix(key, []byte("filter.")) && (bytes.HasSuffix(key, []byte(".clean")) || bytes.HasSuffix(key, []byte(".process")) || bytes.HasSuffix(key, []byte(".smudge"))) {
			if bytes.ContainsAny(key, "=\r\n") {
				return nil, false, errors.New("unsafe Git filter name")
			}
			overrides = append(overrides, "-c", string(key)+"=")
		}
	}
	if len(overrides) != 0 {
		args = append(overrides, args...)
	}
	return runBoundedExactEnv(ctx, s.workspace, maxBytes, env, git, args...)
}
