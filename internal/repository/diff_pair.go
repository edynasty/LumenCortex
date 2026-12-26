package repository

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/editing"
)

const (
	// DefaultDiffPairMaxSideBytes bounds each side of a two-sided Git diff pair by default.
	DefaultDiffPairMaxSideBytes = 512 << 10
	// MaxDiffPairSideBytes is the hard per-side upper bound for a Git diff pair.
	MaxDiffPairSideBytes = 1 << 20
	// DefaultDiffPairMaxTotalBytes bounds the combined content of both sides by default.
	DefaultDiffPairMaxTotalBytes = 1 << 20
	// MaxDiffPairTotalBytes is the hard aggregate upper bound for a Git diff pair.
	MaxDiffPairTotalBytes = 2 << 20
	// MaxDiffPairEncodedBytes bounds the serialized JSON representation of a GitDiffPair
	// (including both sides, JSON escaping, metadata, and envelope margin) strictly below
	// the 4 MiB host page limit.
	MaxDiffPairEncodedBytes = (4 << 20) - (64 << 10)

	maxDiffPairAttempts = 3
)

// GitDiffPairMode names the explicit comparison endpoints of a two-sided diff pair (CORE-REQ-18).
type GitDiffPairMode string

const (
	GitDiffPairStaged         GitDiffPairMode = "staged"
	GitDiffPairUnstaged       GitDiffPairMode = "unstaged"
	GitDiffPairHeadToWorktree GitDiffPairMode = "head_to_worktree"
)

// GitDiffPairSideKind identifies which Git or filesystem source produced one side of a pair.
type GitDiffPairSideKind string

const (
	DiffSideHead     GitDiffPairSideKind = "head"
	DiffSideIndex    GitDiffPairSideKind = "index"
	DiffSideWorktree GitDiffPairSideKind = "worktree"
)

// GitDiffPairSideState classifies whether one side carries complete UTF-8 text or why it is absent/omitted.
type GitDiffPairSideState string

const (
	DiffSideComplete GitDiffPairSideState = "complete"
	DiffSideMissing  GitDiffPairSideState = "missing"
	DiffSideBinary   GitDiffPairSideState = "binary"
	DiffSideTooLarge GitDiffPairSideState = "too_large"
	DiffSideOmitted  GitDiffPairSideState = "omitted"
	DiffSideUnmerged GitDiffPairSideState = "unmerged"
)

var (
	// ErrInvalidGitDiffPairRequest reports malformed git.diff.pair arguments.
	ErrInvalidGitDiffPairRequest = errors.New("invalid git diff pair request")
	// ErrNotGitRepository reports a workspace that is not inside a Git working tree.
	ErrNotGitRepository = errors.New("workspace is not a git repository")
	// ErrGitSnapshotConflict reports that HEAD, index, or worktree changed concurrently across all
	// bounded consistency retry attempts, so a consistent two-sided pair could not be established.
	ErrGitSnapshotConflict = errors.New("git snapshot changed concurrently during diff pair capture")
	// ErrGitDiffPairForbiddenPath reports a path escaping the checkout or reaching protected state.
	ErrGitDiffPairForbiddenPath = errors.New("path is not reachable for git diff pair")
)

// DiffPairGuard enforces checkout confinement, symlink escape checks, and protected-state refusal
// on both oldPath and newPath, plus bounded guarded worktree reads.
type DiffPairGuard interface {
	CheckPath(relPath string) error
	ReadWorktree(ctx context.Context, relPath string, maxBytes int) (raw []byte, size int64, tooLarge bool, err error)
}

// GitDiffPairRequest asks for one read-only two-sided diff pair scoped to the service's checkout.
type GitDiffPairRequest struct {
	Path          string
	OldPath       string
	Mode          GitDiffPairMode
	MaxSideBytes  int
	MaxTotalBytes int
	Guard         DiffPairGuard
}

// GitDiffPairSide is one side (left or right) of a two-sided Git diff pair.
type GitDiffPairSide struct {
	Kind          GitDiffPairSideKind  `json:"kind"`
	Path          string               `json:"path"`
	State         GitDiffPairSideState `json:"state"`
	Revision      string               `json:"revision,omitempty"`
	ObjectOID     string               `json:"objectOid,omitempty"`
	Mode          string               `json:"mode,omitempty"`
	Size          int64                `json:"size"`
	Binary        bool                 `json:"binary,omitempty"`
	BOM           bool                 `json:"bom,omitempty"`
	EOL           string               `json:"eol,omitempty"`
	Content       string               `json:"content,omitempty"`
	OmittedReason string               `json:"omittedReason,omitempty"`
}

// GitDiffPair is the complete, bounded two-sided comparison result (CORE-REQ-18).
type GitDiffPair struct {
	Mode             GitDiffPairMode `json:"mode"`
	Status           string          `json:"status"`
	OldPath          string          `json:"oldPath"`
	NewPath          string          `json:"newPath"`
	HeadOID          string          `json:"headOid,omitempty"`
	UnbornHead       bool            `json:"unbornHead,omitempty"`
	SnapshotRevision string          `json:"snapshotRevision"`
	Left             GitDiffPairSide `json:"left"`
	Right            GitDiffPairSide `json:"right"`
}

// testHookBeforeDiffPairVerify is an optional test-only synchronization point invoked strictly
// between capturing both sides and verifying snapshot consistency.
var testHookBeforeDiffPairVerify func(attempt int)

// testHookDiffPairGitRunner is an optional package-internal test hook wrapping Git plumbing
// invocations for deterministic authorization-order and malformed/mismatched metadata tests.
var testHookDiffPairGitRunner func(ctx context.Context, dir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error)

// SetTestHookBeforeDiffPairVerify installs a test-only barrier hook; pass nil to clear.
func SetTestHookBeforeDiffPairVerify(fn func(attempt int)) {
	testHookBeforeDiffPairVerify = fn
}

