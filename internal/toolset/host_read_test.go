package toolset

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/editing"
)

// The routes to LumenCortex state are covered with the other file tools in guard_test.go; these are
// the host read's own contract: what it returns, what it refuses besides state, and the size limit.

func TestHostReadReturnsTheFileAndItsCheckoutRelativePath(t *testing.T) {
	ws := realDir(t)
	put(t, filepath.Join(ws, "pkg", "main.go"), "package main\n")
	raw, rel, err := ReadHostFile(context.Background(), ws, Protected{}, filepath.Join("pkg", ".", "main.go"))
	if err != nil || string(raw) != "package main\n" || rel != "pkg/main.go" {
		t.Fatalf("got %q %q %v", raw, rel, err)
	}
	if _, rel, err := ReadHostFile(context.Background(), ws, Protected{}, filepath.Join(ws, "pkg", "main.go")); err != nil || rel != "pkg/main.go" {
		t.Fatalf("absolute path inside the checkout: %q %v", rel, err)
	}
}

func TestHostReadDoesNotExposePrivateBotState(t *testing.T) {
	root := realDir(t)
	bots := filepath.Join(root, "bots")
	memory := filepath.Join(bots, "muse", "MEMORY.md")
	put(t, memory, "private")
	if err := os.Link(memory, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{memory, "alias"} {
		data, _, err := ReadHostFile(t.Context(), root, Protected{PrivateRoot: bots}, path)
		if !errors.Is(err, ErrProtectedPath) || len(data) != 0 {
			t.Fatalf("read through %s: data=%q err=%v", path, data, err)
		}
	}
}

func TestHostReadStaysInsideTheCheckout(t *testing.T) {
	base := realDir(t)
	ws, outside := filepath.Join(base, "ws"), filepath.Join(base, "outside")
	put(t, filepath.Join(ws, "inside.txt"), "inside")
	put(t, filepath.Join(outside, "secret.txt"), "outside")
	for name, path := range map[string]string{
		"absolute": filepath.Join(outside, "secret.txt"),
		"dot-dot":  filepath.Join("..", "outside", "secret.txt"),
	} {
		if raw, _, err := ReadHostFile(context.Background(), ws, Protected{}, path); err == nil {
			t.Errorf("%s: read %q outside the checkout", name, raw)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(ws, "out-link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, "out-dir")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"out-link.txt", filepath.Join("out-dir", "secret.txt")} {
		if raw, _, err := ReadHostFile(context.Background(), ws, Protected{}, path); err == nil || !strings.Contains(err.Error(), "escapes workspace") {
			t.Errorf("%s: %q %v, want the workspace boundary", path, raw, err)
		}
	}
	// A link that stays inside is read, as read_file reads it.
	if err := os.Symlink("inside.txt", filepath.Join(ws, "in-link.txt")); err != nil {
		t.Fatal(err)
	}
	if raw, rel, err := ReadHostFile(context.Background(), ws, Protected{}, "in-link.txt"); err != nil || string(raw) != "inside" || rel != "in-link.txt" {
		t.Fatalf("in-checkout link: %q %q %v", raw, rel, err)
	}
}

// The path resolves to an ordinary file and is swapped for a link out of the checkout before the
// open: the descriptor is not the file the path resolves to inside, so nothing is returned.
func TestHostReadRefusesAFileSwappedOutOfTheCheckout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	base := realDir(t)
	ws, outside := filepath.Join(base, "ws"), filepath.Join(base, "outside")
	victim := filepath.Join(ws, "victim.txt")
	put(t, victim, "ordinary")
	put(t, filepath.Join(outside, "secret.txt"), "outside")
	swapped := false
	testHookBeforeOpen = func(path string) {
		if !swapped && path == victim {
			swapped = true
			os.Remove(victim)
			if err := os.Symlink(filepath.Join(outside, "secret.txt"), victim); err != nil {
				t.Error(err)
			}
		}
	}
	defer func() { testHookBeforeOpen = nil }()
	raw, _, err := ReadHostFile(context.Background(), ws, Protected{}, "victim.txt")
	if !swapped {
		t.Fatal("the hook never ran")
	}
	if err == nil {
		t.Fatalf("read %q through a link swapped in after resolve", raw)
	}
}

func TestHostReadDescriptorReplacedBeforeCAS(t *testing.T) {
	ws := realDir(t)
	guard := &Set{workspace: ws, realWorkspace: ws}
	path, next := filepath.Join(ws, "shared.txt"), filepath.Join(ws, "next.txt")
	put(t, path, "original")
	put(t, next, "winner")
	f, opened, err := guard.openRead(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows does not allow replacing an open file. Keep the descriptor's identity.
	if runtime.GOOS == "windows" {
		f.Close()
	} else {
		defer f.Close()
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	err = guard.verifyOpenedDescriptor(path, opened)
	if conflict, ok := editing.AsError(err); !ok || conflict.Code != editing.CodeConflict || conflict.Path != "shared.txt" {
		t.Fatalf("replaced descriptor: got %v, want conflict on shared.txt", err)
	}
	if raw, _, err := ReadHostFile(t.Context(), ws, Protected{}, "shared.txt"); err != nil || string(raw) != "winner" {
		t.Fatalf("re-read after conflict: %q, %v", raw, err)
	}
}

func TestHostReadRefusesWhatIsNotARegularFile(t *testing.T) {
	ws := realDir(t)
	if err := os.MkdirAll(filepath.Join(ws, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadHostFile(context.Background(), ws, Protected{}, "dir"); !errors.Is(err, ErrNotRegularFile) {
		t.Fatalf("directory: %v, want ErrNotRegularFile", err)
	}
	if _, _, err := ReadHostFile(context.Background(), ws, Protected{}, "missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v, want fs.ErrNotExist", err)
	}
}

func TestHostReadRefusesAFileOverTheLimitRatherThanCuttingIt(t *testing.T) {
	ws := realDir(t)
	at := bytes.Repeat([]byte("a"), editing.MaxFileBytes)
	if err := os.WriteFile(filepath.Join(ws, "at.txt"), at, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "over.txt"), append(at, 'b'), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, _, err := ReadHostFile(context.Background(), ws, Protected{}, "at.txt"); err != nil || len(raw) != editing.MaxFileBytes {
		t.Fatalf("a file at the limit: %d bytes, %v", len(raw), err)
	}
	if raw, _, err := ReadHostFile(context.Background(), ws, Protected{}, "over.txt"); !errors.Is(err, ErrFileTooLarge) || raw != nil {
		t.Fatalf("a file over the limit: %d bytes, %v, want ErrFileTooLarge", len(raw), err)
	}
}

func TestHostReadHonoursCancellation(t *testing.T) {
	ws := realDir(t)
	put(t, filepath.Join(ws, "a.txt"), "a")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := ReadHostFile(ctx, ws, Protected{}, "a.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
}

// The size is checked before the open and again on the bytes read: a file that passes the first check
// and grows before it is read is still refused, not cut to the limit (CR02-IR-F01).
func TestHostReadRefusesAFileThatGrowsPastTheLimitAfterItsStat(t *testing.T) {
	ws := realDir(t)
	victim := filepath.Join(ws, "growing.txt")
	if err := os.WriteFile(victim, bytes.Repeat([]byte("a"), editing.MaxFileBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	grew := false
	testHookBeforeOpen = func(path string) {
		if !grew && path == victim {
			grew = true
			f, err := os.OpenFile(victim, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			if _, err := f.WriteString("b"); err != nil {
				t.Error(err)
			}
		}
	}
	defer func() { testHookBeforeOpen = nil }()
	raw, _, err := ReadHostFile(context.Background(), ws, Protected{}, "growing.txt")
	if !grew {
		t.Fatal("the hook never ran")
	}
	if !errors.Is(err, ErrFileTooLarge) || raw != nil {
		t.Fatalf("a file grown past the limit after its stat: %d bytes, %v, want ErrFileTooLarge", len(raw), err)
	}
}

// The file type is checked before the open and again on the descriptor: a file swapped for a directory
// after the first check is refused as not a regular file, so the host can classify it (CR02-IR-F02).
func TestHostReadRefusesAFileSwappedForADirectoryAfterItsStat(t *testing.T) {
	ws := realDir(t)
	victim := filepath.Join(ws, "victim.txt")
	put(t, victim, "ordinary")
	swapped := false
	testHookBeforeOpen = func(path string) {
		if !swapped && path == victim {
			swapped = true
			if err := os.Remove(victim); err != nil {
				t.Error(err)
			}
			if err := os.Mkdir(victim, 0o755); err != nil {
				t.Error(err)
			}
		}
	}
	defer func() { testHookBeforeOpen = nil }()
	raw, _, err := ReadHostFile(context.Background(), ws, Protected{}, "victim.txt")
	if !swapped {
		t.Fatal("the hook never ran")
	}
	if !errors.Is(err, ErrNotRegularFile) || raw != nil {
		t.Fatalf("a file swapped for a directory after its stat: %q, %v, want ErrNotRegularFile", raw, err)
	}
}
