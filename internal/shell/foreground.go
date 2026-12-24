package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/streambuf"
)

// Foreground is one started command. Cmd is for diagnostic identity and exit
// status only. Only the runner calls Cmd.Wait; the new owner joins it via Wait.
type Foreground struct {
	Cmd                    *exec.Cmd
	Process                *ManagedProcess
	StartedAt              time.Time
	done                   chan struct{}
	err                    error
	stdout, stderr         foregroundStream
	partialOut, partialErr streambuf.Snapshot
	headLimit, tailLimit   int
}

type foregroundStream struct {
	mu     sync.Mutex
	buf    *streambuf.HeadTail
	dest   io.Writer
	name   string
	notify func(StreamEvent)
	// spill is Runner.Spill. inline is what the result can hold of the stream and total what it wrote,
	// counted until the two part and spilled takes the rest.
	spill         func(stream string) io.Writer
	spilled       io.Writer
	inline, total int64
}

func (s *foregroundStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dest != nil {
		return s.dest.Write(p)
	}
	if s.spill != nil {
		s.keepWhole(p)
	}
	n, err := s.buf.Write(p)
	if n > 0 && s.notify != nil {
		s.notify(StreamEvent{Stream: s.name, Chunk: slices.Clone(p[:n])})
	}
	return n, err
}

// keepWhole passes the stream to spill from the write that would cut its middle. Nothing was cut before
// that write, so the two ends still hold every earlier byte.
func (s *foregroundStream) keepWhole(p []byte) {
	if s.spilled == nil {
		if s.total += int64(len(p)); s.total <= s.inline {
			return
		}
		before := s.buf.Snapshot()
		s.spilled = s.spill(s.name)
		_, _ = s.spilled.Write(before.Head)
		_, _ = s.spilled.Write(before.Tail[int64(len(before.Head)+len(before.Tail))-before.Total:])
	}
	_, _ = s.spilled.Write(p)
}

// Redirect seeds both job streams with the bounded prefix/suffix and exact totals
// before switching writers. No chunk can slip between snapshot and cutover, and
// no call-scoped output callback runs after this returns successfully.
func (p *Foreground) Redirect(stdout, stderr io.Writer, seed func(streambuf.Snapshot, streambuf.Snapshot) error) error {
	p.stdout.mu.Lock()
	defer p.stdout.mu.Unlock()
	p.stderr.mu.Lock()
	defer p.stderr.mu.Unlock()
	preOut, preErr := p.stdout.buf.Snapshot(), p.stderr.buf.Snapshot()
	if err := seed(preOut, preErr); err != nil {
		return err
	}
	// Seed may retain these slices as writable job buffers. The inline receipt
	// must not alias a suffix the background writer can overwrite.
	p.partialOut, p.partialErr = p.inline(preOut), p.inline(preErr)
	p.partialOut.Tail = slices.Clone(p.partialOut.Tail)
	p.partialErr.Tail = slices.Clone(p.partialErr.Tail)
	p.stdout.buf, p.stderr.buf = nil, nil
	p.stdout.dest, p.stderr.dest = stdout, stderr
	p.stdout.notify, p.stderr.notify = nil, nil
	return nil
}

func (p *Foreground) inline(s streambuf.Snapshot) streambuf.Snapshot {
	s.Head = s.Head[:min(len(s.Head), p.headLimit)]
	s.Tail = s.Tail[max(0, len(s.Tail)-p.tailLimit):]
	s.Truncated = s.Total > int64(len(s.Head)+len(s.Tail))
	return s
}

// Wait joins the already running OS waiter, then releases the pinned group.
func (p *Foreground) Wait() error { return p.wait(true) }
func (p *Foreground) wait(reap bool) error {
	<-p.done
	err := p.err
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if cleanup := p.Process.release(reap); cleanup != nil {
		return errors.Join(err, fmt.Errorf("%w: %w", ErrCleanup, cleanup))
	}
	return err
}

// ErrPromotion means the command ran but its handoff failed. Never suggest an
// automatic retry: the process can already have produced effects.
var ErrPromotion = errors.New("background job admission failed")

// ErrPromotionDeclined marks a handoff the new owner refused before it took
// anything over: no job row, output file or stream changed hands. A promote
// callback returns it (wrapped) only for such a refusal. The runner then keeps
// the same process in the foreground until it exits, its context ends or its
// original deadline passes, and does not ask again.
var ErrPromotionDeclined = errors.New("background job capacity unavailable")

