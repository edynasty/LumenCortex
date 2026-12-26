//go:build unix

package skills

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestMenuSkipsFIFOSkillsAndRejectsFIFOState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	r := lcRegistry(t, root, "")
	writeSkill(t, filepath.Join(root, "ok"), "ordinary skill")
	bad := filepath.Join(root, "pipe")
	if err := os.Mkdir(bad, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(bad, "SKILL.md"), r.statePath(ScopeGlobal)} {
		if err := syscall.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		var items []Skill
		var err error
		go func() {
			items, err = r.Eligible(false)
			close(done)
		}()
		select {
		case <-time.After(3 * time.Second):
			if f, e := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0); e == nil {
				f.Close()
			}
			t.Fatalf("discovery blocked on %s", path)
		case <-done:
		}
		if filepath.Base(path) == "SKILL.md" {
			if err != nil || len(items) != 1 || items[0].ID != "ok" {
				t.Fatalf("FIFO skill not isolated: %v, %v", items, err)
			}
		} else if err == nil || len(items) != 0 {
			t.Fatalf("unreadable enablement must not grant access: %v, %v", items, err)
		}
	}
}
