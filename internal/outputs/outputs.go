// Package outputs keeps the command output a tool result has no room for, so the model can read what a
// result cut instead of running the command again.
//
// One flat directory holds the copies of every session, one file per stream:
//
//	<session>.<handle>.<total>  a finished copy: the first bytes of a stream that wrote total bytes
//	<session>.<handle>.part     a copy still being written, which no handle reaches
//
// The names are the only index: nothing is stored in the database, and removing a session's copies is
// removing its files. A handle is looked up under the session the caller is bound to, never under one it
// names, so another session's handle does not resolve.
package outputs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limits bound what is kept.
type Limits struct {
	StreamBytes  int64 // of one stream: its first bytes
	SessionBytes int64 // of one session; its oldest copies make room
	SessionFiles int
	// Files bounds the directory. The file tools compare every state file's identity with the one they
	// open (toolset.Protected) and refuse to work past a few thousand of them. Commands of several
	// sessions running at once can pass it by the streams each is writing.
	Files int
}

var DefaultLimits = Limits{StreamBytes: 16 << 20, SessionBytes: 64 << 20, SessionFiles: 64, Files: 512}

// streamsPerCommand is the room a capture reserves: stdout and stderr.
const streamsPerCommand = 2

const partSuffix = "part"

var (
	sessionRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	handleRE  = regexp.MustCompile(`^out_[0-9a-f]{32}$`)
)

// Store is the directory of kept copies.
type Store struct {
	dir    string
	limits Limits
}

// New returns the store over dir, which is created when the first copy is.
func New(dir string, limits Limits) *Store { return &Store{dir: dir, limits: limits} }

// ValidHandle reports whether handle has the form of a handle this package issues.
func ValidHandle(handle string) bool { return handleRE.MatchString(handle) }

type entry struct {
	path, session, handle string
	total                 int64 // -1 while the copy is being written
	size                  int64
	modified              time.Time
}

// list returns the copies of one session, or of all when session is "".
func (s *Store) list(session string) ([]entry, error) {
	return s.listMatching(session, "")
}

