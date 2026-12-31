package toolset

import (
	"context"
	"os"
	"path/filepath"
 	"runtime"
 	"strconv"
 	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func BenchmarkValidateToolArgs(b *testing.B) {
	for _, mode := range []string{"hit", "churn"} {
		b.Run(mode, func(b *testing.B) {
			previous := toolSchemaCache
			toolSchemaCache = newToolSchemaCache()
			b.Cleanup(func() { toolSchemaCache = previous })
			spec := protocol.ToolSpec{Name: "lookup", Parameters: map[string]any{
				"type": "object", "required": []string{"query"},
				"properties": map[string]any{"query": map[string]any{"type": "string"}},
			}}
			args := map[string]any{"query": "text"}
			if mode == "hit" {
				if err := ValidateToolArgs(spec, args); err != nil {
					b.Fatal(err)
				}
			}
			i := 0
			for b.Loop() {
				if mode == "churn" {
					spec.Parameters["description"] = strconv.Itoa(i)
					i++
				}
				if err := ValidateToolArgs(spec, args); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(toolSchemaCache.byKey)), "retained-schemas")
		})
	}
}

func TestToolSchemaCacheEviction(t *testing.T) {
	cache := newToolSchemaCache()
	cold := []byte(`{"required":["cold"]}`)
	hot := []byte(`{"required":["hot"]}`)
	inFlight, err := cache.compiled("lookup", cold)
	if err != nil {
		t.Fatal(err)
	}
	frequent, err := cache.compiled("lookup", hot)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 * maxToolSchemas {
		if _, err := cache.compiled("lookup", []byte(`{"required":["field`+strconv.Itoa(i)+`"]}`)); err != nil {
			t.Fatal(err)
		}
		if got, err := cache.compiled("lookup", hot); err != nil || got != frequent {
			t.Fatalf("frequently used schema evicted on insert %d: %v", i, err)
		}
		if want := min(i+3, maxToolSchemas); len(cache.byKey) != want || cache.recent.Len() != want {
			t.Fatalf("insert %d retained %d keys, %d entries; want %d", i, len(cache.byKey), cache.recent.Len(), want)
		}
	}
	if replacement, err := cache.compiled("lookup", cold); err != nil || replacement == inFlight {
		t.Fatalf("expected the cold schema to be recompiled: %v", err)
	}
	if inFlight.Validate(map[string]any{"cold": true}) != nil || inFlight.Validate(map[string]any{"hot": true}) == nil {
		t.Fatal("eviction changed an in-flight validator")
	}
}

func TestToolSchemaCacheConcurrentValidation(t *testing.T) {
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for i := range 128 {
				field := strconv.Itoa(i*8 + worker)
				for _, required := range []string{field, "shared"} {
					spec := protocol.ToolSpec{Name: "lookup", Parameters: map[string]any{"required": []string{required}}}
					if err := ValidateToolArgs(spec, map[string]any{required: true}); err != nil {
						t.Errorf("required %s: %v", required, err)
						return
					}
					if err := ValidateToolArgs(spec, map[string]any{}); err == nil {
						t.Errorf("accepted missing %s", required)
						return
					}
				}
			}
		})
	}
	wg.Wait()
	if got := len(toolSchemaCache.byKey); got > maxToolSchemas {
		t.Fatalf("cache retained %d schemas after concurrent churn", got)
	}
	invalid := protocol.ToolSpec{Name: "lookup", Parameters: map[string]any{"type": "invalid"}}
	if err := ValidateToolArgs(invalid, map[string]any{}); err == nil || !strings.Contains(err.Error(), "tool schema is invalid") {
		t.Fatalf("invalid schema must fail closed: %v", err)
	}
}

func TestReadOnlyPolicyHidesMutationTools(t *testing.T) {
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range set.Specs(nil) {
		// A state tool (the working notebook) writes only the run's own durable state, never a
		// workspace file, so every policy admits it (ADR-0020); nothing else may pass read-only.
		if spec.Permission != "read" && spec.Permission != PermissionState {
			t.Fatalf("read-only exposed %s (%s)", spec.Name, spec.Permission)
		}
	}
	if _, ok := findSpec(set.Specs(nil), "write_file"); ok {
		t.Fatal("read-only exposed write_file")
	}
	if _, ok := findSpec(set.Specs(nil), "shell"); ok {
		t.Fatal("read-only exposed shell")
	}
}

func findSpec(specs []protocol.ToolSpec, name string) (protocol.ToolSpec, bool) {
	for _, spec := range specs {
		if spec.Name == name {
			return spec, true
		}
	}
	return protocol.ToolSpec{}, false
}

func TestResolveRejectsTraversal(t *testing.T) {
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := set.resolve("../escape.txt", true); err == nil {
		t.Fatal("expected traversal rejection")
	}
}

func TestResolveRejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink privilege varies on Windows")
	}
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	set, err := New(Options{Workspace: root, Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := set.resolve("outside/escape.txt", true); err == nil {
		t.Fatal("expected symlink escape rejection")
	}
}

func TestApplyPatchValidatesBeforeMutation(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.txt")
	b := filepath.Join(root, "b.txt")
	if err := os.WriteFile(a, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := New(Options{Workspace: root, Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	_, err = set.Execute(context.Background(), "apply_patch", map[string]any{
		"patches": []map[string]any{
			{"path": "a.txt", "operation": "update", "edits": []map[string]any{{"old_text": "alpha", "new_text": "changed"}}},
			{"path": "b.txt", "operation": "update", "edits": []map[string]any{{"old_text": "missing", "new_text": "x"}}},
		},
	}, nil)
	if err == nil {
		t.Fatal("expected validation failure")
	}
	raw, _ := os.ReadFile(a)
	if string(raw) != "alpha" {
		t.Fatalf("first file mutated before validation completed: %q", raw)
	}
}

func TestReplaceRejectsAmbiguousText(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x x"), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := New(Options{Workspace: root, Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	_, err = set.Execute(context.Background(), "replace_in_file", map[string]any{
		"path": "a.txt", "old_text": "x", "new_text": "y",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("err=%v", err)
	}
}

// TestNotebookToolsNeedAStore: the three tools exist only when the runtime binds the run's notebook.
func TestNotebookToolsNeedAStore(t *testing.T) {
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range set.Specs(nil) {
		if spec.Permission == PermissionState || strings.HasPrefix(spec.Name, "notebook_") {
			t.Fatalf("a run without a notebook store offers %s", spec.Name)
		}
	}
	bound, err := New(Options{Workspace: t.TempDir(), Policy: PolicyReadOnly, Notebook: stubNotebooks{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notebook_list", "notebook_read", "notebook_update"} {
		if _, ok := findSpec(bound.Specs(nil), name); !ok {
			t.Fatalf("read-only run with a notebook store does not offer %s", name)
		}
	}
}

// stubNotebooks is a notebook store that is never called: these tests inspect the tool list only.
type stubNotebooks struct{}

func (stubNotebooks) List(context.Context, string) (any, error) { return nil, nil }

func (stubNotebooks) Read(context.Context, string, string, string) (any, error) { return nil, nil }

func (stubNotebooks) Update(context.Context, NotebookUpdate) (any, error) { return nil, nil }
