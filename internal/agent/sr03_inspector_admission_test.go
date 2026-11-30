package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// admissionRecorder keeps the one admission the loop writes and nothing else of the Store.
type admissionRecorder struct {
	Store
	got session.ExecutionAdmission
}

func (r *admissionRecorder) AdmitExecution(_ context.Context, a session.ExecutionAdmission) error {
	r.got = a
	return nil
}

func TestSR03InspectorAdmissionCarriesVerifiedWitness(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "-q", "-m", "base")
	svc, err := repository.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	call := protocol.ToolCall{ID: "call-1", Name: "write_file"}
	args := map[string]any{"path": "a.txt"}

	native := &Loop{Store: &admissionRecorder{}, Snapshots: svc, InspectionSnapshots: svc}
	x, cause := native.admitExecution(context.Background(), "child", Options{RunID: "run-1"}, "req-1", call, args, tierFiles)
	if cause != nil || x == nil {
		t.Fatalf("admission refused: %+v", cause)
	}
	recorded := native.Store.(*admissionRecorder).got
	if recorded.PreRef == "" || len(recorded.InspectionPre) == 0 {
		t.Fatal("a native child's file admission carries no inspection witness")
	}
	if obs, dec, reason, _ := svc.ObserveInspection(context.Background(), recorded.ExecutionID, recorded.PreRef, recorded.InspectionPre); obs != repository.ObsUnchanged || dec != repository.DecInspect || reason != "bounded_match" {
		t.Fatalf("the recorded witness does not verify: %s/%s/%s", obs, dec, reason)
	}

	root := &Loop{Store: &admissionRecorder{}, Snapshots: svc}
	if _, cause := root.admitExecution(context.Background(), "root", Options{RunID: "run-2"}, "req-2", call, args, tierFiles); cause != nil {
		t.Fatalf("root admission refused: %+v", cause)
	}
	if got := root.Store.(*admissionRecorder).got; len(got.InspectionPre) != 0 || got.PreRef == "" {
		t.Fatal("a root admission stored an inspection witness")
	}
}
