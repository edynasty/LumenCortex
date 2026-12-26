package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageDoesNotDependOnCatalogValidity(t *testing.T) {
	home, dir := env(t)
	root := canon(t, t.TempDir())
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "lumencortex.yml")
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "storage: {dir: ~/private}\nproviders: invalid\n")
	write(filepath.Join(root, "lumencortex.yaml"), "storage: {mode: workspace}\n")
	if _, err := Load(root); err == nil {
		t.Fatal("invalid provider accepted")
	}
	if got, err := ReadStorage(root); err != nil || got.Mode != "central" || got.Dir != filepath.Join(home, "private") {
		t.Fatalf("untrusted redirection or history unavailable: %+v %v", got, err)
	}
	write(path, "trustedWorkspaces: ['"+strings.ReplaceAll(root, "'", "''")+"']\nproviders: invalid\n")
	if got, err := ReadStorage(root); err != nil || got.Mode != "workspace" {
		t.Fatalf("trusted history: %+v %v", got, err)
	}
	for _, src := range []string{"storage: {dir: ./relative}", "storage: {mode: auto}", "trustedWorkspaces: [relative]", "storage: ["} {
		write(path, src)
		if _, err := ReadStorage(root); err == nil {
			t.Errorf("unreliable state location accepted: %s", src)
		}
	}
}
func TestDailyYAMLExample(t *testing.T) {
	_, dir := env(t)
	raw, err := os.ReadFile(filepath.Join("..", "docs", "configuration-example.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, content, ok := strings.Cut(string(raw), "```yaml\n")
	if !ok {
		t.Fatal("missing YAML example")
	}
	content, _, ok = strings.Cut(content, "\n```")
	if !ok {
		t.Fatal("unterminated YAML example")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lumencortex.yaml"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.Effective()
	small, err := e.AuxiliaryModel(e.Compaction.Model)
	if err != nil || small != "public/small" || e.Model != "public/primary" || e.Compaction.Threshold(small) != 80 || len(e.Skills.Roots) != 2 || e.Execution.LeaseSeconds != 3600 {
		t.Fatalf("unusable daily configuration: %v/%v, %v", e.Model, small, err)
	}
}
