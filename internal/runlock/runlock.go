// Package runlock is the cross-process run lock: one agent run per session
// across every process and every Engine that opens the same state directory.
//
// The lock is a kernel advisory lock on <dir>/<session-id>.lock that belongs to
// the open file description (flock(2) on Unix, LockFileEx on Windows). A second
// open of the same file conflicts even inside one process, and the kernel drops
// the lock when the descriptor closes or the process dies (kill -9). POSIX
// fcntl record locks are not acceptable: they belong to the process, so a second
// Engine in the same process would acquire the same lock.
//
// The file content (pid and time) is diagnostic only; the kernel lock is the truth.
package runlock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// ErrHeld reports that another open file description, in this process or another,
// holds the lock.
var ErrHeld = errors.New("runlock: lock is held")

var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Lock is a held run lock.
type Lock struct{ f *os.File }

// TryAcquire takes the lock for id without blocking. It returns ErrHeld when it
// is held, and a validation error for an id outside ^[A-Za-z0-9_-]{1,128}$.
func TryAcquire(dir, id string) (*Lock, error) {
	f, err := openLockFile(dir, id, os.O_RDWR|os.O_CREATE)
	if err != nil {
		return nil, err
	}
	if err := lockExclusive(f); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(fmt.Sprintf("pid=%d at=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))), 0)
	}
	return &Lock{f: f}, nil
}

// TryAcquireShared takes the lock for id in shared mode without blocking. It
// succeeds while every other holder is shared and returns ErrHeld while an
// exclusive holder exists; an exclusive TryAcquire conflicts with every shared
// holder. Any number of descriptors, in this process or others, may hold it at
// once, so a shared holder never writes the lock file.
func TryAcquireShared(dir, id string) (*Lock, error) {
	f, err := openLockFile(dir, id, os.O_RDWR|os.O_CREATE)
	if err != nil {
		return nil, err
	}
	if err := lockShared(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

// ExclusiveHeld tests an existing exclusive owner without creating a lock file or
// writing diagnostic metadata. The answer is a snapshot, not authority to act.
func ExclusiveHeld(dir, id string) (bool, error) {
	f, err := openLockFile(dir, id, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := lockShared(f); err != nil {
		if errors.Is(err, ErrHeld) {
			return true, f.Close()
		}
		return false, errors.Join(err, f.Close())
	}
	return false, errors.Join(unlock(f), f.Close())
}

// Pin the actual directory for both opens and removals. In particular, a
// workspace can replace titles/ after the Engine's initial state checks.
func openLockDir(dir, id string, create bool) (*os.Root, error) {
	if !validID.MatchString(id) {
		return nil, fmt.Errorf("runlock: invalid id %q", id)
	}
	dir = filepath.Clean(dir)
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	entry, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !entry.IsDir() {
		return nil, fmt.Errorf("runlock: refusing linked or invalid directory %s", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(entry, actual) {
		root.Close()
		return nil, fmt.Errorf("runlock: cannot verify directory %s", dir)
	}
	return root, nil
}

func openLockFile(dir, id string, flags int) (*os.File, error) {
	root, err := openLockDir(dir, id, flags&os.O_CREATE != 0)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openLockAt(root, id+".lock", flags)
}

// Never truncate a linked file. Check the opened descriptor, not just the
// directory entry, before allowing diagnostic writes or trusting a lock.
func openLockAt(root *os.Root, name string, flags int) (*os.File, error) {
	entry, err := root.Lstat(name)
	if err == nil && !entry.Mode().IsRegular() {
		return nil, fmt.Errorf("runlock: refusing linked or invalid lock %s", name)
	}
	if err != nil && (flags&os.O_CREATE == 0 || !errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}
	// Only create a missing leaf. If another process wins first creation,
	// open its entry without O_CREATE and verify its identity below.
	var f *os.File
	open := flags&^os.O_CREATE | lockOpenFlags
	if err != nil {
		f, err = root.OpenFile(name, open|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if f == nil && (err == nil || errors.Is(err, os.ErrExist)) {
		f, err = root.OpenFile(name, open, 0)
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	entry, err = root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, entry) || !singleLink(f, info) {
		f.Close()
		return nil, fmt.Errorf("runlock: refusing linked or changed lock %s", name)
	}
	return f, nil
}

// Release unlocks and closes the descriptor. It is safe to call more than once.
// The lock file stays on disk; Remove deletes it.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	return errors.Join(unlock(f), f.Close())
}

// Remove deletes the lock file of id after its session has been deleted. A holder
// that raced the deletion finds no session to run. A missing file is not an error.
func Remove(dir, id string) error {
	root, err := openLockDir(dir, id, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	name := id + ".lock"
	f, err := openLockAt(root, name, os.O_RDONLY)
	if err == nil {
		if err := f.Close(); err != nil {
			return err
		}
		err = root.Remove(name)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
