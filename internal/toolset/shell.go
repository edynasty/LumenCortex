package toolset

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

// bashDescription is the bash tool's description. It names the program commands really run in (ADR-0019
// §0): bash where it is installed, else the system shell, and never claims bash for it.
func bashDescription(interp shell.Interpreter) string {
	runs := "Commands run in bash (" + interp.String() + "), one process per call: cd and exported variables do not carry over."
	switch interp.Name {
	case "sh":
		runs = "bash is not installed here: commands run in POSIX sh (" + interp.String() + "), one process per call; bash-only syntax fails."
	case "cmd.exe":
		runs = "No bash was found on this Windows host: commands run in cmd.exe (" + interp.String() + "), one process per call; POSIX syntax fails."
	}
	return "Run workspace commands, not directory surveys; prefer available file tools for bounded lookups. " +
		"Limit output at the source; retained output may be truncated. " + runs + " At a hard timeout the process group is terminated; partial effects are possible."
}

// ShellTimeouts returns the initial lifetime and the cap for explicit
// timeout_sec requests. A managed job's renewable lease is not a hard cap.
func ShellTimeouts(execution config.Execution, managed bool) (time.Duration, time.Duration) {
	if managed {
		if execution.LeaseSeconds <= 0 || execution.ShellMaxTimeoutSeconds <= 0 {
			execution = execution.Limits()
		}
		return time.Duration(execution.LeaseSeconds) * time.Second, time.Duration(execution.ShellMaxTimeoutSeconds) * time.Second
	}
	if execution.ShellTimeoutSeconds <= 0 || execution.ShellMaxTimeoutSeconds <= 0 {
		execution = execution.Limits()
	}
	def, limit := execution.ShellTimeoutSeconds, execution.ShellMaxTimeoutSeconds
	return time.Duration(min(def, limit)) * time.Second, time.Duration(limit) * time.Second
}

func shellDeadline(ctx context.Context) (time.Time, bool) {
	deadline, ok := protocol.ToolDeadline(ctx)
	if host, limited := ctx.Deadline(); limited && (!ok || host.Before(deadline)) {
		return host, true
	}
	return deadline, ok
}

// shellTimeout is the timeout of one foreground shell call and what set it: the call's timeout_sec, else
// the configured default, clamped to the configured maximum and bounded by the time left before the run's
// tool deadline. left is false when the tool deadline has already passed: the call must not start.
func (s *Set) shellTimeout(ctx context.Context, args map[string]any) (timeout time.Duration, source string, left bool, err error) {
	if raw, ok := args["timeout_sec"]; ok {
		n, ok := wholeArg(raw)
		if !ok || n < 1 || n > maxShellTimeoutSeconds {
			return 0, "", false, fmt.Errorf("timeout_sec must be a whole number of seconds from 1 to %d", maxShellTimeoutSeconds)
		}
		timeout, source = min(time.Duration(n)*time.Second, s.shellMaxTimeout), "argument"
	} else {
		timeout, source = s.shellTimeoutDefault, "config"
	}
	if deadline, ok := shellDeadline(ctx); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, "deadline", false, nil
		}
		if remaining < timeout {
			timeout, source = remaining, "deadline"
		}
	}
	return timeout, source, true, nil
}

const maxShellTimeoutSeconds = config.MaxShellTimeoutSeconds

// The foreground interval is part of the lifetime, not an extension of it.
const maxShellYieldSeconds = 300

// ShellSnapshots belongs to one admitted foreground execution. Only the
// matching invocation may use it, even if its context is reused for a retry.
type ShellSnapshots struct {
	CallID, Command string
	Before          repository.WorkspaceSnapshot
	After           func(context.Context) repository.WorkspaceSnapshot
	claimed         atomic.Bool
}

type shellSnapshotsKey struct{}

// WithShellSnapshots also shadows an enclosing invocation on nested dispatch.
func WithShellSnapshots(ctx context.Context, snapshots *ShellSnapshots) context.Context {
	if snapshots == nil && ctx.Value(shellSnapshotsKey{}) == nil {
		return ctx
	}
	return context.WithValue(ctx, shellSnapshotsKey{}, snapshots)
}

