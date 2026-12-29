package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestP4WP3Handshake(t *testing.T) {
	f := newP4Fixture(t, true)
	wp3 := []string{hostapi.CapNotebooksRead, hostapi.CapNotebooksWrite, hostapi.CapNotebooksExecute, hostapi.CapEvalRead, hostapi.CapEvalManage, hostapi.CapEvalExecute, hostapi.CapProcessesCensusRead}
	for _, transport := range []string{hostapi.TransportEmbedded, hostapi.TransportDaemon} {
		for minor := 0; minor <= 6; minor++ {
			cc := f.cc("")
			cc.TransportKind = transport
			cc.HostAPIMinor = minor
			if transport == hostapi.TransportEmbedded {
				cc.Gate = NewGrantGate(embeddedGrants(nil), nil)
			}
			req := hostapi.HandshakeRequest{HostAPI: fmt.Sprintf("1.%d", minor), ClientName: "probe"}
			out, err := f.facade.Call(context.Background(), cc, hostapi.MethodHandshake, p4MustJSON(t, req))
			var got hostapi.HandshakeResponse
			if err != nil || json.Unmarshal(out, &got) != nil {
				t.Fatalf("%s %s: %v", transport, req.HostAPI, err)
			}
			for _, cap := range wp3 {
				i := slices.IndexFunc(got.Capabilities, func(c hostapi.CapabilityStatus) bool { return c.Name == cap })
				if minor < 6 {
					if i >= 0 {
						t.Errorf("leaked %s to %s", cap, req.HostAPI)
					}
					continue
				}
				if i < 0 {
					t.Errorf("missing %s", cap)
					continue
				}
				c := got.Capabilities[i]
				if transport == hostapi.TransportDaemon && !c.Usable() || transport == hostapi.TransportEmbedded && (c.Supported || c.Permitted || cc.Gate.Permitted(cap)) {
					t.Errorf("%s: %+v", transport, c)
				}
			}
		}
	}
}

func TestP4WP3SensitiveIntent(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	s := f.scope()
	handle, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "receipts"})
	if err != nil {
		t.Fatal(err)
	}
	s.SessionID = handle.ID
	cc := f.cc("create")
	req := hostapi.NotebooksCreateRequest{Scope: s, AttachmentID: f.attachment, Title: "receipt-title-sentinel", Language: "python"}
	create := func() (json.RawMessage, error) {
		return f.facade.Call(ctx, cc, hostapi.MethodNotebooksCreate, p4MustJSON(t, req))
	}
	mac := cc.SensitiveDigest
	cc.SensitiveDigest = nil
	if _, err := create(); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("unkeyed command: %v", err)
	}
	cc.SensitiveDigest = mac
	out, err := create()
	var live hostapi.NotebookView
	if err != nil || json.Unmarshal(out, &live) != nil || live.NotebookID == "" || live.Title != req.Title {
		t.Fatalf("live: %v", err)
	}
	out, err = create()
	var replay hostapi.NotebookView
	if err != nil || json.Unmarshal(out, &replay) != nil || live.NotebookID != replay.NotebookID || !replay.Omitted || bytes.Contains(out, []byte(req.Title)) {
		t.Fatalf("replay: %v", err)
	}
	rec, err := f.engine.GetHostReceipt(ctx, f.ns, "create", cc.ClientID, s.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	proof, ok := p4ProofOpen(rec)
	if !ok || proof.CheckoutDigest == "" || proof.Scope != s || !slices.Contains(proof.Required, hostapi.CapNotebooksWrite) || strings.Contains(rec.ResultJSON, req.Title) || rec.IntentDigest != mac(rec.Method, canonicalIntentPreimage(rec.Method, p4MustJSON(t, req), proof.Required)) {
		t.Fatal("invalid or content-bearing proof")
	}
	req.Title = "new title"
	if _, err := create(); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("reused id: %v", err)
	}
	// Both integers have the same IEEE-754 representation. Neither may be
	// rounded before the MAC or the second request replays the first refusal.
	edit := hostapi.NotebooksCellAddRequest{Scope: s, AttachmentID: f.attachment, ExpectedVersion: 1 << 53, NotebookID: live.NotebookID, Cell: hostapi.NotebookCellInput{CellType: "code", Source: "private-code"}}
	add := func() error {
		_, err := f.facade.Call(ctx, f.cc("edit"), hostapi.MethodNotebooksCellAdd, p4MustJSON(t, edit))
		return err
	}
	if err := add(); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("CAS: %v", err)
	}
	edit.ExpectedVersion++
	if err := add(); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("adjacent versions aliased: %v", err)
	}
	f.gate.SetGrants(slices.DeleteFunc(hostapi.SupportedCapabilities(), func(c string) bool { return c == hostapi.CapNotebooksWrite }))
	for _, method := range []string{hostapi.MethodCommandReceipt, hostapi.MethodAcknowledgeReceipt} {
		id := ""
		if method == hostapi.MethodAcknowledgeReceipt {
			id = "create"
		}
		out, err := f.facade.Call(ctx, f.cc(id), method, p4MustJSON(t, hostapi.ReceiptRequest{Scope: f.scope(), CommandNamespace: f.ns, CommandID: "create"}))
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(out) != 0 {
			t.Errorf("%s: %v", method, err)
		}
	}
}

