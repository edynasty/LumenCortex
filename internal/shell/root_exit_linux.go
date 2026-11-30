package shell

import (
	"os/exec"

	"golang.org/x/sys/unix"
)

func (*guardedGroup) rootExited(cmd *exec.Cmd) bool {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, cmd.Process.Pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
		if err != unix.EINTR {
			return err == unix.ECHILD || (err == nil && info.Signo != 0)
		}
	}
}
