package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const MaxWorktreeOutputBytes = 256 << 10

type GitWorktree struct {
	Path     string `json:"path"`
	Head     string `json:"head,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Detached bool   `json:"detached,omitempty"`
	Locked   bool   `json:"locked,omitempty"`
	Prunable bool   `json:"prunable,omitempty"`
}

func (s *Service) GitRoot(ctx context.Context) (string, error) {
	raw, _, err := runBounded(ctx, s.workspace, 8<<10, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(string(raw))
	if root == "" {
		return "", errors.New("git repository root is empty")
	}
	return filepath.Clean(root), nil
}

func (s *Service) GitWorktrees(ctx context.Context) ([]GitWorktree, error) {
	raw, _, err := runBounded(ctx, s.workspace, MaxWorktreeOutputBytes, "git", "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktrees(string(raw)), nil
}

func (s *Service) GitCreateWorktree(ctx context.Context, path, branch, base string) (GitWorktree, error) {
	path = filepath.Clean(strings.TrimSpace(path))
	branch = strings.TrimSpace(branch)
	base = strings.TrimSpace(base)
	if path == "" || path == "." {
		return GitWorktree{}, errors.New("worktree path is required")
	}
	if branch == "" {
		return GitWorktree{}, errors.New("worktree branch is required")
	}
	if _, _, err := runBounded(ctx, s.workspace, 16<<10, "git", "check-ref-format", "--branch", branch); err != nil {
		return GitWorktree{}, err
	}
	if base == "" {
		base = "HEAD"
	}
	if _, _, err := runBounded(ctx, s.workspace, MaxWorktreeOutputBytes, "git", "worktree", "add", "-b", branch, path, base); err != nil {
		return GitWorktree{}, err
	}
	worktrees, err := s.GitWorktrees(ctx)
	if err != nil {
		return GitWorktree{}, err
	}
	clean := filepath.Clean(path)
	for _, item := range worktrees {
		if filepath.Clean(item.Path) == clean {
			return item, nil
		}
	}
	return GitWorktree{Path: clean, Branch: branch}, nil
}

func (s *Service) GitRemoveWorktree(ctx context.Context, path string, force bool) error {
	path = filepath.Clean(strings.TrimSpace(path))
	if path == "" || path == "." {
		return errors.New("worktree path is required")
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, path)
	_, _, err := runBounded(ctx, s.workspace, MaxWorktreeOutputBytes, "git", args...)
	return err
}

// GitMoveWorktree renames a registered worktree and updates its registration. Git refuses a locked worktree, one with
// submodules, and an existing destination; the directory keeps its identity (one rename).
func (s *Service) GitMoveWorktree(ctx context.Context, from, to string) error {
	from, to = filepath.Clean(strings.TrimSpace(from)), filepath.Clean(strings.TrimSpace(to))
	if from == "" || from == "." || to == "" || to == "." {
		return errors.New("worktree paths are required")
	}
	if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		// git moves into an existing directory instead of refusing; a move must never nest a checkout.
		return fmt.Errorf("worktree move destination exists: %s", to)
	}
	_, _, err := runBounded(ctx, s.workspace, MaxWorktreeOutputBytes, "git", "worktree", "move", from, to)
	return err
}

// WorktreeStatus is the uncommitted state of a working tree:
//   - Files: the dirty paths (tracked and untracked, not ignored);
//   - Ignored: the ignored entries, a fully ignored directory as one "dir/" entry,
//     which `git worktree remove` deletes although git reports the tree clean;
//   - Digest: covers both git listings plus the size, mode and mtime of every listed
//     path, so it changes when a listed file is edited, not only when the list does,
//     and the tree witness (DT04-CR-19): the checkout directory's identity and the
//     metadata of every entry below it, ignored directories included, so a nested edit
//     inside node_modules/ or a replaced checkout changes it too.
//   - Unverifiable: why Digest cannot bind a destructive confirmation (the tree is past
//     the witness bounds); empty when it can.
type WorktreeStatus struct {
	Files   []string `json:"files"`
	Ignored []string `json:"ignored"`
	// IgnoredTruncated: git listed more ignored entries than MaxStatusBytes holds;
	// Ignored is a prefix.
	IgnoredTruncated bool   `json:"ignoredTruncated,omitempty"`
	Digest           string `json:"digest"`
	Unverifiable     string `json:"unverifiable,omitempty"`
	// RootIdentity is the opaque checkout directory identity (dev:ino hash on Unix; empty elsewhere).
	RootIdentity string `json:"rootIdentity,omitempty"`
	// TreeWitness is the standalone tree-witness digest (independent of git registration),
	// used to verify vaulted checkouts after detachment from git.
	TreeWitness string `json:"treeWitness,omitempty"`
	EntryCount  int    `json:"entryCount,omitempty"`
	TotalBytes  int64  `json:"totalBytes,omitempty"`
}

// GitWorktreeStatus reads the status of the service's working tree. A dirty listing
// larger than MaxStatusBytes is an error: a partial list cannot prove what would be
// lost. An over-long ignored listing is kept as a prefix; any ignored entry already
// stops the safe default.
func (s *Service) GitWorktreeStatus(ctx context.Context) (WorktreeStatus, error) {
	raw, truncated, err := runBounded(ctx, s.workspace, MaxStatusBytes, "git", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return WorktreeStatus{}, err
	}
	if truncated {
		return WorktreeStatus{}, errors.New("worktree status exceeded runtime limit")
	}
	// Traditional mode with normal untracked listing collapses an ignored directory
	// into one entry, so node_modules stays one line.
	ignoredRaw, ignoredTruncated, err := runBounded(ctx, s.workspace, MaxStatusBytes, "git", "status", "--porcelain=v1", "-z", "--ignored=traditional", "--untracked-files=normal")
	if err != nil {
		return WorktreeStatus{}, err
	}
	if ignoredTruncated {
		// Drop the entry the limit cut in half.
		if i := bytes.LastIndexByte(ignoredRaw, 0); i >= 0 {
			ignoredRaw = ignoredRaw[:i+1]
		} else {
			ignoredRaw = nil
		}
	}
	out := WorktreeStatus{Files: []string{}, Ignored: []string{}, IgnoredTruncated: ignoredTruncated}
	for _, file := range parseStatus(raw) {
		out.Files = append(out.Files, file.Path)
	}
	for _, file := range parseStatus(ignoredRaw) {
		if file.Index == "!" {
			out.Ignored = append(out.Ignored, file.Path)
		}
	}
	hash := sha256.New()
	hash.Write(raw)
	hash.Write([]byte{0, 0})
	hash.Write(ignoredRaw)
	for _, path := range append(append([]string(nil), out.Files...), out.Ignored...) {
		fmt.Fprintf(hash, "\x00%s\x00", path)
		if info, err := os.Lstat(filepath.Join(s.workspace, filepath.FromSlash(strings.TrimSuffix(path, "/")))); err == nil {
			fmt.Fprintf(hash, "%d:%o:%d", info.Size(), info.Mode(), info.ModTime().UnixNano())
		} else {
			hash.Write([]byte("absent"))
		}
	}
	treeHash := sha256.New()
	stats, reason, err := writeTreeWitnessStats(s.workspace, io.MultiWriter(hash, treeHash))
	if err != nil {
		return WorktreeStatus{}, err
	}
	out.Unverifiable = reason
	out.Digest = "sha256:" + hex.EncodeToString(hash.Sum(nil))
	out.TreeWitness = "sha256:" + hex.EncodeToString(treeHash.Sum(nil))
	out.RootIdentity = opaqueRootIdentity(checkoutRootIdentity(s.workspace))
	out.EntryCount = stats.entries
	out.TotalBytes = stats.bytes
	return out, nil
}

// GitBranchHead returns the commit of refs/heads/<branch>, or "" when the branch does not exist.
func (s *Service) GitBranchHead(ctx context.Context, branch string) (string, error) {
	if err := s.checkBranchName(ctx, branch); err != nil {
		return "", err
	}
	raw, _, err := runBounded(ctx, s.workspace, 4<<10, "git", "for-each-ref", "--format=%(objectname)", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

// GitDeleteBranchAt deletes the branch only while it still points at expected, so a tip that moved since it was
// inspected is kept rather than lost.
func (s *Service) GitDeleteBranchAt(ctx context.Context, branch, expected string) error {
	if err := s.checkBranchName(ctx, branch); err != nil {
		return err
	}
	if expected == "" {
		return errors.New("expected branch head is required")
	}
	_, _, err := runBounded(ctx, s.workspace, MaxWorktreeOutputBytes, "git", "update-ref", "-d", "refs/heads/"+branch, expected)
	return err
}

// GitPruneWorktrees drops the registrations of worktrees whose directories are gone.
func (s *Service) GitPruneWorktrees(ctx context.Context) error {
	_, _, err := runBounded(ctx, s.workspace, MaxWorktreeOutputBytes, "git", "worktree", "prune")
	return err
}

// GitPruneWorktreesNow drops missing worktree registrations immediately regardless of gc.worktreePruneExpire.
func (s *Service) GitPruneWorktreesNow(ctx context.Context) error {
	_, _, err := runBounded(ctx, s.workspace, MaxWorktreeOutputBytes, "git", "worktree", "prune", "--expire", "now")
	return err
}

func (s *Service) checkBranchName(ctx context.Context, branch string) error {
	if strings.TrimSpace(branch) == "" || strings.HasPrefix(branch, "-") {
		return errors.New("invalid branch name")
	}
	_, _, err := runBounded(ctx, s.workspace, 16<<10, "git", "check-ref-format", "--branch", branch)
	return err
}

func parseWorktrees(raw string) []GitWorktree {
	blocks := strings.Split(strings.TrimSpace(raw), "\n\n")
	out := make([]GitWorktree, 0, len(blocks))
	for _, block := range blocks {
		if strings.TrimSpace(block) == "" {
			continue
		}
		var item GitWorktree
		for _, line := range strings.Split(block, "\n") {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				item.Path = filepath.Clean(strings.TrimSpace(value))
			case "HEAD":
				item.Head = strings.TrimSpace(value)
			case "branch":
				item.Branch = strings.TrimPrefix(strings.TrimSpace(value), "refs/heads/")
			case "detached":
				item.Detached = true
			case "locked":
				item.Locked = true
			case "prunable":
				item.Prunable = true
			}
		}
		if item.Path != "" {
			out = append(out, item)
		}
	}
	return out
}
