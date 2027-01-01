package repository

import (
	"bytes"
	"context"
	"crypto/sha1" // Git object identifiers, not authenticity checks.
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// DispatchGit deliberately does not inherit an index, alternates, replace refs,
// conditional global includes, credential helpers or an interactive prompt.
func DispatchGit(ctx context.Context, root string, args ...string) *exec.Cmd {
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "core.attributesFile=" + os.DevNull, "-c", "core.excludesFile=" + os.DevNull, "-c", "submodule.recurse=false", "-c", "protocol.allow=never", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "commit.gpgSign=false"}, args...)
	cmd := exec.CommandContext(ctx, snapshotGit(), args...)
	cmd.Dir = root
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0"}
	return cmd
}

func CheckDispatchGit(ctx context.Context, root string) error {
	err := DispatchGit(ctx, root, "config", "--name-only", "--get-regexp", `^(filter\..*\.(clean|smudge|process)|extensions\.worktreeconfig|core\.sparsecheckout|core\.worktree|core\.alternaterefscommand)$`).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil
	}
	return errDispatchWitness
}

// PrivateSubject exports exactly one commit and its tree closure. It never sets
// a remote/alternate and does not copy parents, refs or the source config.
func PrivateSubject(ctx context.Context, src, dst, oid string) error {
	if !dispatch.ValidOID(oid) {
		return errDispatchWitness
	}
	format := "sha1"
	if len(oid) == 64 {
		format = "sha256"
	}
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	if err := DispatchGit(ctx, dst, "init", "-q", "--template=", "--object-format="+format).Run(); err != nil {
		return err
	}
	tree, err := dispatchRead(ctx, src, "rev-parse", "--verify", oid+"^{tree}")
	if err != nil {
		return err
	}
	entries, err := dispatchRead(ctx, src, "ls-tree", "-rt", "--format=%(objectmode) %(objectname)", oid)
	if err != nil {
		return err
	}
	var list bytes.Buffer
	fmt.Fprintln(&list, oid)
	list.Write(tree)
	for line := range bytes.Lines(entries) {
		mode, id, ok := bytes.Cut(line, []byte(" "))
		if !ok || string(mode) != "040000" && string(mode) != "100644" && string(mode) != "100755" {
			return errDispatchWitness
		}
		list.Write(id)
	}
	pack := DispatchGit(ctx, src, "pack-objects", "--stdout", "--no-reuse-delta")
	pack.Stdin = &list
	if err := importPack(ctx, dst, pack); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, ".git", "shallow"), []byte(oid+"\n"), 0600); err != nil {
		return err
	}
	return DispatchGit(ctx, dst, "checkout", "-q", "--detach", oid).Run()
}

func importPack(ctx context.Context, dst string, pack *exec.Cmd) error {
	unpack := DispatchGit(ctx, dst, "unpack-objects", "-q")
	pipe, err := pack.StdoutPipe()
	if err != nil {
		return err
	}
	defer pipe.Close()
	unpack.Stdin = pipe
	if err := pack.Start(); err != nil {
		return err
	}
	err = unpack.Run()
	pipe.Close()
	return errors.Join(err, pack.Wait())
}

type DispatchWitness struct {
	Changes              dispatch.Changes
	BaseOID              string
	Deliverable, Ignored []string
	base, final          DispatchBaseline
	spec                 dispatch.Spec
}
type CandidateTree struct{ TreeOID, CommitOID string }

func ignoredFiles(ctx context.Context, dir string, paths []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(paths) == 0 {
		return out, nil
	}
	var input bytes.Buffer
	for _, name := range paths {
		input.WriteString("./")
		input.WriteString(name)
		input.WriteByte(0)
	}
	cmd := DispatchGit(ctx, dir, "check-ignore", "--no-index", "-z", "--stdin")
	cmd.Stdin = &input
	data, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, err
	}
	for _, name := range bytes.Split(data, []byte{0}) {
		if len(name) > 0 {
			out[strings.TrimPrefix(string(name), "./")] = true
		}
	}
	return out, nil
}

func (b DispatchBaseline) Head() string   { return b.head }
func (b DispatchBaseline) Digest() string { return b.digest }
func (b DispatchBaseline) Clean(ctx context.Context, oid string) error {
	if b.head != oid || !maps.Equal(b.index, b.tree) {
		return errDispatchWitness
	}
	for name, file := range b.files {
		if name == ".git" {
			continue
		}
		if _, ok := b.tree[name]; !ok || file.mode[0] != '-' {
			return errDispatchWitness
		}
	}
	for name := range b.tree {
		if _, ok := b.files[name]; !ok {
			return errDispatchWitness
		}
	}
	return DispatchGit(ctx, b.root, "diff-files", "--quiet", "--no-ext-diff", "--").Run()
}
func CheckPins(ctx context.Context, root, tree string, pins []dispatch.PathPin) error {
	for _, pin := range pins {
		cmd := DispatchGit(ctx, root, "ls-tree", "-z", tree, "--", pin.Path)
		cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
		raw, err := cmd.Output()
		if err != nil || (!bytes.Equal(raw, []byte("100644 blob "+pin.BlobOID+"\t"+pin.Path+"\x00")) && !bytes.Equal(raw, []byte("100755 blob "+pin.BlobOID+"\t"+pin.Path+"\x00"))) {
			return errDispatchWitness
		}
	}
	return nil
}

