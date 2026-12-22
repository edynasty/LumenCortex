package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

// One manager owns embedded PTYs and observes daemon PTYs. Both modes deliver the same Wails events.
const (
	terminalOutputEvent = "terminal:output"
	terminalExitEvent   = "terminal:exit"

	// maxTerminals bounds how many shells one app may keep: each is a process tree, and the
	// inspector opens one per workspace.
	maxTerminals = 8

	// Output is batched: a chunk is sent when it reaches this size or when the timer fires,
	// whichever comes first, so a fast command does not emit thousands of tiny events.
	terminalBatchBytes = 64 << 10
	terminalBatchDelay = 12 * time.Millisecond

	// After the pty is closed the shell usually exits on SIGHUP; a shell that ignores it is
	// killed once this grace period passes.
	terminalKillDelay = 2 * time.Second
)

// TerminalOutput is one batched chunk of pty output. Data is base64: pty bytes are not always
// valid UTF-8, and a JSON string would silently replace the invalid parts.
type TerminalOutput struct {
	ID         string `json:"id"`
	Data       string `json:"data"`
	Observer   string `json:"observer,omitempty"`
	NextOffset string `json:"nextOffset,omitempty"`
	OutputGap  bool   `json:"outputGap,omitempty"`
	Error      string `json:"error,omitempty"`
}

// TerminalExit reports the shell's exit; the terminal id is no longer usable afterwards.
type TerminalExit struct {
	ID       string `json:"id"`
	Code     int    `json:"code"`
	Observer string `json:"observer,omitempty"`
}

type terminalSession struct {
	id             string
	ownerGen       uint64
	ownerWorkspace string
	cmd            *exec.Cmd
	file           *os.File

	closeOnce sync.Once
	mu        sync.Mutex
	killTimer *time.Timer
}

type terminalManager struct {
	mu          sync.Mutex
	sessions    map[string]*terminalSession
	managed     map[string]*terminalObservation
	closed      bool
	seq         int
	max         int
	minOwnerGen uint64
	emit        func(event string, payload any)

	// shell and shellArgs are the user's login shell; tests replace them with a known binary.
	shell     string
	shellArgs []string
}

func newTerminalManager(emit func(string, any)) *terminalManager {
	return &terminalManager{
		sessions:  map[string]*terminalSession{},
		max:       maxTerminals,
		emit:      emit,
		shellArgs: []string{"-l"},
	}
}

// Start opens one shell in cwd and returns its id. cwd must already be confined to the workspace
// by the caller; the manager only checks that it is a directory.
func (m *terminalManager) Start(cwd string, cols, rows int) (string, error) {
	return m.StartOwned(0, "", cwd, cols, rows)
}

// StartOwned opens one shell bound to a specific workspace generation owner (R2-SOL-01 / R3 A1).
// If workspace cleanup has already advanced past ownerGen while the PTY was spawning, the spawned
// shell is closed immediately and never registered under the new workspace.
func (m *terminalManager) StartOwned(ownerGen uint64, ownerWorkspace, cwd string, cols, rows int) (string, error) {
	info, err := os.Stat(cwd)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("terminal cwd is not a directory: %s", cwd)
	}

	m.mu.Lock()
	if ownerGen > 0 && ownerGen < m.minOwnerGen {
		m.mu.Unlock()
		return "", errors.New("workspace changed before terminal could start")
	}
	if len(m.sessions) >= m.max {
		m.mu.Unlock()
		return "", fmt.Errorf("too many terminals (limit %d)", m.max)
	}
	m.seq++
	id := fmt.Sprintf("term-%d", m.seq)
	m.mu.Unlock()

	command := m.command()
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: dimension(rows, 24), Cols: dimension(cols, 80)})
	if err != nil {
		return "", err
	}
	session := &terminalSession{id: id, ownerGen: ownerGen, ownerWorkspace: ownerWorkspace, cmd: cmd, file: file}

	m.mu.Lock()
	if ownerGen > 0 && ownerGen < m.minOwnerGen {
		m.mu.Unlock()
		session.stop()
		return "", errors.New("workspace changed while terminal was starting")
	}
	m.sessions[id] = session
	m.mu.Unlock()

	go m.pump(session)
	return id, nil
}

// command is the login shell: $SHELL when set, /bin/zsh otherwise, started as a login shell so
// the user's PATH and shell configuration match a normal terminal window.
func (m *terminalManager) command() []string {
	shell := m.shell
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/zsh"
	}
	return append([]string{shell}, m.shellArgs...)
}

