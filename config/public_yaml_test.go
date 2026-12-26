package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestYAMLAndLegacyJSONHaveSeparatePublicGrammars(t *testing.T) {
	for _, raw := range []string{`{"checks":{}}`, `{"model":"p/m"}`, `{"failover":["p/m"]}`, `{"sources":{}}`, `{"features":{"firstExitAudit":true}}`, `{"agents":{"agent":{"instructions":"legacy"}}}`} {
		f, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("legacy JSON %s: %v", raw, err)
		}
		if _, err := ParseDocument("lumencortex.yml", []byte(raw)); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("YAML accepted legacy key in %s: %v", raw, err)
		}
		if f.Model != "" && !errors.Is(ValidateYAML(f), ErrInvalidConfig) {
			t.Fatal("JSON-only setting would be saved into YAML")
		}
	}
}

func TestYAMLRoleCatalogLayeringAndActualDocumentDigest(t *testing.T) {
	xdg, ws := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	dir := filepath.Join(xdg, "lumencortex")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	global := []byte("# settings\nroles:\n  default: [p/first:low, p/second:high]\nproviders:\n  p:\n    settings: {serviceTier: priority, baseURL: 'http://localhost/v1'}\n    models:\n      first: {}\n      second: {serviceTier: none}\n")
	file := filepath.Join(dir, "lumencortex.yml")
	if err := os.WriteFile(file, global, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "lumencortex.yaml"), []byte("roles: {smol: p/second}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	if c.Global().Path != file || c.Global().Digest != Digest(global) || filepath.Ext(c.Workspace().Path) != ".yaml" {
		t.Fatalf("wrong selected documents: %s, %s", c.Global().Path, c.Workspace().Path)
	}
	role := c.Effective().Role("default")
	if len(role) != 2 || role[0].Model != "p/first" || role[0].Effort != "low" || role[1].Effort != "high" {
		t.Fatalf("route: %+v", role)
	}
	for ref, want := range map[ModelRef]string{"p/first": "priority", "p/second": "none"} {
		m, err := c.Resolve(ref)
		if err != nil || m.ServiceTier != want {
			t.Errorf("%s tier %q: %v", ref, m.ServiceTier, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(ws); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("mixed global formats: %v", err)
	}
}
