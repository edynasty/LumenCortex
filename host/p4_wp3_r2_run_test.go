//go:build darwin || linux

package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/internal/session"
)

const (
	r2RunID       = "r2-original-run"
	r2RunArtifact = "r2-private-artifact-bytes"
	// The kernel cannot finish the cell before Go changes authority. A timeout
	// must fail the cell, never let it fall through and commit unconditionally.
	r2RunBarrier = `import os, time
open('r2-private-started', 'w').close()
for _ in range(2000):
    if os.path.exists('r2-private-go'):
        break
    time.sleep(0.01)
else:
    raise TimeoutError('r2-private-barrier')
`
	// Append, rather than overwrite, so even an unrecorded retry is observable.
	r2RunWrite = `with open('r2-private-log', 'a') as log:
    log.write('r2-private-effect')
`
)

func TestP4WP3R2NotebookRun(t *testing.T) {
	for _, tc := range []struct {
		name   string
		revoke bool
	}{
		{"quiesce_between_cells", false},
		{"grant_revoked_between_cells", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			p := r2RunSetup(t, ctx, hostapi.MethodNotebooksRun,
				r2RunBarrier+r2RunWrite+`lc_artifact(b'`+r2RunArtifact+`', name='r2-private.txt', mime='text/plain')
print('r2-private-stdout', os.getcwd())`,
				`open('r2-private-second', 'w').close()`)
			got := r2RunAtBarrier(t, ctx, p, func() {
				if tc.revoke {
					p.gate.SetGrants(slices.DeleteFunc(hostapi.SupportedCapabilities(), func(c string) bool {
						return c == hostapi.CapNotebooksExecute
					}))
				} else {
					p.facade.SetQuiescing(true)
				}
			})

			r2RunEffects(t, ctx, p)
			r2RunStored(t, ctx, p)
			if tc.revoke {
				r2RunDenied(t, ctx, p, got, hostapi.CodePermissionDenied)
				p.gate.SetGrants(hostapi.SupportedCapabilities())
			} else {
				r2RunFailure(t, p, p.method, got, hostapi.CodeOutcomeUnknown, hostapi.CodeServerDraining)
				p.facade.SetQuiescing(false)
			}

			r2RunReconcile(t, ctx, p)
			r2RunEffects(t, ctx, p)
		})
	}
}

func TestP4WP3R2CellFence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	p := r2RunSetup(t, ctx, hostapi.MethodNotebooksCellRun, r2RunWrite+r2RunBarrier+`with open('r2-private-log', 'a') as log:
    log.write('-finished')
print('r2-private-stdout', os.getcwd())`)
	peer, err := session.Open(p.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	got := r2RunAtBarrier(t, ctx, p, func() {
		// The first write is already visible, but recordAfterExecution cannot
		// run until Python is released from the barrier.
		r2RunFile(t, p, "r2-private-effect")
		if _, err := peer.RevokeSession(ctx, p.owner.SessionID, "peer_fence"); err != nil {
			t.Fatal(err)
		}
	})
	r2RunFile(t, p, "r2-private-effect-finished")
	r2RunStored(t, ctx, p)
	r2RunDenied(t, ctx, p, got, hostapi.CodeNotFound)
	r2RunFile(t, p, "r2-private-effect-finished")
	stored, err := peer.GetNotebook(ctx, p.owner.SessionID, p.doc.NotebookID)
	if err != nil || stored.Version != p.doc.Version {
		t.Fatalf("fenced cell must not be recorded: version %d -> %d, err=%v", p.doc.Version, stored.Version, err)
	}
}

type r2RunProbe struct {
	*p4EvalFixture
	kernel, work string
	doc          hostapi.NotebookView
	method       string
	request      json.RawMessage
}

func r2RunSetup(t *testing.T, ctx context.Context, method string, sources ...string) *r2RunProbe {
	t.Helper()
	f, k := newP4PythonKernel(t)
	native, err := f.engine.HostEvalSession(ctx, f.owner.SessionID, k.KernelID)
	if err != nil {
		t.Fatal(err)
	}
	p := &r2RunProbe{p4EvalFixture: f, kernel: k.KernelID, work: filepath.Join(native.Workspace, "work"), method: method}
	f.call("new", hostapi.MethodNotebooksCreate, hostapi.NotebooksCreateRequest{
		Scope: f.owner, AttachmentID: f.attachment, Title: "r2-private-title", Language: "python",
	}, &p.doc, "")
	for i, source := range sources {
		id := fmt.Sprintf("c%d", i+1)
		f.call("add-"+id, hostapi.MethodNotebooksCellAdd, hostapi.NotebooksCellAddRequest{
			Scope: f.owner, AttachmentID: f.attachment, NotebookID: p.doc.NotebookID, ExpectedVersion: p.doc.Version,
			Index: i, Cell: hostapi.NotebookCellInput{CellID: id, CellType: "code", Source: source},
		}, &p.doc, "")
		if len(p.doc.Cells) != i+1 || p.doc.Cells[i].CellID != id {
			t.Fatalf("expected %s at index %d", id, i)
		}
	}
	if method == hostapi.MethodNotebooksRun {
		p.request = p4MustJSON(t, hostapi.NotebooksRunRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: p.doc.NotebookID})
	} else {
		p.request = p4MustJSON(t, hostapi.NotebooksCellRunRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: p.doc.NotebookID, CellID: "c1"})
	}
	return p
}

