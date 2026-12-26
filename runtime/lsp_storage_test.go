package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLSPHostCannotReadCustomStateInsideWorkspace(t *testing.T) {
	isolatedState(t)
	ws := newWorkspace(t)
	root := filepath.Join(ws, "state")
	useGlobalConfig(t, lspConfig(fakeLSPServer(t), fmt.Sprintf(`"storage":{"dir":%q}`, root)))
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
	if _, err := e.LSPDiagnostics(t.Context(), "", "alias.go"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("host read a linked lock: %v", err)
	}
	if _, err := e.LSPHover(t.Context(), "", path, 1, 1); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("host read custom state: %v", err)
	}
	if _, err := e.LSPHover(t.Context(), "", "main.go", 1, 1); err != nil {
		t.Fatalf("ordinary host read: %v", err)
	}
}
