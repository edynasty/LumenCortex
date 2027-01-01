package backend

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// openNotebookRuntime opens a workspace whose Core opt-in execution configuration is empty: the
// notebook tests below exercise storage, import/export and compare-and-set, never a worker.
func openNotebookRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	writeFile(t, useConfigDir(t), `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`)
	workspace := t.TempDir()
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), workspace); err != nil {
		t.Fatal(err)
	}
	trustOpen(t, r)
	session, err := r.CreateSession(context.Background(), "notebook")
	if err != nil {
		t.Fatal(err)
	}
	return r, session.ID
}

func TestExecutionNotebookCRUDAndPersistence(t *testing.T) {
	r, sessionID := openNotebookRuntime(t)
	ctx := context.Background()

	created, err := r.CreateExecutionNotebook(ctx, sessionID, "Analysis", "")
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "Analysis" || created.Version != 1 {
		t.Fatalf("created = %#v", created)
	}

	added, err := r.AddExecutionCell(ctx, sessionID, created.ID, ExecutionCell{
		CellType: "code", Source: "print(1)", Metadata: lcx.ExecutionCellMetadata{LC: &lcx.ExecutionCellLC{Language: "python"}},
	}, -1, created.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(added.Document.Cells) != 1 || added.Version != 2 {
		t.Fatalf("added = %#v", added)
	}
	if added.Document.Cells[0].Metadata.LC == nil || added.Document.Cells[0].Metadata.LC.Language != "python" {
		t.Fatalf("cell language = %#v", added.Document.Cells[0].Metadata)
	}

	// A stale version is refused and writes nothing.
	if _, err := r.AddExecutionCell(ctx, sessionID, created.ID, ExecutionCell{CellType: "markdown", Source: "note"}, -1, 1); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("stale write = %v, want PRECONDITION_FAILED", err)
	}

	list, err := r.ExecutionNotebooks(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Title != "Analysis" || list[0].Version != added.Version {
		t.Fatalf("list = %#v", list)
	}

	read, err := r.ExecutionNotebook(ctx, sessionID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Document.Cells) != 1 || string(read.Document.Cells[0].Source) != "print(1)" {
		t.Fatalf("read = %#v", read)
	}

	if err := r.DeleteExecutionNotebook(ctx, sessionID, created.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := r.ExecutionNotebooks(ctx, sessionID); err != nil || len(list) != 0 {
		t.Fatalf("after delete: %#v, %v", list, err)
	}
}

func TestNotebookFileReadBound(t *testing.T) {
	const limit = lcx.ExecutionNotebookMaxImportBytes
	path := filepath.Join(t.TempDir(), "input.ipynb")
	atLimit := strings.Repeat("a", limit)
	if err := os.WriteFile(path, []byte(atLimit), 0o600); err != nil {
		t.Fatal(err)
	}
	if text, err := readNotebookFile(path); err != nil || text != atLimit {
		t.Fatalf("exactly at the limit: read %d bytes, err=%v", len(text), err)
	}
	// This is what the descriptor can yield even after a successful size check.
	grown := strings.NewReader(atLimit + "xyz")
	if text, err := readNotebookData(grown, path); err == nil || text != "" || grown.Len() != 2 {
		t.Fatalf("oversize: returned=%d unread=%d err=%v", len(text), grown.Len(), err)
	}
	if text, err := readNotebookFile(os.DevNull); err == nil || text != "" {
		t.Fatal("read a device as a notebook")
	}
}

func TestExecutionNotebookImportExportFiles(t *testing.T) {
	r, sessionID := openNotebookRuntime(t)
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "in.ipynb")
	notebook := `{"nbformat": 4, "nbformat_minor": 5, "metadata": {"language_info": {"name": "python"}},
 "cells": [{"cell_type": "code", "metadata": {}, "source": "1 + 1", "outputs": [], "execution_count": null}]}`
	if err := os.WriteFile(source, []byte(notebook), 0o600); err != nil {
		t.Fatal(err)
	}

	imported, err := r.ImportExecutionNotebookFile(ctx, sessionID, "Imported", source)
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.Document.Cells) != 1 || imported.Document.DefaultLanguage() != "python" {
		t.Fatalf("imported = %#v", imported)
	}

	target := filepath.Join(dir, "out")
	saved, err := r.ExportExecutionNotebookFile(ctx, sessionID, imported.ID, target)
	if err != nil {
		t.Fatal(err)
	}
	if saved != target+".ipynb" {
		t.Fatalf("saved path = %q", saved)
	}
	written, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(written, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["nbformat"] != float64(4) {
		t.Fatalf("exported nbformat = %v", decoded["nbformat"])
	}

	// A directory is refused before anything is read, and an oversized file is refused by size.
	if _, err := r.ImportExecutionNotebookFile(ctx, sessionID, "Directory", dir); err == nil {
		t.Fatal("a directory was imported")
	}
	big := filepath.Join(dir, "big.ipynb")
	if err := os.WriteFile(big, make([]byte, lcx.ExecutionNotebookMaxImportBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ImportExecutionNotebookFile(ctx, sessionID, "Big", big); err == nil {
		t.Fatal("an oversized notebook was imported")
	} else if !strings.Contains(err.Error(), "byte notebook limit") {
		t.Fatalf("oversized import error = %v", err)
	}
}

// TestExecutionNotebookRunNeedsTheNotebook: running a cell of a notebook that does not exist fails
// before any kernel is considered, so the page can report it without starting a worker.
func TestExecutionNotebookRunNeedsTheNotebook(t *testing.T) {
	r, sessionID := openNotebookRuntime(t)
	if _, err := r.RunExecutionCell(context.Background(), sessionID, "missing", "cell"); err == nil {
		t.Fatal("running a cell of an unknown notebook succeeded")
	}
	if _, err := r.RunExecutionNotebook(context.Background(), sessionID, "missing", false); err == nil {
		t.Fatal("running an unknown notebook succeeded")
	}
}
