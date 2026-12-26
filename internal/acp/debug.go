package acp

import (
	"context"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// A veto survives configuration changes. A permission cannot be resurrected
// after a trust downgrade, a mode downgrade or an explicit feature disable.
func (b *binding) clearDebugRequest() {
	if b.debug != nil && *b.debug {
		b.debug = nil
	}
}

// A downgrade or close retires binding-owned grants and running adapters.
func (b *binding) revokeDebug(ctx context.Context) error {
	if !b.debugGranted {
		return nil
	}
	if err := b.ws.engine.ApplyDebugBinding(ctx, b.id, nil, nil); err != nil {
		return err
	}
	b.debugGranted = false
	return nil
}

func (b *binding) applyDebug(ctx context.Context, e *lcx.Engine, eff config.Effective) error {
	if b.selection.mode != config.PolicyFull || !lcx.ConfiguredDebugGrant(eff, true).Enabled {
		return b.revokeDebug(ctx)
	}
	if eff.Features.DAP == "on-demand" && b.debug == nil {
		return b.revokeDebug(ctx)
	}
	if eff.Features.DAP == "auto" && config.Enabled(b.debug, true) && !debugAdapterAvailable(e.DebugAdapters()) {
		return b.revokeDebug(ctx)
	}
	if err := e.ApplyDebugBinding(ctx, b.id, &eff, b.debug); err != nil {
		return err
	}
	// Include a possible describe grant acquired later during this turn.
	b.debugGranted = config.Enabled(b.debug, true)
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
