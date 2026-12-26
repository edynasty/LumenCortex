package repository

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// WP8GitStatus retains the bounded observation's cut bit and never emits a
// potentially partial final record. Disable renames here: porcelain's explicit
// delete/add records preserve both authorized path identities.
func (s *Service) WP8GitStatus(ctx context.Context) ([]GitFileStatus, bool, error) {
	info, err := s.inspectGitRepo(ctx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, ctxErr
		}
		return nil, false, err
	}
	raw, cut, err := s.runWorktreeRead(ctx, &info, MaxStatusBytes, "status", "--no-renames", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=dirty", "--", ".")
	if err != nil {
		return nil, false, err
	}
	rows := make([]GitFileStatus, 0)
	for len(raw) != 0 {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		record, rest, ok := bytes.Cut(raw, []byte{0})
		if !ok {
			if cut {
				break
			}
			return nil, false, fmt.Errorf("incomplete status record")
		}
		raw = rest
		if len(record) < 4 || record[2] != ' ' || !utf8.Valid(record[3:]) {
			return nil, false, fmt.Errorf("unrepresentable status record")
		}
		rel, ok := info.checkoutRel(string(record[3:]))
		if !ok {
			cut = true
			continue
		}
		rows = append(rows, GitFileStatus{Path: rel, Index: string(record[0:1]), Worktree: string(record[1:2])})
	}
	return rows, cut, nil
}

// WP8GitPatch captures textual patch and touched path identities in a single
// bounded Git call. No content is returned when the complete path inventory
// cannot be verified. Guard is the existing checkout/protected-state guard.
func (s *Service) WP8GitPatch(ctx context.Context, path string, staged bool, guard DiffPairGuard) (GitDiff, error) {
	v := GitDiff{Path: path, Staged: staged}
	info, err := s.inspectGitRepo(ctx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return v, ctxErr
		}
		return v, err
	}
	relative := "--relative"
	if info.prefix != "" {
		relative = "--relative=" + info.prefix
	}
	args := []string{"diff", "--raw", "-z", "--patch", "--no-renames", "--no-color", "--no-ext-diff", "--no-textconv", relative, "--submodule=short", "--ignore-submodules=dirty", "--unified=3"}
	if staged {
		args = append(args, "--cached")
	}
	args = append(args, "--")
	if path == "" {
		args = append(args, ".")
	} else {
		if err := guard.CheckPath(path); err != nil {
			return v, err
		}
		args = append(args, path)
	}
	raw, cut, err := s.runWorktreeRead(ctx, &info, MaxDiffBytes, args...)
	if err != nil {
		return v, err
	}
	if cut {
		v.Truncated = true
		return v, nil
	}
	n := 0
	for len(raw) > 0 && raw[0] == ':' {
		meta, rest, ok := bytes.Cut(raw, []byte{0})
		if !ok {
			return v, ErrGitDiffPairForbiddenPath
		}
		if bytes.HasPrefix(meta, []byte("::")) {
			return v, ErrGitDiffPairForbiddenPath
		}
		fields := strings.Fields(string(meta))
		if len(fields) != 5 || len(fields[4]) != 1 {
			return v, ErrGitDiffPairForbiddenPath
		}
		if fields[4] == "U" {
			return v, ErrGitDiffPairForbiddenPath
		}
		name, next, ok := bytes.Cut(rest, []byte{0})
		if !ok || len(name) == 0 || !utf8.Valid(name) || !isValidGitRepoPath(string(name)) || strings.ContainsAny(string(name), "\t\r\n") {
			return v, ErrGitDiffPairForbiddenPath
		}
		if err := guard.CheckPath(string(name)); err != nil {
			return v, err
		}
		// Refuse modes that do not denote regular file content.
		for _, mode := range fields[:2] {
			mode = strings.TrimPrefix(mode, ":")
			if mode != "000000" && mode != "100644" && mode != "100755" {
				return v, ErrGitDiffPairForbiddenPath
			}
		}
		raw = next
		n++
	}
	if len(raw) == 0 && n == 0 {
		return v, nil
	}
	if n == 0 || len(raw) < 2 || raw[0] != 0 || !bytes.HasPrefix(raw[1:], []byte("diff --git ")) {
		return v, ErrGitDiffPairForbiddenPath
	}
	raw = raw[1:]
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 || bytes.Contains(raw, []byte("\nBinary files ")) || bytes.Contains(raw, []byte("\nGIT binary patch\n")) {
		return v, ErrGitDiffPairForbiddenPath
	}
	v.Content = string(raw)
	v.Bytes = len(raw)
	return v, nil
}

// WP8RequireRoot refuses WP8 scoped repository reads when the checkout is a subdirectory
// repository: unscoped plan and conflict paths would project paths the caller cannot place.
func (s *Service) WP8RequireRoot(ctx context.Context) error {
	info, err := s.inspectGitRepo(ctx)
	if err != nil {
		return err
	}
	if info.prefix != "" {
		return ErrGitDiffPairForbiddenPath
	}
	return nil
}
