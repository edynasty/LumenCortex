package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

var (
	ErrNoChange      = errors.New("delivery tree unchanged")
	ErrMergeConflict = errors.New("delivery merge conflict")
)

type publicationSource struct{ id, base, tree string }

// Read the actual commit header, not a revision expression, tag, replacement
// or the current checkout. A sealed dispatch has exactly one parent and a
// fixed, single-line message naming its direct source pin.
func (l *DeliveryLease) source(ctx context.Context, oid string) (publicationSource, error) {
	var s publicationSource
	if !dispatch.ValidOID(oid) {
		return s, ErrCandidateRef
	}
	raw, err := dispatchRead(ctx, l.root, "cat-file", "commit", oid)
	if err != nil {
		return s, ErrCandidateRef
	}
	header, message, ok := strings.Cut(string(raw), "\n\n")
	lines := strings.Split(header, "\n")
	if !ok || len(lines) != 4 || !strings.HasPrefix(lines[2], "author ") || !strings.HasPrefix(lines[3], "committer ") {
		return s, ErrCandidateRef
	}
	s.tree = strings.TrimPrefix(lines[0], "tree ")
	s.base = strings.TrimPrefix(lines[1], "parent ")
	s.id = strings.TrimPrefix(strings.TrimSuffix(message, "\n"), "lcx(dispatch): ")
	if !dispatch.ValidOID(s.tree) || !dispatch.ValidOID(s.base) || message != "lcx(dispatch): "+s.id+"\n" {
		return s, ErrCandidateRef
	}
	if ok, err := CandidatePinned(ctx, l.root, s.id, oid); err != nil || !ok {
		return s, ErrCandidateRef
	}
	return s, nil
}

// Synthesize never stages, checks out, merges in, or even reads the index of
// the user's checkout. The caller independently verifies the returned exact
// object and performs its business-authority CAS before calling Publish.
func (l *DeliveryLease) Synthesize(ctx context.Context, old, source string, spec dispatch.Spec, createdMS int64) (CandidateTree, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prepared.next = ""
	var result CandidateTree
	c := spec.Candidate
	if c == nil || spec.GoalID != l.owner.Goal || c.TargetBranch != l.owner.Branch || createdMS <= 0 || !dispatch.ValidOID(old) || len(source) != len(old) {
		return result, errDeliveryRef
	}
	chain, err := l.history(ctx)
	if err != nil || chain[len(chain)-1] != old || !slices.Contains(chain, c.BaseOID) {
		return result, errDeliveryRef
	}
	s, err := l.source(ctx, source)
	if err != nil || s.base != c.BaseOID {
		return result, ErrCandidateRef
	}
	if err := l.checkMergeConfig(ctx); err != nil {
		return result, err
	}
	seenAttributes := make(map[string]bool)
	baseFiles, err := publicationFiles(ctx, l.root, c.BaseOID, c.PinnedContracts, seenAttributes)
	if err != nil {
		return result, err
	}
	sourceFiles, err := publicationFiles(ctx, l.root, s.tree, c.PinnedContracts, seenAttributes)
	if err != nil {
		return result, err
	}
	if err := validatePublicationDelta(baseFiles, sourceFiles, spec); err != nil {
		return result, err
	}
	if old == s.base {
		result = CandidateTree{TreeOID: s.tree, CommitOID: source}
	} else {
		oldFiles, err := publicationFiles(ctx, l.root, old, c.PinnedContracts, seenAttributes)
		if err != nil {
			return result, err
		}
		result, err = l.compose(ctx, old, source, spec, createdMS, oldFiles, seenAttributes)
		if err != nil {
			return CandidateTree{}, err
		}
	}
	l.prepared.old, l.prepared.source, l.prepared.id, l.prepared.next = old, source, s.id, result.CommitOID
	return result, nil
}

func (l *DeliveryLease) checkMergeConfig(ctx context.Context) error {
	// Reject external or ambiguous configuration even though the merge uses a
	// private bare repository. DispatchGit disables system/global config,
	// hooks, lazy fetching, replace objects, prompts and transport protocols.
	if _, err := os.Lstat(filepath.Join(l.common, "info", "attributes")); !errors.Is(err, os.ErrNotExist) {
		return errDispatchWitness
	}
	const dangerous = `^(merge\..*\.(driver|recursive)|merge\.default|filter\..*\.(clean|smudge|process)|diff\.external|diff\..*\.(command|textconv)|core\.(attributesfile|worktree|alternaterefscommand|sparsecheckout)|extensions\.(worktreeconfig|partialclone)|remote\..*\.promisor)$`
	err := DispatchGit(ctx, l.root, "config", "--local", "--includes", "--name-only", "--get-regexp", dangerous).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return errDispatchWitness
	}
	return nil
}

