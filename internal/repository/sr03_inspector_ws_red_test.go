package repository

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestSR03InspectorWorkspaceRedCapture: a workspace pre-ref must be witnessed by its own tier. The current capture refuses it.
func TestSR03InspectorWorkspaceRedCapture(t *testing.T) {
	dir, s := inspectorRepo(t)
	writeInspectorFile(t, dir, "a.txt", "one")
	ctx := context.Background()
	ws := s.SnapshotWorkspace(ctx)
	if raw := s.CaptureInspection(ctx, "exec-1", ws.Ref(), FilesSnapshot{}, ws); raw == nil {
		t.Fatal("a workspace pre-ref has no witness of its own tier")
	}
}

// TestSR03InspectorWorkspaceRedAncestorNotDirectory: a target whose ancestor became a regular file is unverifiable, not absent.
func TestSR03InspectorWorkspaceRedAncestorNotDirectory(t *testing.T) {
	dir, s := inspectorRepo(t)
	writeInspectorFile(t, dir, "sub/a.txt", "one")
	raw, ref := captureInspection(t, s, "sub/a.txt")
	if raw == nil {
		t.Fatal("no witness")
	}
	if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	writeInspectorFile(t, dir, "sub", "not a directory")
	if obs, _, reason, _ := observe(s, raw, ref); obs != ObsUnverifiable {
		t.Fatalf("ancestor replaced by a file = %s/%s, want unverifiable", obs, reason)
	}
}