func MeasureDispatchWitness(ctx context.Context, b DispatchBaseline, s dispatch.Spec) (DispatchWitness, error) {
	w := DispatchWitness{base: b, spec: s, BaseOID: b.head}
	if s.Candidate == nil || s.Candidate.BaseOID != b.head || !maps.Equal(b.index, b.tree) {
		return w, errDispatchWitness
	}
	now, err := dispatchSnapshot(ctx, b.root, &b)
	if err != nil {
		return w, err
	}
	w.final = now
	w.Changes = dispatchChanges(b, now, s)
	if !w.Changes.WithinLimits || !w.Changes.WithinScope || !w.Changes.Complete {
		return w, errDispatchWitness
	}
	var added, ignores []string
	changed := func(name string) {
		if filepath.Base(name) == ".gitignore" {
			ignores = append(ignores, name)
		}
	}
	for name, f := range b.files {
		if name == ".git" {
			continue
		}
		if _, ok := b.tree[name]; !ok {
			return w, errDispatchWitness
		}
		if f != now.files[name] {
			changed(name)
			w.Deliverable = append(w.Deliverable, name)
		}
	}
	for name, f := range now.files {
		if name == ".git" {
			continue
		}
		if f.mode[0] != '-' || !dispatch.InScope(name, []string{"."}) {
			return w, errDispatchWitness
		}
		if _, ok := b.files[name]; !ok {
			added = append(added, name)
			changed(name)
		}
	}
	if len(added) > 0 {
		tmp, err := os.MkdirTemp("", "lcx-ignore-")
		if err != nil {
			return w, err
		}
		defer os.RemoveAll(tmp)
		dir := filepath.Join(tmp, "base")
		if err := PrivateSubject(ctx, b.root, dir, b.head); err != nil {
			return w, err
		}
		old, err := ignoredFiles(ctx, dir, added)
		if err != nil {
			return w, err
		}
		current := old
		if len(ignores) != 0 {
			for _, p := range ignores {
				dst := filepath.Join(dir, p)
				if _, ok := now.files[p]; !ok {
					if err := os.Remove(dst); err != nil {
						return w, err
					}
					continue
				}
				if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
					return w, err
				}
				data, err := os.ReadFile(filepath.Join(b.root, p))
				if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != now.files[p].hash {
					return w, errDispatchWitness
				}
				if err = os.WriteFile(dst, data, 0600); err != nil {
					return w, err
				}
			}
			current, err = ignoredFiles(ctx, dir, added)
			if err != nil {
				return w, err
			}
		}
		for _, p := range added {
			include := !old[p]
			if old[p] && !current[p] {
				idx := slices.IndexFunc(s.Candidate.IgnoredDecisions, func(d dispatch.IgnoreDecision) bool { return d.Path == p })
				if idx < 0 {
					return w, fmt.Errorf("%w: ignore decision required for %q", errDispatchWitness, p)
				}
				include = s.Candidate.IgnoredDecisions[idx].Include
			}
			if include {
				w.Deliverable = append(w.Deliverable, p)
			} else {
				w.Ignored = append(w.Ignored, p)
			}
		}
	}
	slices.Sort(w.Deliverable)
	slices.Sort(w.Ignored)
	return w, nil
}

// Measure file bytes independently of Git conversion machinery. Compare them
// with both the physical witness and the exact object chosen by the index.
func witnessedBlob(root, name string, f dispatchFile, oidLen int) (string, string, error) {
	var obj hash.Hash = sha1.New()
	if oidLen == 64 {
		obj = sha256.New()
	}
	fmt.Fprintf(obj, "blob %d\x00", f.size)
	h := sha256.New()
	file, err := os.Open(filepath.Join(root, name))
	if err != nil {
		return "", "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().String() != f.mode {
		return "", "", errDispatchWitness
	}
	n, err := io.Copy(io.MultiWriter(h, obj), io.LimitReader(file, f.size+1))
	if err != nil || n != f.size || fmt.Sprintf("%x", h.Sum(nil)) != f.hash {
		return "", "", errDispatchWitness
	}
	mode := "100644"
	if info.Mode()&0100 != 0 {
		mode = "100755"
	}
	return mode, fmt.Sprintf("%x", obj.Sum(nil)), nil
}
func exactDelta(ctx context.Context, w DispatchWitness, tree string) error {
	raw, err := dispatchRead(ctx, w.base.root, "diff-tree", "--no-renames", "--no-abbrev", "-r", "-z", w.BaseOID, tree)
	if err != nil {
		return err
	}
	zero := strings.Repeat("0", len(w.BaseOID))
	for _, p := range w.Deliverable {
		head, rest, ok := bytes.Cut(raw, []byte{0})
		name, remaining, found := bytes.Cut(rest, []byte{0})
		if !ok || !found || string(name) != p {
			return errDispatchWitness
		}
		raw = remaining
		from, to := w.base.tree[p], w.final.files[p]
		mode, blob, op := "000000", zero, "M"
		if from.mode == "" {
			from.mode, from.hash, op = "000000", zero, "A"
		}
		if to.mode == "" {
			op = "D"
		} else {
			mode, blob, err = witnessedBlob(w.base.root, p, to, len(w.BaseOID))
			if err != nil {
				return err
			}
		}
		if string(head) != fmt.Sprintf(":%s %s %s %s %s", from.mode, mode, from.hash, blob, op) {
			return errDispatchWitness
		}
	}
	if len(raw) != 0 {
		return errDispatchWitness
	}
	return nil
}

