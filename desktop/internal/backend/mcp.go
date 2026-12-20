package backend

import (
	"context"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

type MCPConfig = lcx.MCPConfig
type MCPStatus = lcx.MCPStatus
type MCPAgentTool = lcx.MCPAgentTool

func (r *Runtime) MCPConfigs() ([]MCPConfig, error) {
	if r.daemonRequested {
		return r.MCPConfigsScope("effective")
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	return engine.MCPConfigs(), nil
}

func (r *Runtime) MCPConfigsScope(scope string) ([]MCPConfig, error) {
	if r.daemonRequested {
		view, err := r.MCPConfigScopeView(context.Background(), scope)
		if err != nil {
			return nil, err
		}
		configs := make([]MCPConfig, 0, len(view.Records))
		for _, record := range view.Records {
			configs = append(configs, legacyMCPConfig(record))
		}
		return configs, nil
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	return engine.MCPConfigsScope(scope)
}

func (r *Runtime) MCPUpsertConfig(cfg MCPConfig) error {
	return r.MCPUpsertConfigScope("project", cfg)
}

func (r *Runtime) MCPUpsertConfigScope(scope string, cfg MCPConfig) error {
	if r.daemonRequested {
		return r.daemonMCPLegacyChange(context.Background(), scope, cfg.ID, &cfg)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return ErrNoWorkspace
	}
	return engine.MCPUpsertConfigScope(scope, cfg)
}

func (r *Runtime) MCPDeleteConfig(id string) error {
	return r.MCPDeleteConfigScope("project", id)
}

func (r *Runtime) MCPDeleteConfigScope(scope, id string) error {
	if r.daemonRequested {
		return r.daemonMCPLegacyChange(context.Background(), scope, id, nil)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return ErrNoWorkspace
	}
	return engine.MCPDeleteConfigScope(scope, id)
}

// MCPStart starts one server for the session's runtime workspace. A server defined by the project
// mcp.json of an untrusted workspace is refused with ErrUntrustedWorkspace before any process is
// created (ADR-0013); the pane turns that refusal into its trust notice instead of an error.
func (r *Runtime) MCPStart(ctx context.Context, sessionID, serverID string) (MCPStatus, error) {
	if r.daemonRequested {
		return r.daemonMCPStart(ctx, sessionID, serverID)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return MCPStatus{}, ErrNoWorkspace
	}
	return engine.MCPStart(ctx, sessionID, serverID)
}

func (r *Runtime) MCPStop(ctx context.Context, sessionID, serverID string) error {
	if r.daemonRequested {
		return r.daemonMCPStop(ctx, sessionID, serverID)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return ErrNoWorkspace
	}
	return engine.MCPStop(ctx, sessionID, serverID)
}

func (r *Runtime) MCPStatuses(ctx context.Context, sessionID string) ([]MCPStatus, error) {
	if r.daemonRequested {
		return r.daemonMCPStatuses(ctx, sessionID)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	return engine.MCPStatuses(ctx, sessionID)
}

func (r *Runtime) MCPTools(ctx context.Context, sessionID string) ([]MCPAgentTool, error) {
	if r.daemonRequested {
		return r.daemonMCPTools(ctx, sessionID)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	return engine.MCPTools(ctx, sessionID)
}

func (r *Runtime) MCPRefreshTools(ctx context.Context, sessionID, serverID string) error {
	if r.daemonRequested {
		return r.daemonMCPRefreshTools(ctx, sessionID, serverID)
	}
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return ErrNoWorkspace
	}
	_, err := engine.MCPRefreshTools(ctx, sessionID, serverID)
	return err
}
