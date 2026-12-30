package repository

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
)

const (
	maxHistoryRows  = 200
	maxHistoryFiles = 500
)

var ErrGitRevisionUnavailable = errors.New("Git revision unavailable")

type HistoryBranch struct {
	Name, Hash      string
	Current, Remote bool
}

type HistoryCommit struct {
	Hash, Subject, Author string
	Parents               []string
	Timestamp             int64
}

type GitHistory struct {
	Branches  []HistoryBranch
	Commits   []HistoryCommit
	Truncated bool
}

type CommitFile struct{ Path, Status string }

type GitCommitDetail struct {
	Hash, Body string
	Files      []CommitFile
	Truncated  bool
}

// Only the actual checkout root can authorize repository-wide metadata. Bind
// every subsequent read to the inspected Git directory, with no filters,
// replacement refs, lazy fetches, notes, signature programs or external diffs.
type historyReader struct {
	root string
	env  []string
	head string
	GitHistory
}

func (r *historyReader) read(ctx context.Context, limit int, args ...string) ([]byte, bool, error) {
	return runBoundedExactEnv(ctx, r.root, limit, r.env, snapshotGit(), diffPairGitArgs(args...)...)
}

// The HEAD file can be a placeholder for reftable. Let Git resolve the
// checkout; only symbolic-ref's documented exit 1 means detached HEAD.
func (r *historyReader) readHEAD(ctx context.Context, boundBranch string) (string, error) {
	raw, cut, err := r.read(ctx, 2048, "symbolic-ref", "-q", "--no-recurse", "HEAD")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err == nil {
		branch, ok := strings.CutPrefix(strings.TrimSuffix(string(raw), "\n"), "refs/heads/")
		if cut || !ok || branch == "" || (boundBranch != "" || strings.HasPrefix(branch, "lumencortex/")) && branch != boundBranch {
			return "", ErrGitDiffPairForbiddenPath
		}
		return branch, nil // An unborn branch has no tip in the inventory yet.
	}
	var exit *exec.ExitError
	if boundBranch != "" || !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return "", ErrGitDiffPairForbiddenPath
	}
	raw, cut, err = r.read(ctx, 128, "rev-parse", "--verify", "HEAD^{commit}")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	oid := strings.TrimSuffix(string(raw), "\n")
	if err != nil || cut || !isValidGitOID(oid) {
		return "", ErrGitDiffPairForbiddenPath
	}
	r.head = oid
	return "", nil
}

