package acp

import (
	"context"
	"reflect"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

var harnessUnavailable = &rpcError{-32004, "External agent or model unavailable; check workspace trust, ACP settings and the installed agent"}

func exposesHarness(eff config.Effective, id string) bool {
	if !eff.ExposesHarnesses() {
		return false
	}
	_, ok := eff.HarnessRegistry()[id]
	return ok
}

func harnessEnabled(b *binding) bool {
	cfg, err := config.Load(b.ws.cwd)
	return err == nil && exposesHarness(cfg.Effective(), b.selection.external.id)
}

func workspacePickers(cwd string) []harnessPicker {
	cfg, err := config.Load(cwd)
	if err != nil {
		return nil
	}
	eff := cfg.Effective()
	if !eff.ExposesHarnesses() {
		return nil
	}
	return harnessPickers(lcx.CachedHarnessCatalog(eff))
}

func (s *server) setOption(ctx context.Context, b *binding, key, value string) *rpcError {
	c := &b.selection
	previous := c.peers
	if c.pinned != "lcx" && (len(previous) != 0 || c.external.id != "" || key == "model" && c.lookup(config.ModelRef(value)) == nil) {
		c.replacePeers(workspacePickers(b.ws.cwd))
	}
	if err := c.set(key, value); err != nil {
		if !reflect.DeepEqual(previous, c.peers) {
			s.notifyOptions(ctx, b)
		}
		return invalid(err.Error())
	}
	return nil
}

type catalogRefresh struct {
	ws              *workspace
	global, project string
	entries         []lcx.HarnessCatalogEntry
}

// One batch per workspace, started only after the bind response. A second
// binding joins the in-flight refresh. The worker never reads the session map,
// holds the workspace mutex during a probe, or writes to the connection.
func (s *server) warmCatalog(parent context.Context, w *workspace) {
	if w.stopWarm != nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	w.stopWarm = cancel
	s.warmers.Go(func() {
		batch := catalogRefresh{ws: w}
		if e, problem := w.openEngine(ctx, s.factory, false); problem == nil {
			// Opening storage can take time. Recheck the opt-out before launching.
			if cfg, err := config.Load(w.cwd); err == nil && cfg.Effective().ExposesHarnesses() {
				batch.global, batch.project = cfg.Global().Digest, cfg.Workspace().Digest
				batch.entries, _ = e.HarnessCatalog(ctx, "stale")
			}
		}
		select {
		case s.catalogReady <- batch:
		case <-ctx.Done():
		}
	})
}

// Use the actual probe result, including failed refreshes. A queued completion
// cannot resurrect a removed entry or expose a new configuration's old data.
// Active turns own their picker until finishTurn re-reads the latest cache.
func (s *server) catalogChanged(ctx context.Context, batch catalogRefresh) {
	w := batch.ws
	w.stopWarm()
	w.stopWarm = nil
	var peers []harnessPicker
	if cfg, err := config.Load(w.cwd); err == nil {
		eff := cfg.Effective()
		if eff.ExposesHarnesses() {
			if cfg.Global().Digest != batch.global || cfg.Workspace().Digest != batch.project {
				batch.entries = lcx.CachedHarnessCatalog(eff)
			}
			peers = harnessPickers(batch.entries)
		}
	}
	for _, b := range s.sessions {
		if b.ws != w {
			continue
		}
		b.mu.Lock()
		t := b.active
		if t != nil {
			t.pendingCatalog = true
		}
		b.mu.Unlock()
		if t == nil {
			s.refreshPicker(ctx, b, peers)
		}
	}
}

func (s *server) refreshPicker(ctx context.Context, b *binding, peers []harnessPicker) {
	if b.selection.pinned == "lcx" {
		return
	}
	if b.draft == nil && b.ws.engine.HostSessionAccess(ctx, b.id) != nil {
		return
	}
	previous := b.selection.peers
	b.selection.replacePeers(peers)
	if !reflect.DeepEqual(previous, b.selection.peers) {
		s.notifyOptions(ctx, b)
	}
}
