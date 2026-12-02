//go:build !windows

package daemon

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ensurePrivateDirOwned creates or validates dir with mode 0700, non-symlink, and matching EUID.
func ensurePrivateDirOwned(dir string) error {
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%w: %q is not a regular directory", ErrInsecureRuntimePath, dir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Geteuid() {
			return fmt.Errorf("%w: %q is owned by uid %d, want %d", ErrInsecureRuntimePath, dir, st.Uid, os.Geteuid())
		}
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %q permissions %o are too permissive", ErrInsecureRuntimePath, dir, fi.Mode().Perm())
	}
	return nil
}

// removeStaleSocketSafe removes an old Unix socket file ONLY when it is verified to be a socket
// owned by our effective UID (never a regular file, directory, or symlink).
func removeStaleSocketSafe(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: socket path %q is a symlink", ErrInsecureRuntimePath, path)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: %q exists and is not a Unix domain socket", ErrInsecureRuntimePath, path)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Geteuid() {
			return fmt.Errorf("%w: socket %q is owned by uid %d, want %d", ErrInsecureRuntimePath, path, st.Uid, os.Geteuid())
		}
	}
	return os.Remove(path)
}
