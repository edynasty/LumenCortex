package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// The context pickers are native modal dialogs; the workspace can be switched while one is open.
// Paths chosen for workspace A must not be attached once B (or a newer generation of A) owns the
// window: they are refused instead of being resolved against whatever is open on return.
func TestW1SubWP1ContextPickersRefuseAnOwnerChangedWhileTheDialogWasOpen(t *testing.T) {
	a := pickerWorkspace(t, "a.txt")
	b := pickerWorkspace(t, "b.txt")
	app := newTestApp(t)
	defer app.shutdown(context.Background())
	open := func(path string) {
		t.Helper()
		if _, err := app.OpenWorkspace(path); err != nil {
			t.Fatal(err)
		}
	}
	pick := func(during func(), file string) ([]string, []string, error, error) {
		t.Helper()
		app.openFilesDialog = func(context.Context, wailsruntime.OpenDialogOptions) ([]string, error) {
			during()
			return []string{filepath.Join(app.backend.WorkspacePath(), file)}, nil
		}
		app.openDirectoryDialog = func(context.Context, wailsruntime.OpenDialogOptions) (string, error) {
			during()
			return filepath.Join(app.backend.WorkspacePath(), "notes"), nil
		}
		files, filesErr := app.PickContextFiles()
		dirs, dirsErr := app.PickContextDirectory()
		return files, dirs, filesErr, dirsErr
	}

	open(a)
	files, dirs, filesErr, dirsErr := pick(func() {}, "a.txt")
	if filesErr != nil || dirsErr != nil || len(files) != 1 || files[0] != "a.txt" || len(dirs) != 1 || dirs[0] != "notes" {
		t.Fatalf("unchanged owner: files=%v %v dirs=%v %v", files, filesErr, dirs, dirsErr)
	}

	cases := []struct {
		name   string
		during func()
		file   string
	}{
		{"A -> B", func() { open(b) }, "b.txt"},
		{"A -> B -> A", func() { open(b); open(a) }, "a.txt"},
	}
	for _, c := range cases {
		open(a)
		before := app.backend.Owner()
		// Each picker opens once per call; reopen A between the two pickers so both start from A.
		app.openFilesDialog = func(context.Context, wailsruntime.OpenDialogOptions) ([]string, error) {
			c.during()
			return []string{filepath.Join(app.backend.WorkspacePath(), c.file)}, nil
		}
		if paths, err := app.PickContextFiles(); !errors.Is(err, backend.ErrWorkspaceChanged) {
			t.Fatalf("%s files: want ErrWorkspaceChanged, got %v %v", c.name, paths, err)
		}
		open(a)
		app.openDirectoryDialog = func(context.Context, wailsruntime.OpenDialogOptions) (string, error) {
			c.during()
			return filepath.Join(app.backend.WorkspacePath(), "notes"), nil
		}
		if paths, err := app.PickContextDirectory(); !errors.Is(err, backend.ErrWorkspaceChanged) {
			t.Fatalf("%s directory: want ErrWorkspaceChanged, got %v %v", c.name, paths, err)
		}
		if after := app.backend.Owner(); after.Generation == before.Generation {
			t.Fatalf("%s: the switch did not install a new generation", c.name)
		}
	}
}

// NEON-W1-N04: with no workspace open the pickers refuse before any dialog opens, from the one Owner
// snapshot that would also give the dialog its folder.
func TestW1SubWP1bContextPickersRefuseWithoutAnOwnerBeforeTheDialog(t *testing.T) {
	app := newTestApp(t)
	defer app.shutdown(context.Background())
	app.openFilesDialog = func(context.Context, wailsruntime.OpenDialogOptions) ([]string, error) {
		t.Fatal("the files dialog opened without a workspace")
		return nil, nil
	}
	app.openDirectoryDialog = func(context.Context, wailsruntime.OpenDialogOptions) (string, error) {
		t.Fatal("the directory dialog opened without a workspace")
		return "", nil
	}
	if _, err := app.PickContextFiles(); !errors.Is(err, backend.ErrNoWorkspace) {
		t.Fatalf("files: want ErrNoWorkspace, got %v", err)
	}
	if _, err := app.PickContextDirectory(); !errors.Is(err, backend.ErrNoWorkspace) {
		t.Fatalf("directory: want ErrNoWorkspace, got %v", err)
	}
	// The dialog opens at the snapshot's workspace.
	ws := pickerWorkspace(t, "a.txt")
	if _, err := app.OpenWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	var folder string
	app.openFilesDialog = func(_ context.Context, options wailsruntime.OpenDialogOptions) ([]string, error) {
		folder = options.DefaultDirectory
		return nil, nil
	}
	if _, err := app.PickContextFiles(); err != nil || folder != app.backend.Owner().Workspace {
		t.Fatalf("dialog folder %q (owner %q), err %v", folder, app.backend.Owner().Workspace, err)
	}
}

func pickerWorkspace(t *testing.T, file string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, file), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}
