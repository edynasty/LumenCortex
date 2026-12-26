package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/lsp"
)

func TestLSPHostCannotReadCustomStateInsideWorkspace(t *testing.T) {
	isolatedState(t)
	ws := newWorkspace(t)
	root := filepath.Join(ws, "state")
	startLog := filepath.Join(t.TempDir(), "starts")
	useGlobalConfig(t, modelConfig(fmt.Sprintf(`"storage":{"dir":%q},"lsp":{"servers":{"go":{"command":%q,"args":["-start-log",%q]}}}`, root, fakeLSPServer(t), startLog)))
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e := openWorkspace(t, ws)
	path := filepath.Join(e.repoDir, "titles", "secret.go")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, filepath.Join(ws, "alias.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(ws, "link.go")); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, input := range []string{path, "alias.go", " link.go "} {
		refused := func(method string, err error) {
			t.Helper()
			if !errors.Is(err, ErrProtectedPath) {
				t.Fatalf("%s did not refuse %q: %v", method, input, err)
			}
		}
		_, err := e.LSPHover(ctx, "", input, 1, 1)
		refused("hover", err)
		_, err = e.LSPDefinition(ctx, "", input, 1, 1)
		refused("definition", err)
		_, err = e.LSPReferences(ctx, "", input, 1, 1, false)
		refused("references", err)
		_, err = e.LSPDocumentSymbols(ctx, "", input)
		refused("document symbols", err)
		_, err = e.LSPDiagnostics(ctx, "", input)
		refused("diagnostics", err)
		_, err = e.LSPRename(ctx, "", input, 1, 1, "Other")
		refused("rename", err)
	}
	statuses, err := e.LSPStatus(ctx, "")
	if err != nil || len(statuses) != 1 || statuses[0].State != lsp.StateStopped || statuses[0].PID != 0 || statuses[0].StartedAt != nil {
		t.Fatalf("server after refused requests: %+v, %v", statuses, err)
	}
	if _, err := os.Stat(startLog); !os.IsNotExist(err) {
		t.Fatalf("refused request started the server: %v", err)
	}
	if _, err := e.LSPHover(t.Context(), "", "main.go", 1, 1); err != nil {
		t.Fatalf("ordinary host read: %v", err)
	}
	if log, err := os.ReadFile(startLog); err != nil || len(log) == 0 {
		t.Fatalf("ordinary host read did not record a server start: %q, %v", log, err)
	}
}
