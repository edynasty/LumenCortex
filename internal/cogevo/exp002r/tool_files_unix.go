//go:build darwin || linux

package exp002r

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

const dirOpenFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// The workspace root is allocated by the trusted caller outside the mutable
// workspace. Resolve only this configured path (e.g. macOS /var -> /private/var).
// Every model-supplied component thereafter is traversed relative to an open
// directory and may not be a symlink, even when it points within the workspace.
func openToolParent(root, rel string, mkdir bool) (int, string, error) {
	root, err := resolveRealPath(root)
	if err != nil {
		return -1, "", err
	}
	fd, err := unix.Open(root, dirOpenFlags, 0)
	if err != nil {
		return -1, "", err
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, part, dirOpenFlags, 0)
		if errors.Is(err, unix.ENOENT) && mkdir {
			if err = unix.Mkdirat(fd, part, 0o755); err == nil || errors.Is(err, unix.EEXIST) {
				next, err = unix.Openat(fd, part, dirOpenFlags, 0)
			}
		}
		_ = unix.Close(fd)
		if err != nil {
			if err == unix.ENOTDIR || err == unix.ELOOP {
				err = fmt.Errorf("%w: not a real directory", errToolFilePolicy)
			}
			return -1, "", err
		}
		fd = next
	}
	return fd, parts[len(parts)-1], nil
}

func checkToolLeaf(st *unix.Stat_t) error {
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return fmt.Errorf("%w: expected singly linked regular file", errToolFilePolicy)
	}
	return nil
}

func checkToolLeafAt(parent int, leaf string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(parent, leaf, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	return checkToolLeaf(&st)
}

func readToolFile(parent int, leaf string) ([]byte, error) {
	// Avoid opening non-regular entries in the common case; the authoritative
	// check is on the opened descriptor, not on this potentially stale stat.
	if err := checkToolLeafAt(parent, leaf); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(parent, leaf, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ELOOP) {
		return nil, fmt.Errorf("%w: symlink target", errToolFilePolicy)
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), leaf)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if err := checkToolLeaf(&st); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxToolFileBytes+1))
	if len(data) > maxToolFileBytes {
		return nil, errors.New("file exceeds tool size limit")
	}
	return data, err
}

func writeToolFile(parent int, leaf, content string) error {
	if len(content) > maxToolFileBytes {
		return errors.New("content exceeds tool size limit")
	}
	// Refuse preexisting symbolic links, hard links and special files. Even
	// if the destination name changes after this check, rename replaces only
	// a directory entry and never opens or truncates the destination inode.
	if err := checkToolLeafAt(parent, leaf); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return err
	}
	tmp := ".exp002r-write-" + hex.EncodeToString(salt[:])
	fd, err := unix.Openat(parent, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(parent, tmp, 0)
	f := os.NewFile(uintptr(fd), tmp)
	_, writeErr := f.WriteString(content)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return unix.Renameat(parent, tmp, parent, leaf)
}

func closeToolParent(fd int) { _ = unix.Close(fd) }
