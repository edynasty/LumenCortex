//go:build !windows

package acpclient

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestACPGroupOwner(t *testing.T) {
	dir := os.Getenv("LCX_ACP_OWNER")
	if dir == "" {
		return
	}
	launch := launchIn(t, dir, "tree")
	_, _ = Run(t.Context(), launch, "", nil, question, Callbacks{})
}

// A SIGKILLed daemon cannot run defers. Exercise the crash guard separately
// from normal cancellation and from a peer whose child inherits both pipes.
func TestRunReapsGroup(t *testing.T) {
	for _, scenario := range []string{"cancel", "peer-crash", "owner-crash"} {
		t.Run(scenario, func(t *testing.T) {
			launch := fakeLaunch(t, "tree")
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			var root, child int
			readPIDs := func() bool {
				b, _ := os.ReadFile(filepath.Join(launch.Dir, "pids"))
				_, err := fmt.Sscan(string(b), &root, &child)
				return err == nil && root > 1 && child > 1
			}
			if scenario == "owner-crash" {
				owner := exec.CommandContext(ctx, launch.Path, "-test.run=^TestACPGroupOwner$")
				owner.Env = append(os.Environ(), "LCX_ACP_OWNER="+launch.Dir)
				if err := owner.Start(); err != nil {
					t.Fatal(err)
				}
				for !readPIDs() && ctx.Err() == nil {
					time.Sleep(10 * time.Millisecond)
				}
				alive := processAlive(root) && processAlive(child)
				err := owner.Process.Kill()
				_ = owner.Wait()
				if err != nil || !alive {
					t.Fatalf("group not running before owner kill: root=%d child=%d err=%v", root, child, err)
				}
			} else {
				cb := Callbacks{Text: func(string) { cancel() }}
				want := context.Canceled
				if scenario == "peer-crash" {
					launch.Env[0] = "LCX_ACP_PEER=tree-crash"
					want = ErrProtocol
				}
				_, err := Run(ctx, launch, "", nil, question, cb)
				if err != want || !readPIDs() {
					t.Fatalf("group: root=%d child=%d err=%v, want %v", root, child, err, want)
				}
			}
			deadline := time.Now().Add(2 * time.Second)
			for processAlive(root) || processAlive(child) {
				if time.Now().After(deadline) {
					t.Fatalf("group survived: root alive=%v, child alive=%v", processAlive(root), processAlive(child))
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func processAlive(pid int) bool {
	if pid <= 1 || errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return false
	}
	// The container's PID 1 may not yet have reaped a dead grandchild.
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}
	return !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}