// RunForeground returns either the ordinary inline result or the admission ID of
// this same command. Promotion does not start or queue another process. Until
// promotion succeeds, this call owns cancellation and must join even on failure.
// A declined promotion (ErrPromotionDeclined) leaves the command running here;
// any other handoff failure stops it.
func (r *Runner) RunForeground(ctx context.Context, command string, timeout, yield time.Duration, jobOutputBytes int, onChunk func(StreamEvent), promote func(context.Context, *Foreground) (string, error)) (Result, string, error) {
	started := time.Now()
	result := Result{Command: command, ExitCode: -1, StartedAt: started.UTC()}
	if err := ctx.Err(); err != nil {
		result.Cancelled = true
		return result, "", err
	}
	interp := r.Interpreter
	if interp.IsZero() {
		interp = System()
	}
	cmd := exec.CommandContext(context.Background(), interp.Path, append(slices.Clip(interp.Args), command)...)
	head, tail := max(0, r.HeadBytes), max(0, r.TailBytes)
	p := &Foreground{Cmd: cmd, StartedAt: started, done: make(chan struct{}), headLimit: head, tailLimit: tail}
	if promote != nil {
		head = max(head, jobOutputBytes/4)
		tail = max(tail, jobOutputBytes-jobOutputBytes/4)
	}
	inline := int64(p.headLimit + p.tailLimit)
	p.stdout = foregroundStream{buf: streambuf.New(head, tail), name: "stdout", notify: onChunk, spill: r.Spill, inline: inline}
	p.stderr = foregroundStream{buf: streambuf.New(head, tail), name: "stderr", notify: onChunk, spill: r.Spill, inline: inline}
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = r.Workspace, &p.stdout, &p.stderr, waitDelay
	var err error
	p.Process, err = StartManaged(cmd)
	if err != nil {
		return result, "", err
	}
	// A cancelled wait can no longer prove that the command did not run.
	commandeffect.Mark(ctx)
	go func() { p.err = cmd.Wait(); close(p.done) }()
	var hard, handoff <-chan time.Time
	deadline := p.StartedAt.Add(timeout)
	if timeout > 0 {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		hard = timer.C
	}
	if promote != nil && yield > 0 && yield < timeout {
		timer := time.NewTimer(time.Until(p.StartedAt.Add(yield)))
		defer timer.Stop()
		handoff = timer.C
	}
	var handoffErr error
	for {
		select {
		case <-p.done:
		case <-ctx.Done():
		case <-hard:
			result.TimedOut = true
		case <-handoff:
			select {
			case <-p.done:
			default:
				if ctx.Err() == nil && time.Now().Before(deadline) {
					admit, cancel := context.WithDeadline(ctx, deadline)
					var id string
					id, handoffErr = promote(admit, p)
					cancel()
					if handoffErr == nil {
						result.Duration = time.Since(p.StartedAt)
						result.Stdout, result.Stderr = p.partialOut, p.partialErr
						return result, id, nil
					}
					if errors.Is(handoffErr, ErrPromotionDeclined) {
						// Nothing changed hands: keep waiting under the same context
						// and deadline. The handoff timer has fired, so no retry.
						handoff, handoffErr = nil, nil
						continue
					}
				}
				result.TimedOut = !time.Now().Before(deadline)
			}
		}
		break
	}
	result.Cancelled = ctx.Err() != nil
	result.TimedOut = result.TimedOut && !result.Cancelled
	stop := result.Cancelled || result.TimedOut || handoffErr != nil
	if stop {
		_ = p.Process.Terminate()
		grace := time.NewTimer(TermGrace)
		select {
		case <-p.done:
		case <-grace.C:
			_ = p.Process.Kill()
		}
		grace.Stop()
	}
	err = p.wait(r.Reap || stop)
	result.Duration = time.Since(p.StartedAt)
	result.Stdout, result.Stderr = p.inline(p.stdout.buf.Snapshot()), p.inline(p.stderr.buf.Snapshot())
	if errors.Is(err, ErrCleanup) {
		result.CleanupError = err.Error()
	}
	switch {
	case result.Cancelled:
		if result.CleanupError == "" {
			err = ctx.Err()
		} else {
			err = errors.Join(ctx.Err(), err)
		}
	case result.TimedOut:
		err = cleanupError(err)
	case handoffErr != nil:
		err = errors.Join(ErrPromotion, handoffErr, cleanupError(err))
	default:
		if cmd.ProcessState != nil {
			result.ExitCode = cmd.ProcessState.ExitCode()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = cleanupError(err)
		}
	}
	return result, "", err
}

func cleanupError(err error) error {
	if errors.Is(err, ErrCleanup) {
		return err
	}
	return nil
}
