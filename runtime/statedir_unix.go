//go:build unix

package runtime

import (
	"os"
	"syscall"
)

const stateOpenFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func stateHardLink(_ string, info os.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Nlink != 1
}