var refID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func SealCandidateTree(ctx context.Context, w DispatchWitness, id string, createdMS int64) (CandidateTree, error) {
	var v CandidateTree
	root := w.base.root
	if !refID.MatchString(id) || createdMS <= 0 || w.BaseOID != w.base.head || !w.Changes.Complete || !w.Changes.WithinLimits || !w.Changes.WithinScope || w.spec.Candidate == nil {
		return v, errDispatchWitness
	}
	if err := CheckDispatchGit(ctx, root); err != nil {
		return v, err
	}
	tmp, err := os.MkdirTemp("", "lcx-index-")
	if err != nil {
		return v, err
	}
	defer os.RemoveAll(tmp)
	git := func(args ...string) *exec.Cmd {
		cmd := DispatchGit(ctx, root, args...)
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+filepath.Join(tmp, "index"))
		return cmd
	}
	if err := git("read-tree", w.BaseOID).Run(); err != nil {
		return v, err
	}
	var adds, dels bytes.Buffer
	for _, p := range w.Deliverable {
		dst := &adds
		if _, ok := w.final.files[p]; !ok {
			dst = &dels
		}
		dst.WriteString(p)
		dst.WriteByte(0)
	}
	for _, op := range []struct {
		paths *bytes.Buffer
		args  []string
	}{{&dels, []string{"rm", "--cached", "--ignore-unmatch"}}, {&adds, []string{"add", "-f"}}} {
		if op.paths.Len() == 0 {
			continue
		}
		cmd := git(append(op.args, "--pathspec-from-file=-", "--pathspec-file-nul")...)
		cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
		cmd.Stdin = op.paths
		if err := cmd.Run(); err != nil {
			return v, err
		}
	}
	raw, err := git("write-tree").Output()
	if err != nil {
		return v, err
	}
	tree := strings.TrimSpace(string(raw))
	if err := exactDelta(ctx, w, tree); err != nil {
		return v, err
	}
	if err := CheckPins(ctx, root, tree, w.spec.Candidate.PinnedContracts); err != nil {
		return v, err
	}
	end, err := dispatchSnapshot(ctx, root, &w.base)
	if err != nil || end.digest != w.final.digest {
		return v, errDispatchWitness
	}
	cmd := git("commit-tree", tree, "-p", w.BaseOID, "-m", "lcx(dispatch): "+id)
	dispatchCommitIdentity(cmd, createdMS)
	raw, err = cmd.Output()
	if err != nil {
		return v, err
	}
	return CandidateTree{tree, strings.TrimSpace(string(raw))}, nil
}

func dispatchCommitIdentity(cmd *exec.Cmd, createdMS int64) {
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		prefix := "GIT_" + role + "_"
		cmd.Env = append(cmd.Env, prefix+"NAME=LumenCortex", prefix+"EMAIL=dispatch@localhost", fmt.Sprintf("%sDATE=@%d +0000", prefix, createdMS/1000))
	}
}

var ErrCandidateRef = errors.New("candidate reference identity mismatch")

func CandidatePinned(ctx context.Context, root, id, oid string) (bool, error) {
	if !refID.MatchString(id) || !dispatch.ValidOID(oid) {
		return false, ErrCandidateRef
	}
	ref := "refs/lcx/dispatch/" + id
	sym := DispatchGit(ctx, root, "symbolic-ref", "-q", ref).Run()
	var exit *exec.ExitError
	if !errors.As(sym, &exit) || exit.ExitCode() != 1 {
		return false, ErrCandidateRef
	}
	got, err := DispatchGit(ctx, root, "rev-parse", "--verify", "--quiet", ref).Output()
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	if err != nil || strings.TrimSpace(string(got)) != oid {
		return false, ErrCandidateRef
	}
	return true, DispatchGit(ctx, root, "cat-file", "-e", oid+"^{commit}").Run()
}
func PinCandidate(ctx context.Context, root, id, oid string) error {
	if ok, err := CandidatePinned(ctx, root, id, oid); ok || err != nil {
		return err
	}
	if err := DispatchGit(ctx, root, "update-ref", "--no-deref", "refs/lcx/dispatch/"+id, oid, "").Run(); err != nil {
		if ok, probe := CandidatePinned(ctx, root, id, oid); !ok || probe != nil {
			return errors.Join(err, probe)
		}
	}
	return nil
}
