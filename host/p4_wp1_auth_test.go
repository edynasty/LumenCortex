package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// authStartTerminal starts one terminal through the full durable path.
func authStartTerminal(t *testing.T, f *p4Fixture, ctx context.Context, cmdID string) hostapi.TerminalView {
	t.Helper()
	raw, err := f.facade.Call(ctx, f.cc(cmdID), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var v hostapi.TerminalView
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// authObserver opens the output stream and returns the server-disclosed observer id. The stream
// stays open for the test duration: closing it ends the observer.
func authObserver(t *testing.T, f *p4Fixture, ctx context.Context, target hostapi.TerminalRef) string {
	t.Helper()
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: target, Offset: "0",
	}))
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	t.Cleanup(func() { stream.Close() })
	openRaw, err := stream.Recv(ctx)
	if err != nil {
		t.Fatalf("open frame: %v", err)
	}
	var openItem hostapi.TerminalOutputItem
	if err := json.Unmarshal(openRaw, &openItem); err != nil {
		t.Fatal(err)
	}
	if openItem.ObserverID == "" {
		t.Fatalf("open frame without observer: %+v", openItem)
	}
	return openItem.ObserverID
}

// authAcquire takes controller ownership so write/resize/close pins exist.
func authAcquire(t *testing.T, f *p4Fixture, ctx context.Context, cmdID string, target hostapi.TerminalRef, observerID string) hostapi.TerminalControlResult {
	t.Helper()
	raw, err := f.facade.Call(ctx, f.cc(cmdID), hostapi.MethodTerminalControl, p4MustJSON(t, hostapi.TerminalControlRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: target,
		Action: "acquire", ObserverID: observerID, ExpectedControllerGeneration: "0",
	}))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	var r hostapi.TerminalControlResult
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestP4WP1AuthBarrierReleaseRevoke proves the admission+effect revalidation chain: once the live
// attachment is released or the controlling capability withdrawn, follow-on effects are refused
// with the typed code and no effect happens.
func TestP4WP1AuthBarrierReleaseRevoke(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-b1")
	obsB := authObserver(t, f, ctx, v.Target)
	ctl := authAcquire(t, f, ctx, "cmd-b2", v.Target, obsB)
	writeReq := func(id string) error {
		_, err := f.facade.Call(ctx, f.cc(id), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
			ObserverID: obsB, ControllerGeneration: ctl.ControllerGeneration,
			InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("echo hi\n")),
		}))
		return err
	}
	if err := writeReq("cmd-b3"); err != nil {
		t.Fatalf("baseline write: %v", err)
	}
	// Attachment release: the exact next effect is a uniform NOT_FOUND.
	close(f.releaseCh)
	if err := writeReq("cmd-b4"); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("write after release: %v", err)
	}
	// Every one of the six remaining verbs, each with its LEGAL request DTO, correct workspace,
	// observer, target and generation: uniformly NOT_FOUND after the attachment release.
	ref := v.Target
	probes := []struct {
		id     string
		method string
		req    any
	}{
		{"cmd-b5", hostapi.MethodTerminalList, hostapi.TerminalListRequest{Scope: f.scope(), AttachmentID: f.attachment}},
		{"cmd-b6", hostapi.MethodTerminalControl, hostapi.TerminalControlRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Target: ref,
			Action: "release", ObserverID: obsB, ExpectedControllerGeneration: ctl.ControllerGeneration,
		}},
		{"cmd-b7", hostapi.MethodTerminalResize, hostapi.TerminalResizeRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Target: ref,
			ObserverID: obsB, ControllerGeneration: ctl.ControllerGeneration, Cols: 100, Rows: 30,
		}},
		{"cmd-b8", hostapi.MethodTerminalClose, hostapi.TerminalCloseRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Target: ref,
			ObserverID: obsB, ControllerGeneration: ctl.ControllerGeneration,
		}},
		{"cmd-b9", hostapi.MethodLSPStatus, hostapi.LSPStatusRequest{Scope: f.scope(), AttachmentID: f.attachment}},
		{"cmd-b10", hostapi.MethodLSPDiagnostics, hostapi.LSPDiagnosticsRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Language: "go", Path: "main.go",
		}},
	}
	for _, p := range probes {
		// The DTO is wire-valid before the probe — a shape failure can never count as the
		// attachment refusal under test.
		m, _ := hostapi.LookupMethod(p.method)
		if _, _, werr := validateP4Wire(m, p4MustJSON(t, p.req)); werr != nil {
			t.Fatalf("%s probe shape invalid: %v", p.method, werr)
		}
		// Valid command identity on mutations only — queries never carry one.
		id := ""
		if m.Kind == hostapi.KindCommand {
			id = p.id
		}
		_, err := f.facade.Call(ctx, f.cc(id), p.method, p4MustJSON(t, p.req))
		if hostapi.CodeOf(err) != hostapi.CodeNotFound {
			t.Fatalf("%s after attachment release: %v", p.method, err)
		}
	}
}

