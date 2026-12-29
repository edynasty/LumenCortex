package repository

import (
	"context"
	"path/filepath"
	"strings"
)

// MaxBlobFileBytes bounds a file FileBlobs hashes, so a cite of a large build output or database is not
// re-read by every recall that returns it.
const MaxBlobFileBytes = 4 << 20

// FileBlobs returns, for each workspace-relative path, the git blob id its current content would have
// in this workspace (`git hash-object` without external filters), or "" when the
// path is not a regular file of at most MaxBlobFileBytes whose real location, symlinks resolved, is
// inside the workspace, or when it could not be hashed. It is how note cites record and later compare
// a file's state (ADR-0010 D1, D4): "" refuses a cite and marks a recorded one stale. It never stores
// content. One git process hashes every file; when it fails (a file removed or unreadable in between)
// each file is hashed alone, so one bad file never fails the others.
func (s *Service) FileBlobs(ctx context.Context, paths []string) (map[string]string, error) {
	out := make(map[string]string, len(paths))
	realWorkspace, err := filepath.EvalSymlinks(s.workspace)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, p := range paths {
		out[p] = ""
		if s.hashable(realWorkspace, p) {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return out, nil
	}
	repo, err := s.snapshotCheckout()
	if err != nil {
		return out, ctx.Err()
	}
	if ids, ok := s.hashObjects(ctx, repo, files); ok {
		for i, p := range files {
			out[p] = ids[i]
		}
		return out, nil
	}
	for _, p := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ids, ok := s.hashObjects(ctx, repo, []string{p}); ok {
			out[p] = ids[0]
		}
	}
	return out, ctx.Err()
}

func (s *Service) hashable(realWorkspace, p string) bool {
	abs, err := s.resolve(p)
	if err != nil || abs == s.workspace {
		return false
	}
	_, info, ok := confinedFile(realWorkspace, abs)
	return ok && info.Size() <= MaxBlobFileBytes
}

func (s *Service) hashObjects(ctx context.Context, repo gitRepoInfo, files []string) ([]string, bool) {
	args := append([]string{"hash-object", "--"}, files...)
	raw, _, err := s.runSnapshotRead(ctx, repo, 128*len(files)+256, args...)
	if err != nil {
		return nil, false
	}
	ids := strings.Fields(string(raw))
	return ids, len(ids) == len(files)
}
