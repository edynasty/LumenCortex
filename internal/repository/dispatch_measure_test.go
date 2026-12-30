//go:build darwin || linux

package repository

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func TestDispatchMeasuresEveryLayer(t *testing.T) {
	_, root := witnessRepo(t)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(data))
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	base, err := CaptureDispatchBaseline(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	spec := dispatch.Spec{Paths: []string{"deps", "asset"}, Limits: dispatch.Limits{Files: 2, Bytes: 6, PatchBytes: 100}}
	measure := func() dispatch.Changes {
		t.Helper()
		c, err := MeasureDispatchChanges(t.Context(), base, spec)
		if err != nil || !c.Complete {
			t.Fatal(c, err)
		}
		return c
	}
	if c := measure(); c.Files != 0 || c.Digest != c.Baseline || !c.WithinLimits || !c.WithinScope {
		t.Fatal(c)
	}
	write("deps/a/b/x.js", "ab")
	write("asset", "\x00\x01")
	if c := measure(); c.Files != 2 || c.Bytes != 6 || !c.WithinScope || !c.WithinLimits || c.Baseline == c.Digest {
		t.Fatal(c)
	}
	write(".gitignore", "staged only")
	git("add", ".gitignore")
	write(".gitignore", "deps/\n")
	if c := measure(); c.Files != 3 || c.WithinScope || c.WithinLimits {
		t.Fatal(c)
	}
	git("commit", "-qm", "staged")
	if err := os.Symlink("/does/not/exist", filepath.Join(root, "external")); err != nil {
		t.Fatal(err)
	}
	spec.Paths = []string{"."}
	if c := measure(); c.Files != 4 || c.WithinScope || c.WithinLimits {
		t.Fatal(c)
	}
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	if c, err := MeasureDispatchChanges(t.Context(), base, spec); err == nil || c.Complete {
		t.Fatal("lost checkout reported complete")
	}
}
