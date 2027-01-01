//go:build !windows

package migrate

import "golang.org/x/sys/unix"

func migrationSpace(path string) (uint64, error) {
	var fs unix.Statfs_t
	if err := unix.Statfs(path, &fs); err != nil {
		return 0, err
	}
	if fs.Bavail <= 0 {
		return 0, nil
	}
	return uint64(fs.Bavail) * uint64(fs.Bsize), nil
}
