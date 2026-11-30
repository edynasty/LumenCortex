//go:build !linux && !darwin && !windows

package shell

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func (*guardedGroup) rootExited(cmd *exec.Cmd) bool {
	err := cmd.Process.Signal(syscall.Signal(0))
	return errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH)
}
