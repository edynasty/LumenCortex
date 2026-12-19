package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/internal/ipynb"
)

func wp3NotebookWithCells(t *testing.T, h *executionNotebookHost, owner string, ids ...string) ExecutionNotebook {
	t.Helper()
	ctx := context.Background()
	n, err := h.create(ctx, owner, "observed", "python")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		n, err = h.addCell(ctx, owner, n.ID, ipynb.Cell{ID: id, CellType: ipynb.CellCode, Source: ipynb.Source(id)}, -1, n.Version)
		if err != nil {
			t.Fatal(err)
		}
	}
	return n
}

func TestP4WP3NotebookInvocationReplayAndPartial(t *testing.T) {
	e, owner, _, fake, h := executionNotebookHostForTest(t)
	ctx := context.Background()
	n := wp3NotebookWithCells(t, h, owner, "first", "second", "last")
	if len(fake.executed) != 0 || len(fake.created) != 0 {
		t.Fatal("an edit started a kernel")
	}
	one, err := h.hostRun(ctx, owner, n.ID, "last", false, nil)
	if err != nil || one.Partial || len(one.Cells) != 1 || one.Cells[0].CellID != "last" || one.Cells[0].RuntimeID != "python" || one.Cells[0].Generation == 0 || one.Cells[0].RequestID == "" || len(fake.executed) != 1 || fake.executed[0].Code != "last" {
		t.Fatalf("single cell: %+v %v", one, err)
	}
	fake.answers["second"] = evalapi.Result{Status: evalapi.ResultStatusFailed, PartialEffects: true}
	partial, err := h.hostRun(ctx, owner, n.ID, "", false, nil)
	if err != nil || !partial.Partial || len(partial.Cells) != 3 || partial.Cells[0].Status != ipynb.StatusOK || partial.Cells[0].KernelID != one.Cells[0].KernelID || partial.Cells[1].Status != ipynb.StatusError || !partial.Cells[1].PartialEffects || partial.Cells[2].Status != ipynb.StatusSkipped || partial.Cells[2].RequestID != "" || len(fake.executed) != 3 || len(fake.controls) != 0 {
		t.Fatalf("stale or incorrect dispositions: %+v %v", partial, err)
	}
	if cellStatusOf(t, partial.Notebook, "last") != ipynb.StatusOK {
		t.Fatal("ordinary run cleared previous output")
	}
	replay, err := h.hostRun(ctx, owner, n.ID, "", true, nil)
	if err != nil || !replay.Partial || len(fake.controls) != 1 || fake.controls[0] != "close:"+one.Cells[0].KernelID || len(replay.Cells) != 3 || replay.Cells[0].KernelID == one.Cells[0].KernelID || replay.Cells[2].Status != ipynb.StatusSkipped {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	last := replay.Notebook.Document.Cells[2]
	if last.ExecutionCount != nil || len(last.Outputs) != 0 || last.Metadata.LC.Kernel != "" || last.Metadata.LC.RequestID != "" || last.Metadata.LC.Generation != 0 {
		t.Fatal("replay retained stale evidence on an unexecuted cell")
	}
	if e.hostActiveNotebookRuns() != 0 {
		t.Fatal("run did not release slot")
	}
	delete(fake.answers, "second")
	before := len(fake.executed)
	denied := errors.New("no longer authorized")
	interrupted, err := h.hostRun(ctx, owner, n.ID, "", false, func(context.Context) error {
		if len(fake.executed) > before {
			return denied
		}
		return nil
	})
	if !errors.Is(err, denied) || !interrupted.Partial || len(fake.executed) != before+1 || interrupted.Cells[1].Status != ipynb.StatusSkipped || e.hostActiveNotebookRuns() != 0 {
		t.Fatalf("ran past revocation: %+v %v", interrupted, err)
	}
}

func TestP4WP3NotebookInterruptAndCancellation(t *testing.T) {
	e, owner, _, fake, h := executionNotebookHostForTest(t)
	n := wp3NotebookWithCells(t, h, owner, "wait", "tail")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	fake.block = make(chan struct{})
	release := fake.block
	fake.failWith = context.Canceled
	finished := make(chan error, 1)
	var result HostNotebookRunResult
	go func() {
		var err error
		result, err = h.hostRun(runCtx, owner, n.ID, "", false, nil)
		finished <- err
	}()
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	waitUntil(t, "running notebook", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.executed) == 1
	})
	if e.hostActiveNotebookRuns() != 1 {
		t.Fatal("missing in-flight run")
	}
	if _, err := e.HostRunExecutionNotebook(ctx, owner, n.ID, "", false, nil); err == nil {
		t.Fatal("second run was not rejected")
	}
	// The interrupt uses its own host. It must name precisely the request
	// captured from the other host's in-flight execution.
	other := &executionNotebookHost{engine: e, exec: fake}
	out, err := other.interruptOutcome(ctx, owner, n.ID)
	if err != nil || out.Status != evalapi.InterruptInterrupted || out.RequestID == "" || out.RequestID != fake.executed[0].ID {
		t.Fatalf("interrupt: %+v %v", out, err)
	}
	stop()
	close(release)
	release = nil
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !result.Partial || len(result.Cells) != 2 || result.Cells[0].Status != ipynb.StatusCancelled || result.Cells[1].Status != ipynb.StatusSkipped || len(fake.executed) != 1 {
		t.Fatalf("cancelled run: %+v", result)
	}
	got, err := e.ExecutionNotebook(ctx, owner, n.ID)
	if err != nil || cellStatusOf(t, got, "wait") != ipynb.StatusCancelled || e.hostActiveNotebookRuns() != 0 {
		t.Fatalf("lost cancellation: %+v %v", got, err)
	}
	out, err = e.HostInterruptExecutionNotebook(ctx, owner, n.ID, nil)
	if err != nil || out.Status != evalapi.InterruptNoActiveExecution || len(fake.interrupted) != 1 {
		t.Fatalf("late interrupt: %+v %v", out, err)
	}
}

