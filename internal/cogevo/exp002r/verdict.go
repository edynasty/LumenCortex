package exp002r

import (
	"context"
	_ "embed"
	"errors"
	"strings"
)

const (
	OutcomeModelFailure              OutcomeCategory = "model_failure"
	OutcomeInfrastructureFailure     OutcomeCategory = "infrastructure_failure"
	OutcomeVerifierCrash             OutcomeCategory = "verifier_crash"
	OutcomeVerifierSignalTermination OutcomeCategory = "verifier_signal_termination"
	OutcomeSandboxProfileFailure     OutcomeCategory = "sandbox_profile_failure"
	OutcomeUnknown                   OutcomeCategory = "unknown_outcome"
)

// Stage 1's read-only frozen Python oracles print VERIFIER_PASS:<task> only after all
// behavioral checks. The adapter maps only their normal explicit verdict to these codes.
// Agent conclusions, arbitrary stdout, and a bare success exit are not verdicts.
//
//go:embed verifier_entry.py
var verifierEntry string

func infraVerdict(kind OutcomeCategory, err error) VerifierResult {
	if err == nil {
		err = errors.New(string(kind))
	}
	return VerifierResult{Outcome: kind, Err: err, Output: string(kind)}
}

func classifyVerifier(p ProcessRunResult, task string) VerifierResult {
	var v VerifierResult
	switch {
	case p.CleanupErr != nil || !p.JobEmpty:
		v = infraVerdict(OutcomeInfrastructureFailure, p.CleanupErr)
	case errors.Is(p.LaunchErr, ErrSandboxProfile):
		v = infraVerdict(OutcomeSandboxProfileFailure, p.LaunchErr)
	case p.LaunchErr != nil || p.InfraErr != nil || !p.Started:
		v = infraVerdict(OutcomeInfrastructureFailure, errors.Join(p.LaunchErr, p.InfraErr))
	case p.Canceled:
		v = infraVerdict(OutcomeExperimentInterrupted, context.Canceled)
	case p.TimedOut:
		v = infraVerdict(OutcomeVerifierTimeout, context.DeadlineExceeded)
		v.TimedOut = true
	case p.Signal != 0:
		v = infraVerdict(OutcomeVerifierSignalTermination, errors.New("verifier terminated by signal"))
	case p.OutputTruncated:
		v = infraVerdict(OutcomeInfrastructureFailure, errors.New("incomplete verifier output"))
	case p.ExitCode == 43 && strings.TrimSpace(p.Output) == "VERIFIER_PASS:"+task:
		v = VerifierResult{Outcome: OutcomeVerifierPassed, Passed: true, Output: "VERIFIER_PASS:" + task}
	case p.ExitCode == 40 && strings.TrimSpace(p.Output) == "VERIFIER_FAIL:"+task:
		v = VerifierResult{Outcome: OutcomeVerifierFailed, Output: "VERIFIER_FAIL:" + task}
	case p.ExitCode != 0 && p.ExitCode != 42 && p.ExitCode != 43 && p.ExitCode != 40:
		v = infraVerdict(OutcomeVerifierCrash, nil)
	default:
		v = infraVerdict(OutcomeUnknown, nil)
	}
	v.DurationMs = p.DurationMs
	return v
}

// Separate the observed cause from its pre-registered ITT disposition. Unknown and
// infrastructure events are retained in the report, never counted as a model error.
func ittDisposition(kind OutcomeCategory) (string, bool) {
	switch kind {
	case OutcomeVerifierPassed:
		return "model_success", false
	case OutcomeVerifierFailed:
		return string(OutcomeModelFailure), false
	case OutcomeAgentArmTimeout:
		return string(OutcomeAgentArmTimeout), false
	default:
		return "infra_incomplete", true
	}
}
