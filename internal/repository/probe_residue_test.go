package repository

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotFileResiduePinsHeadAndLiteralPaths(t *testing.T) {
	s, root := blobWorkspace(t)
	ctx := t.Context()
	const target = "sub/[abc].go"
	write(t, filepath.Join(root, target), "v1")
	write(t, filepath.Join(root, "sub/a.go"), "unrelated")
	write(t, filepath.Join(root, "gone"), "gone")
	first, ok := s.SnapshotFileResidue(ctx, s.SnapshotWorkspace(ctx), []string{target})
	if !ok || len(first) != 1 || first[0].HeadBlob != BlobAbsent || first[0].Blob == BlobAbsent {
		t.Fatalf("unborn HEAD: %+v", first)
	}
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "base")
	ws := s.SnapshotWorkspace(ctx)
	write(t, filepath.Join(root, target), "v2")
	if err := os.Remove(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "commit", "-qam", "advance HEAD")
	files, ok := s.SnapshotFileResidue(ctx, ws, []string{target, "gone", target})
	if !ok || len(files) != 2 || files[0].Path != "gone" || files[0].HeadBlob == BlobAbsent || files[0].Blob != BlobAbsent ||
		files[1].Path != target || files[1].HeadBlob != first[0].Blob || files[1].Blob == first[0].Blob || files[1].Blob == BlobAbsent {
		t.Fatalf("wrong paths or baseline: %+v", files)
	}
}

func TestSnapshotFileResidueRefusesUnverifiableSet(t *testing.T) {
	s, root := blobWorkspace(t)
	ctx := t.Context()
	ws := s.SnapshotWorkspace(ctx)
	write(t, filepath.Join(root, "ok"), "ok")
	if err := os.Mkdir(filepath.Join(root, "not-file"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../outside", ".git/HEAD", ".LumenCortex/state", "not-file", " ok"} {
		if files, ok := s.SnapshotFileResidue(ctx, ws, []string{"ok", p}); ok || files != nil {
			t.Errorf("accepted unsafe/incomplete set for %q: %+v", p, files)
		}
	}
}
