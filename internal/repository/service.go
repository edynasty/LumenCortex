package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
)

const (
	DefaultSearchResults = 200
	MaxSearchResults     = 1000
	MaxSearchBytes       = 512 << 10
	MaxDiffBytes         = 1 << 20
	MaxStatusBytes       = 512 << 10
	MaxFallbackFileBytes = 1 << 20
	MaxWalkFiles         = 20000
)

type Service struct {
	workspace     string
	workspaceInfo os.FileInfo
	// stateDir, when set, is an absolute private directory no inspection may read or hash (see WithInspectionStateDir).
	stateDir          string
	workspaceExcludes []string
	legacyDir         string
	legacyState       func(string) bool
	searchExcluded    []os.FileInfo
	searchBytes       int
}

// WithInspectionStateDir returns a copy of the service that refuses to inspect any path at or under dir, the engine's
// private state. It is a shallow copy: the service itself is unchanged, and no generic method reads the directory.
func (s *Service) WithInspectionStateDir(dir string) *Service {
	c := *s
	if dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			c.stateDir = filepath.Clean(abs)
		}
	}
	return &c
}

type SearchMatch struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column,omitempty"`
	Text   string `json:"text"`
}

type SearchResult struct {
	Matches   []SearchMatch `json:"matches"`
	Truncated bool          `json:"truncated"`
	Engine    string        `json:"engine"`
}

type FileResult struct {
	Paths     []string `json:"paths"`
	Truncated bool     `json:"truncated"`
}

type GitFileStatus struct {
	Path     string `json:"path"`
	Index    string `json:"index"`
	Worktree string `json:"worktree"`
}

type GitStatus struct {
	Files []GitFileStatus `json:"files"`
}

type GitDiff struct {
	Path      string `json:"path,omitempty"`
	Content   string `json:"content"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"`
	Staged    bool   `json:"staged"`
}