func TestLegacyExecutorP4Receipts(t *testing.T) {
	ctx := t.Context()
	f := newP4Fixture(t, true)
	call := func(minor int, method, id string, req any) (json.RawMessage, error) {
		cc := f.cc(id)
		cc.HostAPIMinor = minor
		return f.facade.Call(ctx, cc, method, mustJSON(t, req))
	}
	create := hostapi.SessionCreateWithContextRequest{Scope: f.scope(), AttachmentID: f.attachment, Goal: "private", Harness: "opencode"}
	out, err := call(12, hostapi.MethodSessionCreateWithContext, "session", create)
	var view hostapi.SessionView
	if err != nil || json.Unmarshal(out, &view) != nil || view.SessionID == "" || view.Harness != "opencode" {
		t.Fatalf("create: %s %v", out, err)
	}
	scope := f.scope()
	scope.SessionID = view.SessionID
	book := hostapi.NotebooksCreateRequest{Scope: scope, AttachmentID: f.attachment, Title: "private book"}
	out, err = call(12, hostapi.MethodNotebooksCreate, "book", book)
	var doc hostapi.NotebookView
	if err != nil || json.Unmarshal(out, &doc) != nil || doc.NotebookID == "" {
		t.Fatalf("create notebook: %s %v", out, err)
	}
	if out, err = call(11, hostapi.MethodNotebooksCreate, "book", book); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(out) != 0 {
		t.Fatalf("legacy replay: %s %v", out, err)
	}
	out, err = call(12, hostapi.MethodNotebooksCreate, "book", book)
	var replay hostapi.NotebookView
	if err != nil || json.Unmarshal(out, &replay) != nil || !replay.Omitted || replay.NotebookID != doc.NotebookID {
		t.Fatalf("modern replay: %s %v", out, err)
	}
	// Neither a workspace-scoped creation nor an omitted lookup filter can
	// hide the session binding from receipt authorization.
	for _, id := range []string{"session", "book"} {
		if err := f.engine.AttachHostReceiptDisposition(ctx, f.ns, id, session.HostDispositionOutcomeUnknown); err != nil {
			t.Fatal(err)
		}
		lookup := hostapi.ReceiptRequest{Scope: f.scope(), CommandNamespace: f.ns, CommandID: id}
		ack := hostapi.AcknowledgeReceiptRequest{Scope: f.scope(), CommandNamespace: f.ns, CommandID: id}
		if out, err := call(11, hostapi.MethodCommandReceipt, "", lookup); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(out) != 0 {
			t.Fatalf("legacy %s lookup: %s %v", id, out, err)
		}
		if out, err := call(11, hostapi.MethodAcknowledgeReceipt, id, ack); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(out) != 0 {
			t.Fatalf("legacy %s ack: %s %v", id, out, err)
		}
		out, err := call(12, hostapi.MethodAcknowledgeReceipt, id, ack)
		var result hostapi.AcknowledgeReceiptResult
		if err != nil || json.Unmarshal(out, &result) != nil || !result.Acknowledged || result.AlreadyAcknowledged {
			t.Fatalf("modern %s ack: %s %v", id, out, err)
		}
	}
}

