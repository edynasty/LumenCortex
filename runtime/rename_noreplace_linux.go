//go:build linux

package runtime

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// renameAtNoReplace renames fromName inside fromDirFD to toName inside toDirFD in one renameat2(RENAME_NOREPLACE)
// syscall: the kernel pins both parent directories and refuses any existing destination, including one created
// concurrently. A kernel or filesystem without the flag reports errNoReplaceUnsupported; there is no fallback.
func renameAtNoReplace(fromDirFD int, fromName string, toDirFD int, toName string, fromPath, toPath string) error {
	err := unix.Renameat2(fromDirFD, fromName, toDirFD, toName, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		return errNoReplaceUnsupported
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: fromPath, New: toPath, Err: err}
	}
	return nil
}

// renameNoReplace renames from to to in one renameat2(RENAME_NOREPLACE) call relative to AT_FDCWD.
func renameNoReplace(from, to string) error {
	return renameAtNoReplace(unix.AT_FDCWD, from, unix.AT_FDCWD, to, from, to)
}
