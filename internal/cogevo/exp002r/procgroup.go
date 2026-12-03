package exp002r

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
)

// OutcomeCategory identifies an observed cause, separate from its ITT disposition.
type OutcomeCategory string

const (
	OutcomeVerifierPassed        OutcomeCategory = "verifier_passed"
	OutcomeVerifierFailed        OutcomeCategory = "verifier_failed"
	OutcomeVerifierTimeout       OutcomeCategory = "verifier_timeout"
	OutcomeAgentArmTimeout       OutcomeCategory = "agent_arm_timeout"
	OutcomeProviderFailure       OutcomeCategory = "provider_failure"
	OutcomeExperimentInterrupted OutcomeCategory = "experiment_interrupted"
)

const maxSubprocessOutputBytes = 256 << 10

var (
	ErrSandboxProfile = errors.New("sandbox profile rejected or not enforced")
	errLaunchUnknown  = errors.New("unconfirmed sandbox startup")
	errJobUnknown     = errors.New("cannot establish that the sandbox job is empty")
)

// ProcessRunResult separates authenticated launch, owned-job cleanup, and payload exit.
// ExitCode is -1 unless the authenticated payload exited normally. Signal is the raw
// wait status signal, which can also describe termination during trusted startup.
type ProcessRunResult struct {
	Output          string
	OutputTruncated bool
	ExitCode        int
	Started         bool
	JobEmpty        bool
	Signal          syscall.Signal
	TimedOut        bool
	Canceled        bool
	LaunchErr       error
	CleanupErr      error
	InfraErr        error
	DurationMs      int64
}

// applyLaunchEvidence only accepts a profile-loaded record from the private boot
// channel, paired with the kernel exec notification from the same owned child.
// EOF, an exit code, and stdout/stderr are not evidence of startup.
func (r *ProcessRunResult) applyLaunchEvidence(record []byte, execObserved bool) {
	switch {
	case bytes.Equal(record, []byte{'R'}) && execObserved:
		r.Started = true
	case bytes.Equal(record, []byte{'P'}):
		r.LaunchErr = ErrSandboxProfile
	case bytes.Equal(record, []byte{'I'}):
		r.LaunchErr = errors.New("sandbox bootstrap descriptor setup failed")
	case len(record) >= 2 && record[0] == 'R' && record[1] == 'X':
		r.LaunchErr = fmt.Errorf("sandbox payload exec failed: %s", record[2:])
	default:
		r.LaunchErr = errLaunchUnknown
	}
}

func runSandboxedCommand(ctx context.Context, timeout time.Duration, dir string, env []string, profile, executable string, args ...string) ProcessRunResult {
	start := time.Now()
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	jobCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r := runOwnedSandboxJob(jobCtx, dir, env, profile, executable, args)
	if r.TimedOut && ctx.Err() != nil {
		r.TimedOut, r.Canceled = false, true
	}
	r.DurationMs = time.Since(start).Milliseconds()
	return r
}