func (s *Service) historyReader(ctx context.Context, boundBranch string) (*historyReader, error) {
	info, err := s.inspectGitRepo(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrNotGitRepository) {
			if _, e := os.Lstat(filepath.Join(s.workspace, ".git")); errors.Is(e, os.ErrNotExist) {
				return nil, ErrNotGitRepository
			}
		}
		return nil, ErrGitDiffPairForbiddenPath
	}
	if info.prefix != "" {
		return nil, ErrGitDiffPairForbiddenPath
	}
	head, err := os.Lstat(filepath.Join(info.gitDir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() || head.Size() > 2048 {
		return nil, ErrGitDiffPairForbiddenPath
	}
	r := &historyReader{root: info.topLevel, env: append(sanitizedGitEnv(), "GIT_DIR="+info.gitDir, "GIT_WORK_TREE="+info.topLevel)}
	branch, err := r.readHEAD(ctx, boundBranch)
	if err != nil {
		return nil, err
	}
	// HEAD first ensures the active branch is present even in large checkouts.
	raw, cut, err := r.read(ctx, 64<<10, "for-each-ref", "--sort=refname", "--sort=-HEAD", "--count="+strconv.Itoa(maxHistoryRows+1), "--format=%(refname)%00%(objectname)%00%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	r.Truncated = cut
	// Git applies --count before we filter aliases and private branches.
	for scanned := 0; len(raw) != 0; scanned++ {
		line, rest, complete := bytes.Cut(raw, []byte{'\n'})
		if !complete || scanned == maxHistoryRows {
			r.Truncated = true
			break
		}
		raw = rest
		ref, fields, _ := bytes.Cut(line, []byte{0})
		oid, alias, ok := bytes.Cut(fields, []byte{0})
		if !ok || !isValidGitOID(string(oid)) {
			return nil, ErrGitRevisionUnavailable
		}
		if len(alias) != 0 { // e.g. origin/HEAD
			continue
		}
		name, remote := strings.CutPrefix(string(ref), "refs/remotes/")
		if !remote {
			name = strings.TrimPrefix(name, "refs/heads/")
		}
		current := !remote && name == branch
		// Managed branches belong to their session, not every other
		// session that happens to share the same object database.
		managed := strings.HasPrefix(name, "lumencortex/") || remote && strings.Contains(name, "/lumencortex/")
		if managed && !current {
			continue
		}
		if len(ref) > 1024 || !utf8.Valid(ref) || diag.MaskSecrets(name) != name {
			r.Truncated = true
			continue
		}
		if current {
			r.head = string(oid)
		}
		r.Branches = append(r.Branches, HistoryBranch{Name: name, Hash: string(oid), Remote: remote, Current: current})
	}
	return r, nil
}

func (r *historyReader) resolve(ref string) (string, error) {
	if ref == "" { // Includes detached HEAD and an unborn repository.
		return r.head, nil
	}
	for _, b := range r.Branches {
		prefix := "refs/heads/"
		if b.Remote {
			prefix = "refs/remotes/"
		}
		if ref == prefix+b.Name {
			return b.Hash, nil
		}
	}
	return "", ErrGitRevisionUnavailable
}

func historyText(raw []byte, limit int, cut *bool) string {
	if len(raw) > limit {
		*cut = true
		// Mask before clipping so that a cut through a credential cannot
		// turn its prefix into apparently safe display text.
		raw = []byte(diag.MaskSecrets(string(raw)))
		raw = raw[:min(len(raw), limit)]
	}
	return strings.Map(func(c rune) rune {
		if unicode.IsControl(c) && c != '\n' && c != '\t' {
			return -1
		}
		return c
	}, strings.ToValidUTF8(string(raw), "�"))
}

func (s *Service) WP8GitHistory(ctx context.Context, boundBranch, ref string, limit int) (GitHistory, error) {
	if limit < 1 || limit > maxHistoryRows {
		return GitHistory{}, ErrGitRevisionUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	r, err := s.historyReader(ctx, boundBranch)
	if err != nil {
		return GitHistory{}, err
	}
	tip, err := r.resolve(ref)
	if err != nil || tip == "" {
		return r.GitHistory, err
	}
	raw, cut, err := r.read(ctx, 256<<10, "log", "--no-patch", "--no-decorate", "--no-notes", "--no-show-signature", "--no-color", "--encoding=UTF-8", "--topo-order", "-z", "--format=%H%x00%P%x00%at%x00%an%x00%s", "--max-count="+strconv.Itoa(limit+1), tip, "--")
	if err != nil {
		return GitHistory{}, err
	}
	r.Truncated = r.Truncated || cut
	for len(raw) != 0 {
		if len(r.Commits) == limit {
			r.Truncated = true
			break
		}
		var fields [5][]byte
		for i := range fields {
			var complete bool
			fields[i], raw, complete = bytes.Cut(raw, []byte{0})
			if !complete {
				if cut {
					return r.GitHistory, nil
				}
				return GitHistory{}, ErrGitRevisionUnavailable
			}
		}
		seconds, err := strconv.ParseInt(string(fields[2]), 10, 64)
		if err != nil || !isValidGitOID(string(fields[0])) || seconds < 0 || seconds > 253402300799 {
			return GitHistory{}, ErrGitRevisionUnavailable
		}
		parents := strings.Fields(string(fields[1]))
		for _, parent := range parents {
			if !isValidGitOID(parent) {
				return GitHistory{}, ErrGitRevisionUnavailable
			}
		}
		r.Commits = append(r.Commits, HistoryCommit{Hash: string(fields[0]), Parents: parents, Timestamp: seconds * 1000,
			Author: historyText(fields[3], 256, &r.Truncated), Subject: historyText(fields[4], 1024, &r.Truncated)})
	}
	return r.GitHistory, nil
}

// A full object ID is not authority. The merge base with the hypothetical
// merge of the visible tips is the requested commit iff at least one such
// tip contains it. Never use --all (stash, archive and private refs).
func (r *historyReader) authorizeCommit(ctx context.Context, hash string) error {
	args := []string{"merge-base", hash}
	if r.head != "" {
		args = append(args, r.head)
	}
	for _, b := range r.Branches {
		if b.Hash != r.head {
			args = append(args, b.Hash)
		}
	}
	if len(args) == 2 {
		return ErrGitRevisionUnavailable
	}
	base, cut, err := r.read(ctx, 128, args...)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || cut || strings.TrimSpace(string(base)) != hash {
		return ErrGitRevisionUnavailable
	}
	return nil
}

func (s *Service) WP8GitCommitDetail(ctx context.Context, boundBranch, hash string, guard DiffPairGuard) (GitCommitDetail, error) {
	if !isValidGitOID(hash) {
		return GitCommitDetail{}, ErrGitRevisionUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	r, err := s.historyReader(ctx, boundBranch)
	if err != nil {
		return GitCommitDetail{}, err
	}
	if err := r.authorizeCommit(ctx, hash); err != nil {
		return GitCommitDetail{}, err
	}
	body, cut, err := r.read(ctx, 32<<10, "log", "-1", "--no-patch", "--no-decorate", "--no-notes", "--no-show-signature", "--no-color", "--encoding=UTF-8", "--format=%b", hash, "--")
	if err != nil {
		return GitCommitDetail{}, err
	}
	out := GitCommitDetail{Hash: hash, Truncated: cut}
	if !cut { // Do not disclose fragments of a secret in an incomplete message.
		out.Body = historyText(bytes.TrimRight(body, "\r\n"), len(body), &out.Truncated)
	}
	raw, cut, err := r.read(ctx, 64<<10, "diff-tree", "--root", "--diff-merges=first-parent", "-r", "-z", "--no-commit-id", "--name-status", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", hash, "--")
	if err != nil {
		return GitCommitDetail{}, err
	}
	out.Truncated = out.Truncated || cut
	for n := 0; len(raw) != 0; n++ {
		if err := ctx.Err(); err != nil {
			return GitCommitDetail{}, err
		}
		status, rest, _ := bytes.Cut(raw, []byte{0})
		path, next, ok := bytes.Cut(rest, []byte{0})
		if n == maxHistoryFiles || !ok {
			out.Truncated = true
			break
		}
		raw = next
		name := string(path)
		if len(status) != 1 || !strings.Contains("AMDT", string(status)) || len(path) > 4096 || !utf8.Valid(path) ||
			!isValidGitRepoPath(name) || strings.HasPrefix(name, ".") || strings.Contains(name, "/.") || strings.ContainsAny(name, `\:`) ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || diag.MaskSecrets(name) != name || guard.CheckPath(name) != nil {
			out.Truncated = true
			continue
		}
		out.Files = append(out.Files, CommitFile{Path: name, Status: string(status)})
	}
	return out, nil
}