// GitDiffPair captures one read-only, bounded two-sided Git diff pair for a checkout-relative path
// without mutating the Git index or working tree and without invoking external diff/filter drivers.
func (s *Service) GitDiffPair(ctx context.Context, req GitDiffPairRequest) (GitDiffPair, error) {
	if err := ctx.Err(); err != nil {
		return GitDiffPair{}, err
	}
	if req.Mode != GitDiffPairStaged && req.Mode != GitDiffPairUnstaged && req.Mode != GitDiffPairHeadToWorktree {
		return GitDiffPair{}, fmt.Errorf("%w: unsupported mode %q", ErrInvalidGitDiffPairRequest, req.Mode)
	}
	if req.MaxSideBytes < 0 || req.MaxTotalBytes < 0 {
		return GitDiffPair{}, fmt.Errorf("%w: byte limits must not be negative", ErrInvalidGitDiffPairRequest)
	}
	maxSide := req.MaxSideBytes
	if maxSide == 0 {
		maxSide = DefaultDiffPairMaxSideBytes
	}
	if maxSide > MaxDiffPairSideBytes {
		maxSide = MaxDiffPairSideBytes
	}
	maxTotal := req.MaxTotalBytes
	if maxTotal == 0 {
		maxTotal = DefaultDiffPairMaxTotalBytes
	}
	if maxTotal > MaxDiffPairTotalBytes {
		maxTotal = MaxDiffPairTotalBytes
	}

	reqPath, err := normalizeDiffPairRelPath(req.Path)
	if err != nil {
		return GitDiffPair{}, err
	}
	var reqOldPath string
	if req.OldPath != "" {
		reqOldPath, err = normalizeDiffPairRelPath(req.OldPath)
		if err != nil {
			return GitDiffPair{}, err
		}
	}

	// Verify requested path(s) immediately before invoking Git so forbidden paths are always refused.
	if err := s.checkDiffPairPath(req.Guard, reqPath); err != nil {
		return GitDiffPair{}, err
	}
	if reqOldPath != "" {
		if err := s.checkDiffPairPath(req.Guard, reqOldPath); err != nil {
			return GitDiffPair{}, err
		}
	}

	repoInfo, err := s.inspectGitRepo(ctx)
	if err != nil {
		return GitDiffPair{}, err
	}

	for attempt := 0; attempt < maxDiffPairAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return GitDiffPair{}, err
		}
		pair, consistent, err := s.captureDiffPairAttempt(ctx, repoInfo, req, reqPath, reqOldPath, maxSide, maxTotal, attempt)
		if err != nil {
			return GitDiffPair{}, err
		}
		if consistent {
			return pair, nil
		}
	}
	return GitDiffPair{}, ErrGitSnapshotConflict
}

type gitRepoInfo struct {
	topLevel string
	gitDir   string
	prefix   string // forward-slash prefix ending with "/" if non-empty
}

func diffPairGitArgs(args ...string) []string {
	prefix := []string{
		"--no-optional-locks",
		"--literal-pathspecs",
		"--no-replace-objects",
		"-c", "core.useReplaceRefs=false",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.quotePath=false",
		"-c", "core.pager=cat",
		"-c", "diff.external=",
		"-c", "diff.textconv=",
		"-c", "diff.mnemonicPrefix=false",
		"-c", "protocol.ext.allow=never",
	}
	return append(prefix, args...)
}

func (s *Service) runDiffPairGit(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
	return s.runDiffPairGitInDir(ctx, s.workspace, maxBytes, args...)
}

func (s *Service) runDiffPairGitInDir(ctx context.Context, dir string, maxBytes int, args ...string) ([]byte, bool, error) {
	next := func() ([]byte, bool, error) {
		return runBoundedExactEnv(ctx, dir, maxBytes, sanitizedGitEnv(), snapshotGit(), diffPairGitArgs(args...)...)
	}
	if hook := testHookDiffPairGitRunner; hook != nil {
		return hook(ctx, dir, maxBytes, args, next)
	}
	return next()
}

func (s *Service) inspectGitRepo(ctx context.Context) (gitRepoInfo, error) {
	raw, truncated, err := s.runDiffPairGit(ctx, 64<<10, "rev-parse", "--is-inside-work-tree", "--show-toplevel", "--absolute-git-dir", "--show-prefix")
	if err != nil || truncated {
		if err != nil {
			return gitRepoInfo{}, fmt.Errorf("%w: %v", ErrNotGitRepository, err)
		}
		return gitRepoInfo{}, ErrNotGitRepository
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 4 || lines[0] != "true" || !filepath.IsAbs(lines[1]) || !filepath.IsAbs(lines[2]) {
		return gitRepoInfo{}, ErrNotGitRepository
	}
	info := gitRepoInfo{topLevel: filepath.Clean(lines[1]), gitDir: filepath.Clean(lines[2]), prefix: lines[3]}
	if info.prefix != "" && (!strings.HasSuffix(info.prefix, "/") || !isValidGitRepoPath(strings.TrimSuffix(info.prefix, "/"))) {
		return gitRepoInfo{}, ErrGitDiffPairForbiddenPath
	}
	// Git can report a different work tree via core.worktree, and a .git
	// file can point to another checkout's index even when the top matches.
	checkout, err := os.Stat(filepath.Join(info.topLevel, filepath.FromSlash(info.prefix)))
	if err != nil || !os.SameFile(checkout, s.workspaceInfo) || !info.ownsGitDir() {
		return gitRepoInfo{}, ErrGitDiffPairForbiddenPath
	}
	return info, nil
}

func (r gitRepoInfo) repoPath(checkoutRel string) string {
	if r.prefix == "" {
		return checkoutRel
	}
	return r.prefix + checkoutRel
}

func (r gitRepoInfo) checkoutRel(repoRel string) (string, bool) {
	if !isValidGitRepoPath(repoRel) {
		return "", false
	}
	if r.prefix == "" {
		return repoRel, true
	}
	if !strings.HasPrefix(repoRel, r.prefix) {
		return "", false
	}
	rel := strings.TrimPrefix(repoRel, r.prefix)
	if !isValidGitRepoPath(rel) {
		return "", false
	}
	return rel, true
}

func isValidGitRepoPath(p string) bool {
	if p == "" || strings.ContainsRune(p, 0) {
		return false
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return false
		}
	}
	return true
}

