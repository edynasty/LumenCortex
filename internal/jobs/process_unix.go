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
// the id is diagnostic. Only the owner signals the managed handle.
func controlPID(cmd *exec.Cmd) int {
	return cmd.SysProcAttr.Pgid
}

func commandAlive(cmd *execCommand) bool {
	pgid := cmd.Pid()
	return pgid > 0 && !cmd.managed.RootExited() && !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
}

// signalGroup sends sig to a command this process started, through its managed process, which knows the
// group and the guard's pid. A nil command has no process to signal and is not an error.
func signalGroup(cmd *execCommand, sig syscall.Signal) error {
	if cmd == nil {
		return nil
	}
	if sig == sigTerm {
		return cmd.managed.Terminate()
	}
	return cmd.managed.Kill()
}

// processAlive reports whether pid may name a live process. Only "no such process" proves death; any other
// probe result, including a refused one, counts as alive, so a live owner is never settled as dead. A zombie
// of this process still counts as alive until it is reaped, which the job manager does through Wait.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
