//go:build windows

package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const treeEntry = "-test.run=^TestWindowsProcessTreeHelper$"

func treeCommand(role, dir string) *exec.Cmd {
	return exec.CommandContext(context.Background(), os.Args[0], treeEntry, "--", role, dir)
}

// Helpers stop themselves even when testing an older implementation that leaves
// descendants alive. A leaf reports its own PID, only after it is executing.
func TestWindowsProcessTreeHelper(t *testing.T) {
	if len(os.Args) < 5 || os.Args[2] != "--" {
		return
	}
	role, dir := os.Args[3], os.Args[4]
	publish := func(name string) {
		tmp := filepath.Join(dir, name+".tmp")
		if err := os.WriteFile(tmp, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	switch role {
	case "owner":
		p, err := StartManaged(treeCommand("root", dir))
		if err != nil {
			t.Fatal(err)
		}
		_ = p.Wait()
	case "root":
		publish(role)
		if err := treeCommand("leaf", dir).Run(); err != nil {
			t.Fatal(err)
		}
	case "leaf", "decoy":
		publish(role)
		time.Sleep(25 * time.Second)
	default:
		t.Fatalf("unexpected helper role %q", role)
	}
}

func treeHandle(t *testing.T, dir, role string) windows.Handle {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(dir, role))
		if err == nil {
			pid, err := strconv.ParseUint(string(data), 10, 32)
			if err != nil {
				t.Fatal(err)
			}
			h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = windows.TerminateProcess(h, 1); _ = windows.CloseHandle(h) })
			return h
		}
		// The helper publishes by renaming its .tmp over this name; an open that races the rename
		// fails with a sharing violation on Windows, which is not-yet-ready, not a failure.
		pending := os.IsNotExist(err) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
		if !pending || time.Now().After(deadline) {
			t.Fatalf("helper %s did not report readiness: %v", role, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWindowsManagedProcessTree(t *testing.T) {
	for _, mode := range []string{"kill", "timeout", "owner_crash"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			decoy := treeCommand("decoy", dir)
			if err := decoy.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoy.Process.Kill(); _ = decoy.Wait() })
			unrelated := treeHandle(t, dir, "decoy")
			var stop func() error
			switch mode {
			case "kill":
				proc, err := StartManaged(treeCommand("root", dir))
				if err != nil {
					t.Fatal(err)
				}
				waited := false
				t.Cleanup(func() {
					if !waited {
						_ = proc.Kill()
						_ = proc.Wait()
					}
				})
				stop = func() error {
					if err := proc.Kill(); err != nil {
						return err
					}
					waited = true
					if err := proc.Wait(); err == nil {
						return fmt.Errorf("killed root exited successfully")
					}
					return nil
				}
			case "owner_crash":
				owner := treeCommand("owner", dir)
				owner.Stderr = os.Stderr
				if err := owner.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = owner.Process.Kill(); _ = owner.Wait() })
				stop = owner.Process.Kill
			case "timeout":
				r := New(dir)
				r.Interpreter = Interpreter{Path: os.Args[0], Args: []string{treeEntry, "--", "root", dir}}
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() {
					result, err := r.RunTimeout(ctx, "fixture", 5*time.Second, nil)
					if err == nil && (!result.TimedOut || result.Cancelled || result.ExitCode != -1) {
						err = fmt.Errorf("timeout incorrectly classified: %+v", result)
					}
					done <- err
					close(done)
				}()
				t.Cleanup(func() { cancel(); <-done })
				stop = func() error { return <-done }
			}
			root, leaf := treeHandle(t, dir, "root"), treeHandle(t, dir, "leaf")
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			for name, h := range map[string]windows.Handle{"root": root, "leaf": leaf} {
				if event, err := windows.WaitForSingleObject(h, 2500); err != nil || event != windows.WAIT_OBJECT_0 {
					t.Errorf("%s survived %s: event=%d err=%v", name, mode, event, err)
				}
			}
			if event, err := windows.WaitForSingleObject(unrelated, 0); err != nil || event != uint32(windows.WAIT_TIMEOUT) {
				t.Fatalf("unrelated process was stopped: event=%d err=%v", event, err)
			}
		})
	}
}
