package mcp

import (
	"context"
	"errors"
)

// A client registry has no config file, trust callback or shared lifetime. Its
// owner approves the processes for one run and closes it after RunAgent joins.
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
		if cfg.transport() != TransportStdio || cfg.ProtocolMode != ModeLegacy || ValidateConfig(cfg) != nil {
			return errors.New("invalid stdio MCP server")
		}
	}
	return nil
}

func WithClientServers(ctx context.Context, workspace, session string, configs []Config) (context.Context, *Registry, error) {
	if err := ValidateClientServers(configs); err != nil {
		return ctx, nil, err
	}
	r, err := newRegistry(workspace, "", "")
	if err != nil {
		return ctx, nil, err
	}
	for _, cfg := range configs {
		r.globalConfigs[cfg.ID] = cfg
	}
	r.initConfigLifetimesLocked()
	return context.WithValue(ctx, clientKey{workspace, session}, r), r, nil
}
