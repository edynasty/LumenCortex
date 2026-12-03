package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/pluginapi"
)

type noopTogglePlugin struct {
	id string
}

func (p *noopTogglePlugin) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{ID: p.id, Name: p.id, Version: "1.0.0", APIVersion: pluginapi.APIVersion}
}
func (p *noopTogglePlugin) Start(context.Context, pluginapi.Host) error { return nil }
func (p *noopTogglePlugin) Stop(context.Context) error                  { return nil }

type countingHungImportPlugin struct {
	id      string
	calls   atomic.Int32
	release chan struct{}
}

func (p *countingHungImportPlugin) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{ID: p.id, Name: p.id, Version: "1.0.0", APIVersion: pluginapi.APIVersion, Capabilities: []string{pluginapi.CapabilitySessionImport}}
}
func (p *countingHungImportPlugin) Start(context.Context, pluginapi.Host) error { return nil }
func (p *countingHungImportPlugin) Stop(context.Context) error                  { return nil }
func (p *countingHungImportPlugin) ImportSource() pluginapi.ImportSourceInfo {
	return pluginapi.ImportSourceInfo{ID: p.id, Name: p.id, Converter: 1}
}
func (p *countingHungImportPlugin) ListSessions(context.Context, pluginapi.ImportListRequest) ([]pluginapi.ImportSourceSession, error) {
	p.calls.Add(1)
	<-p.release
	return nil, nil
}
func (p *countingHungImportPlugin) LoadSession(context.Context, pluginapi.ImportLoadRequest) (*pluginapi.ImportBundle, error) {
	p.calls.Add(1)
	<-p.release
	return nil, nil
}

// TestOpusF05PluginSetEnabledCoordinatesWithCASNoLostUpdate verifies Opus F05:
// Legacy PluginRegistry.SetEnabled holds the shared advisory file lock and merges onto fresh disk
// state so concurrent Daemon SavePluginStateCAS updates to another plugin are never lost.
func TestOpusF05PluginSetEnabledCoordinatesWithCASNoLostUpdate(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "plugins.json")
	bus := newEventBus()
	defer bus.close()
	reg := newPluginRegistry(bus, newHookDispatcher(bus), statePath)
	if err := reg.Register(&noopTogglePlugin{id: "alpha-plug"}, false); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(&noopTogglePlugin{id: "beta-plug"}, false); err != nil {
		t.Fatal(err)
	}

	// Step 1: Seed initial state via Daemon CAS (disable beta-plug) AFTER reg was initialized with empty r.disabled!
	doc0, err := ReadPluginStateDocument(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := SavePluginStateCAS(statePath, "beta-plug", false, doc0.Digest); err != nil {
		t.Fatalf("SavePluginStateCAS beta-plug: %v", err)
	}

	// Step 2: Legacy SetEnabled disables alpha-plug — MUST preserve beta-plug disabled on disk (no lost update!).
	if err := reg.SetEnabled(context.Background(), "alpha-plug", false); err != nil {
		t.Fatalf("SetEnabled alpha-plug: %v", err)
	}
	doc1, err := ReadPluginStateDocument(statePath)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, id := range doc1.Disabled {
		got[id] = true
	}
	if !got["alpha-plug"] || !got["beta-plug"] {
		t.Fatalf("lost update on plugins.json: disabled=%v, want both alpha-plug and beta-plug", doc1.Disabled)
	}

	// Step 3: Concurrent SetEnabled + CAS loop under -race (zero deadlock, valid JSON).
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 8; i++ {
			_ = reg.SetEnabled(context.Background(), "alpha-plug", i%2 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 8; i++ {
			d, derr := ReadPluginStateDocument(statePath)
			if derr == nil {
				_, _, _ = SavePluginStateCAS(statePath, "beta-plug", i%2 == 0, d.Digest)
			}
		}
	}()
	wg.Wait()
	if _, err := ReadPluginStateDocument(statePath); err != nil {
		t.Fatalf("plugins.json corrupted after concurrent writers: %v", err)
	}
}

// TestOpusO06FailedHungPluginFailsFastWithoutSpawningMoreGoroutines verifies Opus O06:
// Once an uncooperative plugin hangs and times out once (transitioning to PluginFailed), subsequent
// callBounded invocations fail fast without spawning additional goroutines (bounding leaked
// uncooperative goroutines to <= 1 per hung plugin until HP-P4 process isolation).
func TestOpusO06FailedHungPluginFailsFastWithoutSpawningMoreGoroutines(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	hung := &countingHungImportPlugin{id: "o06-hung", release: release}
	bus := newEventBus()
	defer bus.close()
	reg := newPluginRegistry(bus, newHookDispatcher(bus), filepath.Join(t.TempDir(), "plugins.json"))
	reg.lifecycleTimeout = 40 * time.Millisecond
	if err := reg.Register(hung, false); err != nil {
		t.Fatal(err)
	}
	reg.StartAll(context.Background())

	// 1st call hangs -> hits bounded deadline, transitions plugin to PluginFailed.
	err1 := reg.callBounded(context.Background(), hung.id, "list_sessions", func(ctx context.Context) error {
		_, err := hung.ListSessions(ctx, pluginapi.ImportListRequest{})
		return err
	})
	if !errors.Is(err1, context.DeadlineExceeded) {
		t.Fatalf("1st hung call err = %v, want DeadlineExceeded", err1)
	}
	if hung.calls.Load() != 1 {
		t.Fatalf("calls after 1st timeout = %d, want 1", hung.calls.Load())
	}

	// 2nd and 3rd calls MUST fail fast immediately WITHOUT invoking the plugin or spawning new goroutines!
	for i := 2; i <= 3; i++ {
		start := time.Now()
		errN := reg.callBounded(context.Background(), hung.id, "list_sessions", func(ctx context.Context) error {
			_, err := hung.ListSessions(ctx, pluginapi.ImportListRequest{})
			return err
		})
		if errN == nil || !strings.Contains(errN.Error(), "already failed") {
			t.Fatalf("call %d err = %v, want fail-fast 'already failed'", i, errN)
		}
		if time.Since(start) >= reg.lifecycleTimeout {
			t.Fatalf("call %d took %s, expected immediate fail-fast", i, time.Since(start))
		}
	}
	if hung.calls.Load() != 1 {
		t.Fatalf("total plugin invocations = %d, want strictly 1 (no extra hung goroutines spawned)", hung.calls.Load())
	}
}
