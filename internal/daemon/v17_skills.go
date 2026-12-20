package daemon

import (
	"context"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
)

// Global skills use a live, caller-authorized engine to reach the profile,
// but deduplicate only in global_receipts.db, just like global configuration.
func (d *Daemon) handleGlobalSkill(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	return d.runP4Global(ctx, client, req, func(effect *GlobalEffect) (any, error) {
		d.coordMu.Lock()
		defer d.coordMu.Unlock()
		c := ctx.Value(p4GlobalKey{}).(*host.P4Coordinator)
		out, committed, err := c.ExecuteGlobalSkill(ctx)
		if committed {
			effect.MarkCommitted()
			if err == nil {
				err = d.checkPostEffectHook(c.Method())
			}
		}
		return out, err
	})
}
