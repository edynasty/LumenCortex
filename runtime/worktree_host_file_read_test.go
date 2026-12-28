package runtime

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/editing"
)

func TestReadWorkspaceFileReportsTextShapeAndTheEditingRevision(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		raw, content, eol string
		bom               bool
	}{
		"lf":       {raw: "package main\n\nfunc main() {}\n", content: "package main\n\nfunc main() {}\n", eol: "lf"},
		"bom crlf": {raw: "\uFEFFline one\r\nline two\r\n", content: "line one\r\nline two\r\n", eol: "crlf", bom: true},
		"mixed":    {raw: "a\nb\r\nc", content: "a\nb\r\nc", eol: "crlf"},
		"empty":    {raw: "", content: "", eol: "lf"},
	} {
		path := filepath.Join(engine.workspace, "src", name+".txt")
		writeFile(t, path, tc.raw)
		got, err := engine.ReadWorkspaceFile(ctx, filepath.Join("src", name+".txt"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		rev, err := engine.FileRevision(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		want := WorkspaceFile{Path: "src/" + name + ".txt", Revision: rev, Size: int64(len(tc.raw)), Content: tc.content, BOM: tc.bom, EOL: tc.eol}
		if got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
		// The host and the edit engine agree on the shape of the same bytes.
		if doc := editing.DecodeDoc([]byte(tc.raw)); doc.BOM != got.BOM || doc.EOL != got.EOL || doc.Rev != got.Revision {
			t.Errorf("%s: DecodeDoc says bom=%v eol=%s rev=%s", name, doc.BOM, doc.EOL, doc.Rev)
		}
	}
}

func TestReadWorkspaceFileReportsBinaryWithoutContent(t *testing.T) {
	engine := &Engine{workspace: t.TempDir()}
	for name, raw := range map[string][]byte{
		"nul":          []byte("text\x00more"),
		"invalid utf8": {'a', 0xff, 0xfe, '\n'},
	} {
		writeFile(t, filepath.Join(engine.workspace, name), string(raw))
		got, err := engine.ReadWorkspaceFile(context.Background(), name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !got.Binary || got.Content != "" || got.EOL != "" || got.BOM || got.Size != int64(len(raw)) || got.Revision != editing.RevOf(raw) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestReadWorkspaceFileRefusals(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	if _, err := engine.ReadWorkspaceFile(ctx, "missing.go"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v, want fs.ErrNotExist", err)
	}
	if err := os.MkdirAll(filepath.Join(engine.workspace, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ReadWorkspaceFile(ctx, "pkg"); !errors.Is(err, ErrNotRegularFile) {
		t.Errorf("directory: %v, want ErrNotRegularFile", err)
	}
	if err := os.WriteFile(filepath.Join(engine.workspace, "big.bin"), bytes.Repeat([]byte("x"), editing.MaxFileBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ReadWorkspaceFile(ctx, "big.bin"); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("over the limit: %v, want ErrFileTooLarge", err)
	}
	if _, err := engine.ReadWorkspaceFile(ctx, filepath.Join("..", "elsewhere.txt")); err == nil {
		t.Error("a path out of the workspace was read")
	}
	// The engine's own protection is in force: a state file an earlier build keeps in .lumencortex.
	writeFile(t, filepath.Join(engine.workspace, ".lumencortex", "backups", "old.sql"), "STATE")
	if _, err := engine.ReadWorkspaceFile(ctx, ".lumencortex/backups/old.sql"); !errors.Is(err, ErrProtectedPath) {
		t.Errorf("state file: %v, want ErrProtectedPath", err)
	}
	// Project configuration in the same directory is an ordinary file.
	writeFile(t, filepath.Join(engine.workspace, ".lumencortex", "mcp.json"), "{}\n")
	if got, err := engine.ReadWorkspaceFile(ctx, ".lumencortex/mcp.json"); err != nil || got.Content != "{}\n" {
		t.Errorf("project configuration: %+v %v", got, err)
	}
}

func TestSessionReadWorkspaceFileReadsTheSessionsCheckout(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	initGitRepo(t, root)
	engine, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()

	local := newTestSession(t, engine, "local")
	got, err := engine.SessionReadWorkspaceFile(ctx, local.ID, "README.md")
	if err != nil || got.Content != "base\n" {
		t.Fatalf("local session: %+v %v", got, err)
	}

	isolated := newTestSession(t, engine, "isolated")
	identity, err := engine.AttachWorktree(ctx, isolated.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(identity.Path, "README.md"), "changed in worktree\n")
	got, err = engine.SessionReadWorkspaceFile(ctx, isolated.ID, "README.md")
	if err != nil || got.Content != "changed in worktree\n" || got.Path != "README.md" {
		t.Fatalf("worktree session: %+v %v", got, err)
	}
	if main, err := engine.ReadWorkspaceFile(ctx, "README.md"); err != nil || main.Content != "base\n" || main.Revision == got.Revision {
		t.Fatalf("the workspace read must not see the worktree: %+v %v", main, err)
	}
	// The worktree is the boundary: the main checkout's copy is outside it.
	if _, err := engine.SessionReadWorkspaceFile(ctx, isolated.ID, filepath.Join(root, "README.md")); err == nil {
		t.Error("an isolated session read the main checkout")
	}

	if err := os.RemoveAll(identity.Path); err != nil {
		t.Fatal(err)
	}
	var missing *WorktreeMissingError
	if _, err := engine.SessionReadWorkspaceFile(ctx, isolated.ID, "README.md"); !errors.As(err, &missing) {
		t.Fatalf("removed worktree: %v, want WorktreeMissingError", err)
	}
}
