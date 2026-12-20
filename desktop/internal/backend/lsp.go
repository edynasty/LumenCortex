package backend

import (
	"context"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

type LSPConfig = lcx.LSPConfig
type LSPStatus = lcx.LSPStatus
type LSPDiagnostic = lcx.LSPDiagnostic

// LSPServerStatus is one language server of the workspace's catalogue, as Core's LSPServerStatus
// reports it. Core starts a server on demand, so a listed server is usually "stopped" until an lsp_*
// call or StartLSP wakes it. The timestamps cross the bridge as strings: the Wails binding generator
// cannot express time.Time.
type LSPServerStatus struct {
	Language   string `json:"language"`
	Name       string `json:"name,omitempty"`
	Command    string `json:"command,omitempty"`
	Root       string `json:"root"`
	State      string `json:"state"`
	PID        int    `json:"pid,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
	LastError  string `json:"lastError,omitempty"`
}

// lspTimeLayout is RFC 3339 in UTC at millisecond precision: the date-time string format ECMAScript
// specifies for Date, so the page's Date parses it in any engine.
const lspTimeLayout = "2006-01-02T15:04:05.000Z07:00"

// lspServerStatuses converts every server Core lists, in Core's order. The result is never nil, so a
// catalogue without servers reaches the page as [] rather than null.
func lspServerStatuses(servers []lcx.LSPServerStatus) []LSPServerStatus {
	out := make([]LSPServerStatus, 0, len(servers))
	for _, server := range servers {
		out = append(out, LSPServerStatus{
			Language:   server.Language,
			Name:       server.Name,
			Command:    server.Command,
			Root:       server.Root,
			State:      server.State,
			PID:        server.PID,
			StartedAt:  lspTime(server.StartedAt),
			LastUsedAt: lspTime(server.LastUsedAt),
			LastError:  server.LastError,
		})
	}
	return out
}

func lspTime(value *time.Time) string {
	if value == nil || value.IsZero() {
		return ""
	}
	return value.UTC().Format(lspTimeLayout)
}

func (r *Runtime) StartLSP(ctx context.Context, sessionID string, cfg LSPConfig) (LSPStatus, error) {
	if r.daemonRequested {
		return r.daemonLSPStart(ctx, sessionID, cfg)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return LSPStatus{}, ErrNoWorkspace
	}
	return engine.LSPStart(ctx, sessionID, cfg)
}

func (r *Runtime) StopLSP(ctx context.Context, sessionID string) error {
	if r.daemonRequested {
		return r.daemonLSPStop(ctx, sessionID)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return ErrNoWorkspace
	}
	return engine.LSPStop(ctx, sessionID)
}

// LSPStatus lists every language server of the session's workspace with its state, live or not. It
// starts nothing.
func (r *Runtime) LSPStatus(ctx context.Context, sessionID string) ([]LSPServerStatus, error) {
	if r.daemonRequested {
		return r.daemonLSPStatus(ctx, sessionID)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	servers, err := engine.LSPStatus(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return lspServerStatuses(servers), nil
}

func (r *Runtime) LSPDiagnostics(ctx context.Context, sessionID, path string) ([]LSPDiagnostic, error) {
	if r.daemonRequested {
		return r.daemonLSPDiagnostics(ctx, sessionID, path)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	return engine.LSPDiagnostics(ctx, sessionID, path)
}
