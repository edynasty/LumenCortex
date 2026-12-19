package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// This file is the Desktop adapter over Core's plugin platform and session import (ADR-0012). Core
// owns everything that matters: plugins declare import sources, read another runtime's session
// files, convert their visible history, derive the native session ids, write the whole tree in one
// transaction and record the provenance. Desktop only forwards the calls, always against the
// source's default directory (Root ""): the UI never chooses a source directory. A preview writes
// nothing, and an import of a session imported before returns AlreadyImported without writing.

// ImportSource is one running session import source.
type ImportSource = lcx.ImportSource

// ImportSessionSummary is one top-level session of a source as the import dialog lists it.
type ImportSessionSummary = lcx.ImportSessionSummary

// ImportPreview is what importing one session would write.
type ImportPreview = lcx.ImportPreview

// ImportResult reports an import; AlreadyImported means nothing was written.
type ImportResult = lcx.ImportResult

// ImportStats counts what a conversion copied, changed and left out.
type ImportStats = lcx.ImportStats

// ImportWarning is one preview finding: a stable code and Core's English explanation.
type ImportWarning = lcx.ImportWarning

// ImportRef is the native session a source session was imported into.
type ImportRef = lcx.ImportRef

// ImportChildPreview is one subagent session imported with its parent.
type ImportChildPreview = lcx.ImportChildPreview

// ImportListOptions selects the sessions to list. Root "" is the source's default directory; All
// lists every workspace instead of this one; Query filters by title, id or directory; Limit
// defaults to 100.
type ImportListOptions = lcx.ImportListOptions

// PluginCatalog is the Host's redacted plugin catalog (plugins.catalog.inspect, DT04-CR-04): every
// registered plugin from one registry read. It names no file: StatePath is the symbolic location of
// the global enablement document, absent when none is configured, and StateError is a closed code
// (PLUGIN_STATE_UNREADABLE) that the page localizes, never a filesystem error.
type PluginCatalog struct {
	// APIVersion is the plugin API version (the Host's pluginApiVersion), not a Host minor.
	APIVersion    int                  `json:"apiVersion"`
	Plugins       []PluginInfo         `json:"plugins"`
	StateReadable bool                 `json:"stateReadable"`
	StatePath     *PluginStateLocation `json:"statePath,omitempty"`
	StateError    string               `json:"stateError,omitempty"`
}

// PluginInfo is one plugin as the Settings pane shows it. Error is the closed code
// PLUGIN_FAILURE_RECORDED, LastFailureAt an RFC 3339 instant, and ImportSource only the registered
// {id, name, converter}: never the source's default directory.
type PluginInfo = hostapi.WP8PluginCatalogRow

// PluginManifest is a plugin's declared identity and capabilities.
type PluginManifest = hostapi.WP8PluginManifest

// PluginImportSource is the session import source a plugin registered, without its directory.
type PluginImportSource = hostapi.WP8PluginImportSource

// PluginStateLocation names where plugin enablement lives by kind ("global_plugins_file").
type PluginStateLocation = hostapi.WP8SymbolicLocation

// ImportSources lists the session import sources whose plugin is running. A disabled or failed
// plugin has no source, so it does not appear here.
func (r *Runtime) ImportSources(ctx context.Context) ([]ImportSource, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	return engine.ImportSources(), nil
}

// ListImportSessions lists a source's sessions for the import dialog. Without All it returns only
// sessions that ran in the open workspace or below it; a missing source directory is an empty list,
// not an error.
func (r *Runtime) ListImportSessions(ctx context.Context, source string, opts ImportListOptions) ([]ImportSessionSummary, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	return engine.ListImportSessions(ctx, source, opts)
}

// PreviewImport reads one session of a source and reports what an import would write. It writes
// nothing.
func (r *Runtime) PreviewImport(ctx context.Context, source, root, path string) (ImportPreview, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return ImportPreview{}, err
	}
	return engine.PreviewImport(ctx, source, root, path)
}

// ImportSession imports one session of a source and its subagent sessions into the open workspace.
func (r *Runtime) ImportSession(ctx context.Context, source, root, path string) (ImportResult, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return ImportResult{}, err
	}
	return engine.ImportSession(ctx, source, root, path)
}

// Plugins reads the registered plugins with their enablement, state and failures through the Host
// (plugins.catalog.inspect). The Host checks both the detail and the base catalog grants; any refusal
// or error is returned as it is, with no read of the Engine, the database or the plugins file.
// Enablement is global: a change applies to every workspace at its next open.
func (r *Runtime) Plugins(ctx context.Context) (PluginCatalog, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return PluginCatalog{}, err
	}
	view, err := h.client.WP8PluginsCatalogInspect(ctx, hostapi.WP8PluginsCatalogInspectRequest{Scope: h.client.Workspace()})
	if err != nil {
		return PluginCatalog{}, err
	}
	plugins := view.Plugins
	if plugins == nil {
		plugins = []PluginInfo{}
	}
	for i := range plugins {
		if plugins[i].Manifest.Capabilities == nil {
			plugins[i].Manifest.Capabilities = []string{}
		}
	}
	return PluginCatalog{
		APIVersion: view.PluginAPIVersion, Plugins: plugins, StateReadable: view.StateReadable,
		StatePath: view.StatePath, StateError: view.StateError,
	}, nil
}

// SetPluginEnabled records a plugin's enablement and applies it to the open Engine now.
func (r *Runtime) SetPluginEnabled(ctx context.Context, id string, enabled bool) error {
	engine, err := r.currentEngine()
	if err != nil {
		return err
	}
	return engine.SetPluginEnabled(ctx, id, enabled)
}
