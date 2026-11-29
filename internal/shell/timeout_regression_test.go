//go:build !windows

package shell

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// A FIFO safely models a special file whose read does not finish. Never scan /.
func TestRecursiveCanarySearchTimeoutLeavesOtherSessionAlive(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "controlled-root")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	r := New(dir)
	r.Interpreter = System()
	r.Interpreter.Args = []string{"-c"}
	result, err := r.RunTimeout(context.Background(), `echo $$ > shell.pid; ps -o pgid= -p $$ > shell.pgid; grep -rl "harbor-canary" controlled-root/blocked | head -40`, 150*time.Millisecond, nil)
	if err != nil || !result.TimedOut || result.Cancelled {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if alive(readPID(t, filepath.Join(dir, "shell.pid"))) {
		t.Fatal("pipeline shell survived")
	}
	if !alive(other.Process.Pid) {
		t.Fatal("timeout killed another session")
	}
	// The process group must be gone, not just the shell leader.
	pid := readPID(t, filepath.Join(dir, "shell.pgid"))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		out, _ := exec.Command("ps", "-eo", "pgid=,stat=").Output()
		running := false
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] == strconv.Itoa(pid) && !strings.HasPrefix(fields[1], "Z") {
				running = true
			}
		}
		if !running {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("pipeline process group survived timeout")
}

func TestCallerCancellationGraceAndNoStartAfterCancellation(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan Result, 1)
	go func() {
		result, _ := New(dir).Run(ctx, `trap 'echo term > term.seen; exit 0' TERM; echo $$ > shell.pid; while :; do sleep 1; done`, nil)
		done <- result
	}()
	waitFor(t, filepath.Join(dir, "shell.pid"))
	cancel()
	select {
	case result := <-done:
		if !result.Cancelled || result.TimedOut {
			t.Fatalf("result=%+v", result)
		}
	case <-time.After(TermGrace + waitDelay + 2*time.Second):
		t.Fatal("cancel did not release Wait")
	}
	if _, err := os.Stat(filepath.Join(dir, "term.seen")); err != nil {
		t.Fatalf("shell did not receive SIGTERM: %v", err)
	}
	marker := filepath.Join(dir, "must-not-run")
	result, err := New(dir).Run(ctx, "touch "+marker, nil)
	if err != context.Canceled || !result.Cancelled {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("cancelled command started")
	}
}

type runOutcome struct {
	result Result
	err    error
}

func pgidOf(t *testing.T, pid int) int {
	t.Helper()
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatal(err)
	}
	return pgid
}

// The parent traps TERM before it starts the child, so the TERM it receives is observed, and the
// child ignores TERM before it reports readiness. Only the group kill after cancellation reaps it.
func TestCancelledGroupReapsTermIgnoringChild(t *testing.T) {
	dir := t.TempDir()
	r := New(dir)
	r.Interpreter = System()
	r.Interpreter.Args = []string{"-c"}
	command := `trap 'echo term > parent.term; exit 0' TERM
printf '%s\n' "$$" > parent.pid
/bin/sh -c 'trap "" TERM; kill -TERM "$$"; printf "%s\n" "$$" > child.ready; exec sleep 30' </dev/null >/dev/null 2>&1 &
wait`
	childPID, group := 0, 0
	defer func() {
		if childPID > 0 && group > 0 && alive(childPID) {
			if pgid, err := syscall.Getpgid(childPID); err == nil && pgid == group {
				_ = syscall.Kill(childPID, syscall.SIGKILL)
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan runOutcome, 1)
	go func() {
		result, err := r.Run(ctx, command, nil)
		done <- runOutcome{result, err}
	}()
	waitFor(t, filepath.Join(dir, "child.ready"))
	parentPID := readPID(t, filepath.Join(dir, "parent.pid"))
	childPID = readPID(t, filepath.Join(dir, "child.ready"))
	group = pgidOf(t, childPID)
	if group <= 0 || group != pgidOf(t, parentPID) || group == syscall.Getpgrp() || !alive(parentPID) || !alive(childPID) {
		t.Fatalf("fixture: parent=%d child=%d group=%d testGroup=%d", parentPID, childPID, group, syscall.Getpgrp())
	}
	cancel()
	var out runOutcome
	select {
	case out = <-done:
	case <-time.After(TermGrace + waitDelay + 5*time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	if !errors.Is(out.err, context.Canceled) {
		t.Fatalf("err=%v", out.err)
	}
	if !out.result.Cancelled || out.result.TimedOut || out.result.ExitCode != -1 {
		t.Fatalf("result=%+v", out.result)
	}
	if _, err := os.Stat(filepath.Join(dir, "parent.term")); err != nil {
		t.Fatalf("parent did not receive SIGTERM: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for (alive(parentPID) || alive(childPID)) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if alive(childPID) {
		t.Fatalf("TERM-ignoring child %d survived cancellation of group %d", childPID, group)
	}
	if alive(parentPID) {
		t.Fatalf("parent %d survived cancellation", parentPID)
	}
}

// countingDoneContext counts Done calls, the first thing the runner does with a context once a
// command has started.
type countingDoneContext struct {
	context.Context
	calls *atomic.Int32
}

func (c countingDoneContext) Done() <-chan struct{} {
	c.calls.Add(1)
	return c.Context.Done()
}

func TestPreCancelledNeverStartsCommand(t *testing.T) {
	dir := t.TempDir()
	base, cancel := context.WithCancel(context.Background())
	cancel()
	var calls atomic.Int32
	r := New(dir)
	r.Interpreter = System()
	r.Interpreter.Args = []string{"-c"}
	result, err := r.Run(countingDoneContext{Context: base, calls: &calls}, "printf ran > must-not-run", nil)
	if !errors.Is(base.Err(), context.Canceled) {
		t.Fatalf("underlying context err=%v", base.Err())
	}
	if !errors.Is(err, context.Canceled) || !result.Cancelled || result.TimedOut || result.ExitCode != -1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("command entered the start path: Done called %d times", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "must-not-run")); !os.IsNotExist(err) {
		t.Fatalf("pre-cancelled command ran: %v", err)
	}
}

// Positive control for TestPreCancelledNeverStartsCommand: the same fixture, not cancelled, runs.
func TestPreCancelledNeverStartsCommandControl(t *testing.T) {
	dir := t.TempDir()
	r := New(dir)
	r.Interpreter = System()
	r.Interpreter.Args = []string{"-c"}
	result, err := r.Run(context.Background(), "printf ran > must-not-run", nil)
	if err != nil || result.Cancelled || result.ExitCode != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "must-not-run")); err != nil || string(raw) != "ran" {
		t.Fatalf("control did not run: %q %v", raw, err)
	}
}
