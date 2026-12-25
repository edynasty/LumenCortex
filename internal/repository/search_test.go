package repository

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchIgnoreDescendantsAndClasses(t *testing.T) {
	for _, tc := range []struct{ rules, visible string }{
		{"generated/**\n!generated/public.go\n", "generated/public.go"},
		{"cache[0-9_-].txt\n[-abc].txt\n[!z]x.txt\n", "zx.txt"},
	} {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "generated"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(tc.rules), 0600); err != nil {
			t.Fatal(err)
		}
		hidden := []string{"cache1.txt", "cache-.txt", "cache_.txt", "-.txt", "ax.txt"}
		if strings.HasPrefix(tc.visible, "generated/") {
			hidden = []string{"generated/secret.go"}
		}
		for _, file := range append(hidden, tc.visible) {
			if err := os.WriteFile(filepath.Join(root, file), []byte("needle"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		s, err := New(root)
		if err != nil {
			t.Fatal(err)
		}
		result, err := s.SearchText(t.Context(), "needle", ".", 10)
		if err != nil || result.Truncated || len(result.Matches) != 1 || result.Matches[0].Path != tc.visible {
			t.Errorf("%q: %+v, %v", tc.rules, result, err)
		}
	}
}

func TestSearchServiceSymlinkAncestors(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "leak.go"), []byte("needle"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "alias")); err != nil {
		t.Skip(err)
	}
	service, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"alias", "alias/leak.go"} {
		if result, err := service.SearchText(t.Context(), "needle", path, 10); err == nil || len(result.Matches) != 0 {
			t.Fatalf("searched symlink %s: %v, %v", path, result, err)
		}
		if files, err := service.FindFiles(t.Context(), "*.go", path, 10); err == nil || len(files.Paths) != 0 {
			t.Fatalf("listed symlink %s: %v, %v", path, files, err)
		}
	}
}

func TestSearchServiceRegexWorkBounds(t *testing.T) {
	root := t.TempDir()
	data := strings.Repeat("a", 128<<10) + "needle\nneedle\n"
	if err := os.WriteFile(filepath.Join(root, "long.txt"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	service, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	opts := SearchOptions{Regex: true}
	if _, err := service.SearchTextWithOptions(t.Context(), `x{1000}`, ".", 1, opts); err == nil {
		t.Fatal("accepted excessive counted repeat")
	}
	found, err := service.SearchTextWithOptions(t.Context(), `(a+)+needle|^needle$`, ".", 10, opts)
	if err != nil || !found.Truncated || len(found.Matches) != 1 || found.Matches[0].Line != 2 {
		t.Fatalf("long regex input: truncated=%t, hits=%d, err=%v", found.Truncated, len(found.Matches), err)
	}
	literal, err := service.SearchText(t.Context(), "needle", ".", 10)
	if err != nil || literal.Truncated || len(literal.Matches) != 2 || literal.Matches[0].Column != (128<<10)+1 {
		t.Fatalf("long literal input: truncated=%t, hits=%d, err=%v", literal.Truncated, len(literal.Matches), err)
	}
}

func TestSearchServicePrivateStateAndOutputBudget(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "private")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "state.txt"), []byte("needle"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "public.txt"), []byte(strings.Repeat("needle"+strings.Repeat("\t", 1024)+"\n", 512)), 0o644); err != nil {
		t.Fatal(err)
	}
	service, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	service = service.WithInspectionStateDir(state)
	t.Setenv("PATH", t.TempDir())
	files, err := service.FindFiles(t.Context(), "*.txt", ".", 100)
	if err != nil || len(files.Paths) != 1 || files.Paths[0] != "public.txt" {
		t.Errorf("private path found: %v, %v", files, err)
	}
	result, err := service.SearchText(t.Context(), "needle", ".", 1000)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil || !result.Truncated || len(raw) > MaxSearchBytes || len(result.Matches) == 0 || result.Matches[0].Path != "public.txt" {
		t.Fatalf("matches=%d, truncated=%v, bytes=%d, err=%v", len(result.Matches), result.Truncated, len(raw), err)
	}
}
