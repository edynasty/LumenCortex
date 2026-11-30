package shell

import (
	"errors"
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

func (*guardedGroup) rootExited(cmd *exec.Cmd) bool {
	if errors.Is(cmd.Process.Signal(unix.Signal(0)), os.ErrProcessDone) {
		return true
	}
	pid := cmd.Process.Pid
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err == nil {
		return p.Proc.P_stat == 5
	} // SZOMB in sys/proc.h
	// Darwin returns zero bytes when the process object has been reaped.
	return errors.Is(unix.Kill(pid, 0), unix.ESRCH)
}
