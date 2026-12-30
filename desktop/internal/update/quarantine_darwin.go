package update

import (
	"errors"
	"io/fs"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Never recurse through a link or touch the running app, its parent or siblings.
func clearQuarantine(bundle string) error {
	return filepath.WalkDir(bundle, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return errBundle
		}
		err = unix.Lremovexattr(path, "com.apple.quarantine")
		if errors.Is(err, unix.ENOATTR) {
			return nil
		}
		return err
	})
}