func (s *Set) watchShellWorkspace(ctx context.Context, command string) func(context.Context) bool {
	shared, _ := ctx.Value(shellSnapshotsKey{}).(*ShellSnapshots)
	if shared != nil && shared.CallID != "" && shared.CallID == protocol.ToolCallID(ctx) && shared.Command == command &&
		shared.Before.MatchesWorkspace(s.repository) && shared.claimed.CompareAndSwap(false, true) {
		return func(ctx context.Context) bool {
			return !shared.Before.Unchanged(shared.After(ctx))
		}
	}
	before, known := s.repository.WorkspaceState(ctx)
	return func(ctx context.Context) bool {
		if !known {
			return true
		}
		after, ok := s.repository.WorkspaceState(ctx)
		return !ok || after != before
	}
}

func (s *Set) runShell(ctx context.Context, args map[string]any, onOutput func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	command, _ := args["command"].(string)
	if command == "" {
		return protocol.ToolResult{}, errors.New("bash command is required")
	}
	wait := s.foregroundWait
	if raw, present := args["yield_sec"]; present {
		if s.jobs == nil {
			return protocol.ToolResult{}, errors.New("yield_sec requires a job queue")
		}
		if len(command) > jobs.MaxCommandBytes {
			return protocol.ToolResult{}, fmt.Errorf("yield_sec requires a command of at most %d bytes", jobs.MaxCommandBytes)
		}
		if mode, specified := args["mode"]; specified && mode != "foreground" {
			return protocol.ToolResult{}, errors.New("yield_sec is only valid in foreground mode")
		}
		n, ok := wholeArg(raw)
		if !ok || n < 1 || n > maxShellYieldSeconds {
			return protocol.ToolResult{}, fmt.Errorf("yield_sec must be a whole number of seconds from 1 to %d", maxShellYieldSeconds)
		}
		wait = time.Duration(n) * time.Second
	}
	timeout, source, left, err := s.shellTimeout(ctx, args)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	if !left {
		out := map[string]any{"error": "not run: the run has no time left before its deadline reserve; stop starting work and deliver your answer now"}
		if protocol.ReplacedArgs(ctx) {
			out["command"] = command
		}
		return protocol.ToolResult{OK: false, Content: string(textJSON(out))}, nil
	}
	// A later external deadline still makes this job non-renewable. Never
	// infer renewability from the duration after clamping it to the lease.
	deadline, limited := shellDeadline(ctx)
	renewable := s.leases != nil && source == "config" && !limited
	if args["mode"] == "background" {
		if s.jobs == nil {
			return protocol.ToolResult{}, errors.New("background mode requires a job queue")
		}
		if renewable {
			timeout = 0
		}
		return s.runShellBackground(ctx, command, timeout)
	}
	// A command changed the workspace only if its state differs afterwards. When the state cannot be read
	// either time, the command counts as a change.
	workspaceChanged := s.watchShellWorkspace(ctx, command)
	var stream func(shell.StreamEvent)
	if onOutput != nil {
		stream = func(chunk shell.StreamEvent) {
			onOutput(protocol.ToolOutput{Stream: chunk.Stream, Chunk: string(chunk.Chunk)})
		}
	}
	// Workspace inspection consumes real time from an absolute tool deadline.
	if limited {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return protocol.ToolResult{Content: `{"error":"not run: tool deadline passed"}`}, nil
		}
		if remaining < timeout {
			timeout, source = remaining, "deadline"
		}
	}
	// Hand off before the first lease expires, even when the configured
	// foreground window would otherwise consume the entire lease.
	if renewable && timeout <= wait {
		wait = min(wait, timeout/2)
	}
	var promote func(context.Context, *shell.Foreground) (string, error)
	if s.jobs != nil && timeout > wait && len(command) <= jobs.MaxCommandBytes {
		promote = func(admit context.Context, p *shell.Foreground) (string, error) {
			lifetime := timeout
			if renewable {
				lifetime = 0
			} else if limited {
				if !time.Now().Before(deadline) {
					return "", context.DeadlineExceeded
				}
				lifetime = min(lifetime, deadline.Sub(p.StartedAt))
			}
			job, err := s.jobs.Promote(admit, command, lifetime, p)
			return job.ID, err
		}
	}
	runner := *s.shell
	runner.LeaseOnPromotion = renewable
	var kept *outputs.Capture
	if s.outputs != nil && ctx.Value(outputReaderKey{}) != nil {
		kept = s.outputs.Capture()
		runner.Spill = kept.Writer
		defer func() {
			if err := kept.Close(); err != nil {
				s.log.Warn("command output was not kept whole", "tool_call_id", protocol.ToolCallID(ctx), "error", err)
			}
		}()
	}
	// Only the interpreter sees the probe. Receipts and promoted jobs retain the original command.
	script := command
	var probe *pipeProbe
	if !s.noBashPipeProbe {
		script, probe = pipeCommand(runner.Interpreter, command)
	}
	result, id, err := runner.RunForeground(ctx, script, timeout, wait, s.jobOutputBytes, stream, promote)
	pipe := probe.finish(result, id)
	// A cancelled runner call still carries the output it read and the reason, and so does a command
	// whose containment could not be removed afterwards; only a call that could not run at all is an
	// error.
	if err != nil && !result.Cancelled && !errors.Is(err, shell.ErrCleanup) && !errors.Is(err, shell.ErrPromotion) {
		return protocol.ToolResult{}, err
	}
	out := map[string]any{
		"exitCode":      result.ExitCode,
		"cancelled":     result.Cancelled,
		"durationNanos": result.Duration.Nanoseconds(),
	}
	if pipe != nil {
		out["pipe"] = pipe
	}
	encode := func() string {
		return foregroundResult(out, result.Stdout, result.Stderr, kept, resultBudget(ctx))
	}
	if protocol.ReplacedArgs(ctx) {
		out["command"] = command // Otherwise the call right above the result shows it.
	}
	if id != "" {
		delete(out, "exitCode") // The command has not reported an exit status.
		out["jobId"], out["backgrounded"], out["mode"], out["state"] = id, true, "background", "running"
		s.addLease(out, id)
		out["recentOutputBytes"] = result.RecentOutputBytes
		return protocol.ToolResult{OK: true, Content: encode(), MutatesWorkspace: true}, nil
	}
	if errors.Is(err, shell.ErrPromotion) {
		out["error"] = fmt.Sprintf("%v; command interrupted; effects may be partial. Inspect before retrying.", err)
		if result.CleanupError != "" {
			out["cleanupError"] = result.CleanupError
		}
		return protocol.ToolResult{Interrupted: true, Content: encode(), MutatesWorkspace: true}, nil
	}
	if result.CleanupError != "" {
		out["cleanupError"] = result.CleanupError
	}
	if result.TimedOut {
		seconds := int64(math.Ceil(timeout.Seconds()))
		out["timedOut"], out["timeoutSec"] = true, seconds
		reason := fmt.Sprintf("the command ran past its %ds timeout", seconds)
		if source == "deadline" {
			reason = fmt.Sprintf("the command ran into the run's deadline reserve after %ds", seconds)
		}
		out["error"] = reason + "; its process group was terminated (SIGTERM, then SIGKILL). The output is partial and the command may have left partial effects. Narrow the command or give it a larger timeout_sec."
	} else if result.Cancelled {
		reason := "the run was cancelled"
		if errors.Is(context.Cause(ctx), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reason = "the run's deadline passed"
		}
		out["error"] = reason + " while the command was running; its process group was terminated (SIGTERM, then SIGKILL). The output is partial."
	}
	content := encode()
	return protocol.ToolResult{
		OK:               result.ExitCode == 0 && !result.Cancelled && !result.TimedOut,
		Interrupted:      result.TimedOut || result.Cancelled,
		Content:          content,
		MutatesWorkspace: workspaceChanged(ctx),
	}, nil
}
