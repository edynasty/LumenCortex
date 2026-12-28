package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/repository"
)

// Decode the public tool payload rather than relying on the repository's Go representation.
type searchPayload struct {
	Matches []struct {
		Path, Text    string
		Line, Column  int
		Before, After []string
	}
	Truncated bool
	Engine    string
}

func runTextQuery(t *testing.T, set *Set, args map[string]any) searchPayload {
	t.Helper()
	result := callTool(t, set, "search_text", args)
	var body searchPayload
	if !result.OK || json.Unmarshal([]byte(result.Content), &body) != nil {
		t.Fatalf("bad search result: %.240s", result.Content)
	}
	return body
}

func TestListDirLimit(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"c", "a", "b"} {
		writeTestFile(t, root, "src/"+name, "")
	}
	set := newEditingSet(t, root)
	for _, tt := range []struct {
		limit     any
		want      []string
		truncated bool
	}{
		{float64(1), []string{"a"}, true},
		{json.Number("2"), []string{"a", "b"}, true},
		{3, []string{"a", "b", "c"}, false},
		{500, []string{"a", "b", "c"}, false},
		{nil, []string{"a", "b", "c"}, false},
	} {
		args := map[string]any{"path": "src"}
		if tt.limit != nil {
			args["limit"] = tt.limit
		}
		result := callTool(t, set, "list_dir", args)
		var body struct {
			Entries   []struct{ Name string }
			Truncated bool
		}
		if !result.OK || json.Unmarshal([]byte(result.Content), &body) != nil {
			t.Fatalf("list_dir: %s", result.Content)
		}
		var names []string
		for _, entry := range body.Entries {
			names = append(names, entry.Name)
		}
		if !slices.Equal(names, tt.want) || body.Truncated != tt.truncated {
			t.Errorf("limit=%v: %s", tt.limit, result.Content)
		}
	}
	for _, limit := range []any{0, -1, 501, 1.5, 1e100, json.Number("9223372036854775808"), "2", true, nil} {
		result, err := set.Execute(t.Context(), "list_dir", map[string]any{"path": "src", "limit": limit}, nil)
		if err == nil || !strings.Contains(err.Error(), "limit") || result.OK || result.Content != "" {
			t.Errorf("invalid limit %#v: result=%+v err=%v", limit, result, err)
		}
	}
}

func TestSearchToolQueryModes(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "src/root.ts", "before\r\nπ: FuNc  Run()\r\nafter\r\n")
	writeTestFile(t, root, "src/lib/deep/view.tsx", "interface View\n")
	writeTestFile(t, root, "src/other.py", "func skip\n")
	writeTestFile(t, root, "elsewhere.ts", "func skip\n")
	writeTestFile(t, root, "literal.txt", "a.b\naxb\nA.B\n")
	set := newEditingSet(t, root)
	args := map[string]any{"query": `func\s+\w+|interface`, "regex": true, "ignore_case": true, "glob": "**/*.{ts,tsx}", "context": float64(1), "path": "src"}
	got := runTextQuery(t, set, args)
	t.Setenv("PATH", t.TempDir())
	if without := runTextQuery(t, set, args); !reflect.DeepEqual(got, without) {
		t.Fatalf("search depends on PATH: %+v vs %+v", got, without)
	}
	if len(got.Matches) != 2 || got.Truncated || got.Matches[0].Path != "src/lib/deep/view.tsx" || got.Matches[0].Line != 1 || len(got.Matches[0].After) != 0 {
		t.Fatalf("scoped regex/brace glob: %+v", got)
	}
	m := got.Matches[1]
	if m.Path != "src/root.ts" || m.Line != 2 || m.Column != 5 || m.Text != "π: FuNc  Run()" || !slices.Equal(m.Before, []string{"before"}) || !slices.Equal(m.After, []string{"after"}) {
		t.Fatalf("bad match anchor or context: %+v", m)
	}
	literal := map[string]any{"query": "a.b", "path": "literal.txt"}
	if got := runTextQuery(t, set, literal); len(got.Matches) != 1 || got.Matches[0].Text != "a.b" {
		t.Fatalf("default not case-sensitive literal: %+v", got)
	}
	literal["ignore_case"] = true
	if got := runTextQuery(t, set, literal); len(got.Matches) != 2 || got.Matches[1].Text != "A.B" {
		t.Fatalf("case-insensitive literal: %+v", got)
	}
	args["limit"] = 1
	if got := runTextQuery(t, set, args); !got.Truncated || len(got.Matches) != 1 || got.Matches[0].Line != 1 {
		t.Fatalf("limit counts matches, not context: %+v", got)
	}
}

