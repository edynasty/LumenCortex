//go:build unix

package runtime

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func closeDirFD(fd int) {
	if fd >= 0 {
		_ = unix.Close(fd)
	}
}

// openDirNoFollow opens path as a directory without following a symlink on its final component.
func openDirNoFollow(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return fd, nil
}

// openDirAtNoFollow opens a direct child directory of dirFD without following symlinks.
func openDirAtNoFollow(dirFD int, name string) (int, error) {
	fd, err := unix.Openat(dirFD, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	return fd, nil
}

// openDirResolve opens path as a directory (allowing symlinks along explicit user paths) so callers can pin its
// kernel vnode and verify containment via fdInsideDirFD before performing dirfd-scoped renames.
func openDirResolve(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return fd, nil
}

// sameDirFD reports whether two open directory file descriptors refer to the same OS directory inode.
func sameDirFD(fdA, fdB int) (bool, error) {
	var stA, stB unix.Stat_t
	if err := unix.Fstat(fdA, &stA); err != nil {
		return false, err
	}
	if err := unix.Fstat(fdB, &stB); err != nil {
		return false, err
	}
	return stA.Dev == stB.Dev && stA.Ino == stB.Ino, nil
}

// sameDeviceFD reports whether two open directory file descriptors reside on the same filesystem device.
func sameDeviceFD(fdA, fdB int) (bool, error) {
	var stA, stB unix.Stat_t
	if err := unix.Fstat(fdA, &stA); err != nil {
		return false, err
	}
	if err := unix.Fstat(fdB, &stB); err != nil {
		return false, err
	}
	return stA.Dev == stB.Dev, nil
}

// fdInsideDirFD reports whether candidateFD is rootFD or a descendant of rootFD by walking openat("..") from the
// pinned candidateFD up to the filesystem root. Because both descriptors are pinned kernel vnodes, a concurrent
// symlink swap along the string path cannot redirect the check.
func fdInsideDirFD(candidateFD, rootFD int) (bool, error) {
	var rootStat unix.Stat_t
	if err := unix.Fstat(rootFD, &rootStat); err != nil {
		return false, err
	}
	curFD, err := unix.Dup(candidateFD)
	if err != nil {
		return false, err
	}
	unix.CloseOnExec(curFD)
	defer closeDirFD(curFD)

	const maxDepth = 4096
	for range maxDepth {
		var curStat unix.Stat_t
		if err := unix.Fstat(curFD, &curStat); err != nil {
			return false, err
		}
		if curStat.Dev == rootStat.Dev && curStat.Ino == rootStat.Ino {
			return true, nil
		}
		parentFD, err := unix.Openat(curFD, "..", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return false, err
		}
		var parentStat unix.Stat_t
		if err := unix.Fstat(parentFD, &parentStat); err != nil {
			closeDirFD(parentFD)
			return false, err
		}
		if parentStat.Dev == curStat.Dev && parentStat.Ino == curStat.Ino {
			closeDirFD(parentFD)
			return false, nil
		}
		closeDirFD(curFD)
		curFD = parentFD
	}
	return true, errors.New("directory ancestry walk exceeded depth limit")
}

// readRegularFileAtNoFollow reads a regular file directly inside dirFD without following symlinks and enforces a
// strict upper byte bound.
func readRegularFileAtNoFollow(dirFD int, name string, maxBytes int64) ([]byte, error) {
	fd, err := unix.Openat(dirFD, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if (st.Mode & unix.S_IFMT) != unix.S_IFREG {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if maxBytes > 0 && st.Size > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum metadata size (%d bytes)", name, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum metadata size (%d bytes)", name, maxBytes)
	}
	return data, nil
}

// writeFileExclusiveNoReplaceAt writes data to a freshly generated O_CREAT|O_EXCL|O_NOFOLLOW temp file inside the
// pinned directory dirFD and publishes it to finalName via atomic no-replace rename. It never uses O_TRUNC on a
// predictable path, never follows symlinks, and never overwrites an existing target.
func writeFileExclusiveNoReplaceAt(dirFD int, finalName string, data []byte, renameFn func(int, string, int, string, string, string) error, dirPath string) error {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	tmpName := fmt.Sprintf(".tmp-%s-%s", finalName, hex.EncodeToString(b[:]))
	fd, err := unix.Openat(dirFD, tmpName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return &os.PathError{Op: "openat", Path: filepath.Join(dirPath, tmpName), Err: err}
	}
	f := os.NewFile(uintptr(fd), filepath.Join(dirPath, tmpName))
	cleanupTmp := func() {
		_ = unix.Unlinkat(dirFD, tmpName, 0)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanupTmp()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanupTmp()
		return err
	}
	if err := f.Close(); err != nil {
		cleanupTmp()
		return err
	}
	if err := renameFn(dirFD, tmpName, dirFD, finalName, filepath.Join(dirPath, tmpName), filepath.Join(dirPath, finalName)); err != nil {
		cleanupTmp()
		return err
	}
	_ = unix.Fsync(dirFD)
	return nil
}

// unlinkRegularAt removes a single regular file directly inside a pinned Core-owned control directory (never
// following symlinks and never removing directories).
func unlinkRegularAt(dirFD int, name string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dirFD, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	if (st.Mode & unix.S_IFMT) != unix.S_IFREG {
		return fmt.Errorf("refusing to unlink non-regular control entry %s", name)
	}
	if err := unix.Unlinkat(dirFD, name, 0); err != nil {
		return &os.PathError{Op: "unlinkat", Path: name, Err: err}
	}
	return nil
}

// readDirNamesFromFD reads entry names directly from a pinned open directory descriptor.
func readDirNamesFromFD(dirFD int) ([]string, error) {
	dupFD, err := unix.Dup(dirFD)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(dupFD)
	if _, err := unix.Seek(dupFD, 0, io.SeekStart); err != nil {
		closeDirFD(dupFD)
		return nil, err
	}
	f := os.NewFile(uintptr(dupFD), "")
	defer f.Close()
	return f.Readdirnames(-1)
}