type GitActionResult struct {
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

func New(workspace string) (*Service, error) {
	if strings.TrimSpace(workspace) == "" {
		return nil, errors.New("workspace is required")
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("workspace is not a directory")
	}
	return &Service{workspace: abs, workspaceInfo: info}, nil
}

func (s *Service) GitStatus(ctx context.Context) (GitStatus, error) {
	raw, _, err := s.runWorktreeRead(ctx, nil, MaxStatusBytes, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=dirty")
	if err != nil {
		return GitStatus{}, err
	}
	return GitStatus{Files: parseStatus(raw)}, nil
}

// WorkspaceState compares HEAD, porcelain status and dirty path metadata in Git, or a bounded
// metadata digest outside Git, even when Git is not installed. If either observation is unknown,
// callers must assume a change. Neither token is proof of file contents.
func (s *Service) WorkspaceState(ctx context.Context) (token string, ok bool) {
	snap := s.SnapshotWorkspace(ctx)
	if snap.OK && snap.Complete {
		return snap.Ref(), true
	}
	if snap.gitDir != nil || ctx.Err() != nil {
		return "", false
	}
	// A failed checkout lookup is not proof of a plain directory. Require
	// Git's discovery error (or a missing binary) and the tree walk's checks.
	env := append(sanitizedGitEnv(), "LC_ALL=C")
	head, _, err := runBoundedExactEnv(ctx, s.workspace, 256, env, snapshotGit(),
		"rev-parse", "--verify", "-q", "HEAD")
	if err != nil && len(head) == 0 && (gitReportedNoRepository(err) || gitMissing(err)) {
		return s.workspaceTreeState(ctx, workspaceTreeEntries, workspaceTreeTimeout)
	}
	return "", false
}

func parseStatus(raw []byte) []GitFileStatus {
	parts := bytes.Split(raw, []byte{0})
	files := make([]GitFileStatus, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		item := parts[i]
		if len(item) < 4 {
			continue
		}
		index, worktree := string(item[0]), string(item[1])
		path := strings.TrimSpace(string(item[3:]))
		if (index == "R" || index == "C") && i+1 < len(parts) {
			i++
			path = strings.TrimSpace(string(parts[i]))
		}
		if path != "" {
			files = append(files, GitFileStatus{Path: filepath.ToSlash(path), Index: index, Worktree: worktree})
		}
	}
	return files
}

func (s *Service) GitDiff(ctx context.Context, relative string, staged bool) (GitDiff, error) {
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--unified=3", "--ignore-submodules=dirty", "--submodule=short"}
	if staged {
		args = append(args, "--cached")
	}
	relative = strings.TrimSpace(relative)
	if relative != "" {
		resolved, err := s.resolve(relative)
		if err != nil {
			return GitDiff{}, err
		}
		rel, _ := filepath.Rel(s.workspace, resolved)
		relative = filepath.ToSlash(rel)
		args = append(args, "--", relative)
	}
	raw, truncated, err := s.runWorktreeRead(ctx, nil, MaxDiffBytes, diffPairGitArgs(args...)...)
	if err != nil {
		return GitDiff{}, err
	}
	return GitDiff{
		Path: relative, Content: string(raw), Bytes: len(raw), Truncated: truncated, Staged: staged,
	}, nil
}

// OwnsGitCheckout checks the reverse link as well as the branch. A different
// repository can have an identically named branch, and replacing a linked
// worktree's .git file need not change the main repository's registration.
func (s *Service) OwnsGitCheckout(ctx context.Context, checkout *Service, branch string) bool {
	common, cut, err := s.runDiffPairGit(ctx, 8<<10, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || cut || branch == "" {
		return false
	}
	meta, err := checkout.inspectGitRepo(ctx)
	if err != nil || meta.prefix != "" {
		return false
	}
	registered, err := os.Stat(filepath.Join(strings.TrimSuffix(string(common), "\n"), "worktrees"))
	if err != nil {
		return false
	}
	gitDir, err := filepath.EvalSymlinks(meta.gitDir)
	if err != nil {
		return false
	}
	parent, err := os.Stat(filepath.Dir(gitDir))
	if err != nil || !os.SameFile(parent, registered) {
		return false
	}
	ref, cut, err := checkout.runDiffPairGit(ctx, 8<<10, "symbolic-ref", "-q", "HEAD")
	return err == nil && !cut && string(ref) == "refs/heads/"+branch+"\n"
}

func (s *Service) GitStage(ctx context.Context, relative string) (GitActionResult, error) {
	path, err := s.gitPath(relative)
	if err != nil {
		return GitActionResult{}, err
	}
	if err := s.checkGitFileSpec(ctx, path, false); err != nil {
		return GitActionResult{}, err
	}
	return s.gitMutation(ctx, "add", "--", path)
}

func (s *Service) GitUnstage(ctx context.Context, relative string) (GitActionResult, error) {
	path, err := s.gitPath(relative)
	if err != nil {
		return GitActionResult{}, err
	}
	if err := s.checkGitFileSpec(ctx, path, true); err != nil {
		return GitActionResult{}, err
	}
	return s.gitMutation(ctx, "restore", "--staged", "--", path)
}

func (s *Service) GitRevert(ctx context.Context, relative string) (GitActionResult, error) {
	path, err := s.gitPath(relative)
	if err != nil {
		return GitActionResult{}, err
	}
	if err := s.checkGitFileSpec(ctx, path, false); err != nil {
		return GitActionResult{}, err
	}
	// Never infer deletion authority from a trimmed or truncated status row.
	raw, cut, err := s.runDiffPairGit(ctx, len(path)+1, "ls-files", "-z", "--others", "--exclude-standard", "--", path)
	if err != nil {
		return GitActionResult{}, err
	}
	if cut || (len(raw) != 0 && string(raw) != path+"\x00") {
		return GitActionResult{}, ErrGitDiffPairForbiddenPath
	}
	if len(raw) != 0 {
		if err := removeUntrackedGitFile(ctx, s.workspace, path); err != nil {
			return GitActionResult{}, err
		}
		return GitActionResult{Output: "removed untracked file " + path}, nil
	}
	return s.gitMutation(ctx, "restore", "--worktree", "--", path)
}

// Even a literal path can select a whole deleted directory. Verify both the
// index and (for restore --staged) its source tree before touching either.
func (s *Service) checkGitFileSpec(ctx context.Context, path string, staged bool) error {
	check := func(args ...string) error {
		raw, cut, err := s.runDiffPairGit(ctx, 4*(len(path)+1), args...)
		if err != nil {
			return err
		}
		if cut {
			return ErrGitDiffPairForbiddenPath
		}
		for len(raw) != 0 {
			name, rest, ok := bytes.Cut(raw, []byte{0})
			if !ok || string(name) != path {
				return ErrGitDiffPairForbiddenPath
			}
			raw = rest
		}
		return nil
	}
	if err := check("ls-files", "-z", "--", path); err != nil || !staged {
		return err
	}
	return check("ls-tree", "-r", "--name-only", "-z", "HEAD", "--", path)
}

func (s *Service) GitCommit(ctx context.Context, message string) (GitActionResult, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return GitActionResult{}, errors.New("commit message is required")
	}
	return s.gitMutation(ctx, "commit", "-m", message)
}

func (s *Service) GitPush(ctx context.Context) (GitActionResult, error) {
	// Always select a single local branch. In particular, never let a
	// configured wildcard refspec, mirror or push.followTags export local
	// dispatch and delivery refs. Detached checkouts have no branch to push.
	raw, err := DispatchGit(ctx, s.workspace, "symbolic-ref", "--quiet", "HEAD").Output()
	ref := strings.TrimSuffix(string(raw), "\n")
	if err != nil || !strings.HasPrefix(ref, "refs/heads/") || DispatchGit(ctx, s.workspace, "check-ref-format", ref).Run() != nil {
		return GitActionResult{}, errors.New("push requires a checked-out local branch")
	}
	branch := "branch." + strings.TrimPrefix(ref, "refs/heads/")
	remote := "origin"
	for _, key := range []string{branch + ".pushRemote", "remote.pushDefault", branch + ".remote"} {
		out, err := DispatchGit(ctx, s.workspace, "config", "--get", key).Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			continue
		}
		remote = strings.TrimSuffix(string(out), "\n")
		if err != nil || remote == "" || strings.ContainsAny(remote, "\n\r") {
			return GitActionResult{}, errors.New("invalid push remote")
		}
		break
	}
	return s.gitMutation(ctx, "-c", "remote."+remote+".mirror=false", "push", "--no-follow-tags", "--recurse-submodules=no", "--", remote, ref+":"+ref)
}

// A read may stop at its output limit; a mutation must drain to completion and
// report the actual exit status even after its output has been truncated.
func (s *Service) gitMutation(ctx context.Context, args ...string) (GitActionResult, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--literal-pathspecs"}, args...)...)
	cmd.Dir = s.workspace
	cmd.WaitDelay = 2 * time.Second
	stdout := &cappedWriter{max: MaxStatusBytes + 1}
	stderr := &cappedWriter{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return GitActionResult{}, err
	}
	commandeffect.Mark(ctx)
	err := cmd.Wait()
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if err != nil && stderr.buf.Len() != 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.buf.String()))
	}
	raw := stdout.buf.Bytes()
	return GitActionResult{Output: string(raw[:min(len(raw), MaxStatusBytes)]), Truncated: len(raw) > MaxStatusBytes}, err
}