type r2RunResult struct {
	wrote bool
	err   error
}

// Watch the daemon writer as well as the error: even a receipt-only write
// would disclose the command after loss of access.
func r2RunCall(ctx context.Context, p *r2RunProbe, id, method string, raw json.RawMessage) r2RunResult {
	var got r2RunResult
	got.err = p.facade.CallWithReceiptWriter(ctx, p.cc(id), method, raw, func(json.RawMessage, *hostapi.CommandReceipt) error {
		got.wrote = true
		return nil
	})
	return got
}

func r2RunAtBarrier(t *testing.T, ctx context.Context, p *r2RunProbe, interrupt func()) r2RunResult {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var got r2RunResult
	go func() {
		defer close(done)
		got = r2RunCall(ctx, p, r2RunID, p.method, p.request)
	}()
	defer func() { cancel(); <-done }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for Python to start")
		case <-done:
			t.Fatalf("%s returned before the barrier: %s", p.method, hostapi.CodeOf(got.err))
		case <-tick.C:
			if _, err := os.Stat(filepath.Join(p.work, "r2-private-started")); os.IsNotExist(err) {
				continue
			} else if err != nil {
				t.Fatal("cannot inspect kernel barrier")
			}
			interrupt()
			if err := os.WriteFile(filepath.Join(p.work, "r2-private-go"), nil, 0600); err != nil {
				t.Fatal("cannot release kernel barrier")
			}
			<-done
			return got
		}
	}
}

func r2RunFile(t *testing.T, p *r2RunProbe, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.work, "r2-private-log"))
	if err != nil || string(data) != want {
		t.Fatalf("expected one Python write sequence (%d bytes), got %d bytes", len(want), len(data))
	}
}

func r2RunEffects(t *testing.T, ctx context.Context, p *r2RunProbe) {
	t.Helper()
	r2RunFile(t, p, "r2-private-effect")
	if _, err := os.Stat(filepath.Join(p.work, "r2-private-second")); !os.IsNotExist(err) {
		t.Fatal("second cell was not stopped")
	}
	stored, err := p.engine.ExecutionNotebook(ctx, p.owner.SessionID, p.doc.NotebookID)
	if err != nil || stored.Version != p.doc.Version+1 {
		t.Fatalf("expected one notebook commit: version %d -> %d, err=%v", p.doc.Version, stored.Version, err)
	}
	first, ok := stored.Document.Find("c1")
	if !ok || first.Metadata.LC == nil || first.Metadata.LC.Status != ipynb.StatusOK || first.Metadata.LC.RequestID == "" {
		t.Fatal("missing successful first-cell execution in SQLite")
	}
	second, ok := stored.Document.Find("c2")
	if !ok || second.ExecutionCount != nil || len(second.Outputs) != 0 {
		t.Fatal("expected an unexecuted second cell in SQLite")
	}
	history, err := p.engine.EvalResults(ctx, p.owner.SessionID, p.kernel)
	if err != nil || len(history) != 1 || history[0].RequestID != first.Metadata.LC.RequestID || history[0].CellID != "c1" {
		t.Fatalf("expected exactly the recorded first request in kernel history, got %d results, err=%v", len(history), err)
	}
	for _, out := range first.Outputs {
		if out.LC == nil || out.LC.ArtifactID == "" || out.LC.NotDurable {
			continue
		}
		a, err := p.engine.StoredExecutionArtifact(ctx, p.owner.SessionID, out.LC.ArtifactID)
		if err != nil || a.CellID != "c1" || string(a.Data) != r2RunArtifact {
			t.Fatal("wrong stored first-cell artifact")
		}
		return
	}
	t.Fatal("first cell did not persist a durable artifact")
}

func r2RunNoLeak(t *testing.T, p *r2RunProbe, raw []byte) {
	t.Helper()
	text := string(raw)
	for _, private := range []string{"r2-private", "lc_artifact", base64.StdEncoding.EncodeToString([]byte(r2RunArtifact)), filepath.Dir(p.work), p.ws, p.engine.StateInfo().Path} {
		if strings.Contains(text, private) {
			t.Fatal("notebook content, artifact bytes or a private path escaped in the receipt or error")
		}
	}
}

