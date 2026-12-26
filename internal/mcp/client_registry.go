package mcp

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
)

// A client registry has no config file, trust callback or shared lifetime. Its
// owner approves the servers for one run and closes it after RunAgent joins.
// Match both keys: inheriting a context must not grant a child these servers.
type clientKey struct{ workspace, session string }

func ClientRegistry(ctx context.Context, workspace, session string) *Registry {
	r, _ := ctx.Value(clientKey{workspace, session}).(*Registry)
	return r
}

// BoundToClient checks the ACP workspace that granted the turn, which can
// differ from the working directory of a session running in a worktree.
func (r *Registry) BoundToClient(ctx context.Context, session string) bool {
	return r != nil && ClientRegistry(ctx, r.workspace, session) == r
}

type engineNames struct {
	ids, aliases map[string]bool
}

// AgentToolsWithClient overlays a turn's approved tools without transferring
// configuration, catalogs or process ownership. Engine IDs win even when cold;
// distinct IDs can share a lossy prefix as long as their full aliases differ.
func (r *Registry) AgentToolsWithClient(workspace string, client *Registry) (tools []AgentTool, shadowed bool, err error) {
	var reserved *engineNames
	if client != nil {
		reserved = &engineNames{ids: make(map[string]bool)}
	}
	if r != nil {
		tools, err = r.agentTools(workspace, reserved)
		if err != nil || (reserved != nil && reserved.aliases == nil) { // closed engine
			return nil, false, err
		}
	}
	if client == nil {
		return tools, false, nil
	}
	guest, err := client.AgentTools(workspace)
	if err != nil {
		return tools, false, err
	}
	for _, tool := range guest {
		if _, taken := reserved.aliases[tool.Name]; taken || reserved.ids[tool.ServerID] {
			shadowed = true
			continue
		}
		tool.FromClient = true
		tools = append(tools, tool)
	}
	return tools, shadowed, nil
}

// Check precedence before startup and again after waiting for a call slot.
// Never hold one registry's locks while consulting the other. The call target
// is fixed at registration; a new conflict can deny it, never redirect it.
func (r *Registry) permitsClient(workspace, id, alias string) bool {
	if r == nil {
		return true
	}
	trusted, clear := r.lockAgentAlias(workspace, "", alias)
	defer r.mu.Unlock()
	cfg, _, exists := r.resolveLocked(id, trusted)
	return !r.closed && clear && (!exists || cfg.Disabled && !cfg.invalid)
}
func ValidateClientServers(configs []Config) error {
	if len(configs) > MaxServers {
		return errors.New("too many MCP servers")
	}
	seen := make(map[string]bool, len(configs))
	for _, cfg := range configs {
		if !serverIDPattern.MatchString(cfg.ID) || seen[cfg.ID] {
			return errors.New("MCP server names must be unique and match [A-Za-z0-9._-]{1,64}")
		}
		seen[cfg.ID] = true
		// Report only the field category: neither endpoint nor client literals
		// may escape into a diagnostic or a permission transcript.
		if cfg.ProtocolMode != ModeLegacy || cfg.Session != nil || len(cfg.Tools) != 0 || ValidateConfig(cfg) != nil {
			return errors.New("invalid client MCP server configuration")
		}
		switch cfg.transport() {
		case TransportStdio:
			if cfg.URL != "" || len(cfg.Headers) != 0 || !clientLiteral(cfg.Command) {
				return errors.New("invalid client MCP command")
			}
			for _, arg := range cfg.Args {
				if !clientLiteral(arg) {
					return errors.New("invalid client MCP argument")
				}
			}
			for key, value := range cfg.Env {
				if key == "" || strings.Contains(key, "=") || !clientLiteral(key) || !clientLiteral(value) {
					return errors.New("invalid client MCP environment")
				}
			}
		case TransportHTTP, TransportSSE:
			// ValidateConfig has already parsed a literal HTTP(S) or unix URL
			// and rejected userinfo. Unix sockets are host configuration only.
			if !clientLiteral(cfg.URL) || cfg.URL != strings.TrimSpace(cfg.URL) || strings.HasPrefix(cfg.URL, "unix://") ||
				cfg.Command != "" || len(cfg.Args) != 0 || len(cfg.Env) != 0 {
				return errors.New("invalid client MCP endpoint")
			}
			for _, value := range cfg.Headers {
				if !clientLiteral(value) {
					return errors.New("client MCP headers must be literal")
				}
			}
		}
	}
	return nil
}

func clientLiteral(value string) bool {
	return !strings.ContainsRune(value, '\x00') && !strings.Contains(value, "{env:") && !strings.Contains(value, "{secret:")
}

func WithClientServers(ctx context.Context, workspace, session string, configs []Config) (context.Context, *Registry, error) {
	if err := ValidateClientServers(configs); err != nil {
		return ctx, nil, err
	}
	r, err := newRegistry(workspace, "", "")
	if err != nil {
		return ctx, nil, err
	}
	// Freeze an empty state directory: even a later SetStateDir must not
	// publish a client catalog or reuse another binding's cached tools.
	r.stateDirFrozen = true
	for _, cfg := range configs {
		// Snapshot all mutable input, so a caller cannot add references or
		// replace the approved command's arguments after validation.
		cfg.clientOwned = true
		cfg.Headers = maps.Clone(cfg.Headers)
		cfg.Env = maps.Clone(cfg.Env)
		cfg.Args = slices.Clone(cfg.Args)
		cfg.Include = slices.Clone(cfg.Include)
		cfg.Tools = nil
		r.globalConfigs[cfg.ID] = cfg
	}
	r.initConfigLifetimesLocked()
	return context.WithValue(ctx, clientKey{workspace, session}, r), r, nil
}
