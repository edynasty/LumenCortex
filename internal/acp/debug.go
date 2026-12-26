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
	if err := b.ws.engine.SetDebugGrant(ctx, b.id, lcx.DebugGrant{}); err != nil {
		return err
	}
	b.debugGranted = false
	return nil
}

func (b *binding) applyDebug(ctx context.Context, e *lcx.Engine, eff config.Effective) error {
	grant := lcx.ConfiguredDebugGrant(eff, config.Enabled(b.debug, false))
	if !grant.Enabled || b.selection.mode != "full" || !config.Enabled(b.debug, true) {
		return b.revokeDebug(ctx)
	}
	if err := e.SetDebugGrant(ctx, b.id, grant); err != nil {
		return err
	}
	b.debugGranted = true
	return nil
}
