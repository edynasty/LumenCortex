package evalruntime

import (
	"context"

	"github.com/edynasty/LumenCortex/evalapi"
)

// GuardedExecutor is implemented only by hosts which can check the worker
// generation and revalidate authority inside the execution queue.
type GuardedExecutor interface {
	ExecuteGuarded(context.Context, evalapi.Request, uint64, func(context.Context) error) (evalapi.Result, error)
}

var _ GuardedExecutor = (*Manager)(nil)

// ConfiguredRuntimes lists locally resolvable built-ins without initializing a
// manager. There is no interpreter, sandbox, capability or version probe here;
// Create remains authoritative about whether a worker can actually start.
func ConfiguredRuntimes(python, javascript string) []evalapi.Manifest {
	var runtimes []evalapi.Manifest
	add := func(id, configured string, defaults ...string) {
		exe, _ := resolveExecutable(configured, defaults...)
		if exe == "" {
			return
		}
		if _, err := trustedExecutable(exe); err == nil {
			runtimes = append(runtimes, evalapi.Manifest{ID: id, Language: id, Version: builtinManifestVersion})
		}
	}
	add("javascript", javascript, "node", "nodejs")
	add("python", python, "python3")
	return runtimes
}
