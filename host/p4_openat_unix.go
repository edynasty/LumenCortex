//go:build unix

package host

import (
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// p4OpenControlledFile opens rel beneath root with an anchored component walk: the root and every
// intermediate directory are opened O_NOFOLLOW|O_DIRECTORY from their parent and the leaf is opened
// O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC, so no symlink — inside or escaping the root, including one
// aliased to .git — is ever followed. Protected segments are refused before any open. The returned
// file is a stable open descriptor; the caller fstats before/after the read.
func p4OpenControlledFile(root, rel string) (*os.File, error) {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errP4FileMissing
	}
	parts := strings.Split(rel, "/")
	for _, comp := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, comp, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return nil, errP4FileMissing
		}
		fd = next
	}
	leaf, err := unix.Openat(fd, parts[len(parts)-1], unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	unix.Close(fd)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK) {
			return nil, errP4FileSymlink
		}
		return nil, errP4FileMissing
	}
	return os.NewFile(uintptr(leaf), parts[len(parts)-1]), nil
}

// p4ReadOpenedFile reads a bounded regular file from its already-open stable descriptor and proves
// it did not change during the read.
func p4ReadOpenedFile(f *os.File, maxBytes int64) ([]byte, error) {
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return nil, errP4FileMissing
	}
	if before.Size() > maxBytes {
		return nil, errP4FileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, errP4FileMissing
	}
	if int64(len(data)) > maxBytes {
		return nil, errP4FileTooLarge
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || int64(len(data)) != before.Size() {
		return nil, errP4FileUnstable
	}
	return data, nil
}
