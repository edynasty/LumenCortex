package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/mcp"
)

// MCPLiveService binds the Engine's registry to the same checkout as a run.
// It owns no client or lease: dropping a view never stops a server.
type MCPLiveService struct {
	engine    *Engine
	workspace string
	sessionID string
}

func (e *Engine) HostMCPLive(ctx context.Context, sessionID string) (*MCPLiveService, error) {
	if e.mcpRegistry == nil {
		return nil, mcp.ErrRegistryClosed
	}
	workspace, err := e.lspWorkspace(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return &MCPLiveService{engine: e, workspace: workspace, sessionID: sessionID}, nil
}

func (s *MCPLiveService) Snapshots(ctx context.Context, id string) ([]mcp.LiveSnapshot, error) {
	return s.engine.mcpRegistry.LiveSnapshots(ctx, s.workspace, id)
}

func (s *MCPLiveService) BeginStart(ctx context.Context, id string) (mcp.LiveFinish, error) {
	finish, err := s.engine.mcpRegistry.BeginLiveStart(ctx, id, s.workspace)
	if err != nil {
		return nil, err
	}
	return func() (mcp.LiveSnapshot, error) {
		v, err := finish()
		if err == nil {
			s.engine.publishMCPStarted(s.sessionID, id, s.workspace, v.PID, len(v.Tools))
		}
		return v, err
	}, nil
}

func (s *MCPLiveService) BeginStop(ctx context.Context, id string, expected uint64) (mcp.LiveFinish, error) {
	finish, err := s.engine.mcpRegistry.BeginLiveStop(ctx, id, s.workspace, expected)
	if err != nil {
		return nil, err
	}
	return func() (mcp.LiveSnapshot, error) {
		v, err := finish()
		if err == nil {
			s.engine.publishMCPStopped(s.sessionID, id, s.workspace)
		}
		return v, err
	}, nil
}

func (s *MCPLiveService) BeginRefresh(ctx context.Context, id string, expected uint64) (mcp.LiveFinish, error) {
	return s.engine.mcpRegistry.BeginLiveRefresh(ctx, id, s.workspace, expected)
}
