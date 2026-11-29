//go:build linux

package shell

import (
	"os/exec"
	"syscall"
	"testing"
)

// A process that exits between the signal probe and the proc read is not live. The fixture is a test-owned cat whose
// stdin is closed only after the positive probe, so the exit happens in the window the observer must tolerate.
func TestLinuxExitBetweenObserverReadsIsNotLive(t *testing.T) {
	cmd := exec.Command("/bin/cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = stdin.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	if !alive(pid) || syscall.Kill(pid, 0) != nil {
		t.Fatalf("fixture cat pid %d is not alive before its exit", pid)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	waited = true
	if err := cmd.Wait(); err != nil {
		t.Fatalf("fixture cat wait: %v", err)
	}
	if aliveAfterPositiveProbe(pid) {
		t.Fatalf("exited fixture pid %d reported live by the proc/ps continuation", pid)
	}
	if alive(pid) {
		t.Fatalf("exited fixture pid %d reported live", pid)
	}
}
