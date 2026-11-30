//go:build linux

package shell

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// Run the injection in a fresh process: startProcess is a package variable,
// and another test's released commands can still have active supervisors.
func TestGuardReplacement(t *testing.T) {
	for _, tc := range []struct {
		name         string
		kernel, fail bool
	}{
		{"control-success", false, false}, {"control-start-error", false, true},
		{"cgroup-success", true, false}, {"cgroup-start-error", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if os.Getenv("LC_TEST_GUARD_REPLACEMENT") != t.Name() {
				if tc.kernel {
					requireCgroupContainment(t)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGuardReplacement$/^"+tc.name+"$", "-test.v", "-test.timeout=12s")
				child.Env = append(os.Environ(), "LC_TEST_GUARD_REPLACEMENT="+t.Name())
				out, err := child.CombinedOutput()
				if err != nil {
					t.Fatalf("isolated supervisor: %v\n%s", err, out)
				}
				t.Logf("%s", out)
				return
			}
			testGuardReplacement(t, tc.kernel, tc.fail)
		})
	}
}

func testGuardReplacement(t *testing.T, kernel, fail bool) {
	injected := errors.New("injected replacement start failure")
	start := startProcess
	// Only the second guard can fail. The workload, initial guard and pool keeper
	// must start normally. The original child remains unreaped until retire.
	attempts := 0
	startProcess = func(cmd *exec.Cmd) error {
		if len(cmd.Args) == 5 && cmd.Args[2] == guardScript && cmd.Args[3] == "lc-shell-guard" {
			attempts++
			if fail && attempts == 2 {
				return injected
			}
		}
		return start(cmd)
	}
	var gd *guardian
	var work *ManagedProcess
	var leafDir string
	if kernel {
		cmd := exec.CommandContext(context.Background(), "/bin/sleep", "30")
		p, err := StartManaged(cmd)
		if err != nil {
			t.Fatal(err)
		}
		work = p
		gd = p.group.guard
		t.Cleanup(func() {
			_ = p.Kill()
			if !p.finished {
				_ = p.Wait()
			}
		})
		if p.group.leaf == nil || !slices.Contains(p.group.leaf.Procs(), cmd.Process.Pid) || p.RootExited() {
			t.Fatal("original command was not live in its own leaf")
		}
		leafDir = p.group.leaf.Dir()
	} else {
		// This regular file records the real supervisor's kill request, but has
		// no kernel semantics. Only the cgroup cases prove workload termination.
		leafDir = t.TempDir()
		if err := os.WriteFile(filepath.Join(leafDir, "cgroup.kill"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		var err error
		gd, err = startGuardian(leafDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { gd.retire("done\n") })
	}
	first := gd.first.Process
	if err := first.Kill(); err != nil {
		t.Fatalf("kill initial guard: %v", err)
	}
	if fail {
		select {
		case <-gd.supervised:
		case <-time.After(3 * time.Second):
			t.Fatal("guard supervisor did not finish after replacement start error")
		}
		if !gd.retired || !errors.Is(gd.failed, injected) || gd.replaced != 0 || attempts != 2 {
			t.Fatalf("failed replacement: retired=%v error=%v replaced=%d starts=%d", gd.retired, gd.failed, gd.replaced, attempts)
		}
	} else {
		if !settled(3*time.Second, func() bool {
			gd.mu.Lock()
			defer gd.mu.Unlock()
			return gd.replaced == 1 && gd.cur != gd.first && !gd.retired && gd.failed == nil && gd.cur.Process.Signal(syscall.Signal(0)) == nil
		}) {
			t.Fatal("initial guard was not replaced by a live guard")
		}
	}
	if !kernel {
		got, err := os.ReadFile(filepath.Join(leafDir, "cgroup.kill"))
		want := ""
		if fail {
			want = "1"
		}
		if err != nil || string(got) != want {
			t.Fatalf("kill request %q, want %q: %v", got, want, err)
		}
		t.Logf("initial guard pid=%d, replacement error=%v, recorded cgroup.kill=%q (control flow only)", first.Pid, gd.failed, got)
		return
	}
	if !fail {
		if work.RootExited() || !slices.Contains(work.group.leaf.Procs(), work.cmd.Process.Pid) {
			t.Fatal("original command did not survive successful replacement")
		}
		t.Logf("original command pid=%d remains in its leaf under replacement guard", work.cmd.Process.Pid)
		return
	}
	// Check before Kill, Wait or leaf.Remove: all three cleanup paths could mask
	// a missing kill in supervise. A natural exit or a different signal fails.
	if !settled(3*time.Second, func() bool { return work.RootExited() && !work.group.leaf.Populated() }) {
		t.Fatal("original command/leaf stayed live after replacement failed")
	}
	err := work.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || errors.Is(err, ErrCleanup) {
		t.Fatalf("original command did not die by SIGKILL with successful cleanup: %v", err)
	}
	if _, err := os.Stat(leafDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("command leaf still present after Wait: %v", err)
	}
	t.Logf("initial guard pid=%d, replacement error=%v, original pid=%d died by SIGKILL before cleanup; leaf removed", first.Pid, injected, work.cmd.Process.Pid)
}
