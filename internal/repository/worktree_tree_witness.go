package repository

import (
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"path/filepath"
)

// worktreeTreeEntryLimit bounds the metadata walk behind a worktree status digest (DT04-CR-19). A tree with more
// entries has no digest a destructive confirmation can be bound to; the cleanup refuses instead of guessing.
var worktreeTreeEntryLimit = 1 << 19

const worktreeTreeDepthLimit = 256

var errTreeWitnessLimit = errors.New("tree witness limit")

// writeTreeWitness hashes the identity of the checkout directory and the metadata of every entry below it, without
// following links: relative path, type and permission bits, size, mtime and, where the platform has them, device,
// inode and ctime. The checkout's .git file and the root's own timestamps are left out, so the same checkout hashes
// the same after a rename (the quarantine), while a nested edit, a replaced file or a replaced directory does not.
// It returns a non-empty reason when the tree cannot be bound (too large or too deep).
func writeTreeWitness(root string, h hash.Hash) (string, error) {
	fmt.Fprintf(h, "\x00tree\x00root=%s\x00", rootEntryIdentity(root))
	count := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
		count++
		if count > worktreeTreeEntryLimit {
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
		fmt.Fprintf(h, "%s\x00%o:%d:%d:%s\x00", rel, info.Mode(), info.Size(), info.ModTime().UnixNano(), entryIdentity(path))
		return nil
	})
	if errors.Is(err, errTreeWitnessLimit) {
		return fmt.Sprintf("the worktree holds more than %d entries or is deeper than %d levels", worktreeTreeEntryLimit, worktreeTreeDepthLimit), nil
	}
	return "", err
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
