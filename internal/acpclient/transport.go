package acpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/shell"
)

const (
	maxFrame  = 4 << 20
	stopGrace = 250 * time.Millisecond
)

type frame struct {
	JSONRPC string
	ID      json.RawMessage
	Method  string
	Params  json.RawMessage
	Result  json.RawMessage
	Error   json.RawMessage
}

type writeRequest struct {
	data []byte
	done chan error
}

type transport struct {
	process    *shell.ManagedProcess
	exited     chan struct{}
	waitErr    error
	frames     chan frame
	writes     chan writeRequest
	writerDone chan struct{}
	readerDone chan struct{}
	peer       context.Context
	disconnect context.CancelFunc
}

func start(ctx context.Context, launch Launch) (*transport, error) {
	if !filepath.IsAbs(launch.Path) {
		return nil, ErrMissing
	}
	// On Linux the admission gate, not the target executable, may be the
	// process actually started by exec. Diagnose a missing target up front.
	if _, err := exec.LookPath(launch.Path); err != nil {
		return nil, ErrMissing
	}
	if !filepath.IsAbs(launch.Dir) {
		return nil, ErrSetup
	}
	// The owner sends session/cancel before forced teardown. CommandContext
	// must not independently kill the peer as soon as the caller cancels.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), launch.Path, launch.Args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = launch.Dir, launch.Env, stopGrace
	if cmd.Env == nil {
		cmd.Env = []string{} // never inherit the daemon's environment
	}
	// Own both pipes independently of Wait. It can reap the process group
	// immediately, even when a descendant holds stdout or a write is blocked.
	in, stdin, err := os.Pipe()
	if err != nil {
		return nil, ErrProtocol
	}
	defer in.Close()
	stdout, out, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return nil, ErrProtocol
	}
	defer out.Close()
	cmd.Stdin, cmd.Stdout = in, out // nil stderr goes to the null device
	process, err := shell.StartManaged(cmd)
	if err != nil {
		stdin.Close()
		stdout.Close()
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return nil, ErrMissing
		}
		return nil, ErrProtocol
	}
	peer, disconnect := context.WithCancel(ctx)
	t := &transport{
		process: process, exited: make(chan struct{}), peer: peer, disconnect: disconnect,
		frames: make(chan frame), writes: make(chan writeRequest),
		writerDone: make(chan struct{}), readerDone: make(chan struct{}),
	}
	go t.read(stdout)
	go t.write(stdin)
	go func() {
		t.waitErr = process.Wait()
		stdin.Close() // interrupt a write even if a detached reader kept its end
		// Normally the group reap closes every writer. Don't wait forever for
		// a writer that deliberately left a process-group-only containment.
		select {
		case <-t.readerDone:
		case <-time.After(stopGrace):
			// The reader may be handing off a second notification behind a
			// pending permission. No one is left to consume its answer.
			t.disconnect()
		}
		stdout.Close()
		close(t.exited)
	}()
	return t, nil
}

func (t *transport) close() error {
	t.disconnect()
	close(t.writes)
	select {
	case <-t.exited:
	case <-time.After(stopGrace):
		_ = t.process.Kill()
		<-t.exited
	}
	<-t.readerDone
	<-t.writerDone
	if errors.Is(t.waitErr, shell.ErrCleanup) {
		return ErrProtocol
	}
	return nil
}

func (t *transport) read(stdout *os.File) {
	defer close(t.readerDone)
	defer t.disconnect() // interrupt an approval on peer EOF
	defer close(t.frames)
	s := bufio.NewScanner(stdout)
	s.Buffer(make([]byte, 32<<10), maxFrame)
	// An unterminated last frame is not a committed end_turn.
	s.Split(func(data []byte, _ bool) (int, []byte, error) {
		if n := bytes.IndexByte(data, '\n'); n >= 0 {
			return n + 1, data[:n], nil
		}
		return 0, nil, nil
	})
	for s.Scan() {
		var f frame
		if !utf8.Valid(s.Bytes()) || json.Unmarshal(s.Bytes(), &f) != nil || f.JSONRPC != "2.0" {
			return
		}
		select {
		case t.frames <- f:
		case <-t.peer.Done():
			return
		}
	}
}

func (t *transport) write(stdin *os.File) {
	defer close(t.writerDone)
	defer stdin.Close()
	for req := range t.writes {
		_, err := stdin.Write(req.data)
		req.done <- err
	}
}

// A pipe write may not support deadlines. A single writer prevents a cancel
// from splitting an in-flight frame. Both enqueue and acknowledgement are bounded.
func (t *transport) send(ctx context.Context, msg map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	msg["jsonrpc"] = "2.0"
	data, err := json.Marshal(msg)
	if err != nil || len(data) >= maxFrame {
		return ErrProtocol
	}
	req := writeRequest{append(data, '\n'), make(chan error, 1)}
	peerGone := t.peer.Done()
	if msg["method"] == "session/cancel" {
		peerGone = nil // use the independent control deadline after cancellation
	}
	select {
	case t.writes <- req:
	case <-peerGone:
		return ErrProtocol
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-peerGone:
		return ErrProtocol
	case err := <-req.done:
		if err != nil {
			return ErrProtocol
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Only one client request is outstanding. Interleaved server requests have
// their own ID namespace; preserve their literal ID, including large numbers.
func (c *client) call(ctx context.Context, method string, params, dst any) error {
	c.nextID++
	if err := c.send(ctx, map[string]any{"id": c.nextID, "method": method, "params": params}); err != nil {
		return err
	}
	id := strconv.Itoa(c.nextID)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case f, ok := <-c.frames:
			if !ok {
				return ErrProtocol
			}
			if f.Method != "" {
				if f.Result != nil || f.Error != nil {
					return ErrProtocol
				}
				if err := c.receive(ctx, f, method == "session/prompt"); err != nil {
					return err
				}
				continue
			}
			if string(f.ID) != id || (f.Error != nil) == (f.Result != nil) {
				return ErrProtocol
			}
			if f.Error != nil {
				var problem struct{ Code int }
				if json.Unmarshal(f.Error, &problem) == nil && problem.Code == -32000 {
					return ErrAuth
				}
				return ErrProtocol
			}
			if f.Result[0] != '{' || json.Unmarshal(f.Result, dst) != nil {
				return ErrProtocol
			}
			return ctx.Err()
		}
	}
}
