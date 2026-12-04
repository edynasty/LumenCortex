//go:build unix

package runtime

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/edynasty/LumenCortex/internal/repository"
)

func closeDirFD(fd int) {
	if fd >= 0 {
		_ = unix.Close(fd)
	}
}

// dirOpenFlags opens a directory read-only. O_NONBLOCK keeps open(2) from waiting when a racing process replaced the
// name with a FIFO or device: O_DIRECTORY then fails instead of the call blocking under the vault lock.
const dirOpenFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NONBLOCK | unix.O_CLOEXEC

// openDirNoFollow opens path as a directory without following a symlink on its final component.
func openDirNoFollow(path string) (int, error) {
	fd, err := unix.Open(path, dirOpenFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return fd, nil
}

// openDirAtNoFollow opens a direct child directory of dirFD without following symlinks.
func openDirAtNoFollow(dirFD int, name string) (int, error) {
	fd, err := unix.Openat(dirFD, name, dirOpenFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	return fd, nil
}

// openDirResolve opens path as a directory (allowing symlinks along explicit user paths) so callers can pin its
// kernel vnode and verify containment via fdInsideDirFD before performing dirfd-scoped renames.
func openDirResolve(path string) (int, error) {
	fd, err := unix.Open(path, dirOpenFlags, 0)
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
// symlink swap along the string path cannot redirect the check. It closes every descriptor it opens, exactly once.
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
	defer func() { closeDirFD(curFD) }()

	const maxDepth = 4096
	for range maxDepth {
		var curStat unix.Stat_t
		if err := unix.Fstat(curFD, &curStat); err != nil {
			return false, err
		}
		if curStat.Dev == rootStat.Dev && curStat.Ino == rootStat.Ino {
			return true, nil
		}
		parentFD, err := unix.Openat(curFD, "..", dirOpenFlags, 0)
		if err != nil {
			return false, err
		}
		var parentStat unix.Stat_t
		if err := unix.Fstat(parentFD, &parentStat); err != nil {
			closeDirFD(parentFD)
			return false, err
		}
		closeDirFD(curFD)
		curFD = parentFD
		if parentStat.Dev == curStat.Dev && parentStat.Ino == curStat.Ino {
			return false, nil
		}
	}
	return true, errors.New("directory ancestry walk exceeded depth limit")
}

// statFileIdentity is the device and inode of a Core control file. It never leaves the process.
func statFileIdentity(st *unix.Stat_t) string {
	return fmt.Sprintf("%d:%d", uint64(st.Dev), uint64(st.Ino))
}

// entryIdentityAt is the opaque checkout identity (repository.CheckoutRootIdentity) of whatever name currently is
// directly inside dirFD, without following a symlink.
func entryIdentityAt(dirFD int, name string) (string, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dirFD, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	return repository.CheckoutIdentityOf(uint64(st.Dev), uint64(st.Ino)), nil
}

// readRegularFileAtNoFollow reads a regular file of at most maxBytes directly inside dirFD and returns it with the
// file's identity. It never follows a symlink and never opens a FIFO, socket or device for reading: the name is
// typed with fstatat first, opened O_NONBLOCK|O_NOFOLLOW (so a FIFO swapped in meanwhile cannot block open(2)), and
// the opened object must be the same regular file before a byte is read.
func readRegularFileAtNoFollow(dirFD int, name string, maxBytes int64) ([]byte, string, error) {
	var pre unix.Stat_t
	if err := unix.Fstatat(dirFD, name, &pre, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, "", &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	if (pre.Mode & unix.S_IFMT) != unix.S_IFREG {
		return nil, "", fmt.Errorf("%s is not a regular file", name)
	}
	if maxBytes > 0 && pre.Size > maxBytes {
		return nil, "", fmt.Errorf("%s exceeds maximum metadata size (%d bytes)", name, maxBytes)
	}
	fd, err := unix.Openat(dirFD, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", &os.PathError{Op: "openat", Path: name, Err: err}
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, "", err
	}
	if (st.Mode&unix.S_IFMT) != unix.S_IFREG || st.Dev != pre.Dev || st.Ino != pre.Ino {
		return nil, "", fmt.Errorf("%s changed while it was opened", name)
	}
	if maxBytes > 0 && st.Size > maxBytes {
		return nil, "", fmt.Errorf("%s exceeds maximum metadata size (%d bytes)", name, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("%s exceeds maximum metadata size (%d bytes)", name, maxBytes)
	}
	return data, statFileIdentity(&st), nil
}

// writeFileExclusiveNoReplaceAt writes data to a freshly generated O_CREAT|O_EXCL|O_NOFOLLOW temp file inside the
// pinned directory dirFD and publishes it to finalName via atomic no-replace rename. It never uses O_TRUNC on a
// predictable path, never follows symlinks, and never overwrites an existing target. It returns the published file's
// identity, which a later deleteControlMetaLocked must match. A failed write removes only the temp file it created
// itself (same identity); a crash leaves the temp file in place.
func writeFileExclusiveNoReplaceAt(dirFD int, finalName string, data []byte, renameFn func(int, string, int, string, string, string) error, dirPath string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	tmpName := fmt.Sprintf(".tmp-%s-%s", finalName, hex.EncodeToString(b[:]))
	fd, err := unix.Openat(dirFD, tmpName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return "", &os.PathError{Op: "openat", Path: filepath.Join(dirPath, tmpName), Err: err}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return "", err
	}
	ident := statFileIdentity(&st)
	f := os.NewFile(uintptr(fd), filepath.Join(dirPath, tmpName))
	cleanupTmp := func() { _ = unlinkRegularAtIfSame(dirFD, tmpName, ident) }
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanupTmp()
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanupTmp()
		return "", err
	}
	if err := f.Close(); err != nil {
		cleanupTmp()
		return "", err
	}
	if err := renameFn(dirFD, tmpName, dirFD, finalName, filepath.Join(dirPath, tmpName), filepath.Join(dirPath, finalName)); err != nil {
		cleanupTmp()
		return "", err
	}
	_ = unix.Fsync(dirFD)
	return ident, nil
}

// unlinkRegularAtIfSame removes the regular file name directly inside the pinned Core-private directory dirFD only
// when it still is the file with identity ident (never following symlinks, never removing directories).
func unlinkRegularAtIfSame(dirFD int, name, ident string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dirFD, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	if (st.Mode & unix.S_IFMT) != unix.S_IFREG {
		return fmt.Errorf("refusing to unlink non-regular control entry %s", name)
	}
	if ident == "" || statFileIdentity(&st) != ident {
		return fmt.Errorf("refusing to unlink control entry %s: it is not the file Core wrote", name)
	}
	if err := unix.Unlinkat(dirFD, name, 0); err != nil {
		return &os.PathError{Op: "unlinkat", Path: name, Err: err}
	}
	return nil
}

// verifyPrivateDirFD accepts an open directory only if Core's effective user owns it and neither group nor others can
// write it: nobody else can then add, replace or remove names inside it.
func verifyPrivateDirFD(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	switch {
	case (st.Mode & unix.S_IFMT) != unix.S_IFDIR:
		return fmt.Errorf("%w: not a directory", errVaultPrivateDirUntrusted)
	case int(st.Uid) != os.Geteuid():
		return fmt.Errorf("%w: owned by uid %d", errVaultPrivateDirUntrusted, st.Uid)
	case st.Mode&0o022 != 0:
		return fmt.Errorf("%w: mode %#o lets other users write it", errVaultPrivateDirUntrusted, st.Mode&0o777)
	}
	return nil
}

// ensurePrivateDirAt opens the Core-private directory name directly inside dirFD, creating it 0700 when absent. An
// existing name that is a symlink, not a directory, or not private to Core's user is refused, never changed.
func ensurePrivateDirAt(dirFD int, name string) (int, error) {
	if err := unix.Mkdirat(dirFD, name, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, &os.PathError{Op: "mkdirat", Path: name, Err: err}
	}
	fd, err := openDirAtNoFollow(dirFD, name)
	if err != nil {
		return -1, fmt.Errorf("%w: %v", errVaultPrivateDirUntrusted, err)
	}
	if err := verifyPrivateDirFD(fd); err != nil {
		closeDirFD(fd)
		return -1, err
	}
	return fd, nil
}

// openPrivateDir opens the Core-private directory path (its final component never a symlink), creating it 0700 in
// its existing parent when create is set.
func openPrivateDir(path string, create bool) (int, error) {
	if create {
		if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return -1, err
		}
	}
	fd, err := openDirNoFollow(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return -1, err
		}
		return -1, fmt.Errorf("%w: %v", errVaultPrivateDirUntrusted, err)
	}
	if err := verifyPrivateDirFD(fd); err != nil {
		closeDirFD(fd)
		return -1, err
	}
	return fd, nil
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
