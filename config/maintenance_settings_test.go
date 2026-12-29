package config

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestMaintenanceSettings(t *testing.T) {
	g := `{"roles":{"smol":"p/a"},"providers":{"p":{"models":{"a":{},"b":{}}}},"compaction":{"modelThresholds":{"p/*":70,"p/b":60}},"storage":{"dir":"~/custom"}}`
	w := `{"compaction":{"thresholdPercent":100,"modelThresholds":{"p/a":78},"methodOrder":["summary","trim"]},"reasoning":{"persist":false},"storage":{"mode":"workspace"},"title":{"enabled":false,"icons":"emoji"}}`
	untrusted, err := loadedGlobal(t, g, nil, w)
	if err != nil {
		t.Fatal(err)
	}
	c := untrusted.Compaction
	if !Enabled(c.Enabled, false) || c.Threshold("p/a") != 70 || c.Threshold("p/b") != 60 || c.Threshold("other/foo") != 85 || c.KeepRecentTokens != 64000 || !slices.Equal(c.MethodOrder, []string{"shake", "remote", "summary", "trim"}) || c.Model != "@smol" || !Enabled(untrusted.Reasoning.Persist, false) || !Enabled(untrusted.Title.Enabled, false) || untrusted.Title.Icons != "none" || untrusted.Storage.Mode != "central" || !filepath.IsAbs(untrusted.Storage.Dir) || filepath.Base(untrusted.Storage.Dir) != "custom" {
		t.Fatalf("project escaped trust or defaults: %+v", untrusted)
	}
	e, err := loadedGlobal(t, g, trustSelf, w)
	if err != nil {
		t.Fatal(err)
	}
	c = e.Compaction
	if c.Threshold("p/a") != 78 || c.Threshold("p/b") != 60 || c.Threshold("other/foo") != 100 || !slices.Equal(c.MethodOrder, []string{"summary", "trim"}) || Enabled(e.Reasoning.Persist, true) || Enabled(e.Title.Enabled, true) || e.Storage.Mode != "workspace" || e.Storage.Dir != "" {
		t.Fatalf("trusted overrides: %+v", e)
	}
}
func TestPromptCachePreservesPrefixUnlessShakeExplicit(t *testing.T) {
	e, err := loadedGlobal(t, `{}`, nil, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, ttl := range []string{"5m", "1h", "24h", "off", ""} {
		methods := e.Compaction.ForPromptCache(PackageOpenAICompatible, ttl).MethodOrder
		if slices.Contains(methods, "shake") != (ttl == "off" || ttl == "") || !slices.Contains(methods, "summary") || !slices.Contains(methods, "trim") {
			t.Errorf("route %q: %v", ttl, methods)
		}
	}
	explicit, err := loadedGlobal(t, `{"compaction":{"methodOrder":["shake","remote","summary","trim"]}}`, nil, `{}`)
	if err != nil || !slices.Equal(explicit.Compaction.ForPromptCache(PackageOpenAIResponses, "5m").MethodOrder, e.Compaction.MethodOrder) {
		t.Fatalf("explicit strategies were overridden: %v %v", explicit.Compaction.MethodOrder, err)
	}
}

func TestExplicitDefaultKeepDisablesAdaptiveRetention(t *testing.T) {
	for _, configured := range []bool{false, true} {
		g := `{}`
		if configured {
			g = `{"compaction":{"keepRecentTokens":64000}}`
		}
		e, err := loadedGlobal(t, g, nil, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		if n, explicit := e.Compaction.ConfiguredKeep(); n != 64000 || explicit != configured {
			t.Fatalf("configured=%t: keep=%d explicit=%t", configured, n, explicit)
		}
	}
}

func TestMaintenanceRejectsInvalidConfig(t *testing.T) {
	for _, raw := range []string{`{"compaction":{"thresholdPercent":9}}`, `{"compaction":{"modelThresholds":{"a/*":101}}}`, `{"compaction":{"modelThresholds":{"*":30}}}`, `{"compaction":{"methodOrder":["shake","shake"]}}`, `{"storage":{"dir":"relative"}}`, `{"title":{"icons":"random"}}`, `{"reasoning":{"persist":"yes"}}`, `{"compaction":{"model":"@missing"}}`, `{"title":{"model":"p/missing"}}`} {
		if _, err := Parse([]byte(raw)); err != nil {
			continue
		}
		if _, err := loadedGlobal(t, raw, nil, `{}`); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
