package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// A Git diff alone misses ignored files and changes which were committed or
// staged then reverted on disk. Keep separate witnesses for all three layers.
type DispatchBaseline struct {
	root, id, head, digest string
	files, index, tree     map[string]dispatchFile
}

type dispatchFile struct {
	mode string
	hash string
	size int64
}

var errDispatchWitness = errors.New("dispatch checkout cannot be measured")

func dispatchRead(ctx context.Context, dir string, args ...string) ([]byte, error) {
	env := []string{"PATH=" + os.Getenv("PATH"), "GIT_NO_REPLACE_OBJECTS=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}
	args = append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.allow=never"}, args...)
	data, overflow, err := runBoundedExactEnv(ctx, dir, 32<<20, env, snapshotGit(), args...)
	if err != nil || overflow {
		return nil, errDispatchWitness
	}
	return data, nil
}

func dispatchGitFiles(ctx context.Context, root, tree string, known map[string]dispatchFile) (map[string]dispatchFile, error) {
	index := tree == ""
	args := []string{"ls-tree", "-rlz", tree}
	if index {
		args = []string{"ls-files", "--stage", "-z"}
	}
	raw, err := dispatchRead(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	files := make(map[string]dispatchFile, len(known))
	var extra int
	for len(raw) > 0 {
		row, rest, ok := bytes.Cut(raw, []byte{0})
		if !ok {
			return nil, errDispatchWitness
		}
		raw = rest
		meta, p, ok := bytes.Cut(row, []byte{'\t'})
		name := string(p)
		if !ok || !fs.ValidPath(name) || len(files) >= worktreeTreeEntryLimit {
			return nil, errDispatchWitness
		}
		f := strings.Fields(string(meta))
		var file dispatchFile
		if !index {
			if len(f) != 4 || f[1] != "blob" {
				return nil, errDispatchWitness
			}
			file.mode, file.hash = f[0], f[2]
			file.size, err = strconv.ParseInt(f[3], 10, 64)
		} else {
			if len(f) != 3 || f[2] != "0" || f[0] == "160000" {
				return nil, errDispatchWitness
			}
			file.mode, file.hash = f[0], f[1]
			if old := known[name]; old.hash == file.hash {
				file.size = old.size
			} else {
				extra++
				if extra > 512 {
					return nil, errDispatchWitness
				}
				size, readErr := dispatchRead(ctx, root, "cat-file", "-s", file.hash)
				if readErr != nil {
					return nil, readErr
				}
				file.size, err = strconv.ParseInt(strings.TrimSpace(string(size)), 10, 64)
			}
		}
		if err != nil || file.size < 0 || file.size > 1<<30 {
			return nil, errDispatchWitness
		}
		files[name] = file
	}
	return files, nil
}

func dispatchDisk(ctx context.Context, root string, prior map[string]dispatchFile) (map[string]dispatchFile, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	files := make(map[string]dispatchFile, len(prior))
	var entries int
	var total int64
	buf := make([]byte, 64<<10)
	err = fs.WalkDir(dir.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if name == ".git" && d.IsDir() {
			return fs.SkipDir
		}
		entries++
		if entries > worktreeTreeEntryLimit || depthOf(name) > worktreeTreeDepthLimit {
			return errTreeWitnessLimit
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() < 0 || info.Size() > 1<<30-total {
			return errTreeWitnessLimit
		}
		total += info.Size()
		file := dispatchFile{mode: info.Mode().String(), size: info.Size()}
		h := sha256.New()
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			text, err := dir.Readlink(filepath.FromSlash(name))
			if err != nil {
				return err
			}
			io.WriteString(h, text)
		case info.Mode().IsRegular():
			f, err := dir.Open(filepath.FromSlash(name))
			if err != nil {
				return err
			}
			defer f.Close()
			seen, err := f.Stat()
			if err != nil || !os.SameFile(info, seen) {
				return errDispatchWitness
			}
			n, err := io.CopyBuffer(h, io.LimitReader(f, info.Size()+1), buf)
			if err != nil || n != info.Size() {
				return errDispatchWitness
			}
		default:
			return errDispatchWitness
		}
		after, err := dir.Lstat(filepath.FromSlash(name))
		if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || info.Mode() != after.Mode() || !info.ModTime().Equal(after.ModTime()) {
			return errDispatchWitness
		}
		file.hash = fmt.Sprintf("%x", h.Sum(nil))
		files[name] = file
		return nil
	})
	return files, err
}

func dispatchSnapshot(ctx context.Context, root string, base *DispatchBaseline) (DispatchBaseline, error) {
	b := DispatchBaseline{root: root, id: CheckoutRootIdentity(root)}
	if b.id == "" || base != nil && b.id != base.id {
		return b, errDispatchWitness
	}
	var err error
	b.files, err = dispatchDisk(ctx, root, nil)
	if err != nil {
		return b, err
	}
	if base != nil && b.files[".git"] != base.files[".git"] {
		return b, errDispatchWitness
	}
	head, err := dispatchRead(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return b, err
	}
	b.head = strings.TrimSpace(string(head))
	if base != nil && b.head == base.head {
		b.tree = base.tree
	} else {
		b.tree, err = dispatchGitFiles(ctx, root, b.head, nil)
		if err != nil {
			return b, err
		}
	}
	b.index, err = dispatchGitFiles(ctx, root, "", b.tree)
	if err != nil {
		return b, err
	}
	after, err := dispatchRead(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || !bytes.Equal(head, after) || b.id != CheckoutRootIdentity(root) {
		return b, errDispatchWitness
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00", b.id, b.head)
	for layer, files := range []map[string]dispatchFile{b.files, b.index, b.tree} {
		keys := make([]string, 0, len(files))
		for k := range files {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			v := files[k]
			fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s\x00%d\x00", layer, k, v.mode, v.hash, v.size)
		}
	}
	b.digest = fmt.Sprintf("sha256:%x", h.Sum(nil))
	return b, nil
}

func CaptureDispatchBaseline(ctx context.Context, root string) (DispatchBaseline, error) {
	return dispatchSnapshot(ctx, root, nil)
}

func MeasureDispatchChanges(ctx context.Context, base DispatchBaseline, spec dispatch.Spec) (dispatch.Changes, error) {
	out := dispatch.Changes{Baseline: base.digest}
	now, err := dispatchSnapshot(ctx, base.root, &base)
	if err != nil {
		return out, err
	}
	return dispatchChanges(base, now, spec), nil
}

func dispatchChanges(base, now DispatchBaseline, spec dispatch.Spec) dispatch.Changes {
	out := dispatch.Changes{Baseline: base.digest}
	out.Complete, out.WithinScope, out.Digest = true, true, now.digest
	// A changed HEAD is never an authorized implicit commit. Retain the
	// changed paths as evidence even when the working copy was then restored.
	if base.head != now.head {
		out.WithinScope = false
	}
	sizes := make(map[string]int64)
	collect := func(before, after map[string]dispatchFile) {
		for path, old := range before {
			if next := after[path]; next != old {
				sizes[path] = max(sizes[path], old.size+next.size)
			}
		}
		for path, next := range after {
			if _, ok := before[path]; !ok {
				sizes[path] = max(sizes[path], next.size)
			}
		}
	}
	collect(base.files, now.files)
	collect(base.index, now.index)
	collect(base.tree, now.tree)
	out.Files = int64(len(sizes))
	for path, size := range sizes {
		allowed := false
		for _, prefix := range spec.Paths {
			if prefix == "." || path == prefix || strings.HasPrefix(path, prefix+"/") {
				allowed = true
				break
			}
		}
		out.WithinScope = out.WithinScope && allowed && (spec.Candidate == nil || !spec.Candidate.Protected(path))
		out.Bytes += size
		// Framed full-image patch budget: two uint64 lengths, the NUL-
		// terminated path and both file images. No truncated diff proves fit.
		out.PatchBytes += 17 + int64(len(path)) + size
	}
	l := spec.Limits
	out.WithinLimits = out.Files <= l.Files && out.Bytes <= l.Bytes && out.PatchBytes <= l.PatchBytes
	return out
}