// TestP4WP1AuthBarrierRevoke proves capability withdrawal blocks the very next command.
func TestP4WP1AuthBarrierRevoke(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-r1")
	obsR := authObserver(t, f, ctx, v.Target)
	ctl := authAcquire(t, f, ctx, "cmd-r2", v.Target, obsR)
	// Withdraw terminal.control.v1 only.
	grants := slices.Clone(hostapi.SupportedCapabilities())
	grants = slices.DeleteFunc(grants, func(c string) bool { return c == hostapi.CapTerminalControl })
	f.gate.SetGrants(grants)
	_, err := f.facade.Call(ctx, f.cc("cmd-r3"), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obsR, ControllerGeneration: ctl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("x")),
	}))
	if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("write after revoke: %v", err)
	}
}

// TestP4WP1AuthConjunctionAllMethods proves every 1.6 method refuses with PERMISSION_DENIED when
// one conjunction capability is missing — before any workspace interaction. The required sets are
// enumerated explicitly here (never derived from the production builder, so the oracle is
// independent): workspace+detach shared everywhere, receipts+execution on every command,
// files.read on syncDisk/diagnostics, sessions.read on session-scoped shapes.
func TestP4WP1AuthConjunctionAllMethods(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ref := hostapi.TerminalRef{ServerInstanceID: "srv", TerminalID: "term", Generation: "1"}
	lref := hostapi.LSPRef{ServerInstanceID: "srv", Language: "go", Generation: "1"}
	zeroDigest := "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	requests := map[string]any{
		hostapi.MethodTerminalList:    hostapi.TerminalListRequest{Scope: f.scope(), AttachmentID: f.attachment},
		hostapi.MethodTerminalStart:   hostapi.TerminalStartRequest{Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24},
		hostapi.MethodTerminalControl: hostapi.TerminalControlRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: ref, Action: "acquire", ObserverID: "o", ExpectedControllerGeneration: "0"},
		hostapi.MethodTerminalWrite:   hostapi.TerminalWriteRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: ref, ObserverID: "o", ControllerGeneration: "1", InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("x"))},
		hostapi.MethodTerminalResize:  hostapi.TerminalResizeRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: ref, ObserverID: "o", ControllerGeneration: "1", Cols: 80, Rows: 24},
		hostapi.MethodTerminalClose:   hostapi.TerminalCloseRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: ref, ObserverID: "o", ControllerGeneration: "1"},
		hostapi.MethodTerminalOutput:  hostapi.TerminalOutputRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: ref, Offset: "0"},
		hostapi.MethodLSPStatus:       hostapi.LSPStatusRequest{Scope: f.scope(), AttachmentID: f.attachment},
		hostapi.MethodLSPStart:        hostapi.LSPStartRequest{Scope: f.scope(), AttachmentID: f.attachment, Language: "go"},
		hostapi.MethodLSPStop:         hostapi.LSPStopRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: lref},
		hostapi.MethodLSPSyncDisk:     hostapi.LSPSyncDiskRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: lref, Path: "main.go", ExpectedRevision: zeroDigest},
		hostapi.MethodLSPDiagnostics:  hostapi.LSPDiagnosticsRequest{Scope: f.scope(), AttachmentID: f.attachment, Language: "go", Path: "main.go"},
		hostapi.MethodLSPWatch:        hostapi.LSPWatchRequest{Scope: f.scope(), AttachmentID: f.attachment, Target: lref},
	}
	if len(requests) != 13 {
		t.Fatalf("table covers %d methods, want all 13", len(requests))
	}
	// Explicit independent oracle: per-method primary capabilities per the catalog rows.
	S, T, C := hostapi.CapTerminalStart, hostapi.CapTerminalAttach, hostapi.CapTerminalControl
	M, L, FR := hostapi.CapLSPManage, hostapi.CapLSP, hostapi.CapFilesRead
	primary := map[string][]string{
		hostapi.MethodTerminalList:    {T},
		hostapi.MethodTerminalStart:   {S, T, C},
		hostapi.MethodTerminalControl: {C, T},
		hostapi.MethodTerminalWrite:   {C, T},
		hostapi.MethodTerminalResize:  {C, T},
		hostapi.MethodTerminalClose:   {C, T},
		hostapi.MethodTerminalOutput:  {T},
		hostapi.MethodLSPStatus:       {L},
		hostapi.MethodLSPStart:        {M, L},
		hostapi.MethodLSPStop:         {M, L},
		hostapi.MethodLSPSyncDisk:     {M, L, FR},
		hostapi.MethodLSPDiagnostics:  {L, FR},
		hostapi.MethodLSPWatch:        {L},
	}
	commands := map[string]bool{
		hostapi.MethodTerminalStart: true, hostapi.MethodTerminalControl: true, hostapi.MethodTerminalWrite: true,
		hostapi.MethodTerminalResize: true, hostapi.MethodTerminalClose: true,
		hostapi.MethodLSPStart: true, hostapi.MethodLSPStop: true, hostapi.MethodLSPSyncDisk: true,
	}
	shared := []string{hostapi.CapWorkspace, hostapi.CapDaemonDetach}
	cmdShared := []string{hostapi.CapReceiptsDurable, hostapi.CapExecutionRead}

	required := func(method string, session bool) []string {
		caps := append([]string{}, primary[method]...)
		caps = append(caps, shared...)
		if commands[method] {
			caps = append(caps, cmdShared...)
		}
		if session {
			caps = append(caps, hostapi.CapSessionsRead)
		}
		return caps
	}
	// The independent oracle must cover exactly the 11 distinct capabilities of the 1.6 surface.
	covered := map[string]bool{}
	for method := range requests {
		for _, c := range required(method, true) {
			covered[c] = true
		}
	}
	if len(covered) != 11 {
		t.Fatalf("oracle covers %d distinct capabilities, want 11: %v", len(covered), covered)
	}

	scopedShape := func(req any, session bool) json.RawMessage {
		raw := p4MustJSON(t, req)
		if !session {
			return raw
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		scope, _ := doc["scope"].(map[string]any)
		if scope == nil {
			scope = map[string]any{}
		}
		scope["sessionId"] = "session-test"
		doc["scope"] = scope
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	for _, session := range []bool{false, true} {
		for method, req := range requests {
			raw := scopedShape(req, session)
			m, _ := hostapi.LookupMethod(method)
			// Wire validation must succeed for the probe shape: an invalid DTO can never count
			// as evidence of the capability refusal.
			if _, _, werr := validateP4Wire(m, raw); werr != nil {
				t.Fatalf("%s session=%v shape invalid: %v", method, session, werr)
			}
			for _, drop := range required(method, session) {
				grants := slices.Clone(hostapi.SupportedCapabilities())
				grants = slices.DeleteFunc(grants, func(c string) bool { return c == drop })
				f.gate.SetGrants(grants)
				tag := fmt.Sprintf("%s-%s-%v", strings.TrimPrefix(method, "terminal."), strings.ReplaceAll(drop, ".", "-"), session)
				if m.Kind == hostapi.KindStream {
					stream, err := f.facade.OpenStream(ctx, f.cc(""), method, raw)
					if err == nil {
						stream.Close()
						t.Fatalf("%s session=%v without %s: stream opened", method, session, drop)
					}
					if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
						t.Fatalf("%s session=%v without %s: %v", method, session, drop, err)
					}
					continue
				}
				id := ""
				if m.Kind == hostapi.KindCommand {
					id = "cmd-conj-" + tag
				}
				_, err := f.facade.Call(ctx, f.cc(id), method, raw)
				if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Fatalf("%s session=%v without %s: %v", method, session, drop, err)
				}
			}
		}
	}
	f.gate.SetGrants(hostapi.SupportedCapabilities())
}

