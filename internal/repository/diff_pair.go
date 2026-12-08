package repository

import (
	"bytes"
	"context"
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
	if strings.TrimSpace(req.OldPath) != "" {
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
	return runBoundedExactEnv(ctx, s.workspace, maxBytes, sanitizedGitEnv(), snapshotGit(), diffPairGitArgs(args...)...)
}

func (s *Service) inspectGitRepo(ctx context.Context) (gitRepoInfo, error) {
	raw, _, err := s.runDiffPairGit(ctx, 64<<10, "rev-parse", "--is-inside-work-tree", "--show-toplevel", "--git-dir", "--show-prefix")
	if err != nil {
		return gitRepoInfo{}, fmt.Errorf("%w: %v", ErrNotGitRepository, err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\r\n"), "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "true" {
		return gitRepoInfo{}, ErrNotGitRepository
	}
	topLevel := strings.TrimSpace(lines[1])
	gitDir := strings.TrimSpace(lines[2])
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(s.workspace, gitDir)
	}
	prefix := ""
	if len(lines) >= 4 {
		prefix = strings.TrimSpace(lines[3])
	}
	return gitRepoInfo{
		topLevel: filepath.Clean(topLevel),
		gitDir:   filepath.Clean(gitDir),
		prefix:   filepath.ToSlash(prefix),
	}, nil
}

func (r gitRepoInfo) repoPath(checkoutRel string) string {
	if r.prefix == "" {
		return checkoutRel
	}
	return strings.TrimSuffix(r.prefix, "/") + "/" + checkoutRel
}

func (r gitRepoInfo) checkoutRel(repoRel string) (string, bool) {
	repoRel = filepath.ToSlash(repoRel)
	if r.prefix == "" {
		return repoRel, true
	}
	if !strings.HasPrefix(repoRel, r.prefix) {
		return "", false
	}
	return strings.TrimPrefix(repoRel, r.prefix), true
}

func normalizeDiffPairRelPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("%w: path is required", ErrInvalidGitDiffPairRequest)
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: path contains NUL byte", ErrInvalidGitDiffPairRequest)
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return "", fmt.Errorf("%w: path must be checkout-relative", ErrInvalidGitDiffPairRequest)
	}
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(p)))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%w: %s", ErrGitDiffPairForbiddenPath, raw)
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") || strings.Contains(cleaned, "/.git/") || strings.HasSuffix(cleaned, "/.git") {
		return "", fmt.Errorf("%w: .git internal path is forbidden", ErrGitDiffPairForbiddenPath)
	}
	return cleaned, nil
}

