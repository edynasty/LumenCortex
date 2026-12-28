package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

// MCPExecutionConstraint carries additional live execution-boundary assertions from callers such as
// nested callbacks and exact Experience replay. It never widens the toolset's own policy or the
// registry's live effective permission.
type MCPExecutionConstraint struct {
	AllowSpec             func(protocol.ToolSpec) bool
	RequireReplayEligible bool
	ExpectedRegistry      *mcp.Registry
	ExpectedWorkspace     string
	ExpectedSessionID     string
	ExpectedBinding       *mcp.AgentTool
}

type mcpExecutionConstraintKey struct{}

// WithMCPExecutionConstraint attaches or narrows an MCP execution-boundary constraint on ctx.
func WithMCPExecutionConstraint(ctx context.Context, c MCPExecutionConstraint) context.Context {
	if prev, ok := mcpExecutionConstraintFromContext(ctx); ok {
		if prev.AllowSpec != nil && c.AllowSpec != nil {
			p, n := prev.AllowSpec, c.AllowSpec
			c.AllowSpec = func(spec protocol.ToolSpec) bool { return p(spec) && n(spec) }
		} else if c.AllowSpec == nil {
			c.AllowSpec = prev.AllowSpec
		}
		c.RequireReplayEligible = c.RequireReplayEligible || prev.RequireReplayEligible
		if c.ExpectedRegistry == nil {
			c.ExpectedRegistry = prev.ExpectedRegistry
		}
		if c.ExpectedWorkspace == "" {
			c.ExpectedWorkspace = prev.ExpectedWorkspace
		}
		if c.ExpectedSessionID == "" {
			c.ExpectedSessionID = prev.ExpectedSessionID
		}
		if c.ExpectedBinding == nil {
			c.ExpectedBinding = prev.ExpectedBinding
		}
	}
	return context.WithValue(ctx, mcpExecutionConstraintKey{}, c)
}

func mcpExecutionConstraintFromContext(ctx context.Context) (MCPExecutionConstraint, bool) {
	if ctx == nil {
		return MCPExecutionConstraint{}, false
	}
	c, ok := ctx.Value(mcpExecutionConstraintKey{}).(MCPExecutionConstraint)
	return c, ok
}

func (s *Set) liveMCPRegistry() *mcp.Registry {
	if s.currentMCP != nil {
		return s.currentMCP()
	}
	return s.mcp
}

func sameMCPBinding(registered *mcp.AgentTool, live mcp.AgentTool) bool {
	return registered.FromClient == live.FromClient && registered.BindingSerial == live.BindingSerial &&
		registered.ServerID == live.ServerID && registered.ToolName == live.ToolName
}

func (s *Set) liveMCPBindings() map[string]mcp.AgentTool {
	if (s.mcp == nil && s.clientMCP == nil) || s.liveMCPRegistry() != s.mcp {
		return nil
	}
	bindings, _, _ := s.mcp.AgentToolsWithClient(s.workspace, s.clientMCP)
	live := make(map[string]mcp.AgentTool, len(bindings))
	for _, b := range bindings {
		live[b.Name] = b
	}
	return live
}

func mcpEffectiveToolPermission(binding mcp.AgentTool) string {
	if binding.Permission != "" {
		return binding.Permission
	}
	if binding.ReadOnly {
		return mcp.PermissionRead
	}
	return mcp.PermissionExec
}

// mcpErrorContent renders a server failure as the JSON object a model reads: what failed, on which
// server and tool, and why. No credential or environment value reaches it.
func mcpErrorContent(ctx context.Context, binding mcp.AgentTool, err error) string {
	raw, marshalErr := json.Marshal(map[string]any{
		"error":    err.Error(),
		"serverId": binding.ServerID,
		"tool":     binding.ToolName,
	})
	tokens := resultBudget(ctx)
	if marshalErr == nil && len(raw) <= shell.DefaultInlineBytes && fitsResult(string(raw), tokens) {
		return string(raw)
	}
	const failure = `{"error":"mcp tool call failed"}`
	if fitsResult(failure, tokens) {
		return failure
	}
	return ""
}

// AddDiscoveredMCPTools completes a Host run's cold registration before its
// first step. Like initial registration, it must precede concurrent use of s.
func (s *Set) AddDiscoveredMCPTools(plans []mcp.Discovery) {
	if len(plans) != 0 && s.liveMCPRegistry() == s.mcp {
		s.registerMCPTools(plans)
	}
}

