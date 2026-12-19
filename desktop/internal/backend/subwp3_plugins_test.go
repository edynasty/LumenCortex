package backend

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// pluginWire is what the page receives: the catalog as Wails encodes it.
func pluginWire(t *testing.T, catalog PluginCatalog) string {
	t.Helper()
	wire, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	return string(wire)
}

// DT04-CR-04: the Host catalog is the Engine's registry snapshot, field for field, without a path.
func TestHostPluginCatalogMatchesTheRegistryWithoutPaths(t *testing.T) {
	workspace := t.TempDir()
	agentDir := useOMPFixture(t, workspace)
	r := openImportRuntime(t, workspace)
	ctx := t.Context()

	catalog, err := r.Plugins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The registry read below is the test's oracle only; Runtime.Plugins never makes it.
	r.mu.RLock()
	want := r.engine.Plugins()
	r.mu.RUnlock()

	if catalog.APIVersion != want.APIVersion || len(catalog.Plugins) != len(want.Plugins) || len(want.Plugins) == 0 {
		t.Fatalf("catalog %+v, registry %+v", catalog, want)
	}
	if catalog.StatePath == nil || catalog.StatePath.Kind != "global_plugins_file" || !catalog.StateReadable || catalog.StateError != "" {
		t.Fatalf("catalog state %+v %v %q", catalog.StatePath, catalog.StateReadable, catalog.StateError)
	}
	for i, got := range catalog.Plugins {
		w := want.Plugins[i]
		m := got.Manifest
		if m.ID != w.Manifest.ID || m.Name != w.Manifest.Name || m.Version != w.Manifest.Version || m.Description != w.Manifest.Description ||
			m.Icon != w.Manifest.Icon || m.APIVersion != w.Manifest.APIVersion || !slices.Equal(m.Capabilities, w.Manifest.Capabilities) {
			t.Fatalf("manifest %d: %+v, registry %+v", i, m, w.Manifest)
		}
		if got.Builtin != w.Builtin || got.Enabled != w.Enabled || got.State != string(w.State) || got.Failures != w.Failures {
			t.Fatalf("plugin %d: %+v, registry %+v", i, got, w)
		}
		if (got.Error != "") != (w.Error != "") || (got.Error != "" && got.Error != "PLUGIN_FAILURE_RECORDED") {
			t.Fatalf("plugin %d error %q, registry %q", i, got.Error, w.Error)
		}
		if (got.LastFailureAt != "") != (w.LastFailureAt != nil) {
			t.Fatalf("plugin %d last failure %q, registry %v", i, got.LastFailureAt, w.LastFailureAt)
		}
		if (got.ImportSource == nil) != (w.ImportSource == nil) {
			t.Fatalf("plugin %d import source %+v, registry %+v", i, got.ImportSource, w.ImportSource)
		}
		if s := got.ImportSource; s != nil && (s.ID != w.ImportSource.ID || s.Name != w.ImportSource.Name || s.Converter != w.ImportSource.Converter) {
			t.Fatalf("plugin %d import source %+v, registry %+v", i, s, w.ImportSource)
		}
	}
	if want.StatePath == "" || want.Plugins[0].ImportSource.DefaultRoot == "" {
		t.Fatalf("the fixture must have a state file and a source directory to prove they are withheld: %+v", want)
	}
	wire := pluginWire(t, catalog)
	for _, private := range []string{want.StatePath, filepath.Dir(want.StatePath), agentDir, want.Plugins[0].ImportSource.DefaultRoot, "defaultRoot", "plugins.json", os.Getenv("HOME")} {
		if strings.Contains(wire, private) {
			t.Fatalf("the catalog discloses %q: %s", private, wire)
		}
	}
}

