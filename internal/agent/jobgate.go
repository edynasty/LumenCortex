package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

// RunJobs is the run's view of the background jobs it started (ADR-0019 §3).
type RunJobs interface {
	// ActiveJobs lists the run's queued and running jobs.
	ActiveJobs(ctx context.Context, runID string) ([]ActiveJob, error)
}

// Lease warnings are owner-scoped even when the command was started on a
// preceding interactive turn. The runtime does not include terminal output.
type LeaseWarning struct {
	JobID       string `json:"jobId"`
	DecisionBy  int64  `json:"decisionByUnix"`
	Elapsed     int64  `json:"elapsedSeconds"`
	RecentBytes int64  `json:"recentOutputBytes"`
	Interactive bool   `json:"interactivePrompt"`
}
type leaseWarnings interface{ LeaseWarnings(string) []LeaseWarning }

// ActiveJob is one queued or running job of the run, as the completion gate names it to the model.
type ActiveJob struct {
	ID      string
	State   string
	Command string
}

// jobControlAction names the job control this step actually offers, so the refusal never asks for a tool
// the model cannot call.
func jobControlAction(specs []protocol.ToolSpec) string {
	var action []string
	switch {
	case containsTool(specs, "job_wait"):
		action = append(action, "Use job_wait to collect the result.")
	case containsTool(specs, "job_status"):
		action = append(action, "Use job_status to check for a state change.")
	}
	if containsTool(specs, "job_cancel") {
		action = append(action, "Use job_cancel only for a job no longer needed.")
	}
	if len(action) == 0 {
		return "No wait, status, or cancel action is offered in this step. The job may still finish independently."
	}
	return strings.Join(action, " ")
}

// jobsCorrection reports unfinished owned resources. Repeated final answers never bypass the gate;
// only the host's explicit controls or the model waiting/cancelling the jobs end this obligation. A job
// state that cannot be read is an error, never a certificate that the run owns no jobs.
func (l *Loop) jobsCorrection(ctx context.Context, sessionID string, step int64, opts Options, specs []protocol.ToolSpec) (string, error) {
	if l.Jobs == nil || opts.RunID == "" {
		return "", nil
	}
	active, err := l.Jobs.ActiveJobs(ctx, opts.RunID)
	if err != nil {
		l.emit("jobs.gate_error", sessionID, map[string]any{"step": step, "error": err.Error()})
		return "", fmt.Errorf("checking active background jobs: %w", err)
	}
	if len(active) == 0 {
		return "", nil
	}
	ids := make([]string, 0, len(active))
	names := make([]string, 0, len(active))
	for _, job := range active {
		ids = append(ids, job.ID)
		command := job.Command
		if len(command) > 60 {
			command = command[:57] + "..."
		}
		names = append(names, fmt.Sprintf("%s %s: %s", job.ID, job.State, command))
	}
	l.emit("jobs.blocked_final", sessionID, map[string]any{"step": step, "jobs": ids})
	return fmt.Sprintf("Completion refused: %d background job(s) this run started are still queued or running (%s). "+
		"%s Jobs still active when the run ends are cancelled.",
		len(active), strings.Join(names, "; "), jobControlAction(specs)), nil
}
