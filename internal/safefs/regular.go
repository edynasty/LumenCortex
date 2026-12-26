package safefs

import (
	"errors"
	"io"
	"os"
)

// ReadRegular bounds synchronous catalog reads, including a FIFO swapped in
// after stat. Pass a prior stat to pin a checked file, or nil to reject links.
// This checks the leaf only; callers still choose and confine the directory.
func ReadRegular(path string, info os.FileInfo, limit int64) ([]byte, error) {
	if info == nil {
		var err error
		info, err = os.Lstat(path)
		if err != nil {
			return nil, err
		}
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > limit {
		return nil, ErrLimit
	}
	f, err := os.OpenFile(path, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) || actual.Size() != info.Size() {
		return nil, errors.New("file changed before reading")
	}
	raw, err := io.ReadAll(io.LimitReader(f, actual.Size()+1))
	if err != nil {
		return nil, err
	}
	end, err := f.Stat()
	if err != nil || int64(len(raw)) != actual.Size() || end.Size() != actual.Size() || !end.ModTime().Equal(actual.ModTime()) {
		return nil, errors.New("file changed during reading")
	}
	return raw, nil
}
