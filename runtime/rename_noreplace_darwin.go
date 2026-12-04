//go:build darwin

package runtime

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// renameAtNoReplace renames fromName inside fromDirFD to toName inside toDirFD in one renameatx_np(RENAME_EXCL)
// syscall: the kernel pins both parent directories and refuses any existing destination, including one created
// concurrently. Filesystems without RENAME_EXCL report errNoReplaceUnsupported; there is no fallback to plain rename.
func renameAtNoReplace(fromDirFD int, fromName string, toDirFD int, toName string, fromPath, toPath string) error {
	err := unix.RenameatxNp(fromDirFD, fromName, toDirFD, toName, unix.RENAME_EXCL)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
		return errNoReplaceUnsupported
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: fromPath, New: toPath, Err: err}
	}
	return nil
}

// renameNoReplace renames from to to in one renameatx_np(RENAME_EXCL) call relative to AT_FDCWD.
func renameNoReplace(from, to string) error {
	return renameAtNoReplace(unix.AT_FDCWD, from, unix.AT_FDCWD, to, from, to)
}
