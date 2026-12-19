// Package commandeffect tracks irreversible effects across a single Host command.
package commandeffect

import (
	"context"
	"sync/atomic"
)

type key struct{}

// Track binds a monotonic bit, not the caller's authority or any result data.
// Nested operations (including terminal recording without cancellation) share it.
func Track(ctx context.Context) (context.Context, *atomic.Bool) {
	started := new(atomic.Bool)
	return context.WithValue(ctx, key{}, started), started
}

// Mark runs at the point after which an error can no longer prove refusal.
// It is safe under kernel locks and inert for non-Host callers.
func Mark(ctx context.Context) {
	if started, ok := ctx.Value(key{}).(*atomic.Bool); ok {
		started.Store(true)
	}
}
