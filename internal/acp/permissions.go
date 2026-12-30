package acp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type literal struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func clientServers(cwd string, servers []json.RawMessage, diagnostics io.Writer) ([]mcp.Config, *rpcError) {
	var configs []mcp.Config
	for _, raw := range servers {
		// Only decode the discriminator first: unknown future transports may use
		// an entirely different representation for headers, args or credentials.
		var server struct{ Name, Type string }
		if json.Unmarshal(raw, &server) != nil {
			return nil, invalid("Invalid MCP server")
		}
		cfg := mcp.Config{ID: server.Name, ProtocolMode: mcp.ModeLegacy}
		switch server.Type {
		case "", "stdio":
			var local struct {
				Command string
				Args    []string
				Env     []literal
			}
			if json.Unmarshal(raw, &local) != nil {
				return nil, invalid("Invalid stdio MCP server")
			}
			cfg.Command, cfg.Args = local.Command, local.Args
			// LookPath happens before cmd.Dir. Leave bare PATH names unchanged.
			if cfg.Command != "" && !filepath.IsAbs(cfg.Command) && filepath.Base(cfg.Command) != cfg.Command {
				cfg.Command = filepath.Join(cwd, cfg.Command)
			}
			cfg.Env = make(map[string]string, len(local.Env))
			for _, env := range local.Env {
				if _, ok := cfg.Env[env.Name]; ok || env.Name == "" || strings.ContainsAny(env.Name, "=\x00") {
					return nil, invalid("Invalid or duplicate MCP environment name")
				}
				cfg.Env[env.Name] = env.Value
			}
		case "http", "sse":
			var remote struct {
				URL     string
				Headers []literal
			}
			if json.Unmarshal(raw, &remote) != nil {
				return nil, invalid("Invalid remote MCP server")
			}
			cfg.Transport = mcp.TransportHTTP
			if server.Type == "sse" {
				cfg.Transport = mcp.TransportSSE
			}
			cfg.URL = remote.URL
			cfg.Headers = make(map[string]string, len(remote.Headers))
			for _, header := range remote.Headers {
				key := http.CanonicalHeaderKey(header.Name)
				if _, ok := cfg.Headers[key]; ok {
					return nil, invalid("Duplicate MCP header")
				}
				cfg.Headers[key] = header.Value
			}
		default:
			fmt.Fprintf(diagnostics, "lcx: skipping unknown MCP server name=%.64q type=%.64q\n", diag.MaskSecrets(server.Name), diag.MaskSecrets(server.Type))
			continue
		}
		configs = append(configs, cfg)
		if len(configs) > mcp.MaxServers {
			return nil, invalid("Too many MCP servers")
		}
	}
	if err := mcp.ValidateClientServers(configs); err != nil {
		return nil, invalid(err.Error())
	}
	return configs, nil
}

// Missing, unsupported, cancelled and malformed replies never confer authority.
func (c *connection) permission(ctx context.Context, id string, call map[string]any, once, always string) string {
	raw := c.request(ctx, "session/request_permission", map[string]any{
		"sessionId": id, "toolCall": call,
		"options": []map[string]string{
			{"kind": "allow_once", "optionId": "allow-once", "name": once},
			{"kind": "allow_always", "optionId": "allow-always", "name": always},
			{"kind": "reject_once", "optionId": "reject-once", "name": "Reject"},
		},
	})
	return permissionSelection(ctx, raw)
}

func permissionSelection(ctx context.Context, raw json.RawMessage) string {
	var response struct {
		Outcome struct {
			Outcome string `json:"outcome"`
			ID      string `json:"optionId"`
		} `json:"outcome"`
	}
	if ctx.Err() == nil && json.Unmarshal(raw, &response) == nil && response.Outcome.Outcome == "selected" {
		return response.Outcome.ID
	}
	return ""
}

