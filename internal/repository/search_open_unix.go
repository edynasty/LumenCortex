//go:build darwin || linux

package repository

import (
	"os"
	"syscall"
)

// Never block on a FIFO swapped in after Lstat or read another tree's hard link.
const searchOpenFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW

func searchHardLink(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink != 1
}
