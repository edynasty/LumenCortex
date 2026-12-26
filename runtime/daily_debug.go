package runtime

import (
	"os"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/config"
)

func debugModeAllowed(eff *config.Effective, requested bool) bool {
	return eff.Trusted && (eff.Features.DAP == "always" || (requested && (eff.Features.DAP == "on-demand" || eff.Features.DAP == "auto")))
}

// ConfiguredDebug prepares CLI and ACP adapter discovery, not a session grant.
// Probes run host commands at Open, so even discovery requires workspace trust.
func ConfiguredDebug(eff config.Effective) *DebugOptions {
	if !debugModeAllowed(&eff, true) {
		return nil
	}
	dap := &eff.DAP
	execution := eff.Execution
	opts := &DebugOptions{
		execution:       &execution,
		Discover:        config.Enabled(dap.Discover, true),
		MaxSessions:     dap.MaxSessions,
		LifetimeSeconds: dap.LifetimeSeconds,
		Adapters:        make([]DebugAdapter, len(dap.Adapters)),
	}
	if path, ok := os.LookupEnv("LCX_EVAL_BUBBLEWRAP"); ok {
		opts.Sandbox.BubblewrapPath = strings.TrimSpace(path)
	}
	if value, ok := os.LookupEnv("LCX_EVAL_REQUIRE_CALLER_ISOLATION"); ok {
		opts.Sandbox.RequireCallerIsolation, _ = strconv.ParseBool(strings.TrimSpace(value))
	}
	for i, a := range dap.Adapters {
		opts.Adapters[i] = DebugAdapter{
			ID: a.ID, Language: a.Language, Command: a.Command, Args: a.Args,
			ReadPaths: a.ReadPaths, Launch: a.Launch, Loopback: a.Loopback,
			Transport: a.Transport, Attach: a.Attach, AttachPIDField: a.AttachPIDField,
			MCPServer: a.MCPServer,
		}
	}
	return opts
}

// ConfiguredDebugGrant resolves the session's initial grant or an explicit
// request to enable debugging. Revoke with DebugGrant{}, even in always mode.
func ConfiguredDebugGrant(eff config.Effective, requested bool) DebugGrant {
	if !debugModeAllowed(&eff, requested) {
		return DebugGrant{}
	}
	return DebugGrant{Enabled: true, AllowAttach: eff.DAP.AllowAttach, AllowEvaluate: config.Enabled(eff.DAP.AllowEvaluate, eff.Trusted)}
}