// An unreadable enablement document is the closed code, never the file's error or path.
func TestHostPluginCatalogReportsAnUnreadableStateByCode(t *testing.T) {
	dir := filepath.Dir(useConfigDir(t))
	writeFile(t, filepath.Join(dir, "plugins.json"), "{not json")
	root := t.TempDir()
	r := New()
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.OpenWorkspace(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	catalog, err := r.Plugins(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if catalog.StateReadable || catalog.StateError != "PLUGIN_STATE_UNREADABLE" || catalog.StatePath == nil || catalog.StatePath.Kind != "global_plugins_file" {
		t.Fatalf("unreadable state: %+v", catalog)
	}
	// Core counts every plugin as enabled while the document is unreadable.
	for _, plugin := range catalog.Plugins {
		if !plugin.Enabled {
			t.Fatalf("plugin %s disabled with an unreadable state document", plugin.Manifest.ID)
		}
	}
	wire := pluginWire(t, catalog)
	for _, private := range []string{dir, "plugins.json", "invalid", "character"} {
		if strings.Contains(wire, private) {
			t.Fatalf("the catalog discloses %q: %s", private, wire)
		}
	}
}

// Either grant alone revoked refuses the read, with no catalog from the Engine in its place.
func TestHostPluginCatalogRefusesWithoutEitherGrant(t *testing.T) {
	workspace := t.TempDir()
	useOMPFixture(t, workspace)
	r := openImportRuntime(t, workspace)
	ctx := t.Context()
	for _, revoked := range []string{hostapi.CapWP8PluginsCatalogInspect, hostapi.CapPluginsCatalog} {
		grants := slices.DeleteFunc(desktopEmbeddedGrants(), func(c string) bool { return c == revoked })
		r.host.embedded.SetGrants(grants)
		catalog, err := r.Plugins(ctx)
		if hostCode(err) != hostapi.CodePermissionDenied {
			t.Fatalf("without %s: want PERMISSION_DENIED, got %+v %v", revoked, catalog, err)
		}
		if catalog.Plugins != nil || catalog.APIVersion != 0 || catalog.StatePath != nil {
			t.Fatalf("without %s a refused read returned a catalog: %+v", revoked, catalog)
		}
	}
	r.host.embedded.SetGrants(nil)
	if catalog, err := r.Plugins(ctx); err != nil || len(catalog.Plugins) == 0 {
		t.Fatalf("restored grants: %+v %v", catalog, err)
	}
}

// The Host's empty arrays stay arrays and its closed codes pass through for the page to localize.
func TestHostPluginCatalogKeepsArraysAndCodes(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	answer := hostapi.WP8PluginsCatalogInspectResponse{PluginAPIVersion: 1}
	useInterceptedClient(t, r, func(method string, _ json.RawMessage) (json.RawMessage, bool, error) {
		if method != hostapi.MethodWP8PluginsCatalogInspect {
			return nil, false, nil
		}
		body, err := json.Marshal(answer)
		return body, true, err
	})
	empty, err := r.Plugins(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if wire := pluginWire(t, empty); !strings.Contains(wire, `"plugins":[]`) || strings.Contains(wire, "statePath") {
		t.Fatalf("empty catalog: %s", wire)
	}

	answer = hostapi.WP8PluginsCatalogInspectResponse{
		PluginAPIVersion: 1, StateError: "PLUGIN_STATE_UNREADABLE",
		Plugins: []hostapi.WP8PluginCatalogRow{{
			Manifest: hostapi.WP8PluginManifest{ID: "p", Name: "P", Version: "1", APIVersion: 1},
			Enabled:  true, State: "running", Failures: 2, Error: "PLUGIN_FAILURE_RECORDED", LastFailureAt: "2026-12-19T01:02:03.456Z",
		}},
	}
	got, err := r.Plugins(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	row := got.Plugins[0]
	if got.StateReadable || got.StateError != "PLUGIN_STATE_UNREADABLE" || row.Manifest.Capabilities == nil ||
		row.State != "running" || row.Failures != 2 || row.Error != "PLUGIN_FAILURE_RECORDED" || row.LastFailureAt != "2026-12-19T01:02:03.456Z" {
		t.Fatalf("running with a recorded failure: %+v", got)
	}
}
