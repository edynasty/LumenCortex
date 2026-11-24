//go:build uiprobe && !darwin

package main

import "fmt"

// ProbeSnapshot needs WebKit's snapshot API; probe builds exist for macOS only.
func (a *App) ProbeSnapshot(path string) error {
	return fmt.Errorf("snapshot is only available in the macOS probe build")
}

// ProbeDeactivate has nothing to hand back outside macOS.
func (a *App) ProbeDeactivate() {}