// TestP4WP1AuthWriteFailClosed proves terminal.write never degrades to a plaintext enumerable
// digest when the server-keyed digest authority is missing: it fails closed before any effect.
func TestP4WP1AuthWriteFailClosed(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-fc1")
	obsF := authObserver(t, f, ctx, v.Target)
	ctl := authAcquire(t, f, ctx, "cmd-fc2", v.Target, obsF)
	// Build a context without the SensitiveDigest authority.
	cc := f.cc("cmd-fc3")
	cc.SensitiveDigest = nil
	_, err := f.facade.Call(ctx, cc, hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obsF, ControllerGeneration: ctl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("echo nope\n")),
	}))
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("write without digest authority: %v", err)
	}
	// Empty digest output also fails closed.
	cc2 := f.cc("cmd-fc4")
	cc2.SensitiveDigest = func(method string, canonical []byte) string { return "" }
	_, err = f.facade.Call(ctx, cc2, hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obsF, ControllerGeneration: ctl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("echo nope\n")),
	}))
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("write with empty digest: %v", err)
	}
}

// TestP4WP1AuthReplayConflictCaps proves a replay of the same command id under a differing
// explicit capability conjunction is an idempotency conflict, never a silent replay.
func TestP4WP1AuthReplayConflictCaps(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	start := hostapi.TerminalStartRequest{Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24}
	if _, err := f.facade.Call(ctx, f.cc("cmd-caps"), hostapi.MethodTerminalStart, p4MustJSON(t, start)); err != nil {
		t.Fatalf("first: %v", err)
	}
	// Same id, same payload, but a differing explicit conjunction: conflict.
	cc := f.cc("cmd-caps")
	cc.CommandMeta.RequiredCapabilities = []string{hostapi.CapFilesRead}
	_, err := f.facade.Call(ctx, cc, hostapi.MethodTerminalStart, p4MustJSON(t, start))
	if hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("differing caps replay: %v", err)
	}
}