// Forward exactly this peer's offered options. Its opaque IDs are scoped to
// the outstanding RPC; no native command or MCP approval is consulted or set.
func (s *server) harnessApproval(b *binding, e *lcx.Engine) func(context.Context, lcx.HarnessPermission) string {
	allowed := func(ctx context.Context) bool {
		return ctx.Err() == nil && e.HostSessionAccess(ctx, b.id) == nil && harnessEnabled(b)
	}
	return func(ctx context.Context, p lcx.HarnessPermission) string {
		if !allowed(ctx) {
			return ""
		}
		call := map[string]any{"toolCallId": cmp.Or(p.ToolCallID, p.ID), "kind": "other", "title": p.Title, "status": "pending"}
		raw := s.request(ctx, "session/request_permission", map[string]any{"sessionId": b.id, "toolCall": call, "options": p.Options})
		choice := permissionSelection(ctx, raw)
		if choice == "" || !allowed(ctx) {
			return ""
		}
		for _, option := range p.Options {
			if option.OptionID == choice {
				return choice
			}
		}
		return ""
	}
}

// Never start a client command on a probe, echo its credentials, or persist
// approval. A fresh binding (including load/resume) starts without grants.
func (c *server) approvedServers(ctx context.Context, b *binding, e *lcx.Engine) []mcp.Config {
	mode := b.selection.mode
	if mode != config.PolicyFull && mode != config.PolicyWorkspace {
		return nil
	}
	// Don't ask to start a server whose ID the engine already owns. The
	// runtime checks again at discovery, assembly and call time.
	configured := mcp.ReservedServerIDs(e.MCPConfigs())
	var approved []mcp.Config
	for _, cfg := range b.servers {
		if ctx.Err() != nil {
			break
		}
		if configured[cfg.ID] {
			fmt.Fprintln(c.diagnostics, "lcx: skipping client MCP server: ID reserved by engine configuration")
			continue
		}
		if diag.MaskSecrets(cfg.ID) != cfg.ID || diag.MaskSecrets(cfg.Command) != cfg.Command {
			continue // Never expose a secret-shaped tool prefix or disguised executable.
		}
		// Full access is authority for this turn, not a grant that survives
		// a switch to workspace mode. Tool calls still obey the run policy.
		if mode == config.PolicyWorkspace && !b.approved[cfg.ID] {
			input := map[string]any{"command": cfg.Command}
			if cfg.URL != "" {
				u, err := url.Parse(cfg.URL)
				if err != nil || diag.MaskSecrets(u.Host) != u.Host {
					continue
				}
				input = map[string]any{"origin": u.Scheme + "://" + u.Host}
			}
			call := map[string]any{"toolCallId": "mcp-start-" + cfg.ID, "kind": "execute", "title": "Start client MCP server: " + cfg.ID, "status": "pending", "rawInput": input}
			switch c.permission(ctx, b.id, call, "Allow for this turn", "Allow this server for this session") {
			case "allow-always":
				if b.approved == nil {
					b.approved = make(map[string]bool)
				}
				b.approved[cfg.ID] = true
			case "allow-once":
			default:
				continue
			}
		}
		approved = append(approved, cfg)
	}
	return approved
}

// Called only at the effective dispatch boundary, with the arguments that
// would run (after tool guards). Never persist or pass the grant to a child.
func (s *server) executionApproval(b *binding, e *lcx.Engine) func(context.Context, string, map[string]any) bool {
	return func(ctx context.Context, name string, args map[string]any) bool {
		if ctx.Err() != nil || e.HostSessionAccess(ctx, b.id) != nil {
			return false
		}
		if b.execAlways {
			return true
		}
		// An approval bypasses the event journal's projection. Don't disclose
		// secrets or request consent for a different (masked/truncated) action.
		raw, err := json.Marshal(args)
		if err != nil || !bytes.Equal(raw, diag.EventPayload(raw)) {
			return false
		}
		call := toolCall(b.ws.cwd, protocol.ToolCallID(ctx), name, args)
		delete(call, "sessionUpdate")
		call["status"] = "pending"
		call["kind"] = "execute"
		if command, ok := args["command"].(string); ok {
			call["title"] = "Run: " + command
		}
		switch s.permission(ctx, b.id, call, "Allow this command", "Allow commands for this session") {
		case "allow-always":
			b.execAlways = true
		case "allow-once":
		default:
			return false
		}
		return ctx.Err() == nil && e.HostSessionAccess(ctx, b.id) == nil
	}
}
