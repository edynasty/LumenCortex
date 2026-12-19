//go:build darwin || linux

package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Faults run inside the durable command, before executeWP3 sees a successful
// return. A post-encode hook would miss the false-rejection branch entirely.
func r2Command(t *testing.T, f *p4EvalFixture, id, method string, req any, fn handler) error {
	t.Helper()
	cc, raw := f.cc(id), p4MustJSON(t, req)
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		t.Fatal(method)
	}
	ctx, err := PreflightP4(context.Background(), cc.HostAPIMinor, cc.Gate, method, raw, cc.CommandMeta)
	if err != nil {
		t.Fatal(err)
	}
	h := &callEnv{WorkspaceFacade: f.facade, cc: cc}
	gen := cc.Gate.Generation()
	if err := h.admitP4(ctx, m, raw, gen, nil); err != nil {
		t.Fatal(err)
	}
	return f.facade.callDurableWorkspaceMutation(ctx, h, m, raw, fn, gen, h.p4.required, func(json.RawMessage, *hostapi.CommandReceipt) error {
		t.Fatal("unexpected delivery after failure")
		return nil
	})
}

func r2Disposition(t *testing.T, f *p4EvalFixture, id string, rejected hostapi.Code) {
	t.Helper()
	rec, err := f.engine.GetHostReceipt(context.Background(), f.ns, id, f.cc(id).ClientID, f.owner.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	proof, ok := p4ProofBinding(rec)
	if !ok || proof.Scope != f.owner || len(proof.Reply) != 0 || strings.Contains(rec.ResultJSON+rec.ErrorJSON, "r2-private") || strings.Contains(rec.ResultJSON+rec.ErrorJSON, f.ws) {
		t.Fatal("lost binding or leaked private result")
	}
	if rejected != "" {
		if rec.Phase != session.HostReceiptRejected || hostapi.CodeOf(decodeSanitizedError(rec.ErrorJSON)) != rejected {
			t.Errorf("%s: phase=%s, want rejected/%s", id, rec.Phase, rejected)
		}
		return
	}
	if rec.Phase != session.HostReceiptSettled || rec.Outcome != "outcome_unknown" || rec.Disposition != session.HostDispositionOutcomeUnknown || rec.ErrorJSON != "" {
		t.Errorf("%s after effect: phase=%q outcome=%q disposition=%q", id, rec.Phase, rec.Outcome, rec.Disposition)
	}
}

func TestP4WP3R2KernelReadback(t *testing.T) {
	for _, method := range []string{hostapi.MethodEvalKernelRestart, hostapi.MethodEvalKernelLifecycle} {
		t.Run(method, func(t *testing.T) {
			f, k := newP4PythonKernel(t)
			peer, err := session.Open(f.engine.StateInfo().Path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			var req any = hostapi.EvalKernelRestartRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID}
			if method == hostapi.MethodEvalKernelLifecycle {
				req = hostapi.EvalKernelLifecycleRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, Action: hostapi.KernelActionReset}
			}
			err = r2Command(t, f, "readback", method, req, func(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
				if _, err := handlers[method](ctx, h, raw); err != nil {
					t.Fatal(err)
				}
				next, err := f.engine.HostEvalSession(ctx, f.owner.SessionID, k.KernelID)
				if err != nil || !next.Alive() || next.Generation != 2 {
					t.Fatalf("kernel did not advance: %d %v", next.Generation, err)
				}
				if _, err = peer.RevokeSession(ctx, f.owner.SessionID, "peer_fence"); err != nil {
					t.Fatal(err)
				}
				_, err = f.engine.HostEvalSession(ctx, f.owner.SessionID, k.KernelID)
				if hostapi.CodeOf(p4EvalError(err)) != hostapi.CodeNotFound {
					t.Fatalf("expected failed readback, got %v", err)
				}
				return nil, p4EvalError(err)
			})
			if he, ok := hostapi.AsError(err); !ok || he.Code != hostapi.CodeNotFound || len(he.Details) != 0 {
				t.Errorf("fenced readback: %v", err)
			}
			r2Disposition(t, f, "readback", "")
		})
	}
}

