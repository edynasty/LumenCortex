//go:build linux

package runtime

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// renameNoReplace renames from to to in one renameat2(RENAME_NOREPLACE) call: the kernel refuses an existing
// destination, including one created after any check the caller made, so nothing is ever replaced. A kernel or
// filesystem without the flag reports errNoReplaceUnsupported; there is no fallback to a plain rename.
func renameNoReplace(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) {
		return errNoReplaceUnsupported
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