func r2RunStored(t *testing.T, ctx context.Context, p *r2RunProbe) {
	t.Helper()
	rec, err := p.engine.GetHostReceipt(ctx, p.ns, r2RunID, p.cc(r2RunID).ClientID, p.owner.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	r2RunNoLeak(t, p, p4MustJSON(t, rec))
	if rec.Method != p.method || rec.Phase != session.HostReceiptSettled || rec.Outcome != string(hostapi.OutcomeUnknown) || rec.Disposition != session.HostDispositionOutcomeUnknown {
		t.Errorf("0031 %s after Python effects: phase=%q outcome=%q disposition=%q, want settled/outcome_unknown/outcome_unknown", p.method, rec.Phase, rec.Outcome, rec.Disposition)
	}
	proof, ok := p4ProofBinding(rec)
	if !ok || proof.Scope != p.owner || !slices.Contains(proof.Required, hostapi.CapNotebooksExecute) || len(proof.Reply) != 0 || rec.ErrorJSON != "" {
		t.Error("expected original execution authority without a stored success or refusal")
	}
}

func r2RunFailure(t *testing.T, p *r2RunProbe, method string, got r2RunResult, want ...hostapi.Code) {
	t.Helper()
	he, ok := hostapi.AsError(got.err)
	if !ok || got.wrote || !slices.Contains(want, he.Code) {
		t.Errorf("%s: wrote=%t code=%q, want no delivery and %v", method, got.wrote, hostapi.CodeOf(got.err), want)
		return
	}
	raw := p4MustJSON(t, he)
	r2RunNoLeak(t, p, raw)
	if he.Code == hostapi.CodePermissionDenied || he.Code == hostapi.CodeNotFound {
		if len(he.Details) != 0 || strings.Contains(string(raw), p.owner.SessionID) || strings.Contains(string(raw), p.doc.NotebookID) || strings.Contains(string(raw), r2RunID) {
			t.Errorf("%s leaked receipt details or identity after access was lost", method)
		}
	}
}

func r2RunDenied(t *testing.T, ctx context.Context, p *r2RunProbe, got r2RunResult, want hostapi.Code) {
	t.Helper()
	r2RunFailure(t, p, p.method, got, want)
	r2RunFailure(t, p, p.method, r2RunCall(ctx, p, r2RunID, p.method, p.request), want)
	// Do not supply a session filter: the receipt itself must retain and check it.
	req := hostapi.ReceiptRequest{Scope: p.scope(), CommandNamespace: p.ns, CommandID: r2RunID}
	read := r2RunCall(ctx, p, "", hostapi.MethodCommandReceipt, p4MustJSON(t, req))
	r2RunFailure(t, p, hostapi.MethodCommandReceipt, read, want)
	ack := r2RunCall(ctx, p, r2RunID, hostapi.MethodAcknowledgeReceipt, p4MustJSON(t, hostapi.AcknowledgeReceiptRequest(req)))
	r2RunFailure(t, p, hostapi.MethodAcknowledgeReceipt, ack, want)
	r2RunStored(t, ctx, p)
}

func r2RunReconcile(t *testing.T, ctx context.Context, p *r2RunProbe) {
	t.Helper()
	check := func(rec hostapi.CommandReceipt, disposition string) {
		t.Helper()
		if rec.CommandNamespace != p.ns || rec.CommandID != r2RunID || rec.Durability != hostapi.ReceiptDurabilityDurable || rec.Error != nil ||
			rec.Phase != hostapi.PhaseSettled || rec.Outcome != hostapi.OutcomeUnknown || rec.DispositionRef != disposition {
			t.Errorf("public receipt: phase=%q outcome=%q disposition=%q, want settled/outcome_unknown/%s", rec.Phase, rec.Outcome, rec.DispositionRef, disposition)
		}
	}
	req := hostapi.ReceiptRequest{Scope: p.scope(), CommandNamespace: p.ns, CommandID: r2RunID}
	var rec hostapi.CommandReceipt
	r2RunNoLeak(t, p, p.call("", hostapi.MethodCommandReceipt, req, &rec, ""))
	check(rec, session.HostDispositionOutcomeUnknown)
	r2RunFailure(t, p, p.method, r2RunCall(ctx, p, r2RunID, p.method, p.request), hostapi.CodeOutcomeUnknown)
	var ack hostapi.AcknowledgeReceiptResult
	r2RunNoLeak(t, p, p.call(r2RunID, hostapi.MethodAcknowledgeReceipt, hostapi.AcknowledgeReceiptRequest(req), &ack, ""))
	if !ack.Acknowledged || ack.AlreadyAcknowledged {
		t.Fatal("expected a fresh acknowledgement of the original run")
	}
	check(ack.Receipt, hostapi.ReceiptDispositionOutcomeUnknownAcknowledged)
	// Acknowledging the unknown outcome must not make the command executable again.
	r2RunFailure(t, p, p.method, r2RunCall(ctx, p, r2RunID, p.method, p.request), hostapi.CodeOutcomeUnknown, hostapi.CodeIdempotencyConflict)
}