// listMatching narrows the entries materialized, not filesystem validation.
// Read still observes every error the ordinary session listing would report.
func (s *Store) listMatching(session, target string) ([]entry, error) {
	dir, err := os.Lstat(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !dir.IsDir() {
		return nil, errors.New("the kept output path is not a directory")
	}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	return collectCopies(s.dir, session, target, files)
}

// collectCopies preserves directory order, malformed-name filtering and all
// eligible metadata lookups. A requested handle only limits result allocation.
func collectCopies(dir, session, target string, files []os.DirEntry) ([]entry, error) {
	var out []entry
	for _, f := range files {
		owner, rest, ok := strings.Cut(f.Name(), ".")
		if !ok || session != "" && owner != session {
			continue
		}
		handle, suffix, ok := strings.Cut(rest, ".")
		if !ok || strings.Contains(suffix, ".") || !handleRE.MatchString(handle) || !f.Type().IsRegular() {
			continue
		}
		total := int64(-1)
		if suffix != partSuffix {
			var err error
			if total, err = strconv.ParseInt(suffix, 10, 64); err != nil {
				continue
			}
		}
		info, err := f.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if target != "" && handle != target {
			continue
		}
		out = append(out, entry{path: filepath.Join(dir, f.Name()), session: owner, handle: handle, total: total, size: info.Size(), modified: info.ModTime()})
	}
	return out, nil
}

func (s *Store) path(session, handle, suffix string) string {
	return filepath.Join(s.dir, session+"."+handle+"."+suffix)
}

// Files lists the copies kept for the sessions.
func (s *Store) Files(sessions []string) ([]string, error) {
	entries, err := s.list("")
	var out []string
	for _, e := range entries {
		if slices.Contains(sessions, e.session) {
			out = append(out, e.path)
		}
	}
	return out, err
}

// Remove deletes every copy of the sessions, and each copy of another that names one of them, as in
// a transcript (session.PurgeStep). A concurrent command may still be writing the latter. Unlink its
// part before looking for finished copies: publication is a rename, so it either fails or is seen by
// the second listing, including when the part disappeared between ReadDir and Info.
func (s *Store) Remove(sessions []string) error {
	for _, parts := range []bool{true, false} {
		entries, err := s.list("")
		if err != nil {
			return err
		}
		for _, e := range entries {
			if (e.total < 0) != parts {
				continue
			}
			if !slices.Contains(sessions, e.session) {
				drop, err := e.names(sessions)
				if err != nil {
					return err
				}
				if !drop {
					continue
				}
			}
			if err := remove(e.path); err != nil {
				return err
			}
		}
	}
	return nil
}

// names reports whether the copy holds one of ids.
func (e entry) names(ids []string) (bool, error) {
	f, err := os.Open(e.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	for _, id := range ids {
		if at, err := find(f, 0, e.size, []byte(id)); err != nil || at >= 0 {
			return at >= 0, err
		}
	}
	return false, nil
}

// Sweep deletes the copies last written before cutoff and those of sessions that no longer exist.
func (s *Store) Sweep(cutoff time.Time, exists func(session string) (bool, error)) error {
	entries, err := s.list("")
	known := map[string]bool{}
	for _, e := range entries {
		live, seen := known[e.session]
		if !seen {
			var lookup error
			if live, lookup = exists(e.session); lookup != nil {
				return errors.Join(err, lookup)
			}
			known[e.session] = live
		}
		if !live || e.modified.Before(cutoff) {
			err = errors.Join(err, remove(e.path))
		}
	}
	return err
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// makeRoom deletes what a crash left half-written for the session, then the oldest copies until one
// more command fits every limit. A session runs one command at a time, so a part of its own is residue.
func (s *Store) makeRoom(session string) error {
	entries, err := s.list("")
	if err != nil {
		return err
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return a.modified.Compare(b.modified) })
	var bytes int64
	own, all := streamsPerCommand, len(entries)+streamsPerCommand
	for _, e := range entries {
		if e.session == session {
			own++
			bytes += e.size
		}
	}
	bytes += streamsPerCommand * s.limits.StreamBytes
	for _, e := range entries {
		mine := e.session == session
		drop := mine
		if e.total >= 0 {
			drop = all > s.limits.Files || mine && (own > s.limits.SessionFiles || bytes > s.limits.SessionBytes)
		}
		if !drop {
			continue
		}
		if err := remove(e.path); err != nil {
			return err
		}
		all--
		if mine {
			own--
			bytes -= e.size
		}
	}
	return nil
}

// Capture keeps the streams of one command. Writer may be called from the goroutines that copy the
// command's output; Publish and Close are called once those have stopped writing.
type Capture struct {
	store   *Store
	session string

	mu      sync.Mutex
	ready   bool
	err     error
	writers map[string]*writer
}

func (s *Store) Capture(session string) *Capture {
	return &Capture{store: s, session: session, writers: map[string]*writer{}}
}

// Writer returns the writer that keeps a stream from its first byte. It accepts every write: a full or
// failing disk ends the copy, never the command.
func (c *Capture) Writer(stream string) io.Writer {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ready {
		c.ready = true
		c.err = c.prepare()
	}
	w := &writer{room: c.store.limits.StreamBytes}
	c.writers[stream] = w
	if c.err != nil {
		return w
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails (crypto/rand)
	w.handle = "out_" + hex.EncodeToString(id)
	w.file, w.err = os.OpenFile(c.store.path(c.session, w.handle, partSuffix), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	return w
}

func (c *Capture) prepare() error {
	if !sessionRE.MatchString(c.session) {
		return errors.New("the session id does not name a file")
	}
	if err := os.MkdirAll(c.store.dir, 0o700); err != nil {
		return err
	}
	return c.store.makeRoom(c.session)
}

// Publish ends the copy of a stream that wrote total bytes and returns its handle and how many of the
// first bytes it holds: fewer than total when a limit or the disk ended it. A copy that holds nothing
// past the first shown bytes is deleted, and the handle is then "".
func (c *Capture) Publish(stream string, total, shown int64) (handle string, kept int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.writers[stream]
	if w == nil {
		return "", 0
	}
	delete(c.writers, stream)
	c.err = errors.Join(c.err, w.err)
	if w.file == nil {
		return "", 0
	}
	err := w.file.Close()
	if err == nil && w.kept > shown {
		if err = os.Rename(w.file.Name(), c.store.path(c.session, w.handle, strconv.FormatInt(total, 10))); err == nil {
			return w.handle, w.kept
		}
	}
	c.err = errors.Join(c.err, err, remove(w.file.Name()))
	return "", 0
}

// Close deletes the copies that were not published and returns what kept any copy from being whole.
func (c *Capture) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for name, w := range c.writers {
		delete(c.writers, name)
		if w.file != nil {
			c.err = errors.Join(c.err, w.err, w.file.Close(), remove(w.file.Name()))
		}
	}
	return c.err
}

type writer struct {
	handle string
	file   *os.File
	room   int64
	kept   int64
	err    error
}

func (w *writer) Write(p []byte) (int, error) {
	if keep := p[:min(int64(len(p)), w.room-w.kept)]; len(keep) > 0 && w.file != nil && w.err == nil {
		n, err := w.file.Write(keep)
		w.kept += int64(n)
		w.err = err
	}
	return len(p), nil
}
