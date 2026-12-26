//go:build unix

package toolset

import (
	"os"
	"syscall"
)

func mayHaveLinks(_ string, info os.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Nlink != 1
}