func (s *Service) gitPath(relative string) (string, error) {
	relative = strings.TrimSpace(relative)
	if relative == "" {
		return "", errors.New("git path is required")
	}
	absolute, err := s.resolve(relative)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(s.workspace, absolute)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func (s *Service) resolve(relative string) (string, error) {
	relative = strings.TrimSpace(relative)
	if relative == "" || relative == "." {
		return s.workspace, nil
	}
	path := relative
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.workspace, path)
	}
	path = filepath.Clean(path)
	rel, err := filepath.Rel(s.workspace, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace: %s", relative)
	}
	return path, nil
}

func normalizeLimit(limit int) int {
	if limit <= 0 {
		return DefaultSearchResults
	}
	if limit > MaxSearchResults {
		return MaxSearchResults
	}
	return limit
}

type cappedWriter struct {
	buf bytes.Buffer
	max int
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	original := len(p)
	remaining := w.max - w.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		_, _ = w.buf.Write(p)
	}
	return original, nil
}

func runBounded(ctx context.Context, dir string, maxBytes int, name string, args ...string) ([]byte, bool, error) {
	return runBoundedEnv(ctx, dir, maxBytes, nil, name, args...)
}

// runBoundedEnv is runBounded with extra environment entries appended to the process environment.
func runBoundedEnv(ctx context.Context, dir string, maxBytes int, env []string, name string, args ...string) ([]byte, bool, error) {
	var fullEnv []string
	if len(env) > 0 {
		fullEnv = append(os.Environ(), env...)
	}
	return runBoundedExactEnv(ctx, dir, maxBytes, fullEnv, name, args...)
}

