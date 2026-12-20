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
// In daemon mode the Host redacts filesystem paths and timestamps; Redacted is true and
// Complete/Omitted carry the bounded list metadata from SessionImportListView.
type ImportSessionSummary struct {
	lcx.ImportSessionSummary
	Redacted bool `json:"redacted,omitempty"`
	Complete bool `json:"complete,omitempty"`
	Omitted  bool `json:"omitted,omitempty"`
}

// ImportPreview is what importing one session would write.
// In daemon mode the Host returns redacted counts, opaque child ids, warning codes and the
// content digest without source excerpts or filesystem paths; Redacted is true.
type ImportPreview struct {
	Source          ImportSessionSummary `json:"source"`
	SessionID       string               `json:"sessionId"`
	Goal            string               `json:"goal"`
	Model           string               `json:"model,omitempty"`
	FirstUser       string               `json:"firstUser,omitempty"`
	LastAssistant   string               `json:"lastAssistant,omitempty"`
	Stats           ImportStats          `json:"stats"`
	OffBranch       int                  `json:"offBranch"`
	Malformed       int                  `json:"malformed"`
	Children        []ImportChildPreview `json:"children,omitempty"`
	ChildrenSkipped int                  `json:"childrenSkipped,omitempty"`
	SHA256          string               `json:"sha256"`
	Warnings        []ImportWarning      `json:"warnings,omitempty"`
	Redacted        bool                 `json:"redacted,omitempty"`
}

// ImportResult reports an import; AlreadyImported means nothing was written.
type ImportResult struct {
	SessionID       string        `json:"sessionId"`
	AlreadyImported bool          `json:"alreadyImported"`
	SourceChanged   bool          `json:"sourceChanged"`
	Sessions        int           `json:"sessions"`
	Preview         ImportPreview `json:"preview"`
}

func importPreviewFromCore(p lcx.ImportPreview) ImportPreview {
	return ImportPreview{
		Source:          ImportSessionSummary{ImportSessionSummary: p.Source},
		SessionID:       p.SessionID,
		Goal:            p.Goal,
		Model:           p.Model,
		FirstUser:       p.FirstUser,
		LastAssistant:   p.LastAssistant,
		Stats:           p.Stats,
		OffBranch:       p.OffBranch,
		Malformed:       p.Malformed,
		Children:        p.Children,
		ChildrenSkipped: p.ChildrenSkipped,
		SHA256:          p.SHA256,
		Warnings:        p.Warnings,
	}
}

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
	APIVersion    int                               `json:"apiVersion"`
	Plugins       []PluginInfo                      `json:"plugins"`
	StateReadable bool                              `json:"stateReadable"`
	StatePath     *PluginStateLocation              `json:"statePath,omitempty"`
	StateError    string                            `json:"stateError,omitempty"`
	Runtime       *hostapi.PluginsRuntimeStatusView `json:"runtime,omitempty"`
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
	if r.daemonRequested {
		return r.daemonImportSources(ctx)
	}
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
	if r.daemonRequested {
		return r.daemonListImportSessions(ctx, source, opts)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	rows, err := engine.ListImportSessions(ctx, source, opts)
	if err != nil {
		return nil, err
	}
	out := make([]ImportSessionSummary, len(rows))
	for i, row := range rows {
		out[i] = ImportSessionSummary{ImportSessionSummary: row}
	}
	return out, nil
}

// PreviewImport reads one session of a source and reports what an import would write. It writes
// nothing.
func (r *Runtime) PreviewImport(ctx context.Context, source, root, path string) (ImportPreview, error) {
	if r.daemonRequested {
		return r.daemonPreviewImport(ctx, source, path)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ImportPreview{}, err
	}
	p, err := engine.PreviewImport(ctx, source, root, path)
	if err != nil {
		return ImportPreview{}, err
	}
	return importPreviewFromCore(p), nil
}

// ImportSession imports one session of a source and its subagent sessions into the open workspace.
func (r *Runtime) ImportSession(ctx context.Context, source, root, path string) (ImportResult, error) {
	if r.daemonRequested {
		return r.daemonImportSession(ctx, source, path)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return ImportResult{}, err
	}
	res, err := engine.ImportSession(ctx, source, root, path)
	if err != nil {
		return ImportResult{}, err
	}
	return ImportResult{
		SessionID:       res.SessionID,
		AlreadyImported: res.AlreadyImported,
		SourceChanged:   res.SourceChanged,
		Sessions:        res.Sessions,
		Preview:         importPreviewFromCore(res.Preview),
	}, nil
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
	catalog := PluginCatalog{
		APIVersion: view.PluginAPIVersion, Plugins: plugins, StateReadable: view.StateReadable,
		StatePath: view.StatePath, StateError: view.StateError,
	}
	if r.daemonRequested {
		runtime, err := h.pluginRuntimeStatus(ctx, r.attachment)
		if err != nil {
			return PluginCatalog{}, err
		}
		catalog.Runtime = &runtime
	}
	return catalog, nil
}

// SetPluginEnabled records a plugin's enablement and applies it to the open Engine now.
func (r *Runtime) SetPluginEnabled(ctx context.Context, id string, enabled bool) error {
	if r.daemonRequested {
		return r.daemonSetPluginEnabled(ctx, id, enabled)
	}
	engine, err := r.currentEngine()
	if err != nil {
		return err
	}
	return engine.SetPluginEnabled(ctx, id, enabled)
}