func isValidGitOID(oid string) bool {
	if len(oid) != 40 && len(oid) != 64 {
		return false
	}
	for i := 0; i < len(oid); i++ {
		c := oid[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isValidGitMode(mode string) bool {
	if len(mode) != 6 {
		return false
	}
	for i := 0; i < len(mode); i++ {
		if mode[i] < '0' || mode[i] > '7' {
			return false
		}
	}
	return true
}

func isValidDiffIndexRenameOrCopyCode(code string) bool {
	if len(code) == 0 || (code[0] != 'R' && code[0] != 'C') {
		return false
	}
	for i := 1; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func isValidDiffIndexSinglePathCode(code string) bool {
	if len(code) != 1 {
		return false
	}
	switch code[0] {
	case 'A', 'D', 'M', 'T', 'U', 'X', 'B':
		return true
	default:
		return false
	}
}

func normalizeDiffPairRelPath(raw string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("%w: path is required", ErrInvalidGitDiffPairRequest)
	}
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: path contains NUL byte", ErrInvalidGitDiffPairRequest)
	}
	if filepath.IsAbs(raw) || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) {
		return "", fmt.Errorf("%w: path must be checkout-relative", ErrInvalidGitDiffPairRequest)
	}
	if os.PathSeparator == '\\' && strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("%w: path must use forward slashes", ErrInvalidGitDiffPairRequest)
	}
	if strings.HasSuffix(raw, "/") {
		return "", fmt.Errorf("%w: path must name a file", ErrInvalidGitDiffPairRequest)
	}
	for _, seg := range strings.Split(raw, "/") {
		switch seg {
		case "..":
			return "", fmt.Errorf("%w: %s", ErrGitDiffPairForbiddenPath, raw)
		case ".git":
			return "", fmt.Errorf("%w: .git internal path is forbidden", ErrGitDiffPairForbiddenPath)
		case "", ".":
			return "", fmt.Errorf("%w: non-canonical path %q", ErrInvalidGitDiffPairRequest, raw)
		}
	}
	return raw, nil
}

func (s *Service) checkDiffPairPath(guard DiffPairGuard, relPath string) error {
	if _, err := normalizeDiffPairRelPath(relPath); err != nil {
		return err
	}
	if guard != nil {
		return guard.CheckPath(relPath)
	}
	// Standalone fallback guard when Service is called directly without runtime/toolset.
	abs, err := s.resolve(relPath)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrGitDiffPairForbiddenPath, err)
	}
	realRoot, err := filepath.EvalSymlinks(s.workspace)
	if err != nil {
		return err
	}
	check := abs
	for {
		if _, err := os.Lstat(check); err == nil {
			break
		}
		parent := filepath.Dir(check)
		if parent == check {
			break
		}
		check = parent
	}
	if realPath, err := filepath.EvalSymlinks(check); err == nil {
		rel, rerr := filepath.Rel(realRoot, realPath)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%w: symlink escapes workspace: %s", ErrGitDiffPairForbiddenPath, relPath)
		}
		if s.stateDir != "" {
			realState := s.stateDir
			if rs, err := filepath.EvalSymlinks(s.stateDir); err == nil {
				realState = rs
			}
			srel, serr := filepath.Rel(realState, realPath)
			if serr == nil && srel != ".." && !strings.HasPrefix(srel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("%w: protected state directory: %s", ErrGitDiffPairForbiddenPath, relPath)
			}
		}
	}
	return nil
}

func (s *Service) captureSnapshotToken(ctx context.Context, repo gitRepoInfo, oldPath, newPath string) (diffPairSnapshotToken, error) {
	var tok diffPairSnapshotToken
	headRaw, truncated, err := s.runDiffPairGitInDir(ctx, repo.topLevel, 256, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		tok.unbornHead = true
	} else {
		if truncated {
			return tok, fmt.Errorf("%w: truncated HEAD revision", ErrGitDiffPairForbiddenPath)
		}
		tok.headOID = strings.TrimSpace(string(headRaw))
		if !isValidGitOID(tok.headOID) {
			return tok, fmt.Errorf("%w: malformed HEAD revision", ErrGitDiffPairForbiddenPath)
		}
	}
	indexPath := filepath.Join(repo.gitDir, "index")
	if info, err := os.Stat(indexPath); err == nil {
		tok.indexStat = fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	} else if !errors.Is(err, fs.ErrNotExist) {
		return tok, err
	}
	tok.oldStageHash, err = s.stageToken(ctx, repo, oldPath)
	if err != nil {
		return tok, err
	}
	if newPath != oldPath {
		tok.newStageHash, err = s.stageToken(ctx, repo, newPath)
		if err != nil {
			return tok, err
		}
	} else {
		tok.newStageHash = tok.oldStageHash
	}
	tok.oldWorkStat = statToken(filepath.Join(s.workspace, filepath.FromSlash(oldPath)))
	if newPath != oldPath {
		tok.newWorkStat = statToken(filepath.Join(s.workspace, filepath.FromSlash(newPath)))
	} else {
		tok.newWorkStat = tok.oldWorkStat
	}
	return tok, nil
}

type diffPairSnapshotToken struct {
	headOID      string
	unbornHead   bool
	indexStat    string
	oldStageHash string
	newStageHash string
	oldWorkStat  string
	newWorkStat  string
}

