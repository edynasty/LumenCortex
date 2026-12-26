package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestStorageCustomRefusesMissingIndexedState(t *testing.T) {
	requireGit(t)
	isolatedState(t)
	ws := newWorkspace(t)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		t.Run(stateDBFile+suffix, func(t *testing.T) {
			repo := newWorkspace(t)
			initGitRepo(t, repo)
			root := filepath.Join(repo, "state")
			useGlobalConfig(t, fmt.Sprintf(`{"storage":{"dir":%q}}`, root))
			rel := filepath.Join("state", "workspaces", workspaceKey(ws), stateDBFile+suffix)
			file := filepath.Join(repo, rel)
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("tracked"), 0o600); err != nil {
				t.Fatal(err)
			}
			gitIn(t, repo, "add", "-f", "--", filepath.ToSlash(rel))
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			e, err := Open(Options{Workspace: ws})
			if e != nil {
				e.Close()
			}
			if !errors.Is(err, ErrRepositoryCarriedState) {
				t.Fatalf("missing tracked %s: %v", rel, err)
			}
			if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused open recreated custom state: %v", err)
			}
		})
	}
}

func TestStorageWorkspaceRefusesLinkedTitleDirectoryBeforeCreation(t *testing.T) {
	isolatedState(t)
	useGlobalConfig(t, `{"storage":{"mode":"workspace"}}`)
	ws, outside := newWorkspace(t), newWorkspace(t)
	dir := filepath.Join(ws, legacyDirName)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "titles")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if e, err := Open(Options{Workspace: ws}); err == nil {
		e.Close()
		t.Fatal("opened workspace with linked title directory")
	}
	for _, name := range []string{".gitignore", "db.lock", stateDBFile} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("refused open created %s: %v", name, err)
		}
	}
}
