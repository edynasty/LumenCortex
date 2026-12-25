package repository

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	maxSearchRead  = 32 << 20
	maxIgnoreRead  = 128 << 10
	maxSearchDepth = 64
)

// WithSearchLimits restricts one search to a caller's output budget and file
// permissions. Reuse the protected identities across the entire traversal.
func (s *Service) WithSearchLimits(entries []os.FileInfo, maxBytes int) *Service {
	copy := *s
	copy.searchExcluded = entries
	copy.searchBytes = min(maxBytes, s.resultLimit())
	return &copy
}

func (s *Service) resultLimit() int {
	if s.searchBytes > 0 {
		return s.searchBytes
	}
	return MaxSearchBytes
}

type searchWalk struct {
	service                          *Service
	workspace, scope                 string
	glob                             fileGlob
	remaining, bytesLeft, ignoreLeft int
	truncated                        bool
	buffer                           []byte
	visit                            func(string, []byte) error
	contents                         bool
}

func (s *Service) walkSearch(ctx context.Context, relative, pattern string, contents bool, visit func(string, []byte) error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	glob, err := compileFileGlob(pattern)
	if err != nil {
		return false, err
	}
	abs, err := s.resolve(relative)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(s.workspace, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return false, fmt.Errorf("invalid search path %q", relative)
	}
	if rel == "." {
		rel = ""
	}
	rel = filepath.ToSlash(rel)
	real, err := filepath.EvalSymlinks(s.workspace)
	if err != nil {
		return false, err
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return false, err
	}
	defer root.Close()
	w := searchWalk{service: s, workspace: real, scope: rel, glob: glob, remaining: MaxWalkFiles, bytesLeft: maxSearchRead, ignoreLeft: maxIgnoreRead, visit: visit, contents: contents}
	info, err := root.Stat(".")
	if err != nil {
		return false, err
	}
	if w.excluded(".", info) {
		return false, errors.New("search root is protected")
	}
	err = w.directory(ctx, root, "", rel, 0, nil)
	if err == fs.SkipAll {
		w.truncated, err = true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return w.truncated, err
}

func (w *searchWalk) excluded(rel string, info os.FileInfo) bool {
	if searchHardLink(info) || w.service.inStateDir(w.workspace, rel) {
		return true
	}
	for _, excluded := range w.service.searchExcluded {
		if os.SameFile(info, excluded) {
			return true
		}
	}
	return false
}

// Pin each directory separately. No slash-containing untrusted name is ever
// opened; a child must still be the object seen by Lstat before it is used.
// An explicit path follows the same ancestor exclusions as a recursive search.
func (w *searchWalk) directory(ctx context.Context, dir *os.Root, prefix, target string, depth int, rules []ignoreRule) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth >= maxSearchDepth || w.remaining == 0 {
		w.truncated = true
		return nil
	}
	// find_files discovers names, including ignored configs and dotfiles. It
	// must not have to read any file's contents, even an ignore file.
	if w.contents {
		for _, name := range []string{".gitignore", ".ignore", ".rgignore"} {
			info, err := dir.Lstat(name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || !info.Mode().IsRegular() || w.excluded(prefix+name, info) || info.Size() > int64(w.ignoreLeft) {
				w.truncated = true
				return nil // Never search a subtree whose exclusions we cannot verify.
			}
			w.ignoreLeft -= int(info.Size())
			data, err := w.read(ctx, dir, name, info)
			if err != nil {
				w.truncated = true
				return ctx.Err()
			}
			rules, err = addIgnoreRules(rules, prefix, data)
			if err != nil {
				return fmt.Errorf("cannot apply %s%s: %w", prefix, name, err)
			}
		}
	}
	if target != "" {
		name, rest, _ := strings.Cut(target, "/")
		w.remaining--
		return w.entry(ctx, dir, prefix, name, rest, depth, rules, true)
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	// Unlike WalkDir, cap the directory read itself, not just its callbacks.
	names, err := f.Readdirnames(w.remaining + 1)
	f.Close()
	if err != nil && err != io.EOF {
		return err
	}
	if len(names) > w.remaining {
		w.truncated = true
		names = names[:w.remaining]
	}
	w.remaining -= len(names)
	slices.Sort(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.entry(ctx, dir, prefix, name, "", depth, rules, false); err != nil {
			return err
		}
	}
	return nil
}

func (w *searchWalk) entry(ctx context.Context, dir *os.Root, prefix, name, rest string, depth int, rules []ignoreRule, explicit bool) error {
	if strings.EqualFold(name, ".git") || strings.EqualFold(name, ".lumencortex") || (w.contents && strings.HasPrefix(name, ".")) {
		return nil
	}
	rel := prefix + name
	info, err := dir.Lstat(name)
	if err != nil {
		if explicit {
			return err
		}
		w.truncated = true
		return nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if explicit {
			return fmt.Errorf("search path contains a symlink: %s", rel)
		}
		return nil
	}
	if info.IsDir() && (name == "node_modules" || name == "dist" || name == "build") {
		return nil
	}
	if ignoredBy(rules, rel, info.IsDir()) || w.excluded(rel, info) {
		return nil
	}
	if info.IsDir() {
		child, err := dir.OpenRoot(name)
		if err != nil {
			w.truncated = true
			return nil
		}
		defer child.Close()
		opened, err := child.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			w.truncated = true
			return nil
		}
		return w.directory(ctx, child, rel+"/", rest, depth+1, rules)
	}
	if rest != "" {
		return fmt.Errorf("not a directory: %s", rel)
	}
	if !info.Mode().IsRegular() || !w.glob.matches(rel, w.scope) {
		return nil
	}
	if !w.contents {
		return w.visit(rel, nil)
	}
	if info.Size() > MaxFallbackFileBytes {
		w.truncated = true
		return nil
	}
	if info.Size() > int64(w.bytesLeft) {
		return fs.SkipAll
	}
	w.bytesLeft -= int(info.Size())
	data, err := w.read(ctx, dir, name, info)
	if err != nil {
		w.truncated = true
		return ctx.Err()
	}
	return w.visit(rel, data)
}

// The slices handed to visit are valid only until the next file read. Read no
// more than the admitted size, even if another process grows a file mid-read.
func (w *searchWalk) read(ctx context.Context, dir *os.Root, name string, info os.FileInfo) ([]byte, error) {
	f, err := dir.OpenFile(name, os.O_RDONLY|searchOpenFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || searchHardLink(opened) || opened.Size() != info.Size() {
		return nil, errors.New("search file changed")
	}
	w.buffer = slices.Grow(w.buffer[:0], int(info.Size()))[:info.Size()]
	for offset := 0; offset < len(w.buffer); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(offset+64<<10, len(w.buffer))
		if _, err := io.ReadFull(f, w.buffer[offset:end]); err != nil {
			return nil, err
		}
		offset = end
	}
	return w.buffer, nil
}
