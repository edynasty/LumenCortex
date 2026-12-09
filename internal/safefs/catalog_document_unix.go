//go:build linux || darwin

package safefs

import (
	"bytes"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
)

// A document's replaceable leaf is never the stable identity. One pinned parent
// is used for verification, read, temporary creation, rename and checked parent sync.
type PinnedCatalogDocument struct {
	dir                  *os.File
	path, name, parentID string
}

func PinCatalogDocument(path string) (*PinnedCatalogDocument, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrCatalogIdentity
	}
	p, n := filepath.Dir(path), filepath.Base(path)
	if n == "." || n == ".." || n == "/" {
		return nil, ErrCatalogIdentity
	}
	root, e := Open(p)
	if e != nil {
		return nil, e
	}
	fd, e := root.dir(nil, false)
	root.Close()
	if e != nil {
		return nil, e
	}
	d := os.NewFile(uintptr(fd), p)
	var st unix.Stat_t
	if e = unix.Fstat(fd, &st); e != nil {
		d.Close()
		return nil, e
	}
	return &PinnedCatalogDocument{d, path, n, fmt.Sprintf("%x:%x", uint64(st.Dev), uint64(st.Ino))}, nil
}
func (p *PinnedCatalogDocument) Close() error {
	if p == nil {
		return nil
	}
	return p.dir.Close()
}
func (p *PinnedCatalogDocument) ParentID() string { return p.parentID }
func (p *PinnedCatalogDocument) current() error {
	id, e := PhysicalCatalogDirectory(filepath.Dir(p.path))
	if e != nil {
		return e
	}
	if id != p.parentID {
		return ErrCatalogIdentity
	}
	return nil
}
func (p *PinnedCatalogDocument) openCurrent() (*os.File, error) {
	fd, e := unix.Openat(int(p.dir.Fd()), p.name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), p.name)
	var a, b unix.Stat_t
	e = unix.Fstat(fd, &a)
	if e == nil {
		e = unix.Fstatat(int(p.dir.Fd()), p.name, &b, unix.AT_SYMLINK_NOFOLLOW)
	}
	if e != nil || a.Mode&unix.S_IFMT != unix.S_IFREG || a.Nlink != 1 || a.Dev != b.Dev || a.Ino != b.Ino {
		f.Close()
		if e != nil {
			return nil, e
		}
		return nil, ErrCatalogIdentity
	}
	return f, nil
}
func (p *PinnedCatalogDocument) Read(limit int) ([]byte, bool, error) {
	if e := p.current(); e != nil {
		return nil, false, e
	}
	f, e := p.openCurrent()
	if errors.Is(e, os.ErrNotExist) {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, e
	}
	defer f.Close()
	if limit < 0 || limit > 1<<20 {
		return nil, false, ErrLimit
	}
	raw, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if len(raw) > limit {
		return nil, false, ErrLimit
	}
	return raw, true, e
}
func (p *PinnedCatalogDocument) Publish(q Publication, data []byte) (Publication, error) {
	if q.Document != p.path {
		return q, q.Rejected("pinned-document", ErrCatalogIdentity)
	}
	if e := p.current(); e != nil {
		return q, q.Rejected("pinned-parent", e)
	}
	return publishDocumentAt(p.dir, p.name, q, data, systemPublicationIO())
}
func (p *PinnedCatalogDocument) Resync(expected []byte) error {
	if e := p.current(); e != nil {
		return e
	}
	f, e := p.openCurrent()
	if e != nil {
		return e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
	if e != nil || !bytes.Equal(raw, expected) {
		return ErrCatalogIdentity
	}
	if e = f.Sync(); e != nil {
		return e
	}
	f2, e := p.openCurrent()
	if e != nil {
		return e
	}
	defer f2.Close()
	a, e := f.Stat()
	if e != nil {
		return e
	}
	b, e := f2.Stat()
	if e != nil || !os.SameFile(a, b) {
		return ErrCatalogIdentity
	}
	return p.dir.Sync()
}
