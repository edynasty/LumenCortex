//go:build darwin || linux

package daemon

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestP4WP3NotebookReceiptUDS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, root := p4WP2TrustedDaemon(t)
	grants := []string{
		hostapi.CapDaemonDetach, hostapi.CapWorkspace, hostapi.CapSessionsRead, hostapi.CapSessionsWrite,
		hostapi.CapNotebooksRead, hostapi.CapNotebooksWrite, hostapi.CapReceiptsDurable,
		hostapi.CapExecutionRead, hostapi.CapReceiptsAcknowledge, hostapi.CapProcessesCensusRead,
	}
	id, token := e.register(t, "wp3-notebook", grants)
	c := p4WP2Dial(t, ctx, e, token)
	ws, err := c.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	workspace := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	sess, err := c.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: workspace, Goal: "notebook receipt"})
	if err != nil {
		t.Fatal(err)
	}
	scope := workspace
	scope.SessionID = sess.SessionID
	ref := hostapi.IPCCommandMeta{
		CommandNamespace: c.Handshake().CommandNamespace, CommandID: "create-notebook",
		RequiredCapabilities: []string{hostapi.CapProcessesCensusRead},
	}
	req := hostapi.NotebooksCreateRequest{Scope: scope, AttachmentID: ws.AttachmentID, Title: "private-title-1287", Language: "python"}
	first, receipt, err := c.NotebooksCreate(ctx, ref, req)
	if err != nil || first.NotebookID == "" || first.SessionID != scope.SessionID || receipt == nil || receipt.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("create: receipt=%+v err=%v", receipt, err)
	}
	again, replay, err := c.NotebooksCreate(ctx, ref, req)
	if err != nil || again.NotebookID != first.NotebookID || !again.Omitted || again.Title != "" || replay == nil || replay.CommandID != ref.CommandID || replay.Outcome != receipt.Outcome {
		t.Fatalf("replay: receipt=%+v err=%v", replay, err)
	}
	changed := req
	changed.Title += "-other"
	if _, _, err := c.NotebooksCreate(ctx, ref, changed); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("same id, changed intent: %v", err)
	}
	list, err := c.NotebooksList(ctx, hostapi.NotebooksListRequest{Scope: scope, AttachmentID: ws.AttachmentID})
	if err != nil || len(list.Notebooks) != 1 || list.Notebooks[0].NotebookID != first.NotebookID || list.Notebooks[0].Title != req.Title {
		t.Fatalf("expected one unchanged notebook: %v", err)
	}
	eng := e.d.Workspaces().Engines()[scope.WorkspaceID]
	stored, err := eng.GetHostReceipt(ctx, ref.CommandNamespace, ref.CommandID, id, scope.WorkspaceID)
	if err != nil || stored.Method != hostapi.MethodNotebooksCreate || !strings.HasPrefix(stored.IntentDigest, "hmac-sha256:") || strings.Contains(stored.ResultJSON+stored.ErrorJSON, req.Title) {
		t.Fatalf("missing HMAC or unsanitized notebook receipt: %v", err)
	}

	// Omit the optional session filter: lookup and ack must consult the
	// command's own sealed scope and conjunction, not trust the request.
	lookup := hostapi.ReceiptRequest{Scope: workspace, CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID}
	ack := hostapi.AcknowledgeReceiptRequest{Scope: workspace, CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID}
	query := func() hostapi.CommandReceipt {
		t.Helper()
		r, err := c.CommandReceipt(ctx, lookup)
		if err != nil || r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeSucceeded || r.CommandID != ref.CommandID || r.SessionID != scope.SessionID {
			t.Fatalf("receipt: %+v %v", r, err)
		}
		return r
	}
	query()
	if _, err := c.AcknowledgeReceipt(ctx, ack); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("ack of clean settlement: %v", err)
	}
	// Model a post-commit delivery failure on the real receipt, keeping its
	// original proof. Neither a revoked nor a drifted lookup may reconcile it.
	if err := eng.AttachHostReceiptDisposition(ctx, ref.CommandNamespace, ref.CommandID, session.HostDispositionOutcomeUnknown); err != nil {
		t.Fatal(err)
	}
	refuse := func(want hostapi.Code) {
		t.Helper()
		if r, err := c.CommandReceipt(ctx, lookup); hostapi.CodeOf(err) != want || r.CommandID != "" {
			t.Fatalf("lookup: %+v %v, want %s", r, err, want)
		}
		if a, err := c.AcknowledgeReceipt(ctx, ack); hostapi.CodeOf(err) != want || a.Acknowledged || a.Receipt.CommandID != "" {
			t.Fatalf("ack: %+v %v, want %s", a, err, want)
		}
	}
	writer, err := OpenClientStore(e.daemonState, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the same connected SDK with its original handshake. A separate
	// registry writer removes a fixed secondary grant, then a caller addition.
	for _, revoke := range []string{hostapi.CapNotebooksRead, hostapi.CapProcessesCensusRead} {
		remaining := slices.DeleteFunc(slices.Clone(grants), func(s string) bool { return s == revoke })
		if _, err := writer.SetGrants(id, remaining); err != nil {
			t.Fatal(err)
		}
		refuse(hostapi.CodePermissionDenied)
		if _, _, err := c.NotebooksCreate(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("replay after revoking %s: %v", revoke, err)
		}
		if _, err := writer.SetGrants(id, grants); err != nil {
			t.Fatal(err)
		}
		if query().DispositionRef != session.HostDispositionOutcomeUnknown {
			t.Fatal("revoked acknowledgement changed the disposition")
		}
	}

	// Replace the directory at the same canonical path while the engine is
	// still open. Restore the original inode before reconciling the command.
	moved := root + "-moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	refuse(hostapi.CodeOutcomeUnknown)
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, root); err != nil {
		t.Fatal(err)
	}
	if query().DispositionRef != session.HostDispositionOutcomeUnknown {
		t.Fatal("drifted acknowledgement changed the disposition")
	}
	for _, retry := range []bool{false, true} {
		res, err := c.AcknowledgeReceipt(ctx, ack)
		if err != nil || res.Acknowledged == retry || res.AlreadyAcknowledged != retry || res.Receipt.CommandID != ref.CommandID || res.Receipt.DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged {
			t.Fatalf("ack retry=%t: %+v %v", retry, res, err)
		}
	}
	if query().DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged {
		t.Fatal("acknowledgement was not durable")
	}
}