// TestP4WP1AuthReceiptLookupAckGate proves command.receipt and execution.receipt.acknowledge
// re-validate the original 1.6 proof: withdrawal of a conjunction capability or an old negotiated
// minor refuses disclosure even though the durable row exists.
func TestP4WP1AuthReceiptLookupAckGate(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	authStartTerminal(t, f, ctx, "cmd-lg1")
	lookup := func(cc *CallContext) error {
		_, err := f.facade.Call(ctx, cc, hostapi.MethodCommandReceipt, p4MustJSON(t, hostapi.ReceiptRequest{
			Scope: f.scope(), CommandNamespace: f.ns, CommandID: "cmd-lg1",
		}))
		return err
	}
	// Baseline: with the full conjunction the receipt is visible.
	if err := lookup(f.cc("")); err != nil {
		t.Fatalf("baseline lookup: %v", err)
	}
	// Withdraw one conjunction capability: lookup refuses with zero disclosure.
	grants := slices.Clone(hostapi.SupportedCapabilities())
	grants = slices.DeleteFunc(grants, func(c string) bool { return c == hostapi.CapTerminalStart })
	f.gate.SetGrants(grants)
	if err := lookup(f.cc("")); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("lookup after withdrawal: %v", err)
	}
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	// Old negotiated minor: the proof is never served to a pre-1.6 caller.
	cc := f.cc("")
	cc.HostAPIMinor = 5
	if err := lookup(cc); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("lookup at minor 5: %v", err)
	}
	cc.HostAPIMinor = 6
	// Acknowledge path: withdrawal refuses before any ack decision, even with no session in the
	// request scope, and the old minor is refused too.
	ack := func(cc *CallContext) error {
		_, err := f.facade.Call(ctx, cc, hostapi.MethodAcknowledgeReceipt, p4MustJSON(t, hostapi.AcknowledgeReceiptRequest{
			Scope: f.scope(), CommandNamespace: f.ns, CommandID: "cmd-lg1",
		}))
		return err
	}
	grants = slices.DeleteFunc(grants, func(c string) bool { return c == hostapi.CapLSP })
	// currently full set minus terminalStart+lsp from above removals; rebuild exactly.
	grants = slices.Clone(hostapi.SupportedCapabilities())
	grants = slices.DeleteFunc(grants, func(c string) bool { return c == hostapi.CapTerminalControl })
	f.gate.SetGrants(grants)
	if err := ack(f.cc("cmd-lg1")); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("ack after withdrawal: %v", err)
	}
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	cc2 := f.cc("cmd-lg1")
	cc2.HostAPIMinor = 5
	if err := ack(cc2); hostapi.CodeOf(err) != hostapi.CodeNotSupported && hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("ack at minor 5: %v", err)
	}
}
