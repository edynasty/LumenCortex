package exp002r

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// OutcomeCategory is the frozen 7-value outcome taxonomy for EXP-002-R (Owner §7, S1-F05, EXP002R-STAT-03).
type OutcomeCategory string

const (
	OutcomeVerifierPassed        OutcomeCategory = "verifier_passed"
	OutcomeVerifierFailed        OutcomeCategory = "verifier_failed"
	OutcomeVerifierTimeout       OutcomeCategory = "verifier_timeout"
	OutcomeVerifierInfraError    OutcomeCategory = "verifier_infra_error"
	OutcomeAgentArmTimeout       OutcomeCategory = "agent_arm_timeout"
	OutcomeProviderFailure       OutcomeCategory = "provider_failure"
	OutcomeExperimentInterrupted OutcomeCategory = "experiment_interrupted"
)

const maxSubprocessOutputBytes = 256 << 10 // 256 KiB bounded stdout+stderr drain

// ProcessRunResult captures the bounded, race-free outcome of a process-group-isolated command.
type ProcessRunResult struct {
	Output     string
	ExitCode   int
	TimedOut   bool
	Canceled   bool
	LaunchErr  error
	DurationMs int64
	ChildPGID  int
}

// runCommandWithProcessGroup executes name+args inside its own OS process group (Setpgid: true),
// drains bounded combined stdout+stderr without leaking open pipe FDs from grandchildren, and
// guarantees full process-group SIGKILL cleanup on timeout, cancellation, AND normal exit
// (fixes Astra S1-F05 30s->36s grandchild pipe hang and background process leaks).
func runCommandWithProcessGroup(ctx context.Context, timeout time.Duration, dir string, env []string, name string, args ...string) ProcessRunResult {
	start := time.Now()
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		return ProcessRunResult{LaunchErr: err, DurationMs: time.Since(start).Milliseconds()}
	}

	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = nil
	cmd.Stdout = wPipe
	cmd.Stderr = wPipe
	cmd.ExtraFiles = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		_ = rPipe.Close()
		_ = wPipe.Close()
		return ProcessRunResult{LaunchErr: err, DurationMs: time.Since(start).Milliseconds()}
	}
	// Close parent's write end immediately so EOF arrives as soon as process group exits/is killed.
	_ = wPipe.Close()
	pgid := cmd.Process.Pid

	// Bounded pipe reader goroutine; owns buf until readDone closes.
	var buf bytes.Buffer
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = io.Copy(&buf, io.LimitReader(rPipe, maxSubprocessOutputBytes))
	}()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	var waitErr error
	var timedOut, canceled bool

	select {
	case waitErr = <-waitDone:
		// Process exited on its own — still SIGKILL the entire process group so any detached
		// background child/grandchild holding stdout or writing files is immediately terminated!
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	case <-cmdCtx.Done():
		if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			timedOut = true
		} else {
			canceled = true
		}
		// Immediately nuke the entire process group (child + all grandchildren).
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		select {
		case waitErr = <-waitDone:
		case <-time.After(2 * time.Second):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			_ = cmd.Process.Kill()
			waitErr = <-waitDone
		}
	}

	// Bounded pipe drain: if any non-pgid descendant inherited the pipe, force-close rPipe promptly
	// so we NEVER block beyond timeout (eliminating Astra's 30s -> 36s hang!).
	select {
	case <-readDone:
		_ = rPipe.Close()
	case <-time.After(150 * time.Millisecond):
		_ = rPipe.Close()
		<-readDone
	}

	// Final defensive sweep of the process group.
	_ = syscall.Kill(-pgid, syscall.SIGKILL)

	exitCode := 0
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}

	return ProcessRunResult{
		Output:     strings.TrimSpace(buf.String()),
		ExitCode:   exitCode,
		TimedOut:   timedOut,
		Canceled:   canceled,
		DurationMs: time.Since(start).Milliseconds(),
		ChildPGID:  pgid,
	}
}
