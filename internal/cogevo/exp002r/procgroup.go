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

// sandboxLaunchPhase names a trusted launcher event in one owned sandbox job.
type sandboxLaunchPhase int

const (
	// Before the job deadline is checked and before anything is spawned.
	sandboxLaunchBeforeSpawn sandboxLaunchPhase = iota
	// The trusted bootstrap exists but is still suspended; no payload code can have run.
	sandboxLaunchBootstrapSuspended
	// First kernel NOTE_EXEC from the owned child: the bootstrap wrote its profile-loaded
	// record and replaced itself with the payload image (the launch evidence Started uses).
	sandboxLaunchPayloadExec
)

type sandboxLaunchEvent struct {
	Phase sandboxLaunchPhase
	Dir   string // job working directory; set for sandboxLaunchBeforeSpawn only
	PID   int    // owned child; 0 for sandboxLaunchBeforeSpawn
}

// testHookSandboxLaunch is a test-only synchronization point on the launcher's trusted
// events; ctx is the job context carrying the job deadline. It is nil in production and
// only assigned from _test.go files, so it never changes runtime behavior.
var testHookSandboxLaunch func(ctx context.Context, ev sandboxLaunchEvent)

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
