package toolset

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/window"
)

func TestStepBudgetRegistersOnlyVisibleReads(t *testing.T) {
	root := t.TempDir()
	s := newEditingSet(t, root)
	put := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	latest := func(name string) string { return s.edit.LatestRev(s.actor(), filepath.Join(root, name)) }
	put("anchor", "first\n")
	callTool(t, s, "read_file", map[string]any{"path": "anchor"})
	before := latest("anchor")
	body := strings.Repeat("<&好\U00020000\"\\\n", 3000)
	put("anchor", body)
	put("plain", body)
	put("small", "end")
	anchor := map[string]any{"path": "anchor", "anchors": true, "end_line": 400}
	plain := map[string]any{"path": "plain"}
	const tokens = 1600
	ctx := WithResultBudget(t.Context(), tokens)
	out, err := s.Execute(ctx, "read_file", anchor, nil)
	if !errors.Is(err, errResultBudget) || out.OK || before == "" || latest("anchor") != before {
		t.Fatalf("rejected single page advanced edit permission: %v", err)
	}
	args := map[string]any{"files": []any{anchor, plain, map[string]any{"path": "small"}}}
	if _, err := s.Execute(WithResultBudget(t.Context(), 1), "read_file", args, nil); !errors.Is(err, errResultBudget) || latest("plain") != "" || latest("small") != "" || latest("anchor") != before {
		t.Fatalf("unreturnable batch changed read state: %v", err)
	}
	out, err = s.Execute(ctx, "read_file", args, nil)
	var batch struct{ Results []batchReadRow }
	if err != nil || out.OK || window.Estimate(out.Content) > tokens || json.Unmarshal([]byte(out.Content), &batch) != nil || len(batch.Results) != 3 {
		t.Fatalf("invalid partial batch: %.200s (%v)", out.Content, err)
	}
	a, b, c := batch.Results[0], batch.Results[1], batch.Results[2]
	if a.OK || a.Error == "" || a.Rev != "" || latest("anchor") != before {
		t.Error("omitted page published a revision or replaced an older read")
	}
	if !b.OK || !b.Truncated || b.Content == "" || !strings.HasPrefix(body, b.Content) || b.Rev != editing.RevOf([]byte(body)) || latest("plain") != b.Rev {
		t.Error("visible UTF-8 preview needs the full-file revision")
	}
	if !c.OK || c.Content != "end" || c.Truncated || latest("small") != editing.RevOf([]byte("end")) {
		t.Error("later small file lost")
	}
}

func TestStepBudgetBinaryReadError(t *testing.T) {
	root := t.TempDir()
	s := newEditingSet(t, root)
	// A short native path can still expand past the share in the agent's JSON error.
	name := strings.Repeat("&", 100) + "/image.png"
	writeTestFile(t, root, name, "abc\x00")
	args := map[string]any{"path": name}
	const tokens = 128
	out, err := s.Execute(WithResultBudget(t.Context(), tokens), "read_file", args, nil)
	if out.OK || err == nil || s.edit.LatestRev(s.actor(), filepath.Join(root, name)) != "" {
		t.Fatal("binary read succeeded or registered an edit snapshot")
	}
	wrapped, _ := json.Marshal(map[string]string{"error": err.Error()})
	if cost := window.Estimate(string(wrapped)); cost > tokens {
		t.Fatalf("binary diagnostic costs %d tokens, want at most %d", cost, tokens)
	}
	for _, part := range []string{"NUL", "4 bytes", "metadata", "image.png"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("lost %q in %v", part, err)
		}
	}
	if _, err := s.Execute(WithResultBudget(t.Context(), 1), "read_file", args, nil); !errors.Is(err, errResultBudget) {
		t.Fatalf("over-budget diagnostic: %v", err)
	}
}

func TestStepBudgetHighEscapePreview(t *testing.T) {
	root := t.TempDir()
	s := newEditingSet(t, root)
	path, body := strings.Repeat("p", 40), strings.Repeat("<br>", 2048)
	if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	files := make([]any, 8)
	for i := range files {
		files[i] = map[string]any{"path": path}
	}
	const tokens = 1600
	out, err := s.Execute(WithResultBudget(t.Context(), tokens), "read_file", map[string]any{"files": files}, nil)
	var batch struct{ Results []batchReadRow }
	if err != nil || window.Estimate(out.Content) > tokens || json.Unmarshal([]byte(out.Content), &batch) != nil || len(batch.Results) != len(files) {
		t.Fatalf("invalid batch: %.200s (%v)", out.Content, err)
	}
	for i, row := range batch.Results {
		if !row.OK || row.Content == "" || !strings.HasPrefix(body, row.Content) || !row.Truncated || row.Rev != editing.RevOf([]byte(body)) {
			t.Fatalf("lost a preview that fits at index %d: %+v", i, row)
		}
	}
}

func TestStepBudgetDirectoryResults(t *testing.T) {
	root := t.TempDir()
	s := newEditingSet(t, root)
	for i := range 40 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("test-%02d.txt", i)), []byte("a\nb\nc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const limit = 220
	for name, args := range map[string]map[string]any{
		"list_dir": {"path": "."}, "find_files": {"pattern": "**/*.txt"}, "search_text": {"query": "b", "context": 1},
	} {
		out, err := s.Execute(WithResultBudget(t.Context(), limit), name, args, nil)
		var result struct {
			Entries []struct{ Name string }
			Paths   []string
			Matches []struct {
				Before, After []string
				Text          string
			}
			Truncated bool
		}
		if err != nil || !out.OK || window.Estimate(out.Content) > limit || json.Unmarshal([]byte(out.Content), &result) != nil || !result.Truncated || len(result.Paths)+len(result.Entries)+len(result.Matches) == 0 {
			t.Fatalf("%s: expected bounded whole rows, got %.160s (%v)", name, out.Content, err)
		}
		for _, m := range result.Matches {
			if m.Text != "b" || strings.Join(m.Before, "") != "a" || strings.Join(m.After, "") != "c" {
				t.Fatal("lost context from a retained match")
			}
		}
	}
}