func (s *Service) checkDiffPairPath(guard DiffPairGuard, relPath string) error {
	if relPath == ".git" || strings.HasPrefix(relPath, ".git/") || strings.Contains(relPath, "/.git/") || strings.HasSuffix(relPath, "/.git") {
		return fmt.Errorf("%w: .git internal path is forbidden", ErrGitDiffPairForbiddenPath)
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
	headRaw, _, err := s.runDiffPairGit(ctx, 256, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		tok.unbornHead = true
	} else {
		tok.headOID = strings.TrimSpace(string(headRaw))
	}
	indexPath := filepath.Join(repo.gitDir, "index")
	if info, err := os.Stat(indexPath); err == nil {
		tok.indexStat = fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	} else if !errors.Is(err, fs.ErrNotExist) {
		return tok, err
	}
	tok.oldStageHash, err = s.stageToken(ctx, repo.repoPath(oldPath))
	if err != nil {
		return tok, err
	}
	if newPath != oldPath {
		tok.newStageHash, err = s.stageToken(ctx, repo.repoPath(newPath))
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

func (s *Service) stageToken(ctx context.Context, repoRel string) (string, error) {
	raw, _, err := s.runDiffPairGit(ctx, 64<<10, "ls-files", "--stage", "-z", "--", repoRel)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func statToken(absPath string) string {
	info, err := os.Lstat(absPath)
	if err != nil {
		return "missing"
	}
	return fmt.Sprintf("%v:%d:%d", info.Mode(), info.Size(), info.ModTime().UnixNano())
}

type indexStageEntry struct {
	mode  string
	oid   string
	stage int
}

func (s *Service) lsIndexStages(ctx context.Context, repoRel string) ([]indexStageEntry, error) {
	raw, _, err := s.runDiffPairGit(ctx, 64<<10, "ls-files", "--stage", "-z", "--", repoRel)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	parts := bytes.Split(raw, []byte{0})
	out := make([]indexStageEntry, 0, len(parts))
	for _, rec := range parts {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			continue
		}
		meta := strings.Fields(string(rec[:tab]))
		if len(meta) < 3 {
			continue
		}
		stage, err := strconv.Atoi(meta[2])
		if err != nil {
			continue
		}
		out = append(out, indexStageEntry{
			mode:  meta[0],
			oid:   meta[1],
			stage: stage,
		})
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
		headRaw, _, herr := s.runDiffPairGit(ctx, 256, "rev-parse", "--verify", "-q", "HEAD")
		headOID := strings.TrimSpace(string(headRaw))
		if herr == nil && headOID != "" {
			raw, truncated, derr := s.runDiffPairGit(ctx, MaxStatusBytes, "diff-index", "--cached", "--no-ext-diff", "--no-textconv", "--name-status", "-z", "-M", "-C", headOID)
			if derr != nil {
				return "", "", "", derr
			}
			if truncated {
				return "", "", "", ErrGitSnapshotConflict
			}
			parts := bytes.Split(raw, []byte{0})
			for i := 0; i < len(parts); i++ {
				code := string(parts[i])
				if code == "" {
					continue
				}
				if (strings.HasPrefix(code, "R") || strings.HasPrefix(code, "C")) && i+2 < len(parts) {
					srcRepo, dstRepo := string(parts[i+1]), string(parts[i+2])
					i += 2
					srcRel, ok1 := repo.checkoutRel(srcRepo)
					dstRel, ok2 := repo.checkoutRel(dstRepo)
					if ok1 && ok2 && (dstRel == reqPath || srcRel == reqPath) {
						oldPath, newPath = srcRel, dstRel
						if strings.HasPrefix(code, "R") {
							detectedStatus = "renamed"
						} else {
							detectedStatus = "copied"
						}
						break
					}
				} else if i+1 < len(parts) {
					i++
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
	// Guard BOTH resolved paths before reading any object or worktree file.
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

	oldStages, err := s.lsIndexStages(ctx, repo.repoPath(oldPath))
	if err != nil {
		return GitDiffPair{}, false, err
	}
	newStages := oldStages
	if newPath != oldPath {
		newStages, err = s.lsIndexStages(ctx, repo.repoPath(newPath))
		if err != nil {
			return GitDiffPair{}, false, err
		}
	}
	unmerged := hasUnmergedStage(oldStages) || hasUnmergedStage(newStages)

	var left, right GitDiffPairSide
	switch req.Mode {
	case GitDiffPairStaged:
		left, err = s.readHeadSide(ctx, repo, beforeTok.unbornHead, beforeTok.headOID, oldPath, maxSide)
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
			right, err = s.readIndexSide(ctx, newPath, newStages, maxSide)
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
			left, err = s.readIndexSide(ctx, oldPath, oldStages, maxSide)
			if err != nil {
				return GitDiffPair{}, false, err
			}
			right, err = s.readWorktreeSide(ctx, req.Guard, newPath, maxSide)
			if err != nil {
				return GitDiffPair{}, false, err
			}
		}
	case GitDiffPairHeadToWorktree:
		left, err = s.readHeadSide(ctx, repo, beforeTok.unbornHead, beforeTok.headOID, oldPath, maxSide)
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

func (s *Service) readHeadSide(ctx context.Context, repo gitRepoInfo, unborn bool, headOID, relPath string, maxSide int) (GitDiffPairSide, error) {
	side := GitDiffPairSide{Kind: DiffSideHead, Path: relPath}
	if unborn || headOID == "" {
		side.State = DiffSideMissing
		return side, nil
	}
	raw, _, err := s.runDiffPairGit(ctx, 64<<10, "ls-tree", "-z", headOID, "--", repo.repoPath(relPath))
	if err != nil {
		return side, err
	}
	if len(raw) == 0 {
		side.State = DiffSideMissing
		return side, nil
	}
	rec := bytes.Split(raw, []byte{0})[0]
	tab := bytes.IndexByte(rec, '\t')
	if tab < 0 {
		side.State = DiffSideMissing
		return side, nil
	}
	fields := strings.Fields(string(rec[:tab]))
	if len(fields) < 3 {
		side.State = DiffSideMissing
		return side, nil
	}
	mode, typ, oid := fields[0], fields[1], fields[2]
	side.Mode = mode
	side.ObjectOID = oid
	if typ != "blob" {
		side.State = DiffSideOmitted
		side.OmittedReason = "unsupported_entry"
		return side, nil
	}
	if mode == "120000" {
		side.State = DiffSideOmitted
		side.OmittedReason = "symlink"
		return side, nil
	}
	return s.populateBlobSide(ctx, side, oid, maxSide)
}

func (s *Service) readIndexSide(ctx context.Context, relPath string, stages []indexStageEntry, maxSide int) (GitDiffPairSide, error) {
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
	entry := stages[0]
	side.Mode = entry.mode
	side.ObjectOID = entry.oid
	if entry.mode == "160000" {
		side.State = DiffSideOmitted
		side.OmittedReason = "unsupported_entry"
		return side, nil
	}
	if entry.mode == "120000" {
		side.State = DiffSideOmitted
		side.OmittedReason = "symlink"
		return side, nil
	}
	return s.populateBlobSide(ctx, side, entry.oid, maxSide)
}

func (s *Service) populateBlobSide(ctx context.Context, side GitDiffPairSide, oid string, maxSide int) (GitDiffPairSide, error) {
	sizeRaw, _, err := s.runDiffPairGit(ctx, 128, "cat-file", "-s", oid)
	if err != nil {
		return side, err
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(sizeRaw)), 10, 64)
	if err != nil {
		return side, err
	}
	side.Size = size
	if size > int64(maxSide) {
		side.State = DiffSideTooLarge
		side.OmittedReason = "side_limit_exceeded"
		return side, nil
	}
	raw, truncated, err := s.runDiffPairGit(ctx, maxSide, "cat-file", "blob", oid)
	if err != nil {
		return side, err
	}
	if truncated || len(raw) > maxSide {
		side.State = DiffSideTooLarge
		side.OmittedReason = "side_limit_exceeded"
		return side, nil
	}
	return decodeSideBytes(side, raw), nil
}

func (s *Service) readWorktreeSide(ctx context.Context, guard DiffPairGuard, relPath string, maxSide int) (GitDiffPairSide, error) {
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
