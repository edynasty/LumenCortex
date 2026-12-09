//go:build darwin || linux

package safefs

import (
	"golang.org/x/sys/unix"
	"os"
)

func openPublicationDirectory(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
func createPublicationTemp(parent *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}
func renamePublicationTemp(parent *os.File, from, to string) error {
	return unix.Renameat(int(parent.Fd()), from, int(parent.Fd()), to)
}
func discardPublicationTemp(parent *os.File, name string) error {
	return unix.Unlinkat(int(parent.Fd()), name, 0)
}
func syncPublicationDirectory(parent *os.File) error { return parent.Sync() }
