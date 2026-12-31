//go:build darwin || linux

package resource

import "os/exec"

const childProvider = true

func childGroup(cmd *exec.Cmd) int {
	// Only include the launcher's explicitly assigned, pinned process group.
	// An ordinary LSP inherits the daemon's group; never traverse that group.
	if attr := cmd.SysProcAttr; attr != nil && attr.Setpgid {
		return attr.Pgid
	}
	return 0
}
