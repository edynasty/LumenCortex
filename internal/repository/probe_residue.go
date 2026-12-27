package repository

import (
	"bytes"
	"context"
	"slices"
	"strings"
)

// FileResidue compares the observed file to a pinned HEAD, not to an execution's
// postimage. Neither a difference nor equality establishes who wrote the bytes.
type FileResidue struct {
	Path     string `json:"path"`
	HeadBlob string `json:"headBlob"`
	Blob     string `json:"blob"`
}

// SnapshotFileResidue returns the named workspace files only, in snapshot order.
// Do not enumerate dirty files: unrelated edits are not probe evidence. An unborn
// branch has an empty baseline. An unreadable file or tree invalidates the set.
func (s *Service) SnapshotFileResidue(ctx context.Context, ws WorkspaceSnapshot, paths []string) ([]FileResidue, bool) {
	if !ws.OK || !ws.Complete || (ws.Head != "" && !isValidGitOID(ws.Head)) || len(paths) == 0 {
		return nil, false
	}
	repo, err := s.inspectGitRepo(ctx)
	if err != nil {
		return nil, false
	}
	for _, p := range paths {
		if _, ok := inspectionRel(p); !ok || strings.TrimSpace(p) != p || s.checkDiffPairPath(nil, p) != nil {
			return nil, false
		}
	}
	current, err := s.SnapshotFiles(ctx, paths)
	if err != nil || !current.Complete || ctx.Err() != nil {
		return nil, false
	}
	files := make([]FileResidue, len(current.Files))
	args := []string{"ls-tree", "--full-name", "-z", ws.Head, "--"}
	for i, f := range current.Files {
		if f.Blob != BlobAbsent && !isValidGitOID(f.Blob) {
			return nil, false
		}
		files[i] = FileResidue{Path: f.Path, HeadBlob: BlobAbsent, Blob: f.Blob}
		args = append(args, repo.repoPath(f.Path))
	}
	if ws.Head == "" {
		return files, true
	}
	// One literal-pathspec read, pinned to the commit observed by SnapshotWorkspace
	// even if another writer advances HEAD during the close.
	raw, cut, err := s.runDiffPairGitInDir(ctx, repo.topLevel, MaxStatusBytes, args...)
	if err != nil || cut {
		return nil, false
	}
	for len(raw) > 0 {
		row, rest, ok := bytes.Cut(raw, []byte{0})
		if !ok {
			return nil, false
		}
		raw = rest
		meta, name, ok := bytes.Cut(row, []byte{'\t'})
		fields := strings.Fields(string(meta))
		if !ok || len(fields) != 3 || (fields[0] != "100644" && fields[0] != "100755") || fields[1] != "blob" || !isValidGitOID(fields[2]) {
			return nil, false
		}
		path, ok := repo.checkoutRel(string(name))
		if !ok {
			return nil, false
		}
		i, found := slices.BinarySearchFunc(files, path, func(f FileResidue, p string) int { return strings.Compare(f.Path, p) })
		if !found || files[i].HeadBlob != BlobAbsent {
			return nil, false
		}
		files[i].HeadBlob = fields[2]
	}
	return files, true
}