func TestP4WP3FenceAtDelivery(t *testing.T) {
	for _, method := range []string{hostapi.MethodNotebooksGet, hostapi.MethodCommandReceipt, hostapi.MethodAcknowledgeReceipt} {
		t.Run(method, func(t *testing.T) {
			ctx := context.Background()
			f := newP4Fixture(t, true)
			handle, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "outbound"})
			if err != nil {
				t.Fatal(err)
			}
			s := f.scope()
			s.SessionID = handle.ID
			req := hostapi.NotebooksCreateRequest{Scope: s, AttachmentID: f.attachment, Title: "secret title", Language: "python"}
			out, err := f.facade.Call(ctx, f.cc("book"), hostapi.MethodNotebooksCreate, p4MustJSON(t, req))
			var doc hostapi.NotebookView
			if err != nil || json.Unmarshal(out, &doc) != nil || doc.NotebookID == "" {
				t.Fatalf("create: %v", err)
			}
			var body any = hostapi.NotebooksGetRequest{Scope: s, AttachmentID: f.attachment, NotebookID: doc.NotebookID}
			id := ""
			if method == hostapi.MethodCommandReceipt {
				body = hostapi.ReceiptRequest{Scope: f.scope(), CommandNamespace: f.ns, CommandID: "book"}
			}
			if method == hostapi.MethodAcknowledgeReceipt {
				id = "book"
				if err := f.engine.AttachHostReceiptDisposition(ctx, f.ns, id, session.HostDispositionOutcomeUnknown); err != nil {
					t.Fatal(err)
				}
				body = hostapi.AcknowledgeReceiptRequest{Scope: f.scope(), CommandNamespace: f.ns, CommandID: id}
			}
			peer, err := session.Open(f.engine.StateInfo().Path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			entered, wrote := false, false
			f.facade.testEncodeHook = func(m string, _ any) error {
				if m != method {
					t.Fatalf("unexpected encode %s", m)
				}
				entered = true
				_, err := peer.RevokeSession(ctx, s.SessionID, "user_revoked")
				return err
			}
			err = f.facade.CallWithWriter(ctx, f.cc(id), method, p4MustJSON(t, body), func(json.RawMessage) error { wrote = true; return nil })
			if !entered || wrote || hostapi.CodeOf(err) != hostapi.CodeNotFound {
				t.Fatalf("encoded=%v wrote=%v err=%v", entered, wrote, err)
			}
		})
	}
}

func TestP4WP3ContentFreeReplays(t *testing.T) {
	const secret = "never-persist-this-output"
	doc := hostapi.NotebookView{NotebookID: "n", Version: 2, Title: secret, Document: secret, Cells: []hostapi.NotebookCellView{{Source: secret}}}
	for _, resp := range []any{doc, hostapi.NotebookRunResult{Notebook: doc, Cells: []hostapi.NotebookCellOutcome{{CellID: "c", Status: "ok"}}}, hostapi.EvalKernelExecuteResult{RequestID: "r", Status: "ok", Stdout: secret, Stderr: secret, Error: secret, Traceback: secret, Displays: []hostapi.EvalDisplay{{Text: secret}}, Artifacts: []hostapi.EvalArtifactView{{Name: secret}}}} {
		out, err := wp3ReceiptReply(resp)
		if err != nil || bytes.Contains(out, []byte(secret)) || !bytes.Contains(out, []byte(`"omitted":true`)) {
			t.Errorf("unsafe %T replay", resp)
		}
	}
}
