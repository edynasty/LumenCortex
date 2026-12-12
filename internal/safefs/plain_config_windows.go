package safefs

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// PublishPlainConfig is only for config.Save after its lock, CAS and enrollment
// checks. FlushFileBuffers requires a writable handle. A read-only directory
// handle is not a supported equivalent of Unix fsync(dir). Flush the staged
// file and request a write-through move, never reporting DurablyPublished.
// Catalog and trust transactions must continue to use their strict paths.
func PublishPlainConfig(p Publication, data []byte) (Publication, error) {
	return publishDocument(p, data, publishIO{syncFile: (*os.File).Sync, configMove: movePlainConfig})
}

func movePlainConfig(parent *os.File, from, to string, replace bool) error {
	src, err := windows.UTF16PtrFromString(filepath.Join(parent.Name(), from))
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(filepath.Join(parent.Name(), to))
	if err != nil {
		return err
	}
	// Same directory, no COPY_ALLOWED fallback. An expected-absent save
	// must not overwrite a destination that appeared after the digest check.
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	return windows.MoveFileEx(src, dst, flags)
}
