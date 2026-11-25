package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/protocol"
)

// failureCode reads the refusal code of a pre-commit replace or write failure.
func failureCode(t *testing.T, result protocol.ToolResult) string {
	t.Helper()
	if result.OK {
		t.Fatalf("expected a refusal, got OK: %s", result.Content)
	}
	var payload struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatalf("refusal is not JSON: %v in %q", err, result.Content)
	}
	return payload.Code
}

func TestV2ReplaceRefusesStaleExplicitBaseRev(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "alpha\nbeta\n")
	set := newEditingSet(t, root)
	rev, _ := readAnchors(t, set, "a.txt", nil)
	writeTestFile(t, root, "a.txt", "alpha\nbeta changed\n")

	result := callTool(t, set, "replace_in_file", map[string]any{
		"path": "a.txt", "old_text": "alpha", "new_text": "omega", "base_rev": rev,
	})
	if code := failureCode(t, result); code != editing.CodeConflict {
		t.Fatalf("code = %q, want %q: %s", code, editing.CodeConflict, result.Content)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "alpha\nbeta changed\n" {
		t.Fatalf("refused replace wrote the file: %q", got)
	}
}

func TestV2ReplaceRefusesStaleImplicitReadEvenWhenFragmentUnchanged(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "target one\nkeep\n")
	set := newEditingSet(t, root)
	readAnchors(t, set, "a.txt", nil)
	writeTestFile(t, root, "a.txt", "target one\nother writer\n")

	result := callTool(t, set, "replace_in_file", map[string]any{
		"path": "a.txt", "old_text": "target one", "new_text": "target two",
	})
	if code := failureCode(t, result); code != editing.CodeConflict {
		t.Fatalf("code = %q, want %q: %s", code, editing.CodeConflict, result.Content)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "target one\nother writer\n" {
		t.Fatalf("refused replace wrote the file: %q", got)
	}
}

func TestV2ReplaceFreshReadSucceeds(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "alpha\nbeta\n")
	set := newEditingSet(t, root)
	readAnchors(t, set, "a.txt", nil)
	writeTestFile(t, root, "a.txt", "alpha\nbeta changed\n")
	rev, _ := readAnchors(t, set, "a.txt", nil)

	result := callTool(t, set, "replace_in_file", map[string]any{
		"path": "a.txt", "old_text": "alpha", "new_text": "omega", "base_rev": rev,
	})
	if !result.OK {
		t.Fatalf("fresh replace refused: %s", result.Content)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "omega\nbeta changed\n" {
		t.Fatalf("file = %q", got)
	}
}

func TestV2ReplaceRejectsOverlappingMatchUnchanged(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "aaa")
	set := newEditingSet(t, root)

	_, err := set.Execute(context.Background(), "replace_in_file", map[string]any{
		"path": "a.txt", "old_text": "aa", "new_text": "b",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "old_text is ambiguous; include more surrounding text") {
		t.Fatalf("err = %v, want the ambiguity refusal", err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "aaa" {
		t.Fatalf("ambiguous replace wrote the file: %q", got)
	}
}

func TestV2ReplaceNotFoundNamesWhitespaceReread(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "alpha\n")
	set := newEditingSet(t, root)

	_, err := set.Execute(context.Background(), "replace_in_file", map[string]any{
		"path": "a.txt", "old_text": "alpha ", "new_text": "b",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "old_text not found; reread the current text including whitespace") {
		t.Fatalf("err = %v, want the not-found refusal", err)
	}
}

func TestV2ReadRangeImpliesAnchorsForRequestedRowsOnly(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "one\ntwo\nthree\n")
	set := newEditingSet(t, root)

	result := callTool(t, set, "read_file", map[string]any{"path": "a.txt", "start_line": 2, "end_line": 2})
	if !result.OK {
		t.Fatalf("range read refused: %s", result.Content)
	}
	if !strings.Contains(result.Content, "rev=") {
		t.Fatalf("range read has no revision header: %q", result.Content)
	}
	rows := 0
	for _, line := range strings.Split(result.Content, "\n") {
		if strings.Contains(line, "|") && strings.Contains(line, ":") && !strings.HasPrefix(line, "#") {
			rows++
			if !strings.HasPrefix(line, "2:") || !strings.Contains(line, "|two") {
				t.Fatalf("range read showed an unrequested row: %q", line)
			}
		}
	}
	if rows != 1 {
		t.Fatalf("range read showed %d rows, want 1: %q", rows, result.Content)
	}
}

func TestV2ReadExplicitAnchorsFalseWithRangeIsDiagnosed(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "one\ntwo\nthree\n")
	set := newEditingSet(t, root)

	result, err := set.Execute(context.Background(), "read_file", map[string]any{
		"path": "a.txt", "start_line": 2, "anchors": false,
	}, nil)
	if err == nil {
		if result.OK {
			t.Fatalf("anchors=false with a range was a silent read: %s", result.Content)
		}
		err = errors.New(result.Content)
	}
	if !strings.Contains(err.Error(), "anchors") {
		t.Fatalf("diagnosis does not name anchors: %v", err)
	}
}

func TestV2PlainReadStaysJSON(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "one\ntwo\n")
	set := newEditingSet(t, root)

	result := callTool(t, set, "read_file", map[string]any{"path": "a.txt"})
	var body struct {
		Content string `json:"content"`
		Rev     string `json:"rev"`
	}
	if err := json.Unmarshal([]byte(result.Content), &body); err != nil {
		t.Fatalf("plain read is not JSON: %v in %q", err, result.Content)
	}
	if body.Content != "one\ntwo\n" || body.Rev == "" {
		t.Fatalf("plain read body = %+v", body)
	}
}

func TestV2SearchTextReportsOneBasedLines(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "first\nneedle here\nthird\n")
	set := newEditingSet(t, root)

	result := callTool(t, set, "search_text", map[string]any{"query": "needle"})
	var body struct {
		Matches []struct {
			Path string `json:"path"`
			Line int    `json:"line"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(result.Content), &body); err != nil {
		t.Fatalf("search result is not JSON: %v in %q", err, result.Content)
	}
	if len(body.Matches) != 1 || body.Matches[0].Line != 2 {
		t.Fatalf("matches = %+v, want one match on line 2", body.Matches)
	}
}

// A plain read whose view was invalidated in this session is refused for a replacement until the file is
// read again; the refusal leaves the file unchanged and a fresh read succeeds.
func TestV2ReplaceAfterInvalidatedReadRequiresReread(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "alpha\n")
	set := newEditingSet(t, root)
	callTool(t, set, "read_file", map[string]any{"path": "a.txt"})
	set.edit.Snapshots().InvalidatePath(set.actor().Session, editing.CanonicalPath(filepath.Join(root, "a.txt")))

	result := callTool(t, set, "replace_in_file", map[string]any{"path": "a.txt", "old_text": "alpha", "new_text": "omega"})
	if code := failureCode(t, result); code != editing.CodeUnknownRev {
		t.Fatalf("code = %q, want %q: %s", code, editing.CodeUnknownRev, result.Content)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "alpha\n" {
		t.Fatalf("refused replace wrote the file: %q", got)
	}

	readAnchors(t, set, "a.txt", nil)
	result = callTool(t, set, "replace_in_file", map[string]any{"path": "a.txt", "old_text": "alpha", "new_text": "omega"})
	if !result.OK {
		t.Fatalf("replace after reread refused: %s", result.Content)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "omega\n" {
		t.Fatalf("file = %q", got)
	}
}