func (m *terminalManager) Write(id, data string) error {
	session, err := m.session(id)
	if err != nil {
		return err
	}
	_, err = session.file.WriteString(data)
	return err
}

func (m *terminalManager) Resize(id string, cols, rows int) error {
	session, err := m.session(id)
	if err != nil {
		return err
	}
	return pty.Setsize(session.file, &pty.Winsize{Rows: dimension(rows, 24), Cols: dimension(cols, 80)})
}

func (m *terminalManager) Close(id string) error {
	m.mu.Lock()
	session := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if session == nil {
		return fmt.Errorf("unknown terminal: %s", id)
	}
	session.stop()
	return nil
}

// CloseOwnedBefore stops only shells owned by workspace generations strictly earlier than newGen
// (R2-SOL-01 / R3 A1), preserving terminals already registered on the newly published workspace
// while closing every terminal of the departing workspace so none outlives a project switch.
func (m *terminalManager) CloseOwnedBefore(newGen uint64) {
	m.mu.Lock()
	if newGen > m.minOwnerGen {
		m.minOwnerGen = newGen
	}
	var closing []*terminalSession
	for id, session := range m.sessions {
		if session.ownerGen < newGen {
			closing = append(closing, session)
			delete(m.sessions, id)
		}
	}
	for id, observation := range m.managed {
		if observation.ownerGen < newGen {
			observation.cancel()
			delete(m.managed, id)
		}
	}
	m.mu.Unlock()
	for _, session := range closing {
		session.stop()
	}
}

// CloseAll stops embedded shells and releases daemon observers; the app calls it on shutdown.
func (m *terminalManager) CloseAll() {
	m.mu.Lock()
	m.closed = true
	for _, observation := range m.managed {
		observation.cancel()
	}
	clear(m.managed)
	sessions := make([]*terminalSession, 0, len(m.sessions))
	for _, session := range m.sessions {
		sessions = append(sessions, session)
	}
	m.sessions = map[string]*terminalSession{}
	m.mu.Unlock()
	for _, session := range sessions {
		session.stop()
	}
}

type terminalObservation struct {
	ownerGen uint64
	token    string
	cancel   context.CancelFunc
	stream   *backend.ManagedTerminalObserver
}

func (m *terminalManager) attachManaged(ctx context.Context, r *backend.Runtime, ownerGen uint64, id, token, offset string) error {
	ctx, cancel := context.WithCancel(ctx)
	o := &terminalObservation{ownerGen: ownerGen, token: token, cancel: cancel}
	m.mu.Lock()
	if m.closed || ownerGen < m.minOwnerGen {
		m.mu.Unlock()
		cancel()
		return errAppClosing
	}
	if m.managed == nil {
		m.managed = make(map[string]*terminalObservation)
	}
	if previous := m.managed[id]; previous != nil {
		previous.cancel()
	}
	m.managed[id] = o
	m.mu.Unlock()

	stream, err := r.ObserveManagedTerminal(ctx, ownerGen, id, offset)
	if err != nil {
		m.finishManaged(id, o)
		return err
	}
	m.mu.Lock()
	if m.managed[id] != o {
		m.mu.Unlock()
		stream.Release()
		return hostapi.NewError(hostapi.CodeCancelled, "the terminal view was detached")
	}
	o.stream = stream
	m.mu.Unlock()
	go m.pumpManaged(ctx, id, o)
	return nil
}

func (m *terminalManager) finishManaged(id string, o *terminalObservation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o.cancel()
	if m.managed[id] == o {
		delete(m.managed, id)
	}
}

func (m *terminalManager) detachManaged(id, token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o := m.managed[id]; o != nil && o.token == token {
		o.cancel()
		delete(m.managed, id)
	}
}

func (m *terminalManager) managedObserver(id string, ownerGen uint64) (*backend.ManagedTerminalObserver, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o := m.managed[id]; o != nil && o.ownerGen == ownerGen && o.stream != nil {
		return o.stream, nil
	}
	return nil, hostapi.NewError(hostapi.CodeNotFound, "the terminal view is not attached")
}

