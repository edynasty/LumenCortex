package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
)

// activeEvalKernels never initializes the optional eval host. In particular,
// inventory must not run discovery, dial a broker, or wake an idle worker.
func (e *Engine) activeEvalKernels(ctx context.Context) (int, error) {
	e.evalMu.Lock()
	host := e.evalManager
	e.evalMu.Unlock()
	if host == nil {
		return 0, nil
	}
	if local, ok := host.(*evalruntime.Manager); ok {
		return local.ActiveKernelCount(), nil
	}
	// The UID broker exposes only per-owner listings. Include idle owners,
	// ignore read shares, and never use the local process census for these.
	ctx, cancel := context.WithTimeout(ctx, shutdownBound)
	defer cancel()
	owners, err := e.store.InventorySessionIDs(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, owner := range owners {
		kernels, err := host.Sessions(ctx, owner)
		if err != nil {
			return count, err
		}
		for _, k := range kernels {
			if k.OwnerID != owner {
				continue
			}
			switch k.State {
			case evalapi.StateStarting, evalapi.StateResetting, evalapi.StateCancelling, evalapi.StateStopping:
				// The worker may still be present during these transitions.
				count++
			default:
				if k.Alive() {
					count++
				}
			}
		}
	}
	return count, nil
}
