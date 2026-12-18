package host

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestWP8PluginsCatalogProjectionRedaction(t *testing.T) {
	at := time.Date(2026, 12, 17, 22, 12, 13, 109876543, time.FixedZone("test", 3600))
	const private = "/test/private/workspace"
	got, err := wp8ProjectPluginCatalog(runtime.PluginCatalog{
		APIVersion: 1, StatePath: private + "/plugins.json", StateError: "STATE-SENSITIVE-DIAG",
		Plugins: []runtime.PluginInfo{
			{Manifest: pluginapi.Manifest{ID: "import", Name: "Import", Icon: "import", Version: "1", APIVersion: 1},
				Builtin: true, Enabled: false, State: runtime.PluginFailed, Failures: 2, Error: "PLUGIN-SENSITIVE-DIAG",
				LastFailureAt: &at, ImportSource: &pluginapi.ImportSourceInfo{ID: "import-z", Name: "Imported", Converter: 2, DefaultRoot: private + "/import"}},
			{Manifest: pluginapi.Manifest{ID: "safe", Name: "Safe", Version: "1", APIVersion: 1}, Enabled: true, State: runtime.PluginRunning},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, ok := got.(hostapi.WP8PluginsCatalogInspectResponse)
	if !ok || out.StateReadable || out.StateError != "PLUGIN_STATE_UNREADABLE" || out.StatePath == nil ||
		out.StatePath.Kind != "global_plugins_file" || len(out.Plugins) != 2 {
		t.Fatalf("bad catalog: %#v", got)
	}
	p := out.Plugins[0]
	if p.ImportSource == nil || p.ImportSource.ID != "import-z" || p.ImportSource.Converter != 2 ||
		p.Error != "PLUGIN_FAILURE_RECORDED" || p.LastFailureAt != "2026-12-17T21:12:13.109876543Z" ||
		p.Manifest.ID != "import" || p.Enabled || p.Failures != 2 || out.Plugins[1].Error != "" {
		t.Fatalf("bad projection: %#v", p)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{private, "defaultRoot", "STATE-SENSITIVE-DIAG", "PLUGIN-SENSITIVE-DIAG"} {
		if strings.Contains(string(b), s) {
			t.Fatal("private field in projection")
		}
	}
}

func TestWP8PluginsCatalogAtomicLimits(t *testing.T) {
	c := runtime.PluginCatalog{Plugins: make([]runtime.PluginInfo, 257)}
	for i := range c.Plugins {
		c.Plugins[i].Manifest = pluginapi.Manifest{ID: fmt.Sprintf("p%03d", i), Name: "P", Version: "1", APIVersion: pluginapi.APIVersion}
	}
	if v, err := wp8ProjectPluginCatalog(c); v != nil || hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("257 rows: %+v, %v", v, err)
	}
	c.Plugins = c.Plugins[:256]
	if _, err := wp8ProjectPluginCatalog(c); err != nil {
		t.Fatalf("256 rows: %v", err)
	}
	c.Plugins = c.Plugins[:1]
	base, _ := wp8ProjectPluginCatalog(c)
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	c.Plugins[0].Manifest.Description = "x"
	one, _ := wp8ProjectPluginCatalog(c)
	withDescription, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	c.Plugins[0].Manifest.Description = strings.Repeat("x", 1+(256<<10)-len(withDescription))
	at, err := wp8ProjectPluginCatalog(c)
	if err != nil {
		t.Fatalf("limit byte: %v", err)
	}
	bytesAt, err := json.Marshal(at)
	if err != nil || len(bytesAt) != 256<<10 || len(withDescription) <= len(raw) {
		t.Fatalf("encoded bound miscomputed: %d, %v", len(bytesAt), err)
	}
	c.Plugins[0].Manifest.Description += "x"
	if v, err := wp8ProjectPluginCatalog(c); v != nil || hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("additional byte: %v", err)
	}
	c.Plugins[0].Manifest.Description = ""
	c.Plugins[0].ImportSource = &pluginapi.ImportSourceInfo{ID: "source", Name: strings.Repeat("中", 86), Converter: 1}
	if v, err := wp8ProjectPluginCatalog(c); v != nil || err == nil {
		t.Fatal("unsafe row was not refused atomically")
	}
}
