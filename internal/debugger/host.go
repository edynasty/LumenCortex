package debugger

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/debugger/dap"
)

// HostGuard is supplied only by the daemon, never parsed from a tool call.
// Enter runs after waiting for the operation slot and validating the target.
type HostGuard struct {
	ServerInstanceID string
	CheckoutDigest   string
	StopEpoch        uint64
	Enter            func() (release func(), err error)
}

func (g *HostGuard) enter() (func(), error) {
	if g != nil && g.Enter != nil {
		return g.Enter()
	}
	return func() {}, nil
}

func (g *HostGuard) owns(v Snapshot) bool {
	// Tool starts are bound to the same checkout but have no daemon caller.
	return g != nil && g.CheckoutDigest != "" && v.CheckoutDigest == g.CheckoutDigest &&
		g.ServerInstanceID != "" && (v.ServerInstanceID == "" || g.ServerInstanceID == v.ServerInstanceID)
}

func hostPath(root, path, resolved string) bool {
	if !filepath.IsLocal(path) || filepath.Clean(path) != path || filepath.Join(root, path) != resolved {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".lumencortex") {
			return false
		}
	}
	return true
}

// Only the Host observes completed targets. Keep neither their process nor
// arguments, guard callbacks or session lifetime in the bounded replay window.
type finishedSession struct {
	view   Snapshot
	output *dap.Output
}

func (s *session) view() Snapshot {
	v := s.snapshot
	v.ExceptionFilters = slices.Clone(v.ExceptionFilters)
	if s.output != nil {
		v.FirstOffset, v.NextOffset = s.output.Offsets()
	}
	if s.client != nil {
		v.DroppedOutput = s.client.DroppedOutput()
	}
	return v
}

func (m *Manager) remember(s *session, state string) {
	if s.snapshot.CheckoutDigest == "" || !s.started || s.revoked {
		return
	}
	v := s.view()
	v.State = state
	if len(m.history) == 16 {
		m.history = slices.Delete(m.history, 0, 1)
	}
	m.history = append(m.history, finishedSession{v, s.output})
}

// HostSessions filters before projecting; checkout changes cannot make an
// earlier session visible even if it came from an Agent tool rather than IPC.
func (m *Manager) HostSessions(sessionID string, guard *HostGuard) []Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Snapshot{}
	for _, s := range m.sessions {
		if !s.revoked && s.opts.SessionID == sessionID && guard.owns(s.snapshot) {
			out = append(out, s.view())
		}
	}
	for _, h := range m.history {
		if h.view.SessionID == sessionID && guard.owns(h.view) {
			v := h.view
			v.ExceptionFilters = slices.Clone(v.ExceptionFilters)
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return a.StartedAt.Compare(b.StartedAt) })
	return out
}

// hostTarget runs under m.mu. Deliberately no epoch or permission check:
// resource visibility precedes trust, CAS and durable receipt replay.
func (m *Manager) hostTarget(c Control) (Snapshot, *dap.Output, error) {
	if s := m.sessions[c.DebugID]; s != nil {
		if s.revoked || s.opts.SessionID != c.SessionID || !c.Host.owns(s.snapshot) {
			return Snapshot{}, nil, ErrNotFound
		}
		var output *dap.Output
		if s.snapshot.State != "starting" && s.client != nil && s.process != nil {
			output = s.output
		}
		return s.view(), output, nil
	}
	for _, h := range m.history {
		if h.view.ID == c.DebugID && h.view.SessionID == c.SessionID && c.Host.owns(h.view) {
			v := h.view
			v.ExceptionFilters = slices.Clone(v.ExceptionFilters)
			return v, h.output, nil
		}
	}
	return Snapshot{}, nil, ErrNotFound
}

func (m *Manager) HostTarget(c Control) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, _, err := m.hostTarget(c)
	return v, err
}

func (m *Manager) hostOutput(c Control) (*dap.Output, error) {
	v, out, err := m.hostTarget(c)
	if err != nil {
		return nil, err
	}
	if v.Epoch != c.Epoch {
		return nil, ErrStale
	}
	if out == nil {
		return nil, ErrState
	}
	return out, nil
}

func (m *Manager) CheckOutput(c Control, offset uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	out, err := m.hostOutput(c)
	if err != nil {
		return err
	}
	if _, next := out.Offsets(); offset > next {
		return dap.ErrFutureOffset
	}
	return nil
}

func (m *Manager) ReadOutput(ctx context.Context, c Control, offset uint64) (dap.OutputFrame, error) {
	for {
		if err := ctx.Err(); err != nil {
			return dap.OutputFrame{}, err
		}
		m.mu.Lock()
		out, err := m.hostOutput(c)
		if err != nil {
			m.mu.Unlock()
			return dap.OutputFrame{}, err
		}
		frame, wake, err := out.Read(offset)
		m.mu.Unlock()
		if wake == nil {
			return frame, err
		}
		select {
		case <-ctx.Done():
			return dap.OutputFrame{}, ctx.Err()
		case <-wake:
		}
	}
}

// Revocation withdraws the old output window as well as the live adapters.
// A later grant for the same session does not re-authorize those bytes.
func (m *Manager) RevokeOwner(id string) func() error {
	m.mu.Lock()
	m.history = slices.DeleteFunc(m.history, func(h finishedSession) bool { return h.view.SessionID == id })
	var withdrawn []*session
	for _, s := range m.sessions {
		if s.opts.SessionID == id {
			s.revoked = true
			withdrawn = append(withdrawn, s)
			if s.output != nil {
				s.output.Wake()
			}
		}
	}
	m.mu.Unlock()
	// The caller releases its grant lock before cleanup. A later, freshly
	// authorized launch must not be swept up by the previous revocation.
	return func() error {
		var err error
		for _, s := range withdrawn {
			err = errors.Join(err, m.stopSession(s))
		}
		return err
	}
}
