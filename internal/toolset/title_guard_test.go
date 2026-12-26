package toolset

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestManyTitleLocksKeepFileToolsWorking(t *testing.T) {
	f := newGuardFixture(t)
	for _, base := range []string{f.legacy, f.insideExt} {
		dir := filepath.Join(base, "titles")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for i := range maxProtectedEntries {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("session-%d.lock", i)), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(dir, "session-0.lock")
		if err := f.call("read_file", map[string]any{"path": path}); !isProtected(err) {
			t.Fatalf("title lock %s: %v, want ErrProtectedPath", path, err)
		}
		if err := f.call("write_file", map[string]any{"path": filepath.Join(dir, "new.lock"), "content": "x"}); !isProtected(err) {
			t.Fatalf("created lock in %s: %v, want ErrProtectedPath", dir, err)
		}
	}
	if err := f.call("read_file", map[string]any{"path": "a.txt"}); err != nil {
		t.Fatalf("ordinary read: %v", err)
	}
	if err := f.call("write_file", map[string]any{"path": "b.txt", "content": "ordinary"}); err != nil {
		t.Fatalf("ordinary write: %v", err)
	}
}