func (s *Service) stageToken(ctx context.Context, repo gitRepoInfo, expectedCheckoutRel string) (string, error) {
	entries, err := s.lsIndexStages(ctx, repo, expectedCheckoutRel)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(h, "%s %s %d\t%s\x00", e.mode, e.oid, e.stage, e.repoPath)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func statToken(absPath string) string {
	info, err := os.Lstat(absPath)
	if err != nil {
		return "missing"
	}
	return fmt.Sprintf("%v:%d:%d", info.Mode(), info.Size(), info.ModTime().UnixNano())
}

type indexStageEntry struct {
	mode     string
	oid      string
	stage    int
	repoPath string
}

func (s *Service) lsIndexStages(ctx context.Context, repo gitRepoInfo, expectedCheckoutRel string) ([]indexStageEntry, error) {
	wantRepoPath := repo.repoPath(expectedCheckoutRel)
	raw, truncated, err := s.runDiffPairGitInDir(ctx, repo.topLevel, 64<<10, "ls-files", "--stage", "--full-name", "-z", "--", wantRepoPath)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, fmt.Errorf("%w: git ls-files output exceeded limit for %s", ErrGitDiffPairForbiddenPath, expectedCheckoutRel)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[len(raw)-1] != 0 {
		return nil, fmt.Errorf("%w: malformed git ls-files output missing NUL terminator", ErrGitDiffPairForbiddenPath)
	}
	parts := bytes.Split(raw[:len(raw)-1], []byte{0})
	out := make([]indexStageEntry, 0, len(parts))
	seenStages := make(map[int]bool, 4)
	sawChild := false
	childPrefix := wantRepoPath + "/"
	for _, rec := range parts {
		if len(rec) == 0 {
			return nil, fmt.Errorf("%w: malformed empty git ls-files record", ErrGitDiffPairForbiddenPath)
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab <= 0 || tab == len(rec)-1 {
			return nil, fmt.Errorf("%w: malformed git ls-files record", ErrGitDiffPairForbiddenPath)
		}
		meta := strings.Fields(string(rec[:tab]))
		if len(meta) != 3 {
			return nil, fmt.Errorf("%w: malformed git ls-files metadata", ErrGitDiffPairForbiddenPath)
		}
		mode, oid := meta[0], meta[1]
		if !isValidGitMode(mode) || !isValidGitOID(oid) {
			return nil, fmt.Errorf("%w: invalid git ls-files mode or object id", ErrGitDiffPairForbiddenPath)
		}
		stage, err := strconv.Atoi(meta[2])
		if err != nil || stage < 0 || stage > 3 {
			return nil, fmt.Errorf("%w: invalid git ls-files stage", ErrGitDiffPairForbiddenPath)
		}
		returnedPath := string(rec[tab+1:])
		if !isValidGitRepoPath(returnedPath) {
			return nil, fmt.Errorf("%w: invalid git ls-files path", ErrGitDiffPairForbiddenPath)
		}
		if returnedPath != wantRepoPath {
			if strings.HasPrefix(returnedPath, childPrefix) {
				// Git ls-files expands directory pathspecs to entries beneath dir/. Never bind
				// child files to a request naming the directory itself.
				sawChild = true
				continue
			}
			return nil, fmt.Errorf("%w: git ls-files returned unexpected path %q for %q", ErrGitDiffPairForbiddenPath, returnedPath, wantRepoPath)
		}
		boundRel, ok := repo.checkoutRel(returnedPath)
		if !ok || boundRel != expectedCheckoutRel {
			return nil, fmt.Errorf("%w: git ls-files path %q does not match checkout path %q", ErrGitDiffPairForbiddenPath, returnedPath, expectedCheckoutRel)
		}
		if seenStages[stage] {
			return nil, fmt.Errorf("%w: duplicate git ls-files stage %d for %q", ErrGitDiffPairForbiddenPath, stage, expectedCheckoutRel)
		}
		seenStages[stage] = true
		out = append(out, indexStageEntry{
			mode:     mode,
			oid:      oid,
			stage:    stage,
			repoPath: returnedPath,
		})
	}
	if sawChild && len(out) > 0 {
		return nil, fmt.Errorf("%w: ambiguous git ls-files output combining exact path and child entries", ErrGitDiffPairForbiddenPath)
	}
	if seenStages[0] && len(out) > 1 {
		return nil, fmt.Errorf("%w: ambiguous git ls-files stages mixing stage 0 with unmerged entries", ErrGitDiffPairForbiddenPath)
	}
	return out, nil
}

func hasUnmergedStage(entries []indexStageEntry) bool {
	for _, e := range entries {
		if e.stage != 0 {
			return true
		}
	}
	return false
}

func (s *Service) resolvePairPaths(ctx context.Context, repo gitRepoInfo, mode GitDiffPairMode, reqPath, reqOldPath string) (oldPath, newPath, detectedStatus string, err error) {
	oldPath, newPath = reqPath, reqPath
	if reqOldPath != "" {
		oldPath = reqOldPath
		return oldPath, newPath, "", nil
	}
	// Staged rename/copy detection uses pure HEAD-tree vs index plumbing (diff-index --cached),
	// never touching the worktree or invoking clean/smudge filters, external diff, or textconv.
	if mode == GitDiffPairStaged || mode == GitDiffPairHeadToWorktree {
		headRaw, headTrunc, herr := s.runDiffPairGitInDir(ctx, repo.topLevel, 256, "rev-parse", "--verify", "-q", "HEAD")
		headOID := strings.TrimSpace(string(headRaw))
		if herr == nil && headOID != "" {
			if headTrunc || !isValidGitOID(headOID) {
				return "", "", "", fmt.Errorf("%w: malformed HEAD revision", ErrGitDiffPairForbiddenPath)
			}
			raw, truncated, derr := s.runDiffPairGitInDir(ctx, repo.topLevel, MaxStatusBytes, "diff-index", "--cached", "--no-ext-diff", "--no-textconv", "--name-status", "-z", "-M", "-C", headOID)
			if derr != nil {
				return "", "", "", derr
			}
			if truncated {
				return "", "", "", ErrGitSnapshotConflict
			}
			if len(raw) == 0 {
				return oldPath, newPath, detectedStatus, nil
			}
			if raw[len(raw)-1] != 0 {
				return "", "", "", fmt.Errorf("%w: malformed git diff-index output missing NUL terminator", ErrGitDiffPairForbiddenPath)
			}
			wantRepoPath := repo.repoPath(reqPath)
			parts := bytes.Split(raw[:len(raw)-1], []byte{0})
			matched := false
			for i := 0; i < len(parts); {
				code := string(parts[i])
				switch {
				case isValidDiffIndexRenameOrCopyCode(code):
					if i+2 >= len(parts) {
						return "", "", "", fmt.Errorf("%w: malformed git diff-index rename/copy record", ErrGitDiffPairForbiddenPath)
					}
					srcRepo, dstRepo := string(parts[i+1]), string(parts[i+2])
					i += 3
					if !isValidGitRepoPath(srcRepo) || !isValidGitRepoPath(dstRepo) {
						return "", "", "", fmt.Errorf("%w: invalid path in git diff-index rename/copy record", ErrGitDiffPairForbiddenPath)
					}
					if dstRepo == wantRepoPath || srcRepo == wantRepoPath {
						srcRel, ok1 := repo.checkoutRel(srcRepo)
						dstRel, ok2 := repo.checkoutRel(dstRepo)
						if !ok1 || !ok2 {
							return "", "", "", fmt.Errorf("%w: rename/copy crosses checkout boundary", ErrGitDiffPairForbiddenPath)
						}
						if matched {
							return "", "", "", fmt.Errorf("%w: ambiguous git diff-index rename/copy metadata for %q", ErrGitDiffPairForbiddenPath, reqPath)
						}
						oldPath, newPath = srcRel, dstRel
						if code[0] == 'R' {
							detectedStatus = "renamed"
						} else {
							detectedStatus = "copied"
						}
						matched = true
					}
				case isValidDiffIndexSinglePathCode(code):
					if i+1 >= len(parts) {
						return "", "", "", fmt.Errorf("%w: malformed git diff-index status record", ErrGitDiffPairForbiddenPath)
					}
					entryPath := string(parts[i+1])
					i += 2
					if !isValidGitRepoPath(entryPath) {
						return "", "", "", fmt.Errorf("%w: invalid path in git diff-index status record", ErrGitDiffPairForbiddenPath)
					}
				default:
					return "", "", "", fmt.Errorf("%w: unrecognized git diff-index status code %q", ErrGitDiffPairForbiddenPath, code)
				}
			}
		}
	}
	return oldPath, newPath, detectedStatus, nil
}

func (s *Service) captureDiffPairAttempt(
	ctx context.Context,
	repo gitRepoInfo,
	req GitDiffPairRequest,
	reqPath, reqOldPath string,
	maxSide, maxTotal, attempt int,
) (GitDiffPair, bool, error) {
	oldPath, newPath, detectedStatus, err := s.resolvePairPaths(ctx, repo, req.Mode, reqPath, reqOldPath)
	if err != nil {
		return GitDiffPair{}, false, err
	}
	// Guard BOTH resolved paths independently before reading any object or worktree file.
	if err := s.checkDiffPairPath(req.Guard, oldPath); err != nil {
		return GitDiffPair{}, false, err
	}
	if newPath != oldPath {
		if err := s.checkDiffPairPath(req.Guard, newPath); err != nil {
			return GitDiffPair{}, false, err
		}
	}

	beforeTok, err := s.captureSnapshotToken(ctx, repo, oldPath, newPath)
	if err != nil {
		return GitDiffPair{}, false, err
	}

	oldStages, err := s.lsIndexStages(ctx, repo, oldPath)
	if err != nil {
		return GitDiffPair{}, false, err
	}
	newStages := oldStages
	if newPath != oldPath {
		newStages, err = s.lsIndexStages(ctx, repo, newPath)
		if err != nil {
			return GitDiffPair{}, false, err
		}
	}
	unmerged := hasUnmergedStage(oldStages) || hasUnmergedStage(newStages)

	var left, right GitDiffPairSide
	switch req.Mode {
	case GitDiffPairStaged:
		left, err = s.readHeadSide(ctx, repo, req.Guard, beforeTok.unbornHead, beforeTok.headOID, oldPath, maxSide)
		if err != nil {
			return GitDiffPair{}, false, err
		}
		if unmerged {
			right = GitDiffPairSide{
				Kind:          DiffSideIndex,
				Path:          newPath,
				State:         DiffSideUnmerged,
				OmittedReason: "unmerged_index_stages",
			}
		} else {
			right, err = s.readIndexSide(ctx, repo, req.Guard, newPath, newStages, maxSide)
			if err != nil {
				return GitDiffPair{}, false, err
			}
		}
	case GitDiffPairUnstaged:
		if unmerged {
			left = GitDiffPairSide{
				Kind:          DiffSideIndex,
				Path:          oldPath,
				State:         DiffSideUnmerged,
				OmittedReason: "unmerged_index_stages",
			}
			right = GitDiffPairSide{
				Kind:          DiffSideWorktree,
				Path:          newPath,
				State:         DiffSideUnmerged,
				OmittedReason: "unmerged_index_stages",
			}
		} else {
			left, err = s.readIndexSide(ctx, repo, req.Guard, oldPath, oldStages, maxSide)
			if err != nil {
				return GitDiffPair{}, false, err
			}
			right, err = s.readWorktreeSide(ctx, req.Guard, newPath, maxSide)
			if err != nil {
				return GitDiffPair{}, false, err
			}
		}
	case GitDiffPairHeadToWorktree:
		left, err = s.readHeadSide(ctx, repo, req.Guard, beforeTok.unbornHead, beforeTok.headOID, oldPath, maxSide)
		if err != nil {
			return GitDiffPair{}, false, err
		}
		if unmerged {
			right = GitDiffPairSide{
				Kind:          DiffSideWorktree,
				Path:          newPath,
				State:         DiffSideUnmerged,
				OmittedReason: "unmerged_index_stages",
			}
		} else {
			right, err = s.readWorktreeSide(ctx, req.Guard, newPath, maxSide)
			if err != nil {
				return GitDiffPair{}, false, err
			}
		}
	}

	if testHookBeforeDiffPairVerify != nil {
		testHookBeforeDiffPairVerify(attempt)
	}

	afterTok, err := s.captureSnapshotToken(ctx, repo, oldPath, newPath)
	if err != nil {
		return GitDiffPair{}, false, err
	}
	if beforeTok != afterTok {
		return GitDiffPair{}, false, nil
	}

	if detectedStatus == "" && left.State == DiffSideMissing && right.State != DiffSideMissing && len(newStages) == 0 && (req.Mode == GitDiffPairUnstaged || req.Mode == GitDiffPairHeadToWorktree) {
		detectedStatus = "untracked"
	}

	// Enforce aggregate byte budget across ALL combinations of complete sides (including single-side
	// responses) and verify serialized JSON overhead against MaxDiffPairEncodedBytes without ever
	// truncating text and claiming "complete".
	enforceDiffPairAggregateBudget(&left, &right, maxTotal)

	status := classifyDiffPairStatus(detectedStatus, unmerged, oldPath, newPath, left, right)
	snapRev := computeDiffPairSnapshotRevision(req.Mode, beforeTok.headOID, status, oldPath, newPath, left, right)

	pair := GitDiffPair{
		Mode:             req.Mode,
		Status:           status,
		OldPath:          oldPath,
		NewPath:          newPath,
		HeadOID:          beforeTok.headOID,
		UnbornHead:       beforeTok.unbornHead,
		SnapshotRevision: snapRev,
		Left:             left,
		Right:            right,
	}
	if pair.Left.State == DiffSideComplete || pair.Right.State == DiffSideComplete {
		if encoded, merr := json.Marshal(pair); merr == nil && len(encoded) > MaxDiffPairEncodedBytes {
			omitCompleteSide(&pair.Left)
			omitCompleteSide(&pair.Right)
			pair.Status = classifyDiffPairStatus(detectedStatus, unmerged, oldPath, newPath, pair.Left, pair.Right)
			pair.SnapshotRevision = computeDiffPairSnapshotRevision(req.Mode, beforeTok.headOID, pair.Status, oldPath, newPath, pair.Left, pair.Right)
		}
	}
	return pair, true, nil
}

func jsonEncodedContentBytes(s string) int64 {
	if s == "" {
		return 0
	}
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return int64(len(s))
	}
	return int64(len(b) - 2)
}

func completeSideBudgetBytes(side GitDiffPairSide) int64 {
	if side.State != DiffSideComplete {
		return 0
	}
	n := side.Size
	if int64(len(side.Content)) > n {
		n = int64(len(side.Content))
	}
	if enc := jsonEncodedContentBytes(side.Content); enc > n {
		n = enc
	}
	return n
}

func omitCompleteSide(side *GitDiffPairSide) {
	if side.State != DiffSideComplete {
		return
	}
	side.State = DiffSideOmitted
	side.Content = ""
	side.OmittedReason = "aggregate_limit_exceeded"
}

func enforceDiffPairAggregateBudget(left, right *GitDiffPairSide, maxTotal int) {
	limit := int64(maxTotal)
	leftBytes := completeSideBudgetBytes(*left)
	rightBytes := completeSideBudgetBytes(*right)
	if leftBytes == 0 && rightBytes == 0 {
		return
	}
	if leftBytes > limit || rightBytes > limit || leftBytes+rightBytes > limit {
		omitCompleteSide(left)
		omitCompleteSide(right)
	}
}

func (s *Service) readHeadSide(ctx context.Context, repo gitRepoInfo, guard DiffPairGuard, unborn bool, headOID, relPath string, maxSide int) (GitDiffPairSide, error) {
	side := GitDiffPairSide{Kind: DiffSideHead, Path: relPath}
	if unborn || headOID == "" {
		side.State = DiffSideMissing
		return side, nil
	}
	wantRepoPath := repo.repoPath(relPath)
	raw, truncated, err := s.runDiffPairGitInDir(ctx, repo.topLevel, 64<<10, "ls-tree", "--full-name", "-z", headOID, "--", wantRepoPath)
	if err != nil {
		return side, err
	}
	if truncated {
		return GitDiffPairSide{}, fmt.Errorf("%w: git ls-tree output exceeded limit for %s", ErrGitDiffPairForbiddenPath, relPath)
	}
	if len(raw) == 0 {
		side.State = DiffSideMissing
		return side, nil
	}
	if raw[len(raw)-1] != 0 {
		return GitDiffPairSide{}, fmt.Errorf("%w: malformed git ls-tree output missing NUL terminator", ErrGitDiffPairForbiddenPath)
	}
	records := bytes.Split(raw[:len(raw)-1], []byte{0})
	if len(records) != 1 || len(records[0]) == 0 {
		return GitDiffPairSide{}, fmt.Errorf("%w: ambiguous git ls-tree output (%d records) for %q", ErrGitDiffPairForbiddenPath, len(records), relPath)
	}
	rec := records[0]
	tab := bytes.IndexByte(rec, '\t')
	if tab <= 0 || tab == len(rec)-1 {
		return GitDiffPairSide{}, fmt.Errorf("%w: malformed git ls-tree record", ErrGitDiffPairForbiddenPath)
	}
	fields := strings.Fields(string(rec[:tab]))
	if len(fields) != 3 {
		return GitDiffPairSide{}, fmt.Errorf("%w: malformed git ls-tree metadata", ErrGitDiffPairForbiddenPath)
	}
	mode, typ, oid := fields[0], fields[1], fields[2]
	returnedPath := string(rec[tab+1:])
	if !isValidGitMode(mode) || !isValidGitOID(oid) || !isValidGitRepoPath(returnedPath) {
		return GitDiffPairSide{}, fmt.Errorf("%w: invalid git ls-tree entry for %q", ErrGitDiffPairForbiddenPath, relPath)
	}
	if typ != "blob" && typ != "tree" && typ != "commit" {
		return GitDiffPairSide{}, fmt.Errorf("%w: invalid git ls-tree object type %q", ErrGitDiffPairForbiddenPath, typ)
	}
	if returnedPath != wantRepoPath {
		return GitDiffPairSide{}, fmt.Errorf("%w: git ls-tree returned unexpected path %q for %q", ErrGitDiffPairForbiddenPath, returnedPath, wantRepoPath)
	}
	boundRel, ok := repo.checkoutRel(returnedPath)
	if !ok || boundRel != relPath {
		return GitDiffPairSide{}, fmt.Errorf("%w: git ls-tree path %q does not match checkout path %q", ErrGitDiffPairForbiddenPath, returnedPath, relPath)
	}
	if typ != "blob" {
		if err := s.checkDiffPairPath(guard, boundRel); err != nil {
			return GitDiffPairSide{}, err
		}
		side.Mode = mode
		side.ObjectOID = oid
		side.State = DiffSideOmitted
		side.OmittedReason = "unsupported_entry"
		return side, nil
	}
	if mode == "120000" {
		if err := s.checkDiffPairPath(guard, boundRel); err != nil {
			return GitDiffPairSide{}, err
		}
		side.Mode = mode
		side.ObjectOID = oid
		side.State = DiffSideOmitted
		side.OmittedReason = "symlink"
		return side, nil
	}
	side.Mode = mode
	side.ObjectOID = oid
	return s.populateAuthorizedBlobSide(ctx, repo, guard, relPath, returnedPath, side, oid, maxSide)
}

func (s *Service) readIndexSide(ctx context.Context, repo gitRepoInfo, guard DiffPairGuard, relPath string, stages []indexStageEntry, maxSide int) (GitDiffPairSide, error) {
	side := GitDiffPairSide{Kind: DiffSideIndex, Path: relPath}
	if len(stages) == 0 {
		side.State = DiffSideMissing
		return side, nil
	}
	if hasUnmergedStage(stages) {
		side.State = DiffSideUnmerged
		side.OmittedReason = "unmerged_index_stages"
		return side, nil
	}
	if len(stages) != 1 {
		return GitDiffPairSide{}, fmt.Errorf("%w: ambiguous index entries (%d) for %q", ErrGitDiffPairForbiddenPath, len(stages), relPath)
	}
	entry := stages[0]
	wantRepoPath := repo.repoPath(relPath)
	if entry.repoPath != wantRepoPath {
		return GitDiffPairSide{}, fmt.Errorf("%w: index entry path %q does not match requested %q", ErrGitDiffPairForbiddenPath, entry.repoPath, wantRepoPath)
	}
	boundRel, ok := repo.checkoutRel(entry.repoPath)
	if !ok || boundRel != relPath {
		return GitDiffPairSide{}, fmt.Errorf("%w: index entry path %q does not match checkout path %q", ErrGitDiffPairForbiddenPath, entry.repoPath, relPath)
	}
	if !isValidGitMode(entry.mode) || !isValidGitOID(entry.oid) {
		return GitDiffPairSide{}, fmt.Errorf("%w: invalid index entry metadata for %q", ErrGitDiffPairForbiddenPath, relPath)
	}
	if entry.mode == "160000" {
		if err := s.checkDiffPairPath(guard, boundRel); err != nil {
			return GitDiffPairSide{}, err
		}
		side.Mode = entry.mode
		side.ObjectOID = entry.oid
		side.State = DiffSideOmitted
		side.OmittedReason = "unsupported_entry"
		return side, nil
	}
	if entry.mode == "120000" {
		if err := s.checkDiffPairPath(guard, boundRel); err != nil {
			return GitDiffPairSide{}, err
		}
		side.Mode = entry.mode
		side.ObjectOID = entry.oid
		side.State = DiffSideOmitted
		side.OmittedReason = "symlink"
		return side, nil
	}
	side.Mode = entry.mode
	side.ObjectOID = entry.oid
	return s.populateAuthorizedBlobSide(ctx, repo, guard, relPath, entry.repoPath, side, entry.oid, maxSide)
}

// populateAuthorizedBlobSide is the single choke point before any git cat-file read. It proves
// that the Git-returned path matches the requested repository-relative and checkout-relative path,
// validates the object ID, and verifies per-side authorization immediately before invoking cat-file.
func (s *Service) populateAuthorizedBlobSide(
	ctx context.Context,
	repo gitRepoInfo,
	guard DiffPairGuard,
	expectedCheckoutRel string,
	gitReturnedRepoPath string,
	side GitDiffPairSide,
	oid string,
	maxSide int,
) (GitDiffPairSide, error) {
	if gitReturnedRepoPath != repo.repoPath(expectedCheckoutRel) {
		return GitDiffPairSide{}, fmt.Errorf("%w: git object path %q does not match requested %q", ErrGitDiffPairForbiddenPath, gitReturnedRepoPath, expectedCheckoutRel)
	}
	boundRel, ok := repo.checkoutRel(gitReturnedRepoPath)
	if !ok || boundRel != expectedCheckoutRel || side.Path != expectedCheckoutRel {
		return GitDiffPairSide{}, fmt.Errorf("%w: git object path %q is not bound to authorized checkout path %q", ErrGitDiffPairForbiddenPath, gitReturnedRepoPath, expectedCheckoutRel)
	}
	if !isValidGitOID(oid) {
		return GitDiffPairSide{}, fmt.Errorf("%w: invalid git object id for %q", ErrGitDiffPairForbiddenPath, expectedCheckoutRel)
	}
	if err := s.checkDiffPairPath(guard, boundRel); err != nil {
		return GitDiffPairSide{}, err
	}
	sizeRaw, sizeTrunc, err := s.runDiffPairGitInDir(ctx, repo.topLevel, 128, "cat-file", "-s", oid)
	if err != nil {
		return GitDiffPairSide{}, err
	}
	if sizeTrunc {
		return GitDiffPairSide{}, fmt.Errorf("%w: truncated git cat-file size output", ErrGitDiffPairForbiddenPath)
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(sizeRaw)), 10, 64)
	if err != nil || size < 0 {
		if err != nil {
			return GitDiffPairSide{}, err
		}
		return GitDiffPairSide{}, fmt.Errorf("%w: invalid negative object size", ErrGitDiffPairForbiddenPath)
	}
	side.Size = size
	if size > int64(maxSide) {
		side.State = DiffSideTooLarge
		side.OmittedReason = "side_limit_exceeded"
		return side, nil
	}
	raw, truncated, err := s.runDiffPairGitInDir(ctx, repo.topLevel, maxSide, "cat-file", "blob", oid)
	if err != nil {
		return GitDiffPairSide{}, err
	}
	if truncated || len(raw) > maxSide {
		side.State = DiffSideTooLarge
		side.OmittedReason = "side_limit_exceeded"
		return side, nil
	}
	if !verifyGitBlobOID(oid, raw) {
		return GitDiffPairSide{}, fmt.Errorf("%w: git cat-file blob bytes do not match object id %s", ErrGitDiffPairForbiddenPath, oid)
	}
	return decodeSideBytes(side, raw), nil
}

