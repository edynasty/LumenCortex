package toolset

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/lsp"
)

func TestLSPGuardsDocumentsBeforeStartingServer(t *testing.T) {
	f := newGuardFixture(t)
	put(t, filepath.Join(f.ws, "main.go"), "package main\n")
	marker := filepath.Join(t.TempDir(), "crash-once")
	put(t, marker, "")
	set := lspSet(t, Options{Workspace: f.ws, Protected: f.set.protected}, "-crash", "initialize", "-crash-once", marker)
	for _, dir := range []string{filepath.Join(f.legacy, "runs"), filepath.Join(f.insideExt, "titles")} {
		path := filepath.Join(dir, "secret.go")
		put(t, path, stateContent)
		for route, input := range f.spellings(t, path) {
			for _, tool := range []string{"lsp_hover", "lsp_definition", "lsp_references", "lsp_document_symbols", "lsp_diagnostics", "lsp_rename"} {
				res, err := set.Execute(t.Context(), tool, map[string]any{"path": input, "line": 1, "column": 1, "new_name": "New"}, nil)
				if err != nil || res.OK || res.MutatesWorkspace || !strings.Contains(res.Content, `"refused"`) || strings.Contains(res.Content, "secret.go") {
					t.Fatalf("%s via %s: %+v, %v", tool, route, res, err)
				}
			}
		}
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the server started on a refused request: %v", err)
	}
}

func TestGuardedReadsRefuseSwapIntoLockTree(t *testing.T) {
	f := newGuardFixture(t)
	victim := filepath.Join(f.ws, "main.go")
	put(t, victim, "package main\n")
	set := lspSet(t, Options{Workspace: f.ws, Protected: f.set.protected})
	for _, tool := range []string{"read_file", "lsp_hover"} {
		for _, link := range []struct {
			name   string
			create func(string, string) error
		}{{"symlink", os.Symlink}, {"hardlink", os.Link}} {
			t.Run(tool+"/"+link.name, func(t *testing.T) {
				target := filepath.Join(f.insideExt, "titles", "secret.go")
				put(t, target, stateContent)
				put(t, victim, "package main\n")
				swapped := false
				testHookBeforeOpen = func(path string) {
					if path != victim || swapped {
						return
					}
					swapped = true
					if err := os.Remove(victim); err != nil {
						t.Fatal(err)
					}
					if err := link.create(target, victim); err != nil {
						t.Skipf("link unavailable: %v", err)
					}
				}
				t.Cleanup(func() { testHookBeforeOpen = nil; os.Remove(victim) })
				args := map[string]any{"path": "main.go"}
				if tool == "lsp_hover" {
					args["line"], args["column"] = 1, 1
				}
				res, err := set.Execute(t.Context(), tool, args, nil)
				if !swapped || res.OK || strings.Contains(res.Content, stateContent) || !(isProtected(err) || strings.Contains(res.Content, `"refused"`)) {
					t.Fatalf("swapped=%v, result=%+v, err=%v", swapped, res, err)
				}
			})
		}
	}
}

func TestLSPDiagnosticAndRPCErrorPathGuard(t *testing.T) {
	f := newGuardFixture(t)
	target := filepath.Join(f.insideExt, "titles", "secret.go")
	put(t, target, stateContent)
	alias := filepath.Join(f.ws, "alias.go")
	if err := os.Link(target, alias); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.ws, "linked diagnostic.go")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		message string
		refuse  bool
	}{
		{"operator / not defined", false},
		{"a.txt:42:3: operator '/' not defined", false},
		{"see " + fileURIOf(filepath.Join(f.ws, "a.txt")) + ":12:4", false},
		{"cannot read " + target + ":42:3: " + stateContent, true},
		{"issue in alias.go:42:3: " + stateContent, true},
		{"issue in (" + fileURIOf(alias) + ":42:3): " + stateContent, true},
		{"issue in " + fileURIOf(link) + "#L42: " + stateContent, true},
		{"issue in ../outside.go:2: " + stateContent, true},
	} {
		raw, err := json.Marshal([]lsp.Diagnostic{{Message: tc.message}})
		if err != nil {
			t.Fatal(err)
		}
		diagnostic := f.set.lspResult(t.Context(), "lsp_diagnostics", raw, nil, time.Now())
		rpcErr := fmt.Errorf("request: %w", &lsp.RPCError{Code: -32603, Message: tc.message})
		failure := f.set.lspResult(t.Context(), "lsp_hover", nil, rpcErr, time.Now())
		if failure.OK {
			t.Fatalf("RPC error reported success: %+v", failure)
		}
		if !tc.refuse {
			if !diagnostic.OK || diagnostic.Content != string(raw) || !strings.Contains(failure.Content, `"code":"failed"`) || !strings.Contains(failure.Content, "request:") {
				t.Fatalf("ordinary message %q: diagnostic=%+v failure=%+v", tc.message, diagnostic, failure)
			}
			continue
		}
		for _, res := range []string{diagnostic.Content, failure.Content} {
			if diagnostic.OK || !strings.Contains(res, `"code":"refused"`) || strings.Contains(res, stateContent) || strings.Contains(res, ".go") {
				t.Fatalf("restricted message %q: %s", tc.message, res)
			}
		}
	}
}

func TestLSPResultRejectsReturnedProtectedLocations(t *testing.T) {
	f := newGuardFixture(t)
	target := filepath.Join(f.insideExt, "titles", "secret.go")
	put(t, target, stateContent)
	alias := filepath.Join(f.ws, "public.go")
	if err := os.Link(target, alias); err != nil {
		t.Fatal(err)
	}
	for tool, response := range map[string]any{
		"lsp_references":        []any{map[string]any{"uri": fileURIOf(alias)}},
		"lsp_definition":        map[string]any{"targetUri": fileURIOf(target)},
		"lsp_workspace_symbols": []any{map[string]any{"name": stateContent, "location": map[string]any{"uri": fileURIOf(target)}}},
		"lsp_diagnostics":       []any{map[string]any{"message": "issue in public.go:42:3"}},
	} {
		raw, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		res := f.set.lspResult(t.Context(), tool, raw, nil, time.Now())
		if res.OK || strings.Contains(res.Content, "secret.go") || strings.Contains(res.Content, stateContent) || !strings.Contains(res.Content, `"refused"`) {
			t.Fatalf("%s: %+v", tool, res)
		}
	}
	raw, err := json.Marshal([]any{map[string]any{"uri": fileURIOf(filepath.Join(f.ws, "a.txt"))}})
	if err != nil {
		t.Fatal(err)
	}
	if res := f.set.lspResult(t.Context(), "lsp_references", raw, nil, time.Now()); !res.OK || res.Content != string(raw) {
		t.Fatalf("ordinary result changed: %+v", res)
	}
}
