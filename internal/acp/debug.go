package acp

import (
	"context"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The Engine is shared, but grants are owned by a single binding. A downgrade
// or rebind must retire the previous grant, including its running adapters.
func (b *binding) revokeDebug(ctx context.Context) error {
	if !b.debugGranted {
		return nil
	}
	if err := b.ws.engine.ReleaseDebugGrant(ctx, b.id); err != nil {
		return err
	}
	b.debugGranted = false
	return nil
}

func (b *binding) applyDebug(ctx context.Context, e *lcx.Engine, eff config.Effective) error {
	if b.selection.mode != config.PolicyFull || !lcx.ConfiguredDebugGrant(eff, true).Enabled {
		return b.revokeDebug(ctx)
	}
	auto := eff.Features.DAP == "auto"
	if auto && !debugAdapterAvailable(e.DebugAdapters()) {
		return b.revokeDebug(ctx)
	}
	if !config.Enabled(b.debug, true) {
		// Record a veto even when /debug off preceded the very first turn:
		// a missing grant is otherwise eligible for automatic activation.
		if err := e.SetDebugGrant(ctx, b.id, lcx.DebugGrant{}); err != nil {
			return err
		}
		b.debugGranted = false
		return nil
	}
	if auto && b.debug == nil {
		// The binding owns any subsequent describe grant. Do not grant on
		// discovery, or overwrite an existing grant on the next turn.
		b.debugGranted = true
		return nil
	}
	grant := lcx.ConfiguredDebugGrant(eff, config.Enabled(b.debug, false))
	if !grant.Enabled {
		return b.revokeDebug(ctx)
	}
	if err := e.SetDebugGrant(ctx, b.id, grant); err != nil {
		return err
	}
	b.debugGranted = true
	return nil
}

func debugAdapterAvailable(adapters []lcx.DebugAdapter) bool {
	for _, adapter := range adapters {
		if adapter.Available {
			return true
		}
	}
	return false
}