func verifyGitBlobOID(oid string, raw []byte) bool {
	header := fmt.Sprintf("blob %d\x00", len(raw))
	switch len(oid) {
	case 40:
		h := sha1.New()
		_, _ = io.WriteString(h, header)
		_, _ = h.Write(raw)
		return hex.EncodeToString(h.Sum(nil)) == oid
	case 64:
		h := sha256.New()
		_, _ = io.WriteString(h, header)
		_, _ = h.Write(raw)
		return hex.EncodeToString(h.Sum(nil)) == oid
	default:
		return false
	}
}

func (s *Service) readWorktreeSide(ctx context.Context, guard DiffPairGuard, relPath string, maxSide int) (GitDiffPairSide, error) {
	if err := s.checkDiffPairPath(guard, relPath); err != nil {
		return GitDiffPairSide{}, err
	}
	side := GitDiffPairSide{Kind: DiffSideWorktree, Path: relPath}
	absPath := filepath.Join(s.workspace, filepath.FromSlash(relPath))
	linfo, lerr := os.Lstat(absPath)
	if lerr != nil {
		if errors.Is(lerr, fs.ErrNotExist) {
			side.State = DiffSideMissing
			return side, nil
		}
		return side, lerr
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		// PathGuard already validated that the symlink does not escape workspace or point at protected state.
		side.Mode = "120000"
		side.State = DiffSideOmitted
		side.OmittedReason = "symlink"
		return side, nil
	}
	if !linfo.Mode().IsRegular() {
		side.State = DiffSideOmitted
		side.OmittedReason = "non_regular_file"
		return side, nil
	}
	if linfo.Mode().Perm()&0o111 != 0 {
		side.Mode = "100755"
	} else {
		side.Mode = "100644"
	}
	var (
		raw      []byte
		size     int64
		tooLarge bool
		err      error
	)
	if guard != nil {
		raw, size, tooLarge, err = guard.ReadWorktree(ctx, relPath, maxSide)
	} else {
		raw, size, tooLarge, err = readWorktreeFallback(absPath, maxSide)
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			side.State = DiffSideMissing
			return side, nil
		}
		return side, err
	}
	side.Size = size
	if tooLarge {
		side.State = DiffSideTooLarge
		side.OmittedReason = "side_limit_exceeded"
		return side, nil
	}
	return decodeSideBytes(side, raw), nil
}

