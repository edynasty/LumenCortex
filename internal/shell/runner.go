package shell

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/streambuf"
)

type StreamEvent struct {
	Stream string `json:"stream"`
	Chunk  []byte `json:"chunk"`
}

type Result struct {
	Command   string             `json:"command"`
	ExitCode  int                `json:"exitCode"`
	StartedAt time.Time          `json:"startedAt"`
	Duration  time.Duration      `json:"duration"`
	Stdout    streambuf.Snapshot `json:"stdout"`
	Stderr    streambuf.Snapshot `json:"stderr"`
	Cancelled bool               `json:"cancelled"`
	// RecentOutputBytes counts both streams in the minute before handoff.
	RecentOutputBytes int64 `json:"recentOutputBytes,omitempty"`
	// TimedOut: the command ran past its timeout and its process group was terminated (SIGTERM, then
	// SIGKILL after TermGrace). Cancelled stays false: a timeout is the command's result, not the
	// caller's cancellation.
	TimedOut bool `json:"timedOut,omitempty"`
	// CleanupError: the command's containment could not be fully removed (for example its cgroup leaf
	// stayed busy). RunTimeout then also returns an error wrapping ErrCleanup; the command's own result
	// above is still accurate. A background reaper keeps retrying the removal (see CleanupFailures).
	CleanupError string `json:"cleanupError,omitempty"`
}

// ErrCleanup marks an error of RunTimeout that comes from removing the command's containment after
// the command itself finished, was cancelled or timed out.
var ErrCleanup = errors.New("shell command cleanup failed")

type Runner struct {
	Workspace string
	HeadBytes int
	TailBytes int
	// Reap kills the command's process group when the shell exits, so nothing the command started in
	// the background outlives it. Evaluator checks set it; the agent's shell tool does not, so a
	// detached `server > log &` keeps running. Cancellation and timeout kill the group either way.
	Reap bool
	// Interpreter runs the command; the zero value is System (/bin/sh -lc, cmd.exe /C on Windows).
	// The agent's bash tool sets Bash.
	Interpreter Interpreter
	// Execution supplies the per-run child environment, never process-wide settings.
	Execution config.Execution
	// LeaseOnPromotion makes the foreground timeout a fallback only if the
	// queue declines the handoff. The lease owner handles even an expiry
	// during admission; the caller's cancellation always remains in force.
	LeaseOnPromotion bool
	// Spill, when set, returns the writer that receives a whole stream, from its first byte, once the
	// result can no longer hold it: at most once per stream, and never for a stream the result holds.
	// The writer must not fail; it gets what the command wrote until it ended or moved to the background.
	Spill func(stream string) io.Writer
}

// waitDelay bounds how long Run waits, after the shell exited or was killed, for background processes
// to close stdout and stderr; the pipes are then closed and Run returns.
const waitDelay = 2 * time.Second

// TermGrace is how long a timed-out command's process group has, after SIGTERM, to exit before SIGKILL.
const TermGrace = 2 * time.Second

// Foreground streams, background job reads and MCP text share the same inline budget.
const (
	DefaultInlineBytes = 50 << 10
	DefaultHeadBytes   = DefaultInlineBytes / 4
	DefaultTailBytes   = DefaultInlineBytes - DefaultHeadBytes
)

func New(workspace string) *Runner {
	return &Runner{Workspace: workspace, HeadBytes: DefaultHeadBytes, TailBytes: DefaultTailBytes}
}

func (r *Runner) Run(ctx context.Context, command string, onChunk func(StreamEvent)) (Result, error) {
	return r.RunTimeout(ctx, command, 0, onChunk)
}

// RunTimeout is Run with a timeout (0: none). At the timeout the command's process group gets SIGTERM,
// then SIGKILL after TermGrace if it has not exited; the result keeps the output read so far and
// reports TimedOut with exit code -1. Caller cancellation uses the same bounded
// group shutdown but remains Cancelled, never a command timeout.
func (r *Runner) RunTimeout(ctx context.Context, command string, timeout time.Duration, onChunk func(StreamEvent)) (Result, error) {
	result, _, err := r.RunForeground(ctx, command, timeout, 0, 0, onChunk, nil)
	return result, err
}
