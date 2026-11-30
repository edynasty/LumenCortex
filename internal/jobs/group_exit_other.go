//go:build !linux

package jobs

// No /proc observer here. Windows ManagedProcess.Wait verifies its job is empty;
// Darwin retains process-group containment.
func waitStoppedGroup(int) error { return nil }
