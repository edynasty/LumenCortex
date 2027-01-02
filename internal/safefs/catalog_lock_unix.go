//go:build darwin || linux

package safefs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// CatalogLease holds independent open-file-description ownership of a single
// name in a pinned private directory. Closing the descriptor releases the BSD
// flock on process death; nobody ever unlinks a stable authority lock file.
type CatalogLease struct {
	parent, file *os.File
	name         string
	staging      bool
}

// PhysicalCatalogDirectory identifies a directory, not its spelling or the
// replaceable config inode. Call after resolving legitimate workspace aliases.
func PhysicalCatalogDirectory(path string) (string, error) {
	r, e := Open(path)
	if e != nil {
		return "", e
	}
	defer r.Close()
	var st unix.Stat_t
	if e = unix.Fstat(r.fd, &st); e != nil {
		return "", e
	}
	return fmt.Sprintf("%x:%x", uint64(st.Dev), uint64(st.Ino)), nil
}
func ResyncDocument(path string, expected []byte) error {
	d, e := openPublicationDirectory(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer d.Close()
	name := filepath.Base(path)
	fd, e := unix.Openat(int(d.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	if e = exactCatalogFile(int(d.Fd()), name, fd); e != nil {
		return e
	}
	st, e := f.Stat()
	if e != nil {
		return e
	}
	if st.Size() != int64(len(expected)) {
		return errors.New("unexpected document length")
	}
	raw, e := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
	if e != nil {
		return e
	}
	if !bytes.Equal(raw, expected) {
		return errors.New("unexpected document bytes")
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = exactCatalogFile(int(d.Fd()), name, fd); e != nil {
		return e
	}
	return d.Sync()
}

func (c *Root) catalogPositiveParent(path string) (*os.File, string, error) {
	parts, e := components(path, false)
	if e != nil || len(parts) != 3 || parts[0] != "v2" || !fixedHex(parts[1], 16) {
		return nil, "", ErrCatalogIdentity
	}
	base := parts[2]
	if !strings.HasSuffix(base, ".json") {
		return nil, "", ErrCatalogIdentity
	}
	stem := strings.TrimSuffix(base, ".json")
	if len(stem) < 66 || stem[len(stem)-65] != '-' {
		return nil, "", ErrCatalogIdentity
	}
	id, h := stem[:len(stem)-65], stem[len(stem)-64:]
	if len(id) < 1 || len(id) > 64 || !fixedHex(h, 64) {
		return nil, "", ErrCatalogIdentity
	}
	for i := range len(id) {
		if !tokenByte(id[i]) {
			return nil, "", ErrCatalogIdentity
		}
	}
	actual := sha256.Sum256([]byte(id))
	if hex.EncodeToString(actual[:]) != h {
		return nil, "", ErrCatalogIdentity
	}
	c.mu.RLock()
	fd, e := c.dir(parts[:2], false)
	c.mu.RUnlock()
	if e != nil {
		return nil, "", e
	}
	p := os.NewFile(uintptr(fd), "catalog-positive-dir")
	if e = checkPrivateParent(fd); e != nil {
		p.Close()
		return nil, "", e
	}
	return p, base, nil
}

// compareImage pins and hashes the exact current entry. Size zero plus an empty
// digest is an explicit absent precondition, not a wildcard or read failure.
func compareImage(d *os.File, name, digest string, n int) (*os.File, error) {
	if n < 0 || n > 1<<20 || digest == "" && n != 0 || digest != "" && (!fixedHex(digest, 64) || n == 0) {
		return nil, ErrCatalogIdentity
	}
	fd, e := unix.Openat(int(d.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, os.ErrNotExist
	}
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), name)
	fail := func(e error) (*os.File, error) { f.Close(); return nil, e }
	if e = exactCatalogFile(int(d.Fd()), name, fd); e != nil {
		return fail(e)
	}
	st, e := f.Stat()
	if e != nil {
		return fail(e)
	}
	if digest == "" || st.Size() != int64(n) {
		return fail(ErrCatalogIdentity)
	}
	h := sha256.New()
	size, e := io.Copy(h, io.LimitReader(f, int64(n)+1))
	if e != nil {
		return fail(e)
	}
	if size != int64(n) || hex.EncodeToString(h.Sum(nil)) != digest {
		return fail(ErrCatalogIdentity)
	}
	if e = exactCatalogFile(int(d.Fd()), name, fd); e != nil {
		return fail(e)
	}
	return f, nil
}

func (c *Root) ReadAndSyncCatalog(rel, digest string, n int) ([]byte, error) {
	d, name, e := c.catalogPositiveParent(rel)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	f, e := compareImage(d, name, digest, n)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	if _, e = f.Seek(0, 0); e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(io.LimitReader(f, int64(n)+1))
	if e != nil {
		return nil, e
	}
	dig := sha256.Sum256(raw)
	if len(raw) != n || hex.EncodeToString(dig[:]) != digest {
		return nil, ErrCatalogIdentity
	}
	if e = f.Sync(); e != nil {
		return nil, e
	}
	if e = exactCatalogFile(int(d.Fd()), name, int(f.Fd())); e != nil {
		return nil, e
	}
	if e = d.Sync(); e != nil {
		return nil, e
	}
	return raw, nil
}

// SettleCatalogImage requires the caller's root lock and matched retirement
// identity. Even ENOENT requires a real parent-directory synchronization.
func (c *Root) ConfirmCatalogAbsent(rel string) error {
	d, name, e := c.catalogPositiveParent(rel)
	if e != nil {
		return e
	}
	defer d.Close()
	var st unix.Stat_t
	e = unix.Fstatat(int(d.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if !errors.Is(e, unix.ENOENT) {
		if e != nil {
			return e
		}
		return ErrCatalogIdentity
	}
	return d.Sync()
}
func (c *Root) SettleCatalogImage(rel, digest string, n int) error {
	d, name, e := c.catalogPositiveParent(rel)
	if e != nil {
		return e
	}
	defer d.Close()
	f, e := compareImage(d, name, digest, n)
	if errors.Is(e, os.ErrNotExist) {
		return d.Sync()
	}
	if e != nil {
		return e
	}
	defer f.Close()
	if e = exactCatalogFile(int(d.Fd()), name, int(f.Fd())); e != nil {
		return e
	}
	if e = unix.Unlinkat(int(d.Fd()), name, 0); e != nil {
		return e
	}
	return d.Sync()
}

// InstallCatalogImage requires prior matching durable root/scope/Trust CAS.
// Only the exact already-synced, exclusively leased stage may replace the
// declared predecessor. Visibility-after-rename and directory-sync failure
// stay distinct in the returned publication evidence.
func (c *Root) InstallCatalogImage(rel string, l *CatalogLease, previous string, pn int, next string, nn int) (Publication, error) {
	p := NewPublication(rel, previous, next)
	before := func(s string, e error) (Publication, error) { return p, p.Rejected(s, e) }
	if l == nil || !l.staging {
		return before("stage-lease", ErrCatalogIdentity)
	}
	if e := l.Revalidate(); e != nil {
		return before("stage-lease", e)
	}
	p.Transaction = l.name
	d, name, e := c.catalogPositiveParent(rel)
	if e != nil {
		return before("positive-parent", e)
	}
	defer d.Close()
	a, e := d.Stat()
	if e != nil {
		return before("positive-parent", e)
	}
	b, e := l.parent.Stat()
	if e != nil || !os.SameFile(a, b) {
		return before("stage-parent", ErrCatalogIdentity)
	}
	stage, e := compareImage(d, l.name, next, nn)
	if e != nil {
		return before("stage-digest", e)
	}
	defer stage.Close()
	old, e := compareImage(d, name, previous, pn)
	if e != nil && !(errors.Is(e, os.ErrNotExist) && previous == "") {
		return before("predecessor", e)
	}
	if old != nil {
		defer old.Close()
		if e = exactCatalogFile(int(d.Fd()), name, int(old.Fd())); e != nil {
			return before("predecessor-name", e)
		}
	}
	if e = l.Revalidate(); e != nil {
		return before("stage-name", e)
	}
	if e = unix.Renameat(int(d.Fd()), l.name, int(d.Fd()), name); e != nil {
		return p.failed(PrecommitOutcomeUnknown, "positive-rename", false, e)
	}
	if e = d.Sync(); e != nil {
		return p.failed(VisibleDurabilityUnknown, "positive-parent-sync", false, e)
	}
	p.Outcome, p.Stage = DurablyPublished, "synced-positive"
	return p, nil
}

// SyncAbsentStage is called under the root lock for a recorded reservation
// whose lease/name could not be opened because it is already absent.
func (c *Root) SyncAbsentStage(rel string) error {
	parts, e := components(rel, false)
	if e != nil || len(parts) != 3 || parts[0] != "v2" || !fixedHex(parts[1], 16) || !canonicalStageName(parts[2]) {
		return ErrCatalogIdentity
	}
	c.mu.RLock()
	fd, e := c.dir(parts[:2], false)
	c.mu.RUnlock()
	if e != nil {
		return e
	}
	defer unix.Close(fd)
	if e = checkPrivateParent(fd); e != nil {
		return e
	}
	var st unix.Stat_t
	e = unix.Fstatat(fd, parts[2], &st, unix.AT_SYMLINK_NOFOLLOW)
	if !errors.Is(e, unix.ENOENT) {
		if e == nil {
			return ErrCatalogIdentity
		}
		return e
	}
	return unix.Fsync(fd)
}

// ReadCatalogManifestForInspection pins one existing private metadata entry,
// avoiding directory creation, write access, flock replacement and arbitrary
// path input. A checked snapshot is informational only.
func (r *Root) ReadCatalogManifestForInspection() ([]byte, error) {
	r.mu.RLock()
	fd, e := r.dir([]string{"v2", ".meta"}, false)
	r.mu.RUnlock()
	if e != nil {
		return nil, e
	}
	p := os.NewFile(uintptr(fd), "catalog-inspection-parent")
	defer p.Close()
	if e = checkPrivateParent(fd); e != nil {
		return nil, e
	}
	name := "manifest.v2"
	n, e := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(n), name)
	defer f.Close()
	if e = exactCatalogFile(fd, name, n); e != nil {
		return nil, e
	}
	st, e := f.Stat()
	if e != nil || st.Size() > CatalogRootBytes {
		return nil, ErrLimit
	}
	raw, e := io.ReadAll(io.LimitReader(f, CatalogRootBytes+1))
	if e != nil {
		return nil, e
	}
	if len(raw) > CatalogRootBytes {
		return nil, ErrLimit
	}
	if e = exactCatalogFile(fd, name, n); e != nil {
		return nil, e
	}
	return raw, nil
}

func checkPrivateParent(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		return errors.New("catalog authority parent not private")
	}
	return nil
}
func exactCatalogFile(parent int, name string, fd int) error {
	var a, b, p unix.Stat_t
	if err := unix.Fstatat(parent, name, &a, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if err := unix.Fstat(fd, &b); err != nil {
		return err
	}
	if err := unix.Fstat(parent, &p); err != nil {
		return err
	}
	if a.Dev != p.Dev || a.Dev != b.Dev || a.Ino != b.Ino || a.Mode&unix.S_IFMT != unix.S_IFREG || b.Mode&unix.S_IFMT != unix.S_IFREG || a.Uid != uint32(os.Geteuid()) || b.Uid != a.Uid || a.Nlink != 1 || b.Nlink != 1 || a.Mode&0077 != 0 || b.Mode&0077 != 0 {
		return errors.New("catalog descriptor identity not established")
	}
	return nil
}

// TryCatalogLease makes exactly one nonblocking attempt. A stable lock can be
// created only during positively established bootstrap. A stage is exclusively
// created for one already-durable reservation; recovery uses existing-only.
func (r *Root) TryCatalogLease(path string, bootstrap, stage bool) (*CatalogLease, error) {
	parts, err := components(path, false)
	if err != nil {
		return nil, err
	}
	name := parts[len(parts)-1]
	if stage {
		if !canonicalStageName(name) {
			return nil, errors.New("invalid catalog stage name")
		}
	} else if name != "root.lock" && name != "scope.lock" && name != "trust.lock" && !canonicalBankName(name) {
		return nil, errors.New("invalid catalog authority lock name")
	}
	r.mu.RLock()
	pfd, err := r.dir(parts[:len(parts)-1], false)
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	parent := os.NewFile(uintptr(pfd), "catalog-private-parent")
	fail := func(err error) (*CatalogLease, error) { _ = parent.Close(); return nil, err }
	if err = checkPrivateParent(pfd); err != nil {
		return fail(err)
	}
	flags := unix.O_RDWR | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOFOLLOW
	created := false
	var fd int
	if bootstrap {
		fd, err = unix.Openat(pfd, name, flags|unix.O_CREAT|unix.O_EXCL, 0600)
		created = err == nil
		if err != nil && errors.Is(err, unix.EEXIST) && !stage {
			fd, err = unix.Openat(pfd, name, flags, 0)
		}
	} else {
		fd, err = unix.Openat(pfd, name, flags, 0)
	}
	if err != nil {
		return fail(err)
	}
	f := os.NewFile(uintptr(fd), name)
	failed := func(err error) (*CatalogLease, error) { _ = f.Close(); return fail(err) }
	if err = exactCatalogFile(pfd, name, fd); err != nil {
		return failed(err)
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if !bootstrap && !stage && (name == "root.lock" || name == "scope.lock" || name == "trust.lock") && (errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN)) {
			err = errors.Join(ErrCatalogContention, err)
		}
		return failed(err)
	}
	if err = exactCatalogFile(pfd, name, fd); err != nil {
		return failed(err)
	}
	if created && !stage {
		if err = f.Sync(); err != nil {
			return failed(err)
		}
		if err = parent.Sync(); err != nil {
			return failed(err)
		}
	}
	return &CatalogLease{parent: parent, file: f, name: name, staging: stage}, nil
}

// BootstrapCatalogBank creates and validates the fixed bank of empty lock
// descriptors (lease-00.lock .. lease-<count-1>.lock) inside dir, syncing the
// private parent directory once rather than per descriptor.
func (r *Root) BootstrapCatalogBank(dir string, count int) error {
	if count < 0 || count > 256 {
		return errors.New("invalid catalog bank count")
	}
	parts, err := components(dir, false)
	if err != nil {
		return err
	}
	r.mu.RLock()
	pfd, err := r.dir(parts, false)
	r.mu.RUnlock()
	if err != nil {
		return err
	}
	parent := os.NewFile(uintptr(pfd), "catalog-private-parent")
	defer parent.Close()
	if err = checkPrivateParent(pfd); err != nil {
		return err
	}
	flags := unix.O_RDWR | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOFOLLOW
	for i := range count {
		name := fmt.Sprintf("lease-%02x.lock", i)
		fd, err := unix.Openat(pfd, name, flags|unix.O_CREAT|unix.O_EXCL, 0600)
		if errors.Is(err, unix.EEXIST) {
			fd, err = unix.Openat(pfd, name, flags, 0)
		}
		if err != nil {
			return err
		}
		if err = exactCatalogFile(pfd, name, fd); err != nil {
			_ = unix.Close(fd)
			return err
		}
		if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
			_ = unix.Close(fd)
			return err
		}
		if err = exactCatalogFile(pfd, name, fd); err != nil {
			_ = unix.Close(fd)
			return err
		}
		if err = unix.Close(fd); err != nil {
			return err
		}
	}
	if count > 0 {
		if err = parent.Sync(); err != nil {
			return err
		}
	}
	return nil
}
func (l *CatalogLease) Revalidate() error {
	if l == nil || l.file == nil || l.parent == nil {
		return os.ErrClosed
	}
	if err := checkPrivateParent(int(l.parent.Fd())); err != nil {
		return err
	}
	return exactCatalogFile(int(l.parent.Fd()), l.name, int(l.file.Fd()))
}
func (l *CatalogLease) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := errors.Join(l.file.Close(), l.parent.Close())
	l.file, l.parent = nil, nil
	return err
}
func canonicalStageName(s string) bool {
	if len(s) != len(".stage-")+16+1+16+len(".tmp") || !strings.HasPrefix(s, ".stage-") || !strings.HasSuffix(s, ".tmp") {
		return false
	}
	a, b, ok := strings.Cut(s[7:len(s)-4], "-")
	return ok && fixedHex(a, 16) && fixedHex(b, 16)
}
func fixedHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < n; i++ {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}
func canonicalBankName(s string) bool {
	return len(s) == len("lease-00.lock") && strings.HasPrefix(s, "lease-") && strings.HasSuffix(s, ".lock") && fixedHex(s[6:8], 2)
}
func (l *CatalogLease) StageBytes(data []byte, limit int) error {
	if l == nil || !l.staging || len(data) > limit || limit < 0 {
		return ErrLimit
	}
	if err := l.Revalidate(); err != nil {
		return err
	}
	if st, err := l.file.Stat(); err != nil {
		return err
	} else if st.Size() != 0 {
		return errors.New("catalog stage already contains bytes")
	}
	n, err := l.file.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return err
	}
	return l.file.Sync()
}

