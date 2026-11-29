//go:build !windows

package jobs

import (
	"errors"
	"os/exec"
	"syscall"
)

// The signals a stop uses: a timeout asks first (SIGTERM) and kills after the grace period; every other
// stop kills the group at once.
const (
	sigTerm = syscall.SIGTERM
	sigKill = syscall.SIGKILL
)

// controlPID is the id of the process group the shell's crash guard leads; the command runs in it, and
// it is the id a manager in another process signals.
func controlPID(cmd *exec.Cmd) int {
	return cmd.SysProcAttr.Pgid
}

// signalGroup sends sig to the command's group. A command this process started is signalled through its
// managed process, which knows that group and the guard's pid; a remote owner's group is named by pid
// alone, and a group that is already gone is not an error.
func signalGroup(cmd *execCommand, pid int, sig syscall.Signal) error {
	if cmd != nil {
		if sig == sigTerm {
			return cmd.managed.Terminate()
		}
		return cmd.managed.Kill()
	}
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// processAlive reports whether pid names a live process (signal 0 succeeds or is refused as another
// user's). A zombie of this process still counts as alive until it is reaped, which the job manager
// does through Wait.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
