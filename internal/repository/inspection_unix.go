//go:build darwin || linux

package repository

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// rootIdentity is the device and inode of the resolved workspace root.
func rootIdentity(root string) (uint64, uint64, error) {
	var st unix.Stat_t
	if err := unix.Stat(root, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Dev), uint64(st.Ino), nil
}

// openRoot opens the workspace root without following a link and proves it is the recorded directory.
func openRoot(root string, want witnessRoot) (int, error) {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, refuse("root")
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || uint64(st.Dev) != want.Dev || uint64(st.Ino) != want.Ino {
		unix.Close(fd)
		return -1, refuse("root_mismatch")
	}
	return fd, nil
}

// readObservedFile reads one relative path under root without following any link: the root is opened only after its
// identity is proven, each directory is opened O_NOFOLLOW from its parent, and the leaf is opened O_NOFOLLOW|O_NONBLOCK
// and must be a regular file. Only a missing name (ENOENT) is absence; a file where a directory belongs (ENOTDIR) is
// unverifiable. The bytes are read once within the per-file and remaining total budget, and the file must not change
// while it is read.
func readObservedFile(root string, id witnessRoot, rel string, budget *int64) (observedFile, error) {
	parts := strings.Split(rel, "/")
	fd, err := openRoot(root, id)
	if err != nil {
		return observedFile{}, err
	}
	for _, comp := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, comp, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			code := "ancestor"
			if errors.Is(err, unix.ENOENT) {
				unix.Close(fd)
				return observedFile{}, nil
			}
			if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
				code = linkOrFile(fd, comp, "ancestor")
			}
			unix.Close(fd)
			return observedFile{}, refuse(code)
		}
		unix.Close(fd)
		fd = next
	}
	leafName := parts[len(parts)-1]
	leaf, err := unix.Openat(fd, leafName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		code := "open"
		if errors.Is(err, unix.ENOENT) {
			unix.Close(fd)
			return observedFile{}, nil
		}
		if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
			code = linkOrFile(fd, leafName, "leaf")
		}
		unix.Close(fd)
		return observedFile{}, refuse(code)
	}
	unix.Close(fd)
	f := os.NewFile(uintptr(leaf), leafName)
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return observedFile{}, refuse("not_regular")
	}
	if before.Size() > MaxInspectionFileBody {
		return observedFile{}, refuse("too_large")
	}
	if *budget < before.Size() {
		return observedFile{}, refuse("total_budget")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxInspectionFileBody+1))
	if err != nil {
		return observedFile{}, refuse("read")
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || int64(len(data)) != before.Size() {
		return observedFile{}, refuse("unstable")
	}
	*budget -= int64(len(data))
	h := sha1.New()
	h.Write([]byte("blob " + strconv.Itoa(len(data)) + "\x00"))
	h.Write(data)
	return observedFile{exists: true, mode: uint32(before.Mode().Perm()), blob: hex.EncodeToString(h.Sum(nil))}, nil
}

// linkOrFile names what stands where a path component should be, without following it: a symbolic link, or else a
// non-directory. It is called after a failed open, so the descriptor may be closed; it never reads content.
func linkOrFile(dirfd int, name, where string) string {
	var st unix.Stat_t
	if err := unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
		if where == "leaf" {
			return "symlink"
		}
		return "ancestor_symlink"
	}
	if where == "leaf" {
		return "ancestor_not_directory"
	}
	return "ancestor_not_directory"
}

// entryIdentity is the device, inode and ctime of path itself (never a link target). ctime cannot be set back by an
// unprivileged writer, so an in-place rewrite that restores size and mtime still changes it.
func entryIdentity(path string) string {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return "unreadable"
	}
	return strconv.FormatUint(uint64(st.Dev), 10) + ":" + strconv.FormatUint(st.Ino, 10) + ":" + strconv.FormatInt(st.Ctim.Nano(), 10)
}

// rootEntryIdentity is the device and inode of the checkout directory itself; a rename keeps both.
func rootEntryIdentity(path string) string {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return "unreadable"
	}
	return strconv.FormatUint(uint64(st.Dev), 10) + ":" + strconv.FormatUint(st.Ino, 10)
}