// runBoundedExactEnv runs a bounded subprocess with an explicit environment slice when non-nil.
func runBoundedExactEnv(ctx context.Context, dir string, maxBytes int, fullEnv []string, name string, args ...string) ([]byte, bool, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = dir
	if fullEnv != nil {
		cmd.Env = fullEnv
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	stderr := &cappedWriter{max: 64 << 10}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	// A cancelled command can leave a child holding stdout. Unblock our read before
	// Wait instead of relying on EOF from that child.
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stop()
	data, readErr := io.ReadAll(io.LimitReader(stdout, int64(maxBytes)+1))
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, truncated, ctx.Err()
	}
	if truncated {
		waitErr = nil
	}
	if readErr != nil {
		return nil, truncated, readErr
	}
	if waitErr != nil {
		if exit, ok := waitErr.(*exec.ExitError); ok {
			exit.Stderr = stderr.buf.Bytes()
		}
		message := strings.TrimSpace(stderr.buf.String())
		if message != "" {
			return data, truncated, fmt.Errorf("%w: %s", waitErr, message)
		}
		return data, truncated, waitErr
	}
	return data, truncated, nil
}

// noReplaceGitArgs prefixes a read-only Git command so it never takes optional locks and never
// interprets Git replacement refs, even when repo-local core.useReplaceRefs=true is configured.
func noReplaceGitArgs(args ...string) []string {
	prefix := []string{
		"--no-optional-locks",
		"--no-replace-objects",
		"-c", "core.useReplaceRefs=false",
	}
	return append(prefix, args...)
}

// noReplaceGitEnv returns a copy of os.Environ() with replacement-object environment overrides
// (and any keys superseded by extra) stripped, and GIT_NO_REPLACE_OBJECTS=1 plus extra forced.
func noReplaceGitEnv(extra ...string) []string {
	stripped := map[string]bool{
		"GIT_NO_REPLACE_OBJECTS": true,
		"GIT_REPLACE_REF_BASE":   true,
	}
	for _, entry := range extra {
		if k, _, ok := strings.Cut(entry, "="); ok {
			stripped[k] = true
		}
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+1+len(extra))
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || stripped[k] {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, "GIT_NO_REPLACE_OBJECTS=1")
	return append(out, extra...)
}

// Read commands select a checkout by directory, never by inherited Git state
// (including a caller's private index, object store, config or trace targets).
func sanitizedGitEnv() []string {
	env := os.Environ()
	out := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if len(key) >= 4 && strings.EqualFold(key[:4], "GIT_") || strings.EqualFold(key, "SSH_ASKPASS") || strings.EqualFold(key, "PAGER") {
			continue
		}
		out = append(out, entry)
	}
	return append(out,
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_PAGER=cat",
		"GIT_CONFIG_COUNT=5",
		"GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=core.hooksPath", "GIT_CONFIG_VALUE_1="+os.DevNull,
		"GIT_CONFIG_KEY_2=status.submoduleSummary", "GIT_CONFIG_VALUE_2=false",
		"GIT_CONFIG_KEY_3=submodule.recurse", "GIT_CONFIG_VALUE_3=false",
		"GIT_CONFIG_KEY_4=core.useReplaceRefs", "GIT_CONFIG_VALUE_4=false",
	)
}