func publicationFiles(ctx context.Context, root, tree string, pins []dispatch.PathPin, checked map[string]bool) (map[string]dispatchFile, error) {
	files, err := dispatchGitFiles(ctx, root, tree, nil)
	if err != nil {
		return nil, err
	}
	aliases := make(map[string]string, len(files))
	for name, f := range files {
		if f.mode != "100644" && f.mode != "100755" || !dispatch.InScope(name, []string{"."}) {
			return nil, errDispatchWitness
		}
		// Never let a file or directory alias a different spelling on the
		// case-insensitive checkout where this object may later be applied.
		for p := name; p != "."; p = path.Dir(p) {
			key := strings.ToLower(p)
			if prior, ok := aliases[key]; ok {
				if prior != p {
					return nil, errDispatchWitness
				}
				break
			}
			aliases[key] = p
		}
		if strings.EqualFold(path.Base(name), ".gitattributes") && !checked[f.hash] {
			data, err := dispatchRead(ctx, root, "cat-file", "blob", f.hash)
			if err != nil || !safeMergeAttributes(data) {
				return nil, errDispatchWitness
			}
			checked[f.hash] = true
		}
	}
	for _, pin := range pins {
		if !dispatch.ValidOID(pin.BlobOID) || files[pin.Path].hash != pin.BlobOID {
			return nil, errDispatchWitness
		}
	}
	return files, nil
}

// Read all attribute blobs, not just the one at the root or the paths touched
// by C. A macro, invalid encoding or ambiguous quoting cannot grant a driver.
func safeMergeAttributes(data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	for raw := range bytes.Lines(data) {
		line := strings.TrimSpace(string(raw))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[attr]") || strings.ContainsAny(line, "\"\\") {
			return false
		}
		for _, attr := range strings.Fields(line)[1:] {
			key, value, set := strings.Cut(attr, "=")
			if set && (key == "filter" || key == "merge" && value != "binary" && value != "text" && value != "union") {
				return false
			}
		}
	}
	return true
}

func validatePublicationDelta(before, after map[string]dispatchFile, spec dispatch.Spec) error {
	// Use the same two-image byte accounting, literal scope and protected
	// input policy as sealing; the comparison here is between object trees.
	changes := dispatchChanges(DispatchBaseline{tree: before}, DispatchBaseline{tree: after}, spec)
	if !changes.WithinLimits || !changes.WithinScope {
		return errDispatchWitness
	}
	if changes.Files == 0 {
		return ErrNoChange
	}
	return nil
}

func (l *DeliveryLease) compose(ctx context.Context, old, source string, spec dispatch.Spec, createdMS int64, oldFiles map[string]dispatchFile, checked map[string]bool) (CandidateTree, error) {
	var result CandidateTree
	version, err := DispatchGit(ctx, l.root, "--version").Output()
	var major, minor int
	if n, _ := fmt.Sscanf(string(version), "git version %d.%d", &major, &minor); err != nil || n != 2 || major < 2 || major == 2 && minor < 38 {
		return result, errors.New("three-way publication requires Git 2.38 or later")
	}
	private, err := os.MkdirTemp("", "lcx-merge-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(private)
	format := "sha1"
	if len(old) == 64 {
		format = "sha256"
	}
	if err := DispatchGit(ctx, private, "init", "--bare", "--template=", "--object-format="+format, "-q").Run(); err != nil {
		return result, err
	}
	// Only object reads cross this boundary. No refs, repository config,
	// worktree files, attributes or hooks are shared with the caller.
	if err := os.WriteFile(filepath.Join(private, "objects", "info", "alternates"), []byte(filepath.Join(l.common, "objects")+"\n"), 0600); err != nil {
		return result, err
	}
	base, err := dispatchRead(ctx, private, "merge-base", "--all", old, source)
	if err != nil {
		return result, err
	}
	if string(base) == source+"\n" {
		return result, ErrNoChange
	}
	if string(base) != spec.Candidate.BaseOID+"\n" {
		return result, errDeliveryRef
	}
	// This invocation is also the capability probe. Only exit 0 with a single
	// full tree ID is success; conflict output is never accepted as a tree.
	out, err := DispatchGit(ctx, private, "merge-tree", "--write-tree", old, source).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return result, ErrMergeConflict
	}
	tree := strings.TrimSuffix(string(out), "\n")
	if err != nil || !dispatch.ValidOID(tree) || len(tree) != len(old) {
		return result, errDispatchWitness
	}
	files, err := publicationFiles(ctx, private, tree, spec.Candidate.PinnedContracts, checked)
	if err != nil {
		return result, err
	}
	if err := validatePublicationDelta(oldFiles, files, spec); err != nil {
		return result, err
	}
	commit := DispatchGit(ctx, private, "commit-tree", tree, "-p", old, "-p", source, "-m", "lcx(delivery): "+l.owner.Goal)
	dispatchCommitIdentity(commit, createdMS)
	out, err = commit.Output()
	next := strings.TrimSuffix(string(out), "\n")
	if err != nil || !dispatch.ValidOID(next) || len(next) != len(old) || !l.held() {
		return result, errDeliveryRef
	}
	// Import only the new commit, trees and blobs. Verification consumes that
	// exact OID from the target object store; no ref is advanced here.
	pack := DispatchGit(ctx, private, "pack-objects", "--revs", "--stdout", "--no-reuse-delta")
	pack.Stdin = strings.NewReader(next + "\n^" + old + "\n^" + source + "\n")
	if err := importPack(ctx, l.root, pack); err != nil {
		return result, err
	}
	return CandidateTree{TreeOID: tree, CommitOID: next}, nil
}
