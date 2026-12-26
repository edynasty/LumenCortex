package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/runlock"
)

func TestTitleLockRejectsLinksAfterOpen(t *testing.T) {
	for _, kind := range []string{"directory", "symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			s := openMetadataStore(t, "{}")
			dir := s.titleLockDir()
			outside := t.TempDir()
			target := filepath.Join(outside, "s.lock")
			if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "s.lock")
			if kind == "directory" {
				if err := os.Symlink(outside, dir); err != nil {
					t.Skipf("directory symlinks unavailable: %v", err)
				}
			} else {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				link := os.Symlink
				if kind == "hardlink" {
					link = os.Link
				}
				if err := link(target, path); err != nil {
					t.Skipf("links unavailable: %v", err)
				}
			}
			if lock, err := s.AcquireTitle("s"); err == nil {
				lock.Release()
				t.Error("acquired linked title lock")
			}
			if _, err := runlock.ExclusiveHeld(dir, "s"); err == nil {
				t.Error("accepted linked title lock during recovery probe")
			}
			s.RemoveTitleLock("s")
			if got, err := os.ReadFile(target); err != nil || string(got) != "keep" {
				t.Fatalf("changed external file: %q, %v", got, err)
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatalf("removed linked lock: %v", err)
			}
		})
	}
}
