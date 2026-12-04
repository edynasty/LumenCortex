package runtime

import (
	"errors"
	"io/fs"
	"syscall"
)

// errNoReplaceUnsupported: the platform or filesystem has no atomic no-replace rename.
var errNoReplaceUnsupported = errors.New("atomic no-replace rename is not supported here")

// isRenameConflict reports a no-replace rename refused because the destination exists (or is a non-empty directory)
// or lies on another filesystem. Nothing moved.
func isRenameConflict(err error) bool {
	return errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.EXDEV)
}
