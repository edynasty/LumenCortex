package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/appswap"
)

// State is a complete immutable snapshot. Receipts and Wails events can arrive
// out of order; consumers must discard older revisions, not merge snapshots.
type State struct {
	Revision          uint64 `json:"revision"`
	Phase             string `json:"phase"`
	CurrentVersion    string `json:"currentVersion"`
	Version           string `json:"version,omitempty"`
	Notes             string `json:"notes,omitempty"`
	Downloaded        int64  `json:"downloaded,omitempty"`
	Total             int64  `json:"total,omitempty"`
	Active            int    `json:"active,omitempty"`
	NeedsConfirmation bool   `json:"needsConfirmation,omitempty"`
	RefreshWorkspace  bool   `json:"refreshWorkspace,omitempty"`
	Checked           bool   `json:"checked,omitempty"`
	Error             string `json:"error,omitempty"`
}

type Daemon interface {
	UpdateActivity(context.Context) (int, error)
	DrainForUpdate(context.Context, func(int)) error
	ResumeAfterUpdateFailure()
}

type Manager struct {
	feed          feed
	target, stamp string
	cmd           runCommand
	daemon        Daemon
	launch        func(string, string) error
	emit          func(State)
	quit          func()

	mu      sync.Mutex
	state   State
	timer   *time.Timer
	cancel  context.CancelFunc
	closed  bool
	workers sync.WaitGroup
	// Only the active worker accesses the release and its private directory.
	candidate *release
	stage     string
	files     bundleFiles
}

func New(current, publicKey string, daemon Daemon, emit func(State), quit func()) *Manager {
	m := &Manager{feed: productionFeed(publicKey), daemon: daemon, cmd: run, launch: appswap.Launch, emit: emit, quit: quit,
		state: State{Phase: "idle", CurrentVersion: current}}
	if runtime.GOOS != "darwin" {
		return m
	}
	path, err := os.Executable()
	if err != nil {
		return m
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return m
	}
	target := filepath.Dir(filepath.Dir(filepath.Dir(path)))
	if filepath.Base(target) == bundleName && path == filepath.Join(target, "Contents", "MacOS", "LumenCortex") {
		m.target = target
		if cache, err := os.UserCacheDir(); err == nil {
			m.stamp = filepath.Join(cache, bundleID, "update-check")
		}
	}
	return m
}

// Start runs after Wails startup. The persistent stamp also throttles failed
// probes across rapid restarts. Manual requests are never throttled.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.target == "" || m.closed || m.timer != nil {
		return
	}
	m.timer = time.AfterFunc(30*time.Second, m.automatic)
}

func (m *Manager) automatic() {
	if fi, err := os.Stat(m.stamp); err == nil {
		if age := time.Since(fi.ModTime()); age >= 0 && age < 6*time.Hour {
			return
		}
	}
	_, _ = m.start("check", true)
}

func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) Action(action string) (State, error) { return m.start(action, false) }

var errAction = errors.New("invalid update action")

func (m *Manager) start(action string, automatic bool) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	if m.closed || (automatic && s.Revision != 0) {
		return s, errAction
	}
	if action == "cancel" && s.Phase == "downloading" && m.cancel != nil {
		m.cancel()
		return s, nil
	}
	if m.cancel != nil {
		return s, errAction
	}
	timeout := 15 * time.Second
	switch {
	case action == "check" && (s.Phase == "idle" || s.Phase == "error"):
		s = State{Phase: "checking", CurrentVersion: s.CurrentVersion, Revision: s.Revision}
	case action == "download" && s.Phase == "available":
		s.Phase, s.Downloaded, timeout = "downloading", 0, 15*time.Minute
	case action == "cancel" && s.NeedsConfirmation:
		s.NeedsConfirmation, s.Active = false, 0
		s.Revision++
		m.state = s
		return s, nil
	case s.Phase == "ready" && ((action == "install" && !s.NeedsConfirmation) || (action == "confirm" && s.NeedsConfirmation)):
		// Keep the ready snapshot until the asynchronous activity probe returns.
		timeout = 30 * time.Minute
	default:
		return s, errAction
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.cancel = cancel
	if s.Phase != "ready" {
		s.Revision++
		m.state = s
	}
	m.workers.Add(1)
	go m.worker(ctx, cancel, action, s)
	return s, nil
}

