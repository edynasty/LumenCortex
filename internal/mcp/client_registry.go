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
