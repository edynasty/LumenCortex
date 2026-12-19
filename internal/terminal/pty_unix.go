//go:build darwin || linux

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// terminalFile is the PTY master endpoint.
type terminalFile interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close() error
	SetSize(cols, rows int) error
}

// processHandle is the owned shell process.
type processHandle interface {
	Wait() error
	KillGroup()
}

// ptmxFile guards the master descriptor lifetime: every raw fd use runs under a read-lock and
// Close takes the write-lock, so the descriptor is never destroyed while a syscall uses it.
// The read poll is bounded so Close never waits more than a poll slice behind a live reader.
type ptmxFile struct {
	f      *os.File
	mu     sync.RWMutex
	closed bool
}

var errPtmxClosed = errors.New("pty master closed")

// Read is effectively blocking even though the shared descriptor is nonblocking for writes: it
// polls until readable and retries EAGAIN, preserving exactly the semantics of a blocking read.
func (p *ptmxFile) Read(b []byte) (int, error) {
	for {
		p.mu.RLock()
		if p.closed {
			p.mu.RUnlock()
			return 0, errPtmxClosed
		}
		fd := int(p.f.Fd())
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, perr := unix.Poll(fds, 100)
		if perr != nil {
			p.mu.RUnlock()
			if errors.Is(perr, unix.EINTR) {
				continue
			}
			return 0, perr
		}
		if n == 0 {
			p.mu.RUnlock()
			continue
		}
		nn, err := unix.Read(fd, b)
		p.mu.RUnlock()
		if err != nil && errors.Is(err, unix.EAGAIN) {
			continue
		}
		return nn, err
	}
}

// Write is nonblocking: input is either fully accepted into the kernel buffer or reports its
// outcome unknown. It never waits a slow shell out, so a blocked consumer can never hold the
// terminal effect serialization hostage against control release or revocation.
func (p *ptmxFile) Write(b []byte) (int, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return 0, errPtmxClosed
	}
	return unix.Write(int(p.f.Fd()), b)
}

// Close destroys the descriptor exactly once, after every in-flight syscall has left it.
func (p *ptmxFile) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	return p.f.Close()
}
func (p *ptmxFile) SetSize(cols, rows int) error {
	// The same descriptor lifetime guard as Read/Write: a resize never races Close and never
	// touches a recycled descriptor.
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return unix.EBADF
	}
	return pty.Setsize(p.f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

type shellProc struct {
	cmd *exec.Cmd
}

func (s *shellProc) Wait() error { return s.cmd.Wait() }

// KillGroup terminates only the process group this service created, never a foreign PID.
func (s *shellProc) KillGroup() {
	if s.cmd.Process == nil {
		return
	}
	pgid, err := unix.Getpgid(s.cmd.Process.Pid)
	if err == nil && pgid == s.cmd.Process.Pid {
		_ = unix.Kill(-pgid, unix.SIGKILL)
		return
	}
	_ = s.cmd.Process.Kill()
}

func exitCodeOf(err error) (int, bool) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), true
	}
	return 0, false
}

// spawner creates one real PTY shell in cwd with a controlled interactive shell and minimal
// environment. The shell is never selected from a request.
type spawner func(cwd string, cols, rows int) (terminalFile, processHandle, error)

func defaultSpawn(cwd string, cols, rows int) (terminalFile, processHandle, error) {
	shell := "/bin/sh"
	if _, err := os.Stat(shell); err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(shell, "-i")
	cmd.Dir = cwd
	// Minimal controlled environment: no user shell initialization, no inherited secrets.
	term := "xterm-256color"
	cmd.Env = []string{
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"TERM=" + term,
		"HOME=" + cwd,
		"PS1=$ ",
		"LC_ALL=C",
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, nil, err
	}
	if err := unix.SetNonblock(int(ptmx.Fd()), true); err != nil {
		_ = ptmx.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, nil, err
	}
	return &ptmxFile{f: ptmx}, &shellProc{cmd: cmd}, nil
}
