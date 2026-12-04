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
	return errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.ENOTEMPTY)
}

func (e *Engine) renameAtNoReplace(fromDirFD int, fromName string, toDirFD int, toName string, fromPath, toPath string) error {
	if e != nil && e.renameAtNoReplaceFn != nil {
		return e.renameAtNoReplaceFn(fromDirFD, fromName, toDirFD, toName, fromPath, toPath)
	}
	return renameAtNoReplace(fromDirFD, fromName, toDirFD, toName, fromPath, toPath)
}
