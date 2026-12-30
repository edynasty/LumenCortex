package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/acpclient"
)

// HarnessCatalogEntry is a selector projection, not a session, launch request
// or grant. Only the peer's original IDs may be sent back as settings.
type HarnessCatalogEntry struct {
	Harness       string          `json:"harness"`
	Label         string          `json:"label"`
	Status        string          `json:"status"`
	Version       string          `json:"version,omitempty"`
	UpdatedAt     string          `json:"updatedAt,omitempty"`
	ConfigOptions []HarnessOption `json:"configOptions,omitempty"`
}

const (
	maxHarnessProbes = 4
	catalogTTL       = 15 * time.Minute
	maxSnapshotBytes = 4<<20 + 4096 // peer's catalog budget plus the envelope
)

// Keep this outside every checkout (including legacy workspace-local state).
// Capture the file identity *before* opening the peer. A binary replaced in
// flight can only publish to its old key, never to its replacement's cache.
func catalogPath(workspace string, launch acpclient.Launch) string {
	if workspace != "" {
		canonical, err := CanonicalWorkspacePath(workspace)
		if err != nil {
			return ""
		}
		workspace = canonical
	}
	root, err := stateRoot()
	if err != nil || launch.Path == "" {
		return ""
	}
	identity, err := dispatchExecutableID(launch.Path)
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(root), "harness-catalog", WorkspaceIDForCanonical(workspace), launch.CatalogKey(identity)+".json")
}

func readCatalogEntry(path string, launch acpclient.Launch, entry *HarnessCatalogEntry) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSnapshotBytes {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSnapshotBytes+1))
	var cached HarnessCatalogEntry
	if err != nil || len(data) > maxSnapshotBytes || json.Unmarshal(data, &cached) != nil || cached.Harness != entry.Harness {
		return
	}
	stamp, err := time.Parse(time.RFC3339Nano, cached.UpdatedAt)
	if err != nil || stamp.After(time.Now()) {
		return
	}
	switch cached.Status {
	case "ready":
		entry.Version, entry.ConfigOptions = launch.Selectors(cached.Version, cached.ConfigOptions)
	case "auth_required", "setup_required", "protocol_error", "refusal", "output_limit", "missing":
		// A failed discovery supersedes the old model list, never a grant.
	default:
		return
	}
	entry.Status, entry.UpdatedAt = cached.Status, stamp.UTC().Format(time.RFC3339Nano)
}

// Writes are best-effort: losing a disposable cache must not fail a confirmed
// turn or cause a client to retry a prompt. The live result remains usable.
func publishHarnessCatalog(ctx context.Context, path string, launch acpclient.Launch, info acpclient.Info) HarnessCatalogEntry {
	entry := HarnessCatalogEntry{Harness: launch.Harness, Status: "ready", UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	entry.Version, entry.ConfigOptions = launch.Selectors(info.Version, info.ConfigOptions)
	entry.Label = launch.CatalogLabel()
	writeCatalogEntry(ctx, path, entry)
	return entry
}

func writeCatalogEntry(ctx context.Context, path string, entry HarnessCatalogEntry) {
	if path != "" && ctx.Err() == nil {
		data, err := json.Marshal(entry)
		if err == nil && len(data) <= maxSnapshotBytes && os.MkdirAll(filepath.Dir(path), 0700) == nil {
			_ = writeFileAtomic(ctx, path, data)
		}
	}
}

// CachedHarnessCatalog never opens an Engine, acquires a workspace lock, or
// starts a subprocess. A stale snapshot remains readable during discovery.
func CachedHarnessCatalog(eff config.Effective) []HarnessCatalogEntry {
	if !eff.Trusted || acpclient.Nested() {
		return nil
	}
	registry := eff.HarnessRegistry()
	out := make([]HarnessCatalogEntry, 0, len(registry))
	for _, name := range slices.Sorted(maps.Keys(registry)) {
		spec := registry[name]
		entry := HarnessCatalogEntry{Harness: name, Label: acpclient.RegistryLabel(name, spec), Status: "registered"}
		launch, err := acpclient.CatalogLaunch(eff, name, spec)
		if err != nil {
			entry.Status = harnessStatus(err)
		} else {
			readCatalogEntry(catalogPath(eff.Workspace, launch), launch, &entry)
		}
		out = append(out, entry)
	}
	return out
}

func needsHarnessRefresh(entry HarnessCatalogEntry) bool {
	if entry.UpdatedAt == "" {
		return entry.Status == "registered"
	}
	ttl := catalogTTL
	if entry.Status != "ready" {
		ttl = time.Minute // don't repeat failed launches on every picker open
	}
	stamp, err := time.Parse(time.RFC3339Nano, entry.UpdatedAt)
	return err != nil || time.Since(stamp) >= ttl
}

func HarnessCatalogNeedsRefresh(entries []HarnessCatalogEntry) bool {
	return slices.ContainsFunc(entries, needsHarnessRefresh)
}

// HarnessCatalog with an empty refresh is an immediate snapshot read. Hosts
// issue stale/all separately, off the handshake path, and own cancellation.
// Workers use the same per-engine capacity, draft key and timeout as explicit
// probes and dispatch. No worker outlives the calling request.
func (e *Engine) HarnessCatalog(ctx context.Context, refresh string) ([]HarnessCatalogEntry, error) {
	if refresh != "" && refresh != "stale" && refresh != "all" {
		return nil, ErrHostIntentUnsupported
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return nil, err
	}
	eff := cfg.Effective()
	entries := CachedHarnessCatalog(eff)
	if refresh == "" || len(entries) == 0 {
		return entries, ctx.Err()
	}
	jobs := make(chan int, len(entries))
	for i, item := range entries {
		if needsHarnessRefresh(item) || refresh == "all" && item.UpdatedAt != "" {
			jobs <- i
		}
	}
	close(jobs)
	if len(jobs) == 0 {
		return entries, ctx.Err()
	}
	var workers sync.WaitGroup
	for range min(maxHarnessProbes, len(jobs)) {
		workers.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				item := &entries[i]
				view, err := e.probeHarness(ctx, "", item.Harness, nil, item)
				if errors.Is(err, ErrAgentLimitExceeded) {
					continue // another owner is already probing; retain the last good view
				}
				if err != nil || view.Status != "ready" {
					status := view.Status
					if err != nil {
						status = harnessStatus(err)
					}
					if item.Status != status {
						*item = HarnessCatalogEntry{Harness: item.Harness, Label: item.Label, Status: status}
					}
				}
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A delayed probe must not reveal an entry removed while it ran. Reload
	// only the local catalog if either protected document was replaced.
	latest, err := config.Load(e.workspace)
	if err != nil {
		return nil, err
	}
	if latest.Global().Digest != cfg.Global().Digest || latest.Workspace().Digest != cfg.Workspace().Digest {
		return CachedHarnessCatalog(latest.Effective()), ctx.Err()
	}
	return entries, ctx.Err()
}