func TestP4WP3NotebookStoredArtifactIntegrity(t *testing.T) {
	e, owner, _, fake, h := executionNotebookHostForTest(t)
	ctx := context.Background()
	n := wp3NotebookWithCells(t, h, owner, "image")
	data := bytes.Repeat([]byte{42}, ipynb.MaxInlineBytes+1)
	fake.artifacts["picture"] = data
	fake.answers["image"] = evalapi.Result{Status: evalapi.ResultStatusCompleted, Artifacts: []evalapi.Artifact{{ID: "picture", MIME: "image/png", Size: int64(len(data))}}}
	run, err := h.hostRun(ctx, owner, n.ID, "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref := run.Notebook.Document.Cells[0].Outputs[0].LC
	if ref == nil || ref.NotDurable {
		t.Fatalf("missing durable reference: %+v", ref)
	}
	id := ref.ArtifactID
	other, err := e.NewSession(ctx, SessionOptions{Goal: "separate owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.StoredExecutionArtifact(ctx, other.ID, id); err == nil {
		t.Fatal("cross-session read")
	}
	stored, err := e.StoredExecutionArtifact(ctx, owner, id)
	if err != nil || !bytes.Equal(stored.Data, data) || stored.CellID != "image" || stored.MIME != "image/png" || stored.SHA256 != "sha256:"+id {
		t.Fatalf("stored metadata: %s %s %v", stored.CellID, stored.MIME, err)
	}
	exported, _, err := e.ExportExecutionNotebook(ctx, owner, n.ID)
	if err != nil || !strings.Contains(exported, "LumenCortex artifact "+id) || len(exported) >= len(data) {
		t.Fatalf("large artifact inlined or not described: %d bytes, %v", len(exported), err)
	}
	path := filepath.Join(e.notebookArtifactDir(owner), id+".json")
	sidecar, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var original notebookArtifactMeta
	if err := json.Unmarshal(sidecar, &original); err != nil {
		t.Fatal(err)
	}
	for _, tamper := range []func(*notebookArtifactMeta){
		func(m *notebookArtifactMeta) { m.Size = 0 }, func(m *notebookArtifactMeta) { m.SHA256 = "sha256:" + strings.Repeat("f", 64) },
		func(m *notebookArtifactMeta) { m.ArtifactID = "wrong" }, func(m *notebookArtifactMeta) { m.MIME = "text/html" }, func(m *notebookArtifactMeta) { m.CellID = "other" },
	} {
		m := original
		tamper(&m)
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := e.StoredExecutionArtifact(ctx, owner, id); err == nil {
			t.Fatalf("accepted changed metadata: %+v", m)
		}
	}
	if err := os.WriteFile(path, sidecar, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DeleteExecutionCell(ctx, owner, n.ID, "image", run.Notebook.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := e.StoredExecutionArtifact(ctx, owner, id); err == nil {
		t.Fatal("served an orphaned sidecar")
	}
}

// A manager can grant a reader access to a kernel owned by someone else.
// The notebook API must still hide that kernel and its artifacts.
type wp3NotebookManager struct {
	evalruntime.Host
	kernel evalapi.Session
	meta   evalapi.Artifact
	data   []byte
	reads  int
}

func (m *wp3NotebookManager) Session(context.Context, string, string) (evalapi.Session, error) {
	return m.kernel, nil
}
func (m *wp3NotebookManager) Artifact(context.Context, string, string, string) (evalapi.Artifact, []byte, error) {
	m.reads++
	return m.meta, m.data, nil
}
func (m *wp3NotebookManager) Dispose(context.Context) error { return nil }

func TestP4WP3NotebookColdQueriesAndLiveIsolation(t *testing.T) {
	ctx := context.Background()
	e, err := Open(Options{Workspace: t.TempDir(), Eval: &EvalOptions{Python: "/missing/private/python", JavaScript: "/missing/private/node"}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	s, err := e.NewSession(ctx, SessionOptions{Goal: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := e.HostCreateExecutionNotebook(ctx, s.ID, "offline", "python")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ExecutionKernels(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ExecutionArtifact(ctx, s.ID, "k", "a"); !errors.Is(err, evalapi.ErrNotFound) {
		t.Fatalf("cold read: %v", err)
	}
	if _, _, err := e.ExportExecutionNotebook(ctx, s.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	e.evalMu.Lock()
	cold := e.evalManager == nil
	e.evalMu.Unlock()
	if !cold {
		t.Fatal("editor or read-only query initialized the interpreter manager")
	}
	data := []byte("live")
	sum := sha256.Sum256(data)
	m := &wp3NotebookManager{kernel: evalapi.Session{ID: "k", State: evalapi.StateReady, OwnerID: "another"}, meta: evalapi.Artifact{ID: "a", CellID: "cell", SessionID: "k", Size: int64(len(data)), MIME: "image/png", SHA256: hex.EncodeToString(sum[:])}, data: data}
	e.evalMu.Lock()
	e.evalManager = m
	e.evalMu.Unlock()
	if _, err := e.ExecutionArtifact(ctx, s.ID, "k", "a"); !errors.Is(err, evalapi.ErrNotFound) || m.reads != 0 {
		t.Fatalf("foreign read: %v", err)
	}
	m.kernel.OwnerID = s.ID
	if _, err := e.ExecutionArtifact(ctx, s.ID, "other", "a"); err == nil || m.reads != 0 {
		t.Fatal("wrong kernel read")
	}
	got, err := e.ExecutionArtifact(ctx, s.ID, "k", "a")
	if err != nil || !bytes.Equal(got.Data, data) {
		t.Fatalf("live read: %v", err)
	}
	if _, err := e.ExecutionArtifact(ctx, s.ID, "k", "b"); err == nil {
		t.Fatal("mismatched artifact identity")
	}
	m.data = []byte("fake")
	if _, err := e.ExecutionArtifact(ctx, s.ID, "k", "a"); err == nil {
		t.Fatal("mismatched live digest")
	}
	m.kernel.State = evalapi.StateStopped
	if _, err := e.ExecutionArtifact(ctx, s.ID, "k", "a"); !errors.Is(err, evalapi.ErrNotFound) {
		t.Fatalf("dead kernel: %v", err)
	}
}