func (m *terminalManager) pumpManaged(ctx context.Context, id string, o *terminalObservation) {
	defer m.finishManaged(id, o)
	defer o.stream.Release()
	for {
		item, err := o.stream.Next(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			m.emit(terminalOutputEvent, TerminalOutput{ID: id, Observer: o.token, Error: err.Error()})
			return
		}
		switch item.Kind {
		case "data", "gap":
			m.emit(terminalOutputEvent, TerminalOutput{
				ID: id, Observer: o.token, NextOffset: item.NextOffset,
				Data: item.DataBase64, OutputGap: item.Kind == "gap",
			})
		case "end":
			code := -1
			if item.ExitCode != nil {
				code = int(*item.ExitCode)
			}
			m.emit(terminalExitEvent, TerminalExit{ID: id, Observer: o.token, Code: code})
			return
		}
	}
}

func (m *terminalManager) session(id string) (*terminalSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[id]
	if session == nil {
		return nil, fmt.Errorf("unknown terminal: %s", id)
	}
	return session, nil
}

func (s *terminalSession) stop() {
	s.closeOnce.Do(func() {
		_ = s.file.Close()
		if s.cmd.Process == nil {
			return
		}
		timer := time.AfterFunc(terminalKillDelay, func() {
			_ = s.cmd.Process.Kill()
		})
		s.mu.Lock()
		s.killTimer = timer
		s.mu.Unlock()
	})
}

func (s *terminalSession) cancelKill() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killTimer != nil {
		s.killTimer.Stop()
		s.killTimer = nil
	}
}

// pump reads the pty until it closes, batches the bytes and reports the exit once the process is
// reaped.
func (m *terminalManager) pump(s *terminalSession) {
	chunks := make(chan []byte, 64)
	go func() {
		defer close(chunks)
		buf := make([]byte, 32<<10)
		for {
			n, err := s.file.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				chunks <- chunk
			}
			if err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(terminalBatchDelay)
	defer ticker.Stop()
	pending := make([]byte, 0, terminalBatchBytes)
	flush := func() {
		if len(pending) == 0 {
			return
		}
		data := base64.StdEncoding.EncodeToString(pending)
		pending = pending[:0]
		m.emit(terminalOutputEvent, TerminalOutput{ID: s.id, Data: data})
	}
	for {
		select {
		case chunk, ok := <-chunks:
			if !ok {
				flush()
				m.finish(s)
				return
			}
			pending = append(pending, chunk...)
			if len(pending) >= terminalBatchBytes {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (m *terminalManager) finish(s *terminalSession) {
	s.cancelKill()
	code := 0
	if err := s.cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}
	m.mu.Lock()
	delete(m.sessions, s.id)
	m.mu.Unlock()
	m.emit(terminalExitEvent, TerminalExit{ID: s.id, Code: code})
}

func dimension(value int, fallback uint16) uint16 {
	if value <= 0 {
		return fallback
	}
	if value > 1000 {
		return 1000
	}
	return uint16(value)
}

func (a *App) startManagedTerminal(generation uint64, sessionID string, cols, rows int) (string, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	terminal, err := a.backend.StartManagedTerminal(ctx, generation, sessionID, cols, rows)
	if err != nil {
		return "", err
	}
	if a.isClosed() || a.backend.Generation() != generation {
		// The daemon owns the shell; even a late start can be found again by the workspace.
		return "", errAppClosing
	}
	return terminal.ID, nil
}

// ListManagedTerminals returns the (possibly empty) live inventory of the daemon's terminals. Session
// scopes are limited to the same page as the workspace state, never a full sweep.
func (a *App) ListManagedTerminals() ([]backend.ManagedTerminal, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ListWorkspaceManagedTerminals(ctx, a.backend.Generation())
}

// AttachManagedTerminal attaches one view to an exact daemon terminal generation. The view token
// labels its events and makes a delayed detach harmless to a replacement observer.
func (a *App) AttachManagedTerminal(id, observer, offset string, generation uint64) error {
	if a.isClosed() {
		return errAppClosing
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.terminals.attachManaged(ctx, a.backend, generation, id, observer, offset)
}

// DetachManagedTerminal releases only this view's output stream, never the shell.
func (a *App) DetachManagedTerminal(id, observer string) {
	a.terminals.detachManaged(id, observer)
}

func (a *App) withTerminalObserver(id string, action func(context.Context, *backend.ManagedTerminalObserver) error) error {
	if a.isClosed() {
		return errAppClosing
	}
	observer, err := a.terminals.managedObserver(id, a.backend.Generation())
	if err != nil {
		return err
	}
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return action(ctx, observer)
}
