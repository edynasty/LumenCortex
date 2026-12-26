package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestYAMLConfigSaveCAS(t *testing.T) {
	for _, tc := range []struct {
		name string
		save func(string, File, string) (string, error)
	}{
		{"lumencortex.yaml", Save},
		{"lumencortex.yml", SaveWorkspace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, dir := env(t)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			if tc.name == "lumencortex.yml" {
				dir = canon(t, t.TempDir())
			}
			path := filepath.Join(dir, tc.name)
			const input = "# provider catalog\nproviders:\n  p:\n    name: |\n      first\n      second\n    models:\n      chat: {} # keep me\n"
			writeFile(t, path, input)
			legacyPath := filepath.Join(dir, FileName)
			doc, err := ReadDocument(legacyPath)
			if err != nil || doc.Path != path || doc.Digest != Digest([]byte(input)) {
				t.Fatalf("discovery or raw digest: %s %s %v", doc.Path, doc.Digest, err)
			}
			provider := doc.File.Providers["p"]
			provider.Name = "revised\nname\n"
			doc.File.Providers["p"] = provider
			digest, err := tc.save(legacyPath, doc.File, doc.Digest)
			if err != nil {
				t.Fatal(err)
			}
			body := readFile(t, path)
			if digest != Digest([]byte(body)) || !strings.Contains(body, "# provider catalog") || !strings.Contains(body, "# keep me") || !strings.Contains(body, "name: |\n      revised\n      name") {
				t.Fatalf("YAML digest, comments or style changed: %s\n%s", digest, body)
			}
			if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unexpected JSON sibling", err)
			}
			if runtime.GOOS != "windows" {
				if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
					t.Fatal("expected private atomic replacement", err)
				}
			}
			edited := "# concurrent change\n" + body
			writeFile(t, path, edited)
			if _, err := tc.save(path, File{}, digest); !errors.Is(err, ErrConflict) || !errors.Is(err, ErrSaveUnpublished) || readFile(t, path) != edited {
				t.Fatalf("comment-only edit not protected by CAS: %v", err)
			}
			writeFile(t, legacyPath, "{}")
			if _, err := tc.save(path, File{}, Digest([]byte(edited))); !errors.Is(err, ErrInvalidConfig) || !errors.Is(err, ErrSaveUnpublished) || readFile(t, path) != edited {
				t.Fatalf("ambiguous save: %v", err)
			}
		})
	}
}

func TestYAMLConfigNewAndInvalid(t *testing.T) {
	home, dir := env(t)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	path := filepath.Join(dir, "lumencortex.yaml")
	cfg := File{Providers: map[string]Provider{"p": {Settings: &ProviderSettings{APIKey: "{env:KEY}"}}}}
	digest, err := Save(path, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	raw := readFile(t, path)
	if !strings.HasPrefix(raw, "providers:\n  p:\n    settings:\n") || digest != Digest([]byte(raw)) {
		t.Fatalf("new document: %s", raw)
	}
	cfg.Providers["p"].Settings.APIKey = "PRIVATE"
	for _, invalid := range []File{cfg, {Model: "p/chat"}} {
		if _, err := Save(path, invalid, digest); !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "PRIVATE") || readFile(t, path) != raw {
			t.Fatalf("invalid save: %v", err)
		}
	}
	for _, body := range []string{
		"providers: {p: {settings: {apiKey: PRIVATE}}}",
		"providers: {p: {name: false}}", "providers: {p: {typo: PRIVATE}}",
		"providers: {p: {name: PRIVATE, name: duplicate}}", "{}\n---\nproviders: {}",
	} {
		writeFile(t, path, body)
		if _, err := ReadDocument(path); !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("expected sanitized invalid document error, got %v", err)
		}
	}
}
