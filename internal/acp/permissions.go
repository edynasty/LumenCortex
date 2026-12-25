package acp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/internal/mcp"
)

type clientServer struct {
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"env"`
}

func clientServers(cwd string, servers []clientServer) ([]mcp.Config, *rpcError) {
	if len(servers) > mcp.MaxServers {
		return nil, invalid("Too many MCP servers")
	}
	var configs []mcp.Config
	for _, server := range servers {
		if server.Type != "" && server.Type != "stdio" {
			return nil, invalid("Only stdio MCP servers are supported")
		}
		// LookPath happens before cmd.Dir. Leave bare PATH names unchanged.
		if server.Command != "" && !filepath.IsAbs(server.Command) && filepath.Base(server.Command) != server.Command {
			server.Command = filepath.Join(cwd, server.Command)
		}
		// Standard stdio servers use initialize/initialized, not server/discover.
		cfg := mcp.Config{ID: server.Name, Command: server.Command, Args: server.Args, ProtocolMode: mcp.ModeLegacy, Env: make(map[string]string, len(server.Env))}
		for _, env := range server.Env {
			if _, exists := cfg.Env[env.Name]; exists || env.Name == "" || strings.ContainsAny(env.Name, "=\x00") || strings.Contains(env.Value, "{env:") || strings.ContainsRune(env.Value, 0) {
				return nil, invalid("Invalid MCP environment; supply unique literal values")
			}
			cfg.Env[env.Name] = env.Value
		}
		configs = append(configs, cfg)
	}
	if err := mcp.ValidateClientServers(configs); err != nil {
		return nil, invalid(err.Error())
	}
	return configs, nil
}

// Client commands aren't permission grants. Never start one on a probe, echo
// its environment/arguments (which may carry secrets), or persist approval.
func (c *connection) approvedServers(ctx context.Context, b *binding) []mcp.Config {
	var approved []mcp.Config
	if b.selection.mode != "full" {
		return nil
	}
	for _, cfg := range b.servers {
		if ctx.Err() != nil {
			break
		}
		request := map[string]any{
			"sessionId": b.id,
			"toolCall":  map[string]any{"toolCallId": "mcp-start-" + cfg.ID, "kind": "execute", "title": "Start client MCP server: " + cfg.ID, "status": "pending", "rawInput": map[string]any{"command": cfg.Command}},
			"options": []map[string]string{
				{"kind": "allow_once", "optionId": "allow-once", "name": "Allow for this turn"},
				{"kind": "reject_once", "optionId": "reject-once", "name": "Do not start"},
			},
		}
		raw := c.request(ctx, "session/request_permission", request)
		var permission struct {
			Outcome struct {
				Outcome string `json:"outcome"`
				ID      string `json:"optionId"`
			} `json:"outcome"`
		}
		if json.Unmarshal(raw, &permission) == nil && permission.Outcome.Outcome == "selected" && permission.Outcome.ID == "allow-once" {
			approved = append(approved, cfg)
		}
	}
	return approved
}