func (s *Set) registerMCPTools(plans []mcp.Discovery) {
	bindings, shadowed, err := s.mcp.AgentToolsWithClient(s.workspace, s.clientMCP)
	if shadowed {
		s.log.Warn("skipping client MCP tools that conflict with the engine catalog")
	}
	if err != nil {
		s.log.Warn("MCP catalog unavailable; only resolved tools will be registered")
	}
	for _, binding := range bindings {
		if plans != nil {
			// Never rebind a name from the original catalog, even if the old
			// tool is now hidden by a collision, trust change or removal.
			if _, registered := s.tools[binding.Name]; registered {
				continue
			}
			owner := s.mcp
			if binding.FromClient {
				owner = s.clientMCP
			}
			if !slices.ContainsFunc(plans, func(d mcp.Discovery) bool {
				return d.Matches(owner, binding.ServerID, binding.BindingSerial)
			}) {
				continue
			}
		}
		// AgentTools resolves the effective permission: the server annotation, or a user override
		// from a global or trusted-project entry (ADR-0013). Anything unannotated stays exec.
		permission := mcpEffectiveToolPermission(binding)
		description := binding.Description
		if description == "" {
			description = fmt.Sprintf("MCP tool %s from server %s.", binding.ToolName, binding.ServerID)
		} else {
			description = fmt.Sprintf("%s (MCP server: %s)", description, binding.ServerID)
		}
		params := binding.InputSchema
		if params == nil {
			params = map[string]any{"type": "object"}
		}
		s.addMCP(binding, protocol.ToolSpec{
			Name:        binding.Name,
			Description: description,
			Permission:  permission,
			Parameters:  params,
		}, func(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
			deny := func(perm, reason string) (protocol.ToolResult, error) {
				if perm == "" {
					perm = mcp.PermissionExec
				}
				return protocol.ToolResult{
					OK:         false,
					Denied:     true,
					Permission: perm,
					Content:    mcpErrorContent(ctx, binding, errors.New(reason)),
				}, nil
			}
			if s.liveMCPRegistry() != s.mcp {
				return deny(mcp.PermissionExec, "mcp registry is unavailable or reloaded")
			}
			liveReg := s.mcp
			constraint, hasConstraint := mcpExecutionConstraintFromContext(ctx)
			req := mcp.AgentCallRequest{
				Workspace:             s.workspace,
				AgentToolName:         binding.Name,
				ServerID:              binding.ServerID,
				ToolName:              binding.ToolName,
				SessionID:             s.sessionID,
				Args:                  args,
				ExpectedScope:         binding.Scope,
				ExpectedBindingSerial: binding.BindingSerial,
			}
			if binding.FromClient {
				liveReg = s.clientMCP
				if !liveReg.BoundToClient(ctx, s.sessionID) || constraint.RequireReplayEligible {
					return deny(mcp.PermissionExec, "client MCP grant does not cover this call")
				}
				req.PreferredRegistry = s.mcp
			}
			if hasConstraint {
				if constraint.ExpectedRegistry != nil && liveReg != constraint.ExpectedRegistry {
					return deny(mcp.PermissionExec, "mcp registry instance mismatch")
				}
				if constraint.ExpectedWorkspace != "" && constraint.ExpectedWorkspace != s.workspace {
					return deny(mcp.PermissionExec, "mcp workspace mismatch")
				}
				if constraint.ExpectedSessionID != "" && constraint.ExpectedSessionID != s.sessionID {
					return deny(mcp.PermissionExec, "mcp session mismatch")
				}
				if constraint.ExpectedBinding != nil {
					exp := constraint.ExpectedBinding
					if exp.Name != binding.Name || !sameMCPBinding(exp, binding) {
						return deny(mcp.PermissionExec, "mcp resolved tool binding mismatch")
					}
					req.ExpectedScope = exp.Scope
					req.ExpectedInstance = exp.ServerInstanceID
					req.ExpectedGen = exp.ServerGen
					req.ExpectedCatalogGen = exp.CatalogGen
				}
				req.VerifyCatalogFresh = constraint.RequireReplayEligible
			}
			req.AllowTool = func(live mcp.AgentTool) error {
				if s.liveMCPRegistry() != s.mcp {
					return errors.New("mcp registry reloaded during admission")
				}
				livePerm := mcpEffectiveToolPermission(live)
				liveSpec := protocol.ToolSpec{
					Name:       live.Name,
					Permission: livePerm,
				}
				if !s.policyAllows(liveSpec) {
					return fmt.Errorf("mcp tool %s denied by policy (%s)", live.Name, livePerm)
				}
				if hasConstraint && constraint.AllowSpec != nil && !constraint.AllowSpec(liveSpec) {
					return fmt.Errorf("mcp tool %s denied by execution constraint (%s)", live.Name, livePerm)
				}
				if hasConstraint && constraint.RequireReplayEligible && !knowledge.ExperienceSpecReplayEligible(liveSpec.Name, liveSpec.Permission) {
					return fmt.Errorf("mcp tool %s is not eligible for exact replay (%s)", live.Name, livePerm)
				}
				return nil
			}
			result, err := liveReg.CallAgentTool(ctx, req)
			if err != nil {
				var denied *mcp.AgentToolDeniedError
				if errors.As(err, &denied) {
					return deny(denied.Permission, denied.Error())
				}
				// A failing server is a tool result, never a loop failure: the model can read the reason
				// and try something else, and the run continues.
				return protocol.ToolResult{Content: mcpErrorContent(ctx, binding, err)}, nil
			}
			return s.mcpResult(ctx, binding, result), nil
		})
	}
}
