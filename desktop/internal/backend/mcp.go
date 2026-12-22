package backend

import (
	"context"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

type MCPConfig = lcx.MCPConfig
type MCPStatus = lcx.MCPStatus
type MCPAgentTool = lcx.MCPAgentTool

func (r *Runtime) MCPConfigsScope(scope string) ([]MCPConfig, error) {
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

func (r *Runtime) MCPUpsertConfigScope(scope string, cfg MCPConfig) error {
	return r.daemonMCPLegacyChange(context.Background(), scope, cfg.ID, &cfg)
}

func (r *Runtime) MCPDeleteConfigScope(scope, id string) error {
	return r.daemonMCPLegacyChange(context.Background(), scope, id, nil)
}

// MCPStart starts one server for the session's runtime workspace. A server defined by the project
// mcp.json of an untrusted workspace is refused with ErrUntrustedWorkspace before any process is
// created (ADR-0013); the pane turns that refusal into its trust notice instead of an error.
func (r *Runtime) MCPStart(ctx context.Context, sessionID, serverID string) (MCPStatus, error) {
	return r.daemonMCPStart(ctx, sessionID, serverID)
}

func (r *Runtime) MCPStop(ctx context.Context, sessionID, serverID string) error {
	return r.daemonMCPStop(ctx, sessionID, serverID)
}

func (r *Runtime) MCPStatuses(ctx context.Context, sessionID string) ([]MCPStatus, error) {
	return r.daemonMCPStatuses(ctx, sessionID)
}

func (r *Runtime) MCPTools(ctx context.Context, sessionID string) ([]MCPAgentTool, error) {
	return r.daemonMCPTools(ctx, sessionID)
}

func (r *Runtime) MCPRefreshTools(ctx context.Context, sessionID, serverID string) error {
	return r.daemonMCPRefreshTools(ctx, sessionID, serverID)
}
