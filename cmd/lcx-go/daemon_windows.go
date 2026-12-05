//go:build windows

package main

import (
	"os/exec"

	"github.com/edynasty/LumenCortex/internal/daemon"
)

func configureDetachedDaemonProcess(*exec.Cmd) {}

func signalDaemonTerminate(int) error {
	return daemon.ErrWindowsIPCNotAuthorized
}
