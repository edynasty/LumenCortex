package repository

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func inspectorRepo(t *testing.T) (string, *Service) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	writeInspectorFile(t, dir, ".gitignore", "*.log\n")
	run("add", ".gitignore")
	run("commit", "-q", "-m", "base")
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, s
}

func writeInspectorFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// captureInspection takes a files pre-state the way admission does.
func captureInspection(t *testing.T, s *Service, targets ...string) (json.RawMessage, string) {
	t.Helper()
	ctx := context.Background()
	snap, err := s.SnapshotFiles(ctx, targets)
	if err != nil {
		t.Fatal(err)
	}
	return s.CaptureInspection(ctx, "exec-1", snap.Ref(), snap, WorkspaceSnapshot{}), snap.Ref()
}

// captureWorkspace takes a workspace pre-state the way admission does.
func captureWorkspace(t *testing.T, s *Service) (json.RawMessage, string) {
	t.Helper()
	ctx := context.Background()
	ws := s.SnapshotWorkspace(ctx)
	return s.CaptureInspection(ctx, "exec-1", ws.Ref(), FilesSnapshot{}, ws), ws.Ref()
}

func observe(s *Service, raw json.RawMessage, ref string) (string, string, string, string) {
	return s.ObserveInspection(context.Background(), "exec-1", ref, raw)
}

func inspectorGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestSR03InspectorSI(t *testing.T) {
	t.Run("missing is not merely a partial content change", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "a.txt", "original")
		raw, ref := captureInspection(t, s, "a.txt", "b.txt")
		if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
			t.Fatal(err)
		}
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsMissing || dec != DecRepair || reason != "missing_target" {
			t.Fatalf("deleted target = %s/%s/%s", obs, dec, reason)
		}
	})
	t.Run("SI01 unchanged with absent target and no content in the witness", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "a.txt", "alpha-private-content")
		raw, ref := captureInspection(t, s, "a.txt", "b.txt")
		if raw == nil {
			t.Fatal("no witness for a clean pre-state")
		}
		if strings.Contains(string(raw), "alpha-private-content") {
			t.Fatal("the witness stores file contents")
		}
		obs, dec, reason, digest := observe(s, raw, ref)
		if obs != ObsUnchanged || dec != DecInspect || reason != "bounded_match" || digest == "" {
			t.Fatalf("stable state = %s/%s/%s digest=%q", obs, dec, reason, digest)
		}
	})

	t.Run("SI02 one of two targets changed is a partial change", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "a.txt", "one")
		writeInspectorFile(t, dir, "c.txt", "two")
		raw, ref := captureInspection(t, s, "a.txt", "c.txt")
		writeInspectorFile(t, dir, "a.txt", "one-changed")
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsChanged || dec != DecRepair || reason != "partial_change" {
			t.Fatalf("one of two targets = %s/%s/%s", obs, dec, reason)
		}
	})

	t.Run("SI02b every target changed is an unattributed change, not a partial one", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "a.txt", "one")
		writeInspectorFile(t, dir, "c.txt", "two")
		raw, ref := captureInspection(t, s, "a.txt", "c.txt")
		writeInspectorFile(t, dir, "a.txt", "one-changed")
		writeInspectorFile(t, dir, "c.txt", "two-changed")
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsChanged || dec != DecDrifted || reason != "unattributed_change" {
			t.Fatalf("all targets changed = %s/%s/%s", obs, dec, reason)
		}
	})

	t.Run("SI03 another process changes one target and is not attributed", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "a.txt", "one")
		raw, ref := captureInspection(t, s, "a.txt")
		cmd := exec.Command("sh", "-c", "printf more >> a.txt")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("writer process: %v %s", err, out)
		}
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsChanged || dec != DecDrifted || reason != "unattributed_change" {
			t.Fatalf("external writer = %s/%s/%s", obs, dec, reason)
		}
	})

	t.Run("SI04 missing witness and unsafe captures stay unavailable", func(t *testing.T) {
		_, s := inspectorRepo(t)
		if obs, dec, reason, digest := observe(s, nil, "files:1:sha256:"+strings.Repeat("0", 64)); obs != ObsUnverifiable || dec != DecInspect || reason != "missing_witness" || digest != "" {
			t.Fatalf("missing witness = %s/%s/%s", obs, dec, reason)
		}
		ctx := context.Background()
		empty := FilesSnapshot{Complete: true}
		if raw := s.CaptureInspection(ctx, "exec-1", empty.Ref(), empty, WorkspaceSnapshot{}); raw != nil {
			t.Fatal("a files:0 snapshot produced a witness")
		}
		writeInspectorFile(t, s.workspace, "a.txt", "x")
		snap, err := s.SnapshotFiles(ctx, []string{"a.txt"})
		if err != nil {
			t.Fatal(err)
		}
		forged := snap
		forged.Files = []FileState{{Path: "a.txt", Blob: strings.Repeat("1", 40)}}
		if raw := s.CaptureInspection(ctx, "exec-1", forged.Ref(), forged, WorkspaceSnapshot{}); raw != nil {
			t.Fatal("a target whose git blob does not match its bytes produced a witness")
		}
	})

	t.Run("SI05 a tampered witness or another execution is refused", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "a.txt", "one")
		raw, ref := captureInspection(t, s, "a.txt")
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		targets := doc["targets"].([]any)
		targets[0].(map[string]any)["blob"] = strings.Repeat("0", 40)
		tampered, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if obs, _, reason, _ := observe(s, tampered, ref); obs != ObsUnverifiable || reason != "seal_mismatch" {
			t.Fatalf("tampered witness = %s/%s", obs, reason)
		}
		if obs, _, reason, _ := s.ObserveInspection(context.Background(), "exec-2", ref, raw); obs != ObsUnverifiable || reason != "witness_mismatch" {
			t.Fatalf("other execution = %s/%s", obs, reason)
		}
	})

	t.Run("SI06 a target or an ancestor replaced by a link is unverifiable", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		outside := filepath.Join(t.TempDir(), "outside.txt")
		if err := os.WriteFile(outside, []byte("elsewhere"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeInspectorFile(t, dir, "a.txt", "one")
		raw, ref := captureInspection(t, s, "a.txt")
		if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "a.txt")); err != nil {
			t.Fatal(err)
		}
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsUnverifiable || dec != DecInspect || reason != "symlink" {
			t.Fatalf("symlinked target = %s/%s/%s", obs, dec, reason)
		}
		writeInspectorFile(t, dir, "sub/c.txt", "two")
		raw2, ref2 := captureInspection(t, s, "sub/c.txt")
		if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), filepath.Join(dir, "sub")); err != nil {
			t.Fatal(err)
		}
		if obs, _, reason, _ := observe(s, raw2, ref2); obs != ObsUnverifiable || reason != "ancestor_symlink" {
			t.Fatalf("symlinked ancestor = %s/%s", obs, reason)
		}
	})

	t.Run("SI06b a missing ancestor is absence, a file in its place is unverifiable", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "sub/c.txt", "two")
		raw, ref := captureInspection(t, s, "sub/c.txt")
		if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
			t.Fatal(err)
		}
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsMissing || dec != DecRepair || reason != "missing_target" {
			t.Fatalf("missing ancestor = %s/%s/%s", obs, dec, reason)
		}
		writeInspectorFile(t, dir, "sub", "not a directory")
		if obs, _, reason, _ := observe(s, raw, ref); obs != ObsUnverifiable || reason != "ancestor_not_directory" {
			t.Fatalf("file in place of ancestor = %s/%s", obs, reason)
		}
	})

	t.Run("SI07 a moved HEAD and a same-HEAD branch switch are drifted", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		base := strings.TrimSpace(string(mustGit(t, dir, "symbolic-ref", "--short", "HEAD")))
		raw, ref := captureWorkspace(t, s)
		if raw == nil {
			t.Fatal("no workspace witness")
		}
		if obs, _, reason, _ := observe(s, raw, ref); obs != ObsUnchanged {
			t.Fatalf("clean workspace = %s/%s", obs, reason)
		}
		inspectorGit(t, dir, "checkout", "-q", "-b", "other")
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsDrifted || dec != DecDrifted || reason != "branch_changed" {
			t.Fatalf("same-HEAD branch switch = %s/%s/%s", obs, dec, reason)
		}
		inspectorGit(t, dir, "checkout", "-q", base)
		inspectorGit(t, dir, "commit", "-q", "--allow-empty", "-m", "moved")
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsDrifted || dec != DecDrifted || reason != "head_changed" {
			t.Fatalf("moved HEAD = %s/%s/%s", obs, dec, reason)
		}
	})

	t.Run("SI08 ignored, dirty and staged content are observed without mtime", func(t *testing.T) {
		dir, s := inspectorRepo(t)
		writeInspectorFile(t, dir, "a.txt", "one")
		inspectorGit(t, dir, "add", "a.txt")
		inspectorGit(t, dir, "commit", "-q", "-m", "a")
		writeInspectorFile(t, dir, "ignored.log", "first")
		raw, ref := captureWorkspace(t, s)
		if raw == nil {
			t.Fatal("no workspace witness with ignored content present")
		}
		if strings.Contains(string(raw), "ignored.log") || strings.Contains(string(raw), "a.txt") {
			t.Fatal("the workspace witness retains filenames")
		}
		if obs, _, _, _ := observe(s, raw, ref); obs != ObsUnchanged {
			t.Fatalf("stable workspace = %s", obs)
		}
		ignored := filepath.Join(dir, "ignored.log")
		stamp, err := os.Stat(ignored)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ignored, []byte("second"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(ignored, stamp.ModTime(), stamp.ModTime()); err != nil {
			t.Fatal(err)
		}
		if obs, dec, reason, _ := observe(s, raw, ref); obs != ObsChanged || dec != DecDrifted || reason != "ignored_change" {
			t.Fatalf("same-length ignored rewrite = %s/%s/%s", obs, dec, reason)
		}
		if err := os.WriteFile(ignored, []byte("first"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeInspectorFile(t, dir, "a.txt", "two")
		stamp = mustStat(t, filepath.Join(dir, "a.txt"))
		writeInspectorFile(t, dir, "a.txt", "one")
		if err := os.Chtimes(filepath.Join(dir, "a.txt"), stamp.ModTime(), stamp.ModTime()); err != nil {
			t.Fatal(err)
		}
		raw2, ref2 := captureWorkspace(t, s)
		writeInspectorFile(t, dir, "a.txt", "two")
		if err := os.Chtimes(filepath.Join(dir, "a.txt"), stamp.ModTime(), stamp.ModTime()); err != nil {
			t.Fatal(err)
		}
		if obs, dec, reason, _ := observe(s, raw2, ref2); obs != ObsChanged || dec != DecDrifted || reason != "worktree_change" {
			t.Fatalf("same-length dirty rewrite with restored mtime = %s/%s/%s", obs, dec, reason)
		}
		inspectorGit(t, dir, "checkout", "-q", "--", "a.txt")
		raw3, ref3 := captureWorkspace(t, s)
		inspectorGit(t, dir, "rm", "-q", "--cached", "a.txt")
		if obs, dec, reason, _ := observe(s, raw3, ref3); obs != ObsChanged || dec != DecDrifted || reason != "index_changed" {
			t.Fatalf("staging-only change = %s/%s/%s", obs, dec, reason)
		}
	})
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func mustGit(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// The configured private state directory is never read by inspection, even when it lies under the workspace.
func TestSR03InspectorStateDirIsExcluded(t *testing.T) {
	dir, s := inspectorRepo(t)
	state := filepath.Join(dir, "state")
	writeInspectorFile(t, dir, "state/private.txt", "secret")
	writeInspectorFile(t, dir, "a.txt", "one")
	guarded := s.WithInspectionStateDir(state)
	ctx := context.Background()
	snap, err := guarded.SnapshotFiles(ctx, []string{"state/private.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if raw := guarded.CaptureInspection(ctx, "exec-1", snap.Ref(), snap, WorkspaceSnapshot{}); raw != nil {
		t.Fatal("a target inside the private state directory was witnessed")
	}
	if raw, _ := captureInspection(t, s, "a.txt"); raw == nil {
		t.Fatal("the unguarded service lost ordinary targets")
	}
	if s.stateDir != "" {
		t.Fatal("WithInspectionStateDir mutated the original service")
	}
}