// DiscardOwnedStage is valid only while holding the root authority for this
// exact reservation and after matching the persisted reservation identity.
func (l *CatalogLease) DiscardOwnedStage() error {
	if l == nil || !l.staging {
		return errors.New("not a staged document")
	}
	if err := l.Revalidate(); err != nil {
		return err
	}
	if err := unix.Unlinkat(int(l.parent.Fd()), l.name, 0); err != nil {
		return err
	}
	return l.parent.Sync()
}
func (l *CatalogLease) readMetadata(name string, max int) ([]byte, error) {
	if l == nil || l.staging || name == l.name || strings.ContainsAny(name, "/\\") || max < 1 {
		return nil, ErrLimit
	}
	if err := l.Revalidate(); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(l.parent.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	if err = exactCatalogFile(int(l.parent.Fd()), name, fd); err != nil {
		return nil, err
	}
	if st, e := f.Stat(); e != nil {
		return nil, e
	} else if st.Size() > int64(max) {
		return nil, ErrLimit
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if len(raw) > max {
		return nil, ErrLimit
	}
	return raw, err
}
func (l *CatalogLease) ReadAuthority(name string) ([]byte, error) {
	cap, err := l.metadataCap(name)
	if err != nil {
		return nil, err
	}
	return l.readMetadata(name, cap)
}
func (l *CatalogLease) metadataCap(name string) (int, error) {
	if l == nil || l.staging {
		return 0, errors.New("missing catalog authority lease")
	}
	switch {
	case l.name == "root.lock" && name == "manifest.v2":
		return 512 << 10, nil
	case l.name == "scope.lock" && name == "scope.v2":
		return 24 << 10, nil
	case l.name == "trust.lock" && name == "trust.v2":
		return 32 << 10, nil
	}
	return 0, fmt.Errorf("unrecognized authority name")
}

// WriteAuthority commits private authority bytes through the same checked
// visibility/durability primitive. It cannot write arbitrary targets or a lock.
// The ordinary target remains on disk on any proven prepublication failure.
func (l *CatalogLease) WriteAuthority(name string, data []byte) (Publication, error) {
	p := NewPublication(name, "", "")
	limit, err := l.metadataCap(name)
	if err != nil {
		return p, p.Rejected("metadata-identity", err)
	}
	if len(data) == 0 || len(data) > limit {
		return p, p.Rejected("metadata-size", ErrLimit)
	}
	if err = l.Revalidate(); err != nil {
		return p, p.Rejected("authority-lock", err)
	}
	_, err = l.readMetadata(name, limit)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return p, p.Rejected("existing-metadata", err)
	}
	return publishDocumentAt(l.parent, name, p, data, systemPublicationIO())
}