func TestP4WP3R2PartialControl(t *testing.T) {
	for _, method := range []string{hostapi.MethodNotebooksKernelControl, hostapi.MethodNotebooksRun} {
		t.Run(method, func(t *testing.T) {
			f, _ := newP4PythonKernel(t)
			var req any = hostapi.NotebooksKernelControlRequest{Scope: f.owner, AttachmentID: f.attachment, Language: "python", Action: hostapi.KernelActionClose}
			if method == hostapi.MethodNotebooksRun {
				var book hostapi.NotebookView
				f.call("book", hostapi.MethodNotebooksCreate, hostapi.NotebooksCreateRequest{Scope: f.owner, AttachmentID: f.attachment, Title: "r2-private", Language: "python"}, &book, "")
				f.call("add", hostapi.MethodNotebooksCellAdd, hostapi.NotebooksCellAddRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: book.NotebookID, ExpectedVersion: book.Version, Cell: hostapi.NotebookCellInput{CellID: "c", CellType: "code", Source: "print(1)"}}, nil, "")
				req = hostapi.NotebooksRunRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: book.NotebookID, Replay: true}
			} else {
				f.call("other", hostapi.MethodEvalKernelCreate, hostapi.EvalKernelCreateRequest{Scope: f.owner, AttachmentID: f.attachment, RuntimeID: "python"}, nil, "")
			}
			stopped := func() int {
				ks, err := f.engine.EvalSessions(context.Background(), f.owner.SessionID)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, kernel := range ks {
					if !kernel.Alive() {
						n++
					}
				}
				return n
			}
			if stopped() != 0 {
				t.Fatal("unexpected stopped kernel")
			}
			cc := f.cc("partial")
			check := cc.CheckAttachment
			cc.CheckAttachment = func(ws, attachment string) (<-chan struct{}, error) {
				if stopped() != 0 {
					return nil, hostapi.NewError(hostapi.CodeNotFound, "")
				}
				return check(ws, attachment)
			}
			raw, err := f.facade.Call(context.Background(), cc, method, p4MustJSON(t, req))
			if len(raw) != 0 || hostapi.CodeOf(err) != hostapi.CodeNotFound || stopped() != 1 {
				t.Fatalf("stopped=%d err=%v", stopped(), err)
			}
			r2Disposition(t, f, "partial", "")
		})
	}
}

func TestP4WP3R2EvalInputBoundary(t *testing.T) {
	f, k := newP4PythonKernel(t)
	ctx := context.Background()
	kernel, err := f.engine.HostEvalSession(ctx, f.owner.SessionID, k.KernelID)
	if err != nil {
		t.Fatal(err)
	}
	r := hostapi.EvalKernelExecuteRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, Code: "lc_artifact(b'written', name='a.txt', mime='text/plain')"}
	var seed hostapi.EvalKernelExecuteResult
	f.call("seed", hostapi.MethodEvalKernelExecute, r, &seed, "")
	if len(seed.Artifacts) != 1 {
		t.Fatal("missing artifact")
	}
	r.Code = "open('r2-private-ran','w').close()"
	r.ExpectedGeneration = "42"
	f.call("stale", hostapi.MethodEvalKernelExecute, r, nil, hostapi.CodeStaleEpoch)
	r2Disposition(t, f, "stale", hostapi.CodeStaleEpoch)
	r.ExpectedGeneration = k.Generation
	r.Inputs = []hostapi.EvalInput{{EvalSessionID: k.KernelID, ArtifactID: "missing", Name: "b.txt"}}
	f.call("no-input", hostapi.MethodEvalKernelExecute, r, nil, hostapi.CodeNotFound)
	r2Disposition(t, f, "no-input", hostapi.CodeNotFound)
	r.Inputs = append([]hostapi.EvalInput{{EvalSessionID: k.KernelID, ArtifactID: seed.Artifacts[0].ArtifactID, Name: "a.txt"}}, r.Inputs...)
	raw, err := f.facade.Call(ctx, f.cc("one-input"), hostapi.MethodEvalKernelExecute, p4MustJSON(t, r))
	if len(raw) != 0 || hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Errorf("partial input response: %v", err)
	}
	work := filepath.Join(kernel.Workspace, "work")
	if data, err := os.ReadFile(filepath.Join(work, "a.txt")); err != nil || string(data) != "written" {
		t.Fatal("first input did not commit")
	}
	if _, err := os.Stat(filepath.Join(work, "r2-private-ran")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("code ran despite input failure")
	}
	r2Disposition(t, f, "one-input", "")
}

func TestP4WP3R2PreEffect(t *testing.T) {
	f, k := newP4PythonKernel(t)
	var book hostapi.NotebookView
	f.call("before", hostapi.MethodNotebooksImport, hostapi.NotebooksImportRequest{Scope: f.owner, AttachmentID: f.attachment, Title: "r2-private", Data: notebookUpload}, &book, "")
	req := hostapi.NotebooksCellDeleteRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: book.NotebookID, ExpectedVersion: book.Version + 1, CellID: "c"}
	f.call("wrong-version", hostapi.MethodNotebooksCellDelete, req, nil, hostapi.CodePreconditionFailed)
	r2Disposition(t, f, "wrong-version", hostapi.CodePreconditionFailed)
	// Cancel the admitted call before the worker slot can be acquired. The
	// already reserved receipt must reflect that no input or code was sent.
	const method = hostapi.MethodEvalKernelExecute
	exec := hostapi.EvalKernelExecuteRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, ExpectedGeneration: k.Generation, Code: "print('r2-private')"}
	err := r2Command(t, f, "cancel-before", method, exec, func(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return handlers[method](ctx, h, raw)
	})
	if hostapi.CodeOf(err) != hostapi.CodeCancelled {
		t.Errorf("cancel before dispatch: %v", err)
	}
	r2Disposition(t, f, "cancel-before", hostapi.CodeCancelled)
	history, err := f.engine.EvalResults(context.Background(), f.owner.SessionID, k.KernelID)
	if err != nil || len(history) != 0 {
		t.Fatalf("unexpected executions: %d %v", len(history), err)
	}
}