func readWorktreeFallback(absPath string, maxSide int) ([]byte, int64, bool, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, 0, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, false, err
	}
	if info.Size() > int64(maxSide) {
		return nil, info.Size(), true, nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(maxSide)+1))
	if err != nil {
		return nil, 0, false, err
	}
	if len(raw) > maxSide {
		return nil, int64(len(raw)), true, nil
	}
	return raw, int64(len(raw)), false, nil
}

func decodeSideBytes(side GitDiffPairSide, raw []byte) GitDiffPairSide {
	side.Size = int64(len(raw))
	side.Revision = editing.RevOf(raw)
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		side.Binary = true
		side.State = DiffSideBinary
		side.Content = ""
		return side
	}
	bom, eol := editing.Shape(raw)
	side.BOM = bom
	side.EOL = eol
	text := raw
	if bom {
		text = raw[len("\uFEFF"):]
	}
	side.Content = string(text)
	side.State = DiffSideComplete
	return side
}

func classifyDiffPairStatus(detected string, unmerged bool, oldPath, newPath string, left, right GitDiffPairSide) string {
	if unmerged || left.State == DiffSideUnmerged || right.State == DiffSideUnmerged {
		return "unmerged"
	}
	if detected == "renamed" || detected == "copied" {
		return detected
	}
	if oldPath != newPath {
		return "renamed"
	}
	if detected == "untracked" && left.State == DiffSideMissing && right.State != DiffSideMissing {
		return "untracked"
	}
	switch {
	case left.State == DiffSideMissing && right.State == DiffSideMissing:
		return "absent"
	case left.State == DiffSideMissing && right.State != DiffSideMissing:
		return "added"
	case left.State != DiffSideMissing && right.State == DiffSideMissing:
		return "deleted"
	case left.Mode != "" && right.Mode != "" && left.Mode != right.Mode:
		return "modified"
	case left.Revision != "" && right.Revision != "" && left.Revision == right.Revision:
		return "unchanged"
	case left.ObjectOID != "" && right.ObjectOID != "" && left.ObjectOID == right.ObjectOID:
		return "unchanged"
	default:
		return "modified"
	}
}

func computeDiffPairSnapshotRevision(mode GitDiffPairMode, headOID, status, oldPath, newPath string, left, right GitDiffPairSide) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00", mode, headOID, status, oldPath, newPath)
	fmt.Fprintf(h, "%s:%s:%s:%s:%s:%d:%s\x00", left.Kind, left.State, left.Mode, left.ObjectOID, left.Revision, left.Size, left.OmittedReason)
	fmt.Fprintf(h, "%s:%s:%s:%s:%s:%d:%s", right.Kind, right.State, right.Mode, right.ObjectOID, right.Revision, right.Size, right.OmittedReason)
	return "gdp1:" + hex.EncodeToString(h.Sum(nil))
}
