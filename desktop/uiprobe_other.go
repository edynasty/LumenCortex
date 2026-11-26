//go:build uiprobe && !darwin

package main

import "fmt"

// ProbeSnapshot needs WebKit's snapshot API; probe builds exist for macOS only.
func (a *App) ProbeSnapshot(path string) error {
	return fmt.Errorf("snapshot is only available in the macOS probe build")
}

// ProbeDeactivate has nothing to hand back outside macOS.
func (a *App) ProbeDeactivate() {}

// ProbePlace needs AppKit's display layout; probe builds exist for macOS only.
func (a *App) ProbePlace(shown bool, display int) (map[string]float64, error) {
	return nil, fmt.Errorf("window placement is only available in the macOS probe build")
}

// repark has no placement to restore outside macOS.
func repark() {}
