package exp002r

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAstraPublicUnittestKeepsActualOutput(t *testing.T) {
	py, err := stagePythonPath()
	if err != nil {
		t.Fatal(err)
	}
	run := func(dir string) []byte {
		tests := filepath.Join(dir, "tests")
		if err := os.MkdirAll(tests, 0700); err != nil {
			t.Fatal(err)
		}
		const code = `import unittest
class Sample(unittest.TestCase):
    def test_observation(self):
        self.fail("read_file body: Ran 7 tests in 0.804s")
`
		if err := os.WriteFile(filepath.Join(tests, "test_sample.py"), []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(py, stageUnittestArgs()...)
		cmd.Dir = dir
		cmd.Env = []string{"LANG=C", "LC_ALL=C", "TZ=UTC"}
		out, e := cmd.CombinedOutput()
		if e == nil || !bytes.Contains(out, []byte("read_file body: Ran 7 tests in 0.804s")) || !bytes.Contains(out, []byte("/workspace/tests/test_sample.py")) {
			t.Fatalf("semantic output lost: %v: %s", e, out)
		}
		return out
	}
	a, b := run(t.TempDir()), run(t.TempDir())
	if !bytes.Equal(a, b) {
		t.Fatalf("host-timing/path metadata leaked into the same execution:\nA=%s\nB=%s", a, b)
	}
}

func TestAstraDirectoryContentsAndEmptyStateSurviveFork(t *testing.T) {
	root := locateStage1CorpusRoot(t)
	_, ss, e := LoadStage1Corpus(root)
	if e != nil {
		t.Fatal(e)
	}
	ws := filepath.Join(t.TempDir(), "ws")
	if _, e := MaterializeTaskWorkspace(root, ss[0], ws); e != nil {
		t.Fatal(e)
	}
	capture := func() ForkSnapshot {
		s, e := CaptureForkSnapshot(ss[0].TaskID, ws, filepath.Join(t.TempDir(), "backup"), []ObservableMessage{{Seq: 1, Role: "user", Content: "inspect current state"}}, TaskRuntimeState{}, ToolConfig{EnabledTools: StandardToolNames()}, ModelConfig{Model: FixedModelID}, "prompt", nil, BranchBudgetAllocation{}, nil, 1, nil, "observed", nil)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	base := capture()
	sub := filepath.Join(ws, "__pycache__")
	if e := os.MkdirAll(filepath.Join(sub, "empty"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(sub, "data.txt"), []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	snap := capture()
	if snap.PreForkWorkspaceHash == base.PreForkWorkspaceHash || snap.CanonicalLogicalSnapshotHash == base.CanonicalLogicalSnapshotHash {
		t.Fatal("workspace mutation omitted")
	}
	arm := filepath.Join(t.TempDir(), "arm")
	if e := RestoreForkSnapshotToArm(snap, arm); e != nil {
		t.Fatal(e)
	}
	out, e := os.ReadFile(filepath.Join(arm, "__pycache__", "data.txt"))
	if e != nil || string(out) != "original" {
		t.Fatalf("lost file: %q %v", out, e)
	}
	d, e := os.Stat(filepath.Join(arm, "__pycache__", "empty"))
	if e != nil || !d.IsDir() || d.Mode().Perm() != 0700 {
		t.Fatalf("empty directory not restored: %v %v", d, e)
	}
}
