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
		return false
	}
	target := strings.TrimSuffix(string(raw), "\n")
	if !filepath.IsAbs(target) {
		target = filepath.Join(r.gitDir, target)
	}
	linked, err := os.Lstat(target)
	return err == nil && os.SameFile(linked, marker)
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
