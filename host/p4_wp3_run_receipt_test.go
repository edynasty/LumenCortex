//go:build darwin || linux

package host

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// A new transport command with replay=true and redelivery of that same
// command have opposite meanings. Only the former may replace the kernel.
func TestP4WP3NotebookDurableRun(t *testing.T) {
	f, k := newP4PythonKernel(t)
	ctx := context.Background()
	var doc hostapi.NotebookView
	f.call("new", hostapi.MethodNotebooksCreate, hostapi.NotebooksCreateRequest{Scope: f.owner, AttachmentID: f.attachment, Title: "Run", Language: "python"}, &doc, "")
	const code = "lc_artifact(b'wp3-value', name='probe.txt', mime='text/plain')\nprint('live-output')"
	edit := hostapi.NotebooksCellAddRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: doc.NotebookID, ExpectedVersion: doc.Version, Cell: hostapi.NotebookCellInput{CellID: "a", CellType: "code", Source: code}}
	f.call("add", hostapi.MethodNotebooksCellAdd, edit, &doc, "")
	var one hostapi.NotebookRunResult
	f.call("cell", hostapi.MethodNotebooksCellRun, hostapi.NotebooksCellRunRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: doc.NotebookID, CellID: "a"}, &one, "")
	if one.Partial || len(one.Cells) != 1 || one.Cells[0].KernelID != k.KernelID || one.Cells[0].Generation != k.Generation || one.Cells[0].RuntimeID != "python" || len(one.Notebook.Cells) != 1 || len(one.Notebook.Cells[0].Outputs) == 0 {
		t.Fatalf("missing real cell disposition: %+v", one.Cells)
	}
	ref := one.Notebook.Cells[0].Outputs[0]
	if ref.ArtifactID == "" || ref.NotDurable {
		t.Fatal("missing durable output")
	}
	req := hostapi.NotebooksRunRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: doc.NotebookID, Replay: true}
	var first, replay hostapi.NotebookRunResult
	f.call("rerun", hostapi.MethodNotebooksRun, req, &first, "")
	raw := f.call("rerun", hostapi.MethodNotebooksRun, req, &replay, "")
	if first.Partial || !first.Replay || len(first.Cells) != 1 || first.Cells[0].KernelID == k.KernelID || first.Cells[0].RequestID == "" || len(replay.Cells) != 1 || first.Cells[0] != replay.Cells[0] || !replay.Notebook.Omitted || strings.Contains(string(raw), "live-output") {
		t.Fatal("redelivery lost or repeated the execution")
	}
	kernels, err := f.engine.EvalSessions(ctx, f.owner.SessionID)
	// The registry retains the stopped kernel as well as its replacement.
	var oldStopped, replacementLive bool
	for _, kernel := range kernels {
		switch kernel.ID {
		case k.KernelID:
			oldStopped = !kernel.Alive()
		case first.Cells[0].KernelID:
			replacementLive = kernel.Alive()
		}
	}
	if err != nil || len(kernels) != 2 || !oldStopped || !replacementLive {
		t.Fatalf("unexpected kernel after redelivery: count=%d oldStopped=%t newLive=%t err=%v", len(kernels), oldStopped, replacementLive, err)
	}
	history, err := f.engine.EvalResults(ctx, f.owner.SessionID, first.Cells[0].KernelID)
	if err != nil || len(history) != 1 || history[0].RequestID != first.Cells[0].RequestID {
		t.Fatalf("redelivery executed again: %v", err)
	}
	var stored hostapi.NotebookArtifactView
	f.call("", hostapi.MethodNotebooksArtifactStored, hostapi.NotebooksArtifactStoredRequest{Scope: f.owner, AttachmentID: f.attachment, ArtifactID: ref.ArtifactID}, &stored, "")
	if stored.DataBase64 != base64.StdEncoding.EncodeToString([]byte("wp3-value")) || stored.CellID != "a" {
		t.Fatal("wrong stored artifact")
	}
	for _, cmd := range []string{"add", "cell", "rerun"} {
		rec, err := f.engine.GetHostReceipt(ctx, f.ns, cmd, f.cc(cmd).ClientID, f.owner.WorkspaceID)
		if err != nil || strings.Contains(rec.ResultJSON, "wp3-value") || strings.Contains(rec.ResultJSON, stored.DataBase64) || strings.Contains(rec.ResultJSON, "live-output") {
			t.Fatalf("content in receipt %s: %v", cmd, err)
		}
	}
}