func TestSearchToolGlobPaths(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{"top.py", "src/b.py", "src/a.go", "src/lib/b.go", "src/lib/sub/c.go", "src/lib/ui.tsx", "src/a.ts", "top.go"} {
		writeTestFile(t, root, file, "needle\n")
	}
	set := newEditingSet(t, root)
	for _, test := range []struct {
		glob, path string
		want       []string
	}{
		{"**/*.py", "", []string{"src/b.py", "top.py"}},
		{"src/**/*.go", "", []string{"src/a.go", "src/lib/b.go", "src/lib/sub/c.go"}},
		{"**/*.{ts,tsx}", "src", []string{"src/a.ts", "src/lib/ui.tsx"}},
		{"[ab].go", "src", []string{"src/a.go", "src/lib/b.go"}},
		{"src/*/*.go", "src", []string{"src/lib/b.go"}},
		{"lib/**/*.go", "src", []string{"src/lib/b.go", "src/lib/sub/c.go"}},
	} {
		r := callTool(t, set, "find_files", map[string]any{"pattern": test.glob, "path": test.path})
		var files repository.FileResult
		if !r.OK || json.Unmarshal([]byte(r.Content), &files) != nil || files.Truncated || !slices.Equal(files.Paths, test.want) {
			t.Errorf("find_files(%s, %s): %s, want %v", test.glob, test.path, r.Content, test.want)
		}
		hits := runTextQuery(t, set, map[string]any{"query": "needle", "glob": test.glob, "path": test.path})
		var paths []string
		for _, m := range hits.Matches {
			paths = append(paths, m.Path)
		}
		if !slices.Equal(paths, test.want) {
			t.Errorf("search glob %q: %v, want %v", test.glob, paths, test.want)
		}
	}
}

func TestSearchToolRejectsInvalidOptions(t *testing.T) {
	set := newEditingSet(t, t.TempDir())
	for _, args := range []map[string]any{
		{"query": "(", "regex": true}, {"query": "x", "regex": "true"}, {"query": "x", "ignore_case": 1},
		{"query": "x", "context": -1}, {"query": "x", "context": 1.5}, {"query": "x", "context": 6},
		{"query": "x", "glob": "**/["}, {"query": "x", "glob": "*.{go,ts"}, {"query": "x", "glob": true},
		{"query": "x", "path": "../"}, {"query": " "}, {}, {"query": "(a{1000}){1000}", "regex": true},
	} {
		if result, err := set.Execute(t.Context(), "search_text", args, nil); err == nil && result.OK {
			t.Errorf("accepted invalid search args: %+v", args)
		}
	}
	if result, err := set.Execute(t.Context(), "find_files", map[string]any{"pattern": "["}, nil); err == nil && result.OK {
		t.Error("accepted invalid glob on empty workspace")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := set.Execute(ctx, "search_text", map[string]any{"query": "x"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestSearchWorkerReceivesWholeMatches(t *testing.T) {
	root := t.TempDir()
	line := "match" + strings.Repeat("\t", 1024)
	writeTestFile(t, root, "large", strings.Repeat(line+"\n", 80))
	set := newEditingSet(t, root)
	result, err := set.Execute(evalapi.WithCallDepth(t.Context(), 1), "search_text", map[string]any{"query": "match", "context": 1}, nil)
	var body searchPayload
	if err != nil || !result.OK || len(result.Content) > evalapi.MaxToolContent || json.Unmarshal([]byte(result.Content), &body) != nil || !body.Truncated || len(body.Matches) == 0 {
		t.Fatalf("worker result: %v bytes=%d truncated=%v", err, len(result.Content), body.Truncated)
	}
	last := body.Matches[len(body.Matches)-1]
	if last.Text != line || !slices.Equal(last.After, []string{line}) {
		t.Fatal("partial search row or context")
	}
}

func TestSearchToolBoundaries(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeTestFile(t, root, ".gitignore", "*.conf\n!public.conf\ncache/\n")
	writeTestFile(t, root, "src/.ignore", "private*\n")
	writeTestFile(t, root, ".rgignore", "generated.txt\n")
	for _, file := range []string{".env", ".git/config", ".lumencortex/data", "node_modules/x", "dist/x", "build/x", "cache/x", "src/private.txt", "src/hidden.conf", "generated.txt", "state/private.txt", "public.conf"} {
		writeTestFile(t, root, file, "needle\n")
	}
	writeTestFile(t, root, "binary", "needle\n\x00")
	writeTestFile(t, outside, "escaped", "needle\n")
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(outside, "escaped"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "state/private.txt"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	set, err := New(Options{Workspace: root, Policy: PolicyReadOnly, Protected: Protected{Trees: []string{filepath.Join(root, "state")}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if got := runTextQuery(t, set, map[string]any{"query": "needle"}); len(got.Matches) != 1 || got.Matches[0].Path != "public.conf" {
		t.Errorf("unexpected search results: %+v", got)
	}
	var files repository.FileResult
	found := callTool(t, set, "find_files", map[string]any{"pattern": "*"})
	wantNames := []string{".env", ".gitignore", ".rgignore", "binary", "cache/x", "generated.txt", "public.conf", "src/.ignore", "src/hidden.conf", "src/private.txt"}
	if json.Unmarshal([]byte(found.Content), &files) != nil || !slices.Equal(files.Paths, wantNames) {
		t.Errorf("unexpected paths: %s", found.Content)
	}
	for _, path := range []string{"link", "linkdir", "linkdir/escaped", "state", "alias", "src/hidden.conf", "src/private.txt", ".git/config", "cache"} {
		for _, name := range []string{"search_text", "find_files"} {
			if name == "find_files" && (path == "src/hidden.conf" || path == "src/private.txt" || path == "cache") {
				continue
			}
			r, err := set.Execute(t.Context(), name, map[string]any{"query": "needle", "pattern": "*", "path": path}, nil)
			var body struct{ Matches, Paths []json.RawMessage }
			if err == nil && r.OK && (json.Unmarshal([]byte(r.Content), &body) != nil || len(body.Matches)+len(body.Paths) != 0) {
				t.Errorf("%s(%s) exposed %s", name, path, r.Content)
			}
		}
	}
}
