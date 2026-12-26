//go:build windows

package jobs

import (
	"errors"
	"os/exec"
	"syscall"
)

// Windows has no POSIX process groups: a stop kills the command's managed tree, and WaitDelay bounds the
// wait for the pipes a surviving child holds.
const (
	sigTerm = syscall.Signal(15)
	sigKill = syscall.Signal(9)
)

// errorInvalidParameter is ERROR_INVALID_PARAMETER: OpenProcess answers it for a process id that names no
// process. The syscall package does not export the constant.
const errorInvalidParameter = syscall.Errno(87)

// controlPID is the pid of the managed command's shell. Windows has no process group to name, so stops
// go through the managed tree instead of this pid.
func controlPID(cmd *exec.Cmd) int { return cmd.Process.Pid }

func commandAlive(cmd *execCommand) bool {
	return !cmd.managed.RootExited() && processAlive(cmd.Pid())
}

// signalGroup stops a command this process started through its managed tree. A nil command has no process
// to stop and is not an error.
func signalGroup(cmd *execCommand, sig syscall.Signal) error {
	_ = sig
	if cmd == nil {
		return nil
	}
	return cmd.managed.Kill()
}

// processAlive reports whether pid names a process that has not exited. A handle that opens
// synchronizes with the process: it is signalled once the process exits. A pid that names no process is
// gone; any other failure to open it (access denied) is not proof of death, so the process counts as alive
// and its jobs are not settled.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, errorInvalidParameter)
	}
	defer syscall.CloseHandle(handle)
	event, err := syscall.WaitForSingleObject(handle, 0)
	if err != nil {
		return true
	}
	return event == syscall.WAIT_TIMEOUT
}