func (m *Manager) publish(s *State, done bool) {
	m.mu.Lock()
	s.Revision = m.state.Revision + 1
	m.state = *s
	if done {
		m.cancel = nil
	}
	closed := m.closed
	m.mu.Unlock()
	if !closed {
		m.emit(*s)
	}
}

func (m *Manager) worker(ctx context.Context, cancel context.CancelFunc, action string, s State) {
	defer cancel()
	if s.Phase != "ready" {
		m.emit(s)
	}
	var err error
	switch action {
	case "check":
		err = m.check(ctx, &s)
	case "download":
		m.files = make(bundleFiles)
		m.stage, err = m.feed.stage(ctx, m.target, m.candidate, m.files, m.cmd, func(n int64) {
			s.Downloaded = n
			m.publish(&s, false)
		}, func() { s.Phase = "verifying"; m.publish(&s, false) })
		if errors.Is(ctx.Err(), context.Canceled) {
			m.cleanup()
			s.Phase, s.Downloaded, err = "available", 0, nil
		} else if err == nil {
			s.Phase = "ready"
		}
	default:
		err = m.install(ctx, &s, action == "confirm")
	}
	if err != nil {
		m.cleanup()
		s.Phase, s.Error, s.NeedsConfirmation = "error", err.Error(), false
	}
	m.publish(&s, true)
	m.workers.Done()
	// Wails can synchronously enter shutdown, which joins outstanding work.
	if s.Phase == "applying" {
		m.quit()
	}
}

func (m *Manager) check(ctx context.Context, s *State) error {
	if m.target == "" {
		return errUnsupported
	}
	if m.stamp != "" && os.MkdirAll(filepath.Dir(m.stamp), 0700) == nil {
		now := time.Now()
		if err := os.Chtimes(m.stamp, now, now); os.IsNotExist(err) {
			if f, err := os.OpenFile(m.stamp, os.O_CREATE|os.O_EXCL, 0600); err == nil {
				f.Close()
			}
		}
	}
	r, err := m.feed.latest(ctx, s.CurrentVersion)
	if err != nil {
		return err
	}
	m.candidate = r
	s.Checked, s.Phase = true, "idle"
	if r != nil {
		s.Phase, s.Version, s.Notes, s.Total = "available", r.Version, r.Notes, r.Size
	}
	return nil
}

func (m *Manager) install(ctx context.Context, s *State, confirmed bool) error {
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	active, err := m.daemon.UpdateActivity(probe)
	cancel()
	if err != nil {
		return errors.New("daemon")
	}
	s.Active = active
	if active > 0 && !confirmed {
		s.NeedsConfirmation = true
		return nil
	}
	s.NeedsConfirmation, s.Phase = false, "draining"
	m.publish(s, false)
	// Re-probe the destination before disturbing the daemon: the user may
	// have waited in Ready or changed the permissions since downloading.
	test, err := stagingDir(m.target)
	if err != nil {
		return err
	}
	if os.Remove(test) != nil {
		return errPermission
	}
	if err := m.daemon.DrainForUpdate(ctx, func(n int) {
		if n != s.Active {
			s.Active = n
			m.publish(s, false)
		}
	}); err != nil {
		return errors.New("daemon")
	}
	handedOff := false
	defer func() {
		if !handedOff {
			m.daemon.ResumeAfterUpdateFailure()
			// A failed reattachment also retires the old workspace generation.
			s.RefreshWorkspace = true
		}
	}()
	if err := m.files.verify(ctx, m.stage); err != nil {
		return errBundle
	}
	if err := verifyBundle(ctx, m.target, m.stage, m.candidate, m.cmd); err != nil {
		return err
	}
	if err := clearQuarantine(filepath.Join(m.stage, bundleName)); err != nil {
		return errPermission
	}
	if ctx.Err() != nil || m.launch(m.target, m.stage) != nil {
		return errors.New("apply")
	}
	handedOff = true
	m.stage = "" // The helper now owns cleanup, including any rollback copy.
	s.Phase, s.Active = "applying", 0
	return nil
}

func (m *Manager) cleanup() {
	m.files = nil
	if m.stage != "" {
		os.RemoveAll(m.stage)
		m.stage = ""
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	if m.timer != nil {
		m.timer.Stop()
	}
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	m.workers.Wait()
	m.cleanup()
}
