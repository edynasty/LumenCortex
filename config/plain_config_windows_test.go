package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

// Exercise native WriteFile/FlushFileBuffers and MoveFileExW, not a mock.
// This is ordinary, non-enrolled config only. Do not certify directory fsync.
func TestWindowsPlainConfigPublication(t *testing.T) {
	_, dir := env(t)
	path := filepath.Join(dir, FileName)
	first, err := Save(path, sample("p/a"), "")
	if err != nil || first == "" {
		t.Fatalf("new nested configuration: %q %v", first, err)
	}
	second, err := Save(path, sample("p/b"), first)
	if err != nil || first == second || second == "" {
		t.Fatalf("replace: %q %v", second, err)
	}
	if _, err = Save(path, sample("p/a"), first); !errors.Is(err, ErrConflict) || !errors.Is(err, ErrSaveUnpublished) {
		t.Fatalf("stale digest not refused: %v", err)
	}
	doc, err := ReadDocument(path)
	if err != nil || doc.Digest != second || doc.File.Model != "p/b" {
		t.Fatalf("wrong current document: %v", err)
	}

	// Isolate the physical primitive from the public Save CAS. The second
	// expected-absent attempt must not clobber an entry already at the leaf.
	leaf := filepath.Join(t.TempDir(), "plain.json")
	p := safefs.NewPublication(leaf, "", Digest([]byte("one")))
	got, err := safefs.PublishPlainConfig(p, []byte("one"))
	if err != nil || got.Outcome != safefs.FileSyncedAndRenamed || got.NoEffect {
		t.Fatalf("incorrect Windows publication evidence: %+v %v", got, err)
	}
	p.Target = Digest([]byte("two"))
	got, err = safefs.PublishPlainConfig(p, []byte("two"))
	if err == nil || got.Outcome != safefs.PrecommitOutcomeUnknown || errors.Is(err, ErrSaveUnpublished) {
		t.Fatalf("expected-absent collision: %+v %v", got, err)
	}
	data, err := os.ReadFile(leaf)
	if err != nil || string(data) != "one" || len(dirEntries(t, filepath.Dir(leaf))) != 1 || len(dirEntries(t, dir)) != 1 {
		t.Fatalf("clobbered document or residue: %q %v", data, err)
	}
}
