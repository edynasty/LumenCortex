//go:build darwin || linux

package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

const inspectHelperRoot = "LCX_TEST_EFFECT_SAMPLE_ROOT"
const inspectWorker = "inspection-worker"

func processInspectCommand() ChildInspectionCommand {
	return ChildInspectionCommand{CommandID: "observe-file", ExecutionID: "effect-write", RunID: "original-run", RunEpoch: 1}
}

// A real linked worktree and a settled original admission. Only the interrupted Run's start is
// seeded; reservation, source, pre-state, reconciliation, inspection and reviews use their real APIs.
func managedInspectionFixture(t *testing.T) (root, parent, path string, engine *Engine) {
	t.Helper()
	ctx := context.Background()
	root = t.TempDir()
	initGitRepo(t, root)
	engine = openEngineAt(t, root)
	parent = newTestSession(t, engine, "effect fixture").ID
	path = filepath.Join(engine.worktreeRoot, inspectWorker)
	wt, err := engine.repo.GitCreateWorktree(ctx, path, "inspector-test", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	b := session.LaunchBinding{Kind: RuntimeWorktree, Owner: inspectWorker, Path: path, Base: wt.Head, Branch: "inspector-test"}
	d := config.Digest([]byte("fixture"))
	c := session.ChildLaunchContract{Version: 1, ChildID: inspectWorker, ParentID: parent, Agent: "worker", Model: "fixture/local",
		Kind: "execution", Policy: "workspace", Tools: []string{"write_file"}, Deny: []string{}, Workspace: b,
		RoleDigest: d, RouteDigest: d, NoDelegation: true, NoMCP: true, Effort: "medium", AutoCeiling: "high"}
	meta, err := json.Marshal(map[string]any{"runtime": b, "subagent": map[string]string{"parentSessionId": parent, "mode": "execution"}})
	if err != nil {
		t.Fatal(err)
	}
	err = engine.store.CreateChildWithMessage(ctx, session.Session{ID: inspectWorker, Goal: "test", Status: "created", Metadata: meta},
		protocol.Message{Role: "user", Content: "fixture"}, session.Relation{ParentSessionID: parent, ChildSessionID: inspectWorker, Kind: "execution", Launch: &c})
	if err != nil {
		t.Fatal(err)
	}
	cmd := processInspectCommand()
	db := stateDB(t, engine)
	if _, err := db.Exec(`UPDATE sessions SET current_run_id=?, run_epoch=?, status='running' WHERE id=?`, cmd.RunID, cmd.RunEpoch, inspectWorker); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	seq := int64(0)
	_, err = engine.store.AdmitRequest(ctx, session.RequestAdmission{SessionID: inspectWorker, RequestID: "fixture-request", RunID: cmd.RunID,
		Purpose: session.PurposeMain, Step: 1, FirstSeq: &seq, LastSeq: &seq, ProjectionVersion: 1, LineageComplete: true, ToolSpecsDigest: d})
	if err != nil {
		t.Fatal(err)
	}
	call := protocol.ToolCall{ID: "file-call", Name: "write_file", Arguments: json.RawMessage(`{"path":"README.md"}`)}
	if _, err := engine.store.AppendAnswered(ctx, inspectWorker, "fixture-request", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	repo, err := repository.New(path)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := repo.SnapshotFiles(ctx, []string{"README.md"})
	if err != nil {
		t.Fatal(err)
	}
	pre := repo.CaptureInspection(ctx, cmd.ExecutionID, snap.Ref(), snap, repository.WorkspaceSnapshot{})
	if len(pre) == 0 {
		t.Fatal("missing real file witness")
	}
	if err := engine.store.AdmitExecution(ctx, session.ExecutionAdmission{SessionID: inspectWorker, RunID: cmd.RunID, ExecutionID: cmd.ExecutionID,
		RequestID: "fixture-request", ToolCallID: call.ID, ToolName: call.Name, ArgsDigest: config.Digest(call.Arguments), PreRef: snap.Ref(), InspectionPre: pre}); err != nil {
		t.Fatal(err)
	}
	if r, err := engine.ReconcileNativeChild(ctx, parent, inspectWorker); err != nil || r.UnknownExecutions != 1 {
		t.Fatalf("fixture failed to reconcile original effect: %+v %v", r, err)
	}
	return root, parent, path, engine
}

func TestHelperPausedEffectInspection(t *testing.T) {
	root := os.Getenv(inspectHelperRoot)
	if root == "" {
		t.Skip("helper process only")
	}
	e := openEngineAt(t, root)
	e.afterEffectSample = func() {
		fmt.Fprintln(os.Stdout, "SAMPLED")
		// Parent owns the pipe and keeps it open until this process has been reaped.
		_, _ = bufio.NewReader(os.Stdin).ReadByte()
	}
	_, err := e.InspectNativeChildEffect(context.Background(), os.Getenv(inspectHelperRoot+"_PARENT"), inspectWorker, processInspectCommand())
	t.Fatalf("helper returned through the crash boundary: %v", err)
}

func TestSR03InspectorManagedWorktree(t *testing.T) {
	ctx := context.Background()
	cmd := processInspectCommand()
	t.Run("SI14_killed_after_sampling_before_receipt", func(t *testing.T) {
		root, parent, path, peer := managedInspectionFixture(t)
		helper := exec.Command(os.Args[0], "-test.count=1", "-test.run=^TestHelperPausedEffectInspection$")
		helper.Env = append(os.Environ(), inspectHelperRoot+"="+root, inspectHelperRoot+"_PARENT="+parent)
		helper.Stderr = os.Stderr
		out, err := helper.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		in, err := helper.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := helper.Start(); err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		defer func() {
			if helper.ProcessState == nil {
				_ = helper.Process.Kill()
				_ = helper.Wait()
			}
		}()
		ready := make(chan string, 1)
		go func() { line, _ := bufio.NewReader(out).ReadString('\n'); ready <- line }()
		select {
		case line := <-ready:
			if line != "SAMPLED\n" {
				t.Fatalf("helper did not reach sampled boundary: %q", line)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("timed out awaiting sampled boundary")
		}
		if _, err := peer.InspectNativeChildEffect(ctx, parent, inspectWorker, cmd); !errors.Is(err, ErrRunHeld) {
			t.Fatalf("peer crossed live owner lock: %v", err)
		}
		if lease, err := peer.acquireWorktreeLease(path, false); !errors.Is(err, ErrWorktreeBusy) {
			if lease != nil {
				_ = lease.Release()
			}
			t.Fatalf("owner not holding exclusive worktree lease while sampling: %v", err)
		}
		if err := helper.Process.Signal(syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		var ee *exec.ExitError
		if !errors.As(helper.Wait(), &ee) || ee.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatal("helper was not reaped as SIGKILL")
		}
		if err := peer.Close(); err != nil {
			t.Fatal(err)
		}
		e := openEngineAt(t, root)
		page, err := e.ListNativeChildInspections(ctx, parent, inspectWorker, ChildInspectionQuery{RunID: cmd.RunID, RunEpoch: cmd.RunEpoch})
		if err != nil || len(page.Inspections) != 0 {
			t.Fatalf("killed inspector left partial evidence: %+v %v", page, err)
		}
		r, err := e.InspectNativeChildEffect(ctx, parent, inspectWorker, cmd)
		if err != nil || r.Observation != "unchanged" || r.Decision != "needs_inspection" || r.EvidenceDigest == "" {
			t.Fatalf("reopen/retry did not complete original observation: %+v %v", r, err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		reopened := openEngineAt(t, root)
		reopened.afterEffectSample = func() { t.Fatal("retry sampled again") }
		if again, err := reopened.InspectNativeChildEffect(ctx, parent, inspectWorker, cmd); err != nil || again != r {
			t.Fatalf("completed inspection lost on reopen: %+v %v", again, err)
		}
		if x, err := reopened.store.Execution(ctx, cmd.ExecutionID); err != nil || x.Outcome != session.OutcomeUnknown || len(envelopeRows(t, reopened, inspectWorker)) != 1 {
			t.Fatal("crash recovery rewrote the effect or submitted a new request")
		}
	})
	t.Run("SI16_two_engines_one_effective_receipt", func(t *testing.T) {
		root, parent, _, owner := managedInspectionFixture(t)
		peer := openEngineAt(t, root)
		sampled, release := make(chan struct{}), make(chan struct{})
		owner.afterEffectSample = func() { close(sampled); <-release }
		type result struct {
			r   ChildInspectionReceipt
			err error
		}
		done := make(chan result, 1)
		go func() {
			r, err := owner.InspectNativeChildEffect(ctx, parent, inspectWorker, cmd)
			done <- result{r, err}
		}()
		select {
		case <-sampled:
		case res := <-done:
			t.Fatalf("owner did not sample: %v", res.err)
		case <-time.After(20 * time.Second):
			close(release)
			t.Fatal("owner missed sampling boundary")
		}
		_, conflict := peer.InspectNativeChildEffect(ctx, parent, inspectWorker, cmd)
		close(release)
		res := <-done
		if !errors.Is(conflict, ErrRunHeld) || res.err != nil || res.r.Observation != "unchanged" {
			t.Fatalf("concurrent owner=%+v peer=%v", res, conflict)
		}
		peer.afterEffectSample = func() { t.Fatal("losing Engine sampled again on retry") }
		if r, err := peer.InspectNativeChildEffect(ctx, parent, inspectWorker, cmd); err != nil || res.r != r {
			t.Fatalf("duplicate returned another verdict: %+v %v", r, err)
		}
		page, err := peer.ListNativeChildInspections(ctx, parent, inspectWorker, ChildInspectionQuery{RunID: cmd.RunID, RunEpoch: 1})
		if err != nil || len(page.Inspections) != 1 || page.Inspections[0] != res.r {
			t.Fatalf("expected a single effective shared receipt: %+v %v", page, err)
		}
	})
}
