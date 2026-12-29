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
	"sort"
	"strings"
)

// Snapshots record the state of the workspace around a side-effect tool (ADR-0018, plan T1-S4). They
// are taken outside every SQLite transaction, they only read, and they never store content: a snapshot
// is a set of paths with blob ids or stat tokens, and its ref is a digest of that set.

// readOnlyGit is the extra environment of every git process a snapshot runs. GIT_OPTIONAL_LOCKS=0
// keeps `git status` from taking index.lock to refresh the index, so a snapshot never writes the
// repository and never makes a concurrent git command fail. No snapshot command writes objects or the
// index (no write-tree, no hash-object -w).
var readOnlyGit = []string{"GIT_OPTIONAL_LOCKS=0"}

// BlobAbsent is the blob of a path that does not exist.
const BlobAbsent = "-"

// FileState is one path of a FilesSnapshot: its workspace-relative slash path and its git blob id,
// BlobAbsent when the path does not exist, or "" when it exists and could not be hashed (not a regular
// file, larger than MaxBlobFileBytes, or resolving outside the workspace).
type FileState struct {
	Path string
	Blob string
}

// FilesSnapshot is the state of a named set of files.
type FilesSnapshot struct {
	// Files are sorted by path, each path once.
	Files []FileState
	// Complete is false when a named path could not be placed in the workspace or one file's state is
	// unknown ("" blob).
	Complete bool
}

// SnapshotFiles records the blob of each named path: one `git hash-object` for all of them (FileBlobs),
// and no scan of the work tree. Paths may be workspace-relative or absolute inside the workspace; one
// that is not is left out and the snapshot is incomplete. The error is the context's.
func (s *Service) SnapshotFiles(ctx context.Context, paths []string) (FilesSnapshot, error) {
	snap := FilesSnapshot{Complete: true}
	seen := map[string]bool{}
	var rels []string
	for _, p := range paths {
		abs, err := s.resolve(p)
		if err != nil || abs == s.workspace {
			snap.Complete = false
			continue
		}
		rel, err := filepath.Rel(s.workspace, abs)
		if err != nil {
			snap.Complete = false
			continue
		}
		rel = filepath.ToSlash(rel)
		if !seen[rel] {
			seen[rel] = true
			rels = append(rels, rel)
		}
	}
	sort.Strings(rels)
	if len(rels) == 0 {
		return snap, ctx.Err()
	}
	blobs, err := s.FileBlobs(ctx, rels)
	if err != nil {
		return FilesSnapshot{}, err
	}
	snap.Files = make([]FileState, 0, len(rels))
	for _, rel := range rels {
		blob := blobs[rel]
		if blob == "" {
			if _, err := os.Lstat(filepath.Join(s.workspace, filepath.FromSlash(rel))); errors.Is(err, os.ErrNotExist) {
				blob = BlobAbsent
			} else {
				snap.Complete = false
			}
		}
		snap.Files = append(snap.Files, FileState{Path: rel, Blob: blob})
	}
	return snap, nil
}

// Ref names the snapshot: the number of paths and a digest of every path with its blob.
func (f FilesSnapshot) Ref() string {
	h := sha256.New()
	for _, file := range f.Files {
		fmt.Fprintf(h, "%s\x00%s\n", file.Path, file.Blob)
	}
	return fmt.Sprintf("files:%d:sha256:%s", len(f.Files), hex.EncodeToString(h.Sum(nil)))
}

// Blob returns the recorded blob of path and whether path is in the snapshot.
func (f FilesSnapshot) Blob(path string) (string, bool) {
	i := sort.Search(len(f.Files), func(i int) bool { return f.Files[i].Path >= path })
	if i < len(f.Files) && f.Files[i].Path == path {
		return f.Files[i].Blob, true
	}
	return "", false
}

