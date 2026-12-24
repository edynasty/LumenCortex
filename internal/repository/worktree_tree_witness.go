package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
)

// worktreeTreeEntryLimit bounds the metadata walk behind a worktree status digest (DT04-CR-19). A tree with more
// entries has no digest a destructive confirmation can be bound to; the cleanup refuses instead of guessing.
var worktreeTreeEntryLimit = 1 << 19

const worktreeTreeDepthLimit = 256

var errTreeWitnessLimit = errors.New("tree witness limit")

// WorktreeTreeWitness summarizes one bounded metadata walk of a checkout directory.
type WorktreeTreeWitness struct {
	Digest       string `json:"digest"`
	RootIdentity string `json:"rootIdentity,omitempty"`
	EntryCount   int    `json:"entryCount"`
	TotalBytes   int64  `json:"totalBytes"`
	Unverifiable string `json:"unverifiable,omitempty"`
}

// ComputeWorktreeTreeWitness walks root without following symlinks and returns a standalone witness digest,
// opaque root identity, entry count, regular-file byte tally, and any unbindable reason.
func ComputeWorktreeTreeWitness(root string) (WorktreeTreeWitness, error) {
	h := sha256.New()
	stats, reason, err := writeTreeWitnessStats(context.Background(), root, h)
	if err != nil {
		return WorktreeTreeWitness{}, err
	}
	return WorktreeTreeWitness{
		Digest:       "sha256:" + hex.EncodeToString(h.Sum(nil)),
		RootIdentity: opaqueRootIdentity(checkoutRootIdentity(root)),
		EntryCount:   stats.entries,
		TotalBytes:   stats.bytes,
		Unverifiable: reason,
	}, nil
}

// opaqueRootIdentity hashes the platform device:inode string into an opaque checkout identity safe for
// external Host API contracts (never leaking raw host device/inode numbers).
func opaqueRootIdentity(raw string) string {
	if raw == "" || raw == "unreadable" {
		return ""
	}
	sum := sha256.Sum256([]byte("lc-wt-root\x00" + raw))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// CheckoutRootIdentity returns the opaque directory identity digest for root, or "" when the platform
// provides no reliable directory identity or root cannot be inspected.
func CheckoutRootIdentity(root string) string {
	return opaqueRootIdentity(checkoutRootIdentity(root))
}

// CheckoutIdentityOf returns the opaque identity of the directory with device dev and inode ino: the digest
// CheckoutRootIdentity derives from a path to it. A caller holding a pinned parent descriptor binds an fstatat result
// to a recorded identity with it, without resolving a path again.
func CheckoutIdentityOf(dev, ino uint64) string {
	return opaqueRootIdentity(fmt.Sprintf("%d:%d", dev, ino))
}

type treeWitnessStats struct {
	entries int
	bytes   int64
}

// writeTreeWitness hashes the identity of the checkout directory and the metadata of every entry below it, without
// following links: relative path, type and permission bits, size, mtime and, where the platform has them, device,
// inode and ctime. The checkout's .git file and the root's own timestamps are left out, so the same checkout hashes
// the same after a rename (the quarantine), while a nested edit, a replaced file or a replaced directory does not.
// It returns a non-empty reason when the tree cannot be bound (too large or too deep).
func writeTreeWitness(root string, h io.Writer) (string, error) {
	_, reason, err := writeTreeWitnessStats(context.Background(), root, h)
	return reason, err
}

// checkoutIdentityUnavailable is the unbindable reason of a checkout whose directory has no reliable OS identity (a
// platform without device and inode numbers, or an unreadable root). A digest of path, size and mtime alone cannot
// tell a replaced checkout from the inspected one, so no destructive confirmation may bind to it (SOL-CR19-05).
const checkoutIdentityUnavailable = "the platform provides no reliable checkout identity"

// checkoutRootIdentity is rootEntryIdentity; a test replaces it to model a platform without directory identity.
var checkoutRootIdentity = rootEntryIdentity

func writeTreeWitnessStats(ctx context.Context, root string, h io.Writer) (treeWitnessStats, string, error) {
	rootID := checkoutRootIdentity(root)
	fmt.Fprintf(h, "\x00tree\x00root=%s\x00", rootID)
	var stats treeWitnessStats
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		stats.entries++
		if stats.entries > worktreeTreeEntryLimit {
			return errTreeWitnessLimit
		}
		if d.IsDir() && depthOf(rel) > worktreeTreeDepthLimit {
			return errTreeWitnessLimit
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(h, "%s\x00vanished\x00", rel)
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && info.Size() > 0 {
			stats.bytes += info.Size()
		}
		fmt.Fprintf(h, "%s\x00%o:%d:%d:%s\x00", rel, info.Mode(), info.Size(), info.ModTime().UnixNano(), entryIdentity(path))
		return nil
	})
	if errors.Is(err, errTreeWitnessLimit) {
		return stats, fmt.Sprintf("the worktree holds more than %d entries or is deeper than %d levels", worktreeTreeEntryLimit, worktreeTreeDepthLimit), nil
	}
	if err == nil && opaqueRootIdentity(rootID) == "" {
		return stats, checkoutIdentityUnavailable, nil
	}
	return stats, "", err
}

func depthOf(rel string) int {
	n := 1
	for _, c := range rel {
		if c == '/' {
			n++
		}
	}
	return n
}
