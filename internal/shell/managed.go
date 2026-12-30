package shell

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
)

// ManagedProcess gives a long-lived stdio server the same containment and owner
// crash supervision as shell commands. Wait must be called exactly once.
// Unlike a shell's optional background release, server exit always reaps its tree.
type ManagedProcess struct {
	cmd        *exec.Cmd
	group      *guardedGroup
	mu         sync.Mutex
	finished   bool
	killed     bool
	killErr    error
	cleanupErr error
}

// release is called by the sole waiter after cmd.Wait. Hold the same lock as
// Kill/Terminate so a late timer cannot signal a released process group.
func (p *ManagedProcess) release(reap bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.finished {
		p.cleanupErr = p.group.release(reap)
		p.finished = true
	}
	return p.cleanupErr
}

// StartManaged starts behind the existing admission gate. No server instruction
// executes before its containment is established; every failed start rolls back.
func StartManaged(cmd *exec.Cmd) (*ManagedProcess, error) {
	group, err := newGuardedGroup(cmd)
	if err != nil {
		return nil, err
	}
	p := &ManagedProcess{cmd: cmd, group: group}
	cmd.Cancel = p.Kill
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, group.release(true))
	}
	if err := group.started(cmd); err != nil {
		_ = cmd.Wait()
		return nil, errors.Join(err, group.release(true))
	}
	return p, nil
}

// RootExited observes the command without reaping it. A remaining descendant
// still belongs to the group: this observation is for attribution, not cleanup.
func (p *ManagedProcess) RootExited() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.finished || p.group.rootExited(p.cmd)
}

// Kill is serialized with releasing the pinned group leader. After Wait returns
// no stale numeric process group is ever signalled.
func (p *ManagedProcess) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return nil
	}
	if !p.killed {
		p.killed = true
		p.killErr = p.group.kill()
	}
	return p.killErr
}

// Terminate asks the contained tree to exit with SIGTERM; the guard ignores it. Kill is the forced stop.
func (p *ManagedProcess) Terminate() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished || p.killed {
		return p.killErr
	}
	return p.group.term()
}

// Wait reaps the server, then its complete contained tree, even when a descendant
// kept stdout or stderr open. Callers must set exec.Cmd.WaitDelay to bound pipes.
func (p *ManagedProcess) Wait() error {
	_, err := p.WaitOutcome()
	return err
}

// ProcessExit is captured by the sole waiter. A signal or a failed wait is
// not an exit code, and an exit code alone is not a containment receipt.
type ProcessExit struct {
	ExitCode *int
	Reaped, CleanupConfirmed bool
}

// WaitOutcome is used instead of Wait, never after it.
func (p *ManagedProcess) WaitOutcome() (ProcessExit, error) {
	err := p.cmd.Wait()
	cleanup := p.release(true)
	state := p.cmd.ProcessState
	out := ProcessExit{Reaped: state != nil, CleanupConfirmed: state != nil && cleanup == nil}
	if state != nil && state.Exited() {
		code := state.ExitCode()
		out.ExitCode = &code
	}
	if cleanup != nil {
		err = errors.Join(err, fmt.Errorf("%w: %w", ErrCleanup, cleanup))
	}
	return out, err
}
