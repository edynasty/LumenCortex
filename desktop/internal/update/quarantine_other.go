//go:build !darwin

package update

// Non-macOS builds have no quarantine attribute. Native installation is
// disabled there by bundle detection and appswap.Launch.
func clearQuarantine(string) error { return nil }