// WorkspaceSnapshot is the work tree as `git status` sees it: HEAD and, for every listed path (tracked
// changes and untracked files, ignored files excluded), its status, stat and bounded content tokens.
// Two snapshots tell which listed paths changed in between; a path that stayed clean, an ignored file
// and anything outside the work tree are not seen.
type WorkspaceSnapshot struct {
	// OK is false when the state could not be read at all: not a git work tree, or git failed.
	OK bool
	// Complete is false when the status was cut at MaxStatusBytes.
	Complete bool
	// Head is the commit HEAD names, "" in a repository without a commit.
	Head      string
	branch    string
	detached  bool
	root      os.FileInfo
	gitDir    os.FileInfo // the worktree's own metadata directory, not the common one
	workspace string
	entries   map[string]workspaceEntry
	ignored   map[string]bool // exclusion evidence only, never part of the mutation inventory
	digest    string
}

type workspaceEntry struct {
	token, content, headBlob string
}

// Dirty includes an incomplete inventory: only a fully observed checkout
// without changes can identify a build by HEAD alone.
func (w WorkspaceSnapshot) Dirty() bool {
	return !w.Complete || len(w.entries) != 0
}

// SnapshotWorkspace reads HEAD and the listed paths in one bounded status invocation.
func (s *Service) SnapshotWorkspace(ctx context.Context) WorkspaceSnapshot {
	if ctx.Err() != nil {
		return WorkspaceSnapshot{}
	}
	repo, err := s.snapshotCheckout()
	if err != nil || repo.gitDir == "" {
		return WorkspaceSnapshot{}
	}
	gitDir, err := os.Stat(repo.gitDir)
	if err != nil {
		return WorkspaceSnapshot{}
	}
	snap := WorkspaceSnapshot{root: s.workspaceInfo, gitDir: gitDir}
	raw, truncated, err := s.runSnapshotRead(ctx, repo, MaxStatusBytes,
		"status", "--porcelain=v2", "-z", "--branch", "--no-ahead-behind", "--untracked-files=all", "--ignored=matching", "--ignore-submodules=dirty", "--", ".")
	if err != nil {
		return snap
	}
	if truncated {
		// Never turn a cut path into a different file's provenance edge.
		raw = raw[:bytes.LastIndexByte(raw, 0)+1]
	}
	head, branch, entries, ok := parseStatusV2(raw)
	if !ok {
		return snap
	}
	// Porcelain prints the same name for a detached HEAD and a perfectly
	// legal branch named (detached). Read only this worktree's HEAD to tell.
	if branch == "(detached)" {
		raw, ok := readGitMetadata(filepath.Join(repo.gitDir, "HEAD"), 8<<10)
		if !ok {
			return snap
		}
		ref := strings.TrimSpace(string(raw))
		snap.detached = head != "" && ref == head
		if !snap.detached && ref != "ref: refs/heads/"+branch {
			return snap
		}
	}
	snap.Head, snap.branch, snap.Complete = head, branch, !truncated
	snap.workspace = s.workspace
	snap.entries = make(map[string]workspaceEntry, len(entries))
	for _, f := range entries {
		if f.status == "!" {
			f.path = strings.TrimSuffix(f.path, "/")
		}
		rel, ok := repo.checkoutRel(f.path)
		if !ok || !filepath.IsLocal(rel) || ctx.Err() != nil {
			return WorkspaceSnapshot{}
		}
		if f.status == "!" {
			if snap.ignored == nil {
				snap.ignored = make(map[string]bool)
			}
			snap.ignored[rel] = true
			continue
		}
		token := f.status + " " + BlobAbsent
		if info, err := os.Lstat(filepath.Join(s.workspace, filepath.FromSlash(rel))); err == nil {
			token = fmt.Sprintf("%s %d %d", f.status, info.Size(), info.ModTime().UnixNano())
		} else if !errors.Is(err, os.ErrNotExist) {
			snap.Complete = false
		}
		// A staged deletion with an untracked replacement has two rows.
		// Preserve its original HEAD blob even when '?' is listed last.
		entry := snap.entries[rel]
		entry.token = token
		if f.headBlob != "" {
			entry.headBlob = f.headBlob
		}
		snap.entries[rel] = entry
	}
	snap.OK = true
	paths := make([]string, 0, len(snap.entries))
	for p := range snap.entries {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%t\n%t\n", snap.Head, snap.branch, snap.detached, snap.Complete)
	// Bound the extra work independently of status coverage. A skipped
	// digest cannot prove a delta, but its path still counts as a mutation.
	var root *os.Root
	if len(paths) != 0 {
		root, _ = os.OpenRoot(s.workspace)
		if root != nil {
			defer root.Close()
		}
	}
	reader := contentReader{budget: MaxInspectionTotal}
	for i, p := range paths {
		entry := snap.entries[p]
		if root != nil && i < MaxInspectionEntries && ctx.Err() == nil && !s.inStateDir(repo.topLevel, repo.prefix+p) {
			entry.content = reader.read(root, p)
			snap.entries[p] = entry
		}
		fmt.Fprintf(h, "%s\x00%s\x00%s\n", p, entry.token, entry.content)
	}
	snap.digest = hex.EncodeToString(h.Sum(nil))
	return snap
}

// contentReader uses the same raw byte domain as editing receipts, not
// Git's potentially normalized object ID. Never run drivers or follow a leaf
// symlink. Empty means unknown; only a confined ENOENT proves absence.
type contentReader struct {
	budget int64
	buffer []byte
}

func (r *contentReader) read(root *os.Root, path string) string {
	if _, ok := inspectionRel(path); !ok {
		return ""
	}
	name := filepath.FromSlash(path)
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return BlobAbsent
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxBlobFileBytes || info.Size() > r.budget {
		return ""
	}
	f, err := root.OpenFile(name, os.O_RDONLY|searchOpenFlags, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || info.Size() != opened.Size() {
		return ""
	}
	r.budget -= info.Size()
	if r.buffer == nil {
		r.buffer = make([]byte, 32<<10)
	}
	h := sha256.New()
	n, err := io.CopyBuffer(h, io.LimitReader(f, info.Size()+1), r.buffer)
	if err != nil || n != info.Size() {
		return ""
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return ""
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// ContentChange compares dirty paths by raw bytes. For a previously clean
// tracked path, porcelain supplies HEAD's blob in the same domain as FileBlobs.
// A previously ignored path becoming visible does not establish creation.
// An empty digest means the status edge is not proof of a file effect.
func (pre WorkspaceSnapshot) ContentChange(post WorkspaceSnapshot, f FileState) (digest string, changed bool) {
	if !pre.unchangedCheckout(post) || !pre.Complete || !post.Complete {
		return "", false
	}
	before, listed := pre.entries[f.Path]
	if listed && before.content == "" {
		return "", false
	}
	after, stillListed := post.entries[f.Path]
	digest = after.content
	if !stillListed && listed {
		// A restore can make a dirty path clean, or remove an untracked file.
		root, err := os.OpenRoot(post.workspace)
		if err != nil {
			return "", false
		}
		defer root.Close()
		reader := contentReader{budget: MaxBlobFileBytes}
		digest = reader.read(root, f.Path)
	}
	if digest == "" || f.Blob == "" || (digest == BlobAbsent) != (f.Blob == BlobAbsent) {
		return "", false
	}
	if listed {
		return digest, before.content != digest
	}
	if strings.HasPrefix(after.token, "u ") {
		return "", false // no single clean baseline in an unmerged entry
	}
	if after.headBlob != "" {
		return digest, after.headBlob != f.Blob
	}
	for path := f.Path; ; {
		if pre.ignored[path] {
			return "", false
		}
		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			break
		}
		path = path[:i]
	}
	return digest, digest != BlobAbsent
}

// Retain the status metadata (including staged blob ids) but never file
// contents. A rename or copy contributes both paths to the observation.
type snapshotEntry struct{ path, status, headBlob string }

func parseStatusV2(raw []byte) (head, branch string, files []snapshotEntry, ok bool) {
	if len(raw) == 0 || raw[len(raw)-1] != 0 {
		return "", "", nil, false
	}
	for rest := string(raw); rest != ""; {
		var item string
		item, rest, _ = strings.Cut(rest, "\x00")
		switch {
		case strings.HasPrefix(item, "# branch.oid "):
			oid := strings.TrimPrefix(item, "# branch.oid ")
			if ok || oid != "(initial)" && !isValidGitOID(oid) {
				return "", "", nil, false
			}
			if oid != "(initial)" {
				head = oid
			}
			ok = true
		case strings.HasPrefix(item, "# branch.head "):
			if branch != "" {
				return "", "", nil, false
			}
			branch = strings.TrimPrefix(item, "# branch.head ")
		case strings.HasPrefix(item, "# "):
			// Other headers, e.g. upstream, are not part of HEAD identity.
		case strings.HasPrefix(item, "? "), strings.HasPrefix(item, "! "):
			files = append(files, snapshotEntry{path: item[2:], status: item[:1]})
		default:
			fields := 0
			switch {
			case strings.HasPrefix(item, "1 "):
				fields = 8
			case strings.HasPrefix(item, "2 "):
				fields = 9
			case strings.HasPrefix(item, "u "):
				fields = 10
			default:
				return "", "", nil, false
			}
			path := item
			var headBlob string
			for i := range fields {
				var field string
				field, path, _ = strings.Cut(path, " ")
				if i == 6 && item[0] != 'u' && strings.Trim(field, "0") != "" {
					if !isValidGitOID(field) {
						return "", "", nil, false
					}
					headBlob = field
				}
			}
			if path == "" {
				return "", "", nil, false
			}
			status := item[:len(item)-len(path)-1]
			if item[0] == '2' {
				// The recorded HEAD blob belongs to the source, not the destination.
				files = append(files, snapshotEntry{path: path, status: status})
				path, rest, _ = strings.Cut(rest, "\x00")
				if path == "" {
					return "", "", nil, false
				}
			}
			files = append(files, snapshotEntry{path: path, status: status, headBlob: headBlob})
		}
	}
	return head, branch, files, ok && branch != "" && branch != "(unknown)"
}

// Ref names the snapshot: HEAD and a digest of the listed paths with their tokens. It is "" for a
// snapshot that is not OK.
func (w WorkspaceSnapshot) Ref() string {
	if !w.OK {
		return ""
	}
	head := w.Head
	if head == "" {
		head = "unborn"
	}
	return "ws:" + head + ":sha256:" + w.digest
}

// MatchesWorkspace permits reuse across separate services for the same physical
// directory, not across siblings, linked worktrees or a replaced workspace.
func (w WorkspaceSnapshot) MatchesWorkspace(s *Service) bool {
	if !os.SameFile(w.root, s.workspaceInfo) {
		return false
	}
	info, err := os.Stat(s.workspace)
	return err == nil && os.SameFile(w.root, info)
}

func (w WorkspaceSnapshot) sameCheckout(other WorkspaceSnapshot) bool {
	return os.SameFile(w.root, other.root) && os.SameFile(w.gitDir, other.gitDir)
}

func (w WorkspaceSnapshot) unchangedCheckout(other WorkspaceSnapshot) bool {
	return w.OK && other.OK && w.sameCheckout(other) && w.Head == other.Head && w.branch == other.branch && w.detached == other.detached
}

// Unchanged requires two complete observations of the same checkout.
func (w WorkspaceSnapshot) Unchanged(other WorkspaceSnapshot) bool {
	return w.OK && other.OK && w.Complete && other.Complete && w.sameCheckout(other) && w.digest == other.digest
}

// ChangedPaths returns the paths whose status, stat or observed content differs between pre and post,
// sorted, and whether that list is the whole change the two snapshots can show: both read whole and HEAD
// unchanged. A moved HEAD means commits were made or checked out in between, and the paths they touched
// are not listed. Neither snapshot OK returns nothing and false. Another writer in the same work tree
// in between (a host command, an editor, another session) is attributed too.
func ChangedPaths(pre, post WorkspaceSnapshot) ([]string, bool) {
	if !pre.OK || !post.OK || !pre.sameCheckout(post) {
		return nil, false
	}
	var changed []string
	for p, token := range post.entries {
		if pre.entries[p] != token {
			changed = append(changed, p)
		}
	}
	for p := range pre.entries {
		if _, ok := post.entries[p]; !ok {
			changed = append(changed, p)
		}
	}
	sort.Strings(changed)
	return changed, pre.Complete && post.Complete && pre.unchangedCheckout(post)
}
