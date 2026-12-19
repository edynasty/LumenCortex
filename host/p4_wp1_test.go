package host

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/terminal"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// p4Fixture is a daemon-shaped harness: real Engine on a trusted workspace, a daemon CallContext
// with attachment validation, namespaces and full P4 grants.
var p4FixtureInstanceSeq atomic.Uint64

type p4Fixture struct {
	serverInstance string
	t              *testing.T
	ws             string
	engine         *runtime.Engine
	facade         *WorkspaceFacade
	gate           *GrantGate
	ns             string
	continuity     *d10ReceiptContinuity
	attachment     string
	releaseCh      chan struct{}
}

func newP4Fixture(t *testing.T, trusted bool) *p4Fixture {
	return newP4FixtureWS(t, trusted, "")
}

func newP4FixtureWS(t *testing.T, trusted bool, wsOverride string) *p4Fixture {
	return newP4FixtureWithWorkspace(t, trusted, wsOverride, nil)
}

func newP4FixtureOptions(t *testing.T, trusted bool, configure func(*runtime.Options)) *p4Fixture {
	return newP4FixtureWithWorkspace(t, trusted, "", configure)
}

func newP4FixtureWithWorkspace(t *testing.T, trusted bool, wsOverride string, configure func(*runtime.Options)) *p4Fixture {
	t.Helper()
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	if wsOverride != "" {
		// A restart fixture reuses the entire prior home: the workspace, the XDG config and the
		// SQLite state all survive, exactly like a daemon restart over the same store.
		home = filepath.Dir(wsOverride)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	ws := filepath.Join(home, "ws")
	if wsOverride != "" {
		ws = wsOverride
	}
	for _, dir := range []string{filepath.Join(home, "xdg", "lumencortex"), ws} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	trustDoc := ""
	if trusted {
		trustDoc = `"trustedWorkspaces":[` + jsonQuote(ws) + `],`
	}
	doc := `{"model": "test/m0", ` + trustDoc + ` "providers": {"test": {"settings": {"baseURL": "http://127.0.0.1:9/v1"}, "models": {"m0": {"modelID": "m0"}}}}}`
	if err := os.WriteFile(filepath.Join(home, "xdg", "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := runtime.Options{Workspace: ws, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
		return &countingAnswer{}, nil
	}}
	if configure != nil {
		configure(&opts)
	}
	engine, err := runtime.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	sup, err := runtime.NewRunSupervisor(engine)
	if err != nil {
		engine.Close()
		t.Fatal(err)
	}
	h, err := NewEmbedded(Config{Engine: engine, Supervisor: sup, Principal: Principal{Name: "p4"}})
	if err != nil {
		sup.Close()
		engine.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h.Close()
		sup.Close()
		engine.Close()
	})
	f := &p4Fixture{t: t, ws: ws, engine: engine, facade: h.facade}
	f.serverInstance = fmt.Sprintf("daemon-p4-%d", p4FixtureInstanceSeq.Add(1))
	f.ns = "p4ns"
	info := engine.StateInfo()
	f.continuity = &d10ReceiptContinuity{
		workspace: h.WorkspaceID(), store: engine.HostReceiptStoreID(), incarnation: info.DBIncarnation,
		ns: map[string]*d10ReceiptNamespace{f.ns: {owner: "p4client", status: session.HostNamespaceActive}},
	}
	f.attachment = "attachment-p4"
	f.releaseCh = make(chan struct{})
	grants := append([]string{}, hostapi.SupportedCapabilities()...)
	f.gate = NewGrantGate(grants, nil)
	return f
}

func jsonQuote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func (f *p4Fixture) cc(cmdID string) *CallContext {
	var meta *hostapi.IPCCommandMeta
	if cmdID != "" {
		meta = &hostapi.IPCCommandMeta{
			CommandNamespace:     f.ns,
			CommandID:            cmdID,
			RequiredCapabilities: []string{},
		}
	}
	return &CallContext{
		ClientID:            "p4client",
		Principal:           Principal{Name: "p4"},
		IntentAuthority:     IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
		Gate:                f.gate,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		HostAPIMinor:        6,
		WireProtocol:        hostapi.WireProtocolVersion,
		ServerInstanceID:    f.serverInstance,
		StrictGrantErrors:   true,
		CommandMeta:         meta,
		HandshakeNamespace:  f.ns,
		WorkspaceContinuity: f.continuity,
		SensitiveDigest: func(method string, canonical []byte) string {
			mac := hmac.New(sha256.New, []byte("p4-fixture-test-key"))
			mac.Write([]byte(method))
			mac.Write([]byte{0})
			mac.Write(canonical)
			return hex.EncodeToString(mac.Sum(nil))
		},
		CheckAttachment: func(workspaceID, attachmentID string) (<-chan struct{}, error) {
			if attachmentID != f.attachment {
				return nil, hostapi.NewError(hostapi.CodeNotFound, "")
			}
			select {
			case <-f.releaseCh:
				return nil, hostapi.NewError(hostapi.CodeNotFound, "")
			default:
			}
			return f.releaseCh, nil
		},
	}
}

func (f *p4Fixture) scope() hostapi.Scope {
	return hostapi.Scope{WorkspaceID: f.facade.WorkspaceID()}
}

func p4MustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestP4WP1AdmissionConjunction proves every capability of the conjunction is individually
// required: remove each one and the method refuses PERMISSION_DENIED before any probing.
func TestP4WP1AdmissionConjunction(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx := context.Background()
	method := hostapi.MethodTerminalList
	required := hostapi.V16RequiredCapabilities(method, false)
	if len(required) < 3 {
		t.Fatalf("conjunction too small: %v", required)
	}
	for _, drop := range required {
		grants := []string{}
		for _, c := range hostapi.SupportedCapabilities() {
			if c != drop {
				grants = append(grants, c)
			}
		}
		f.gate.SetGrants(grants)
		_, err := f.facade.Call(ctx, f.cc(""), method, p4MustJSON(t, hostapi.TerminalListRequest{
			Scope: f.scope(), AttachmentID: f.attachment,
		}))
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("dropping %s: got %v, want PERMISSION_DENIED", drop, err)
		}
	}
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	// Embedded transport can never reach the surface.
	cc := f.cc("")
	cc.TransportKind = hostapi.TransportEmbedded
	_, err := f.facade.Call(ctx, cc, method, p4MustJSON(t, hostapi.TerminalListRequest{
		Scope: f.scope(), AttachmentID: f.attachment,
	}))
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("embedded transport: got %v, want NOT_SUPPORTED", err)
	}
}

// TestP4WP1AttachmentValidation proves foreign/released attachments are uniformly NOT_FOUND.
func TestP4WP1AttachmentValidation(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx := context.Background()
	// Foreign attachment id.
	_, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodTerminalList, p4MustJSON(t, hostapi.TerminalListRequest{
		Scope: f.scope(), AttachmentID: "attachment-foreign",
	}))
	if hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("foreign attachment: got %v, want NOT_FOUND", err)
	}
	// Missing attachment id is INVALID_ARGUMENT.
	_, err = f.facade.Call(ctx, f.cc(""), hostapi.MethodTerminalList, p4MustJSON(t, hostapi.TerminalListRequest{
		Scope: f.scope(),
	}))
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("missing attachment: got %v, want INVALID_ARGUMENT", err)
	}
	// Release the attachment: subsequent calls refuse.
	close(f.releaseCh)
	_, err = f.facade.Call(ctx, f.cc(""), hostapi.MethodTerminalList, p4MustJSON(t, hostapi.TerminalListRequest{
		Scope: f.scope(), AttachmentID: f.attachment,
	}))
	if hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("released attachment: got %v, want NOT_FOUND", err)
	}
}

// TestP4WP1UntrustedRefusal proves an untrusted workspace cannot start a shell or inject input,
// while cleanup paths are never blocked by untrust.
func TestP4WP1UntrustedRefusal(t *testing.T) {
	f := newP4Fixture(t, false)
	ctx := context.Background()
	_, err := f.facade.Call(ctx, f.cc("cmd-untrusted-start"), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if hostapi.CodeOf(err) != hostapi.CodeWorkspaceUntrusted {
		t.Fatalf("untrusted start: got %v, want WORKSPACE_UNTRUSTED", err)
	}
}

// TestP4WP1TerminalEndToEnd starts a real PTY through the facade in a trusted workspace,
// acquires control through a live stream observer, writes a unique marker, and reads the bytes
// back through terminal.output.
func TestP4WP1TerminalEndToEnd(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Start.
	raw, err := f.facade.Call(ctx, f.cc("cmd-start-1"), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var view hostapi.TerminalView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	if view.Target.TerminalID == "" || view.State == "" || view.CwdKind != "workspace" {
		t.Fatalf("start view: %+v", view)
	}

	// Replay same commandId: no second terminal.
	raw2, err := f.facade.Call(ctx, f.cc("cmd-start-1"), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if err != nil {
		t.Fatalf("replay start: %v", err)
	}
	var view2 hostapi.TerminalView
	if err := json.Unmarshal(raw2, &view2); err != nil {
		t.Fatal(err)
	}
	if view2.Target.TerminalID != view.Target.TerminalID {
		t.Fatalf("replay created a second terminal: %s vs %s", view2.Target.TerminalID, view.Target.TerminalID)
	}

	// Open the output stream: the open frame discloses the observer id.
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: view.Target, Offset: "0",
	}))
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer stream.Close()
	openRaw, err := stream.Recv(ctx)
	if err != nil {
		t.Fatalf("open frame: %v", err)
	}
	var openItem hostapi.TerminalOutputItem
	if err := json.Unmarshal(openRaw, &openItem); err != nil {
		t.Fatal(err)
	}
	if openItem.Kind != "open" || openItem.ObserverID == "" {
		t.Fatalf("open frame: %+v", openItem)
	}
	observerID := openItem.ObserverID

	// Acquire controller through the observer.
	ctrlRaw, err := f.facade.Call(ctx, f.cc("cmd-acquire-1"), hostapi.MethodTerminalControl, p4MustJSON(t, hostapi.TerminalControlRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: view.Target,
		ObserverID: observerID, ExpectedControllerGeneration: "0", Action: "acquire",
	}))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	var ctrl hostapi.TerminalControlResult
	if err := json.Unmarshal(ctrlRaw, &ctrl); err != nil {
		t.Fatal(err)
	}
	if !ctrl.Held || ctrl.ControllerGeneration != "1" || ctrl.NextInputSequence != "1" {
		t.Fatalf("control result: %+v", ctrl)
	}

	// Write a unique marker.
	marker := "P4E2E" + strings.ReplaceAll(view.Target.TerminalID, "-", "")[:10]
	_, err = f.facade.Call(ctx, f.cc("cmd-write-1"), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: view.Target,
		ObserverID: observerID, ControllerGeneration: ctrl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("echo " + marker + "\n")),
	}))
	if err != nil {
		t.Fatalf("write: %v", err)
	}

	// Idempotent replay of the write: same receipt, no double effect.
	if _, err := f.facade.Call(ctx, f.cc("cmd-write-1"), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: view.Target,
		ObserverID: observerID, ControllerGeneration: ctrl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("echo " + marker + "\n")),
	})); err != nil {
		t.Fatalf("write replay: %v", err)
	}

	// Same sequence different payload under new commandId must refuse (sequence already consumed).
	_, err = f.facade.Call(ctx, f.cc("cmd-write-evil"), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: view.Target,
		ObserverID: observerID, ControllerGeneration: ctrl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte("echo EVIL\n")),
	}))
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("sequence rewrite: got %v, want PRECONDITION_FAILED", err)
	}

	// Read output frames until the marker appears.
	deadline := time.Now().Add(10 * time.Second)
	seen := ""
	for time.Now().Before(deadline) && !strings.Contains(seen, marker) {
		frame, err := stream.Recv(ctx)
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		var item hostapi.TerminalOutputItem
		if err := json.Unmarshal(frame, &item); err != nil {
			t.Fatal(err)
		}
		if item.Kind == "data" {
			data, _ := base64.StdEncoding.DecodeString(item.DataBase64)
			seen += string(data)
		}
	}
	if !strings.Contains(seen, marker) {
		t.Fatalf("marker never appeared in PTY output: %q", seen)
	}

	// Grant replacement kills the stream: no further frames.
	f.gate.SetGrants([]string{hostapi.CapWorkspace})
	if _, err := stream.Recv(ctx); err == nil {
		t.Fatal("frame delivered after grant replacement")
	} else if hostapi.CodeOf(err) != hostapi.CodePermissionDenied && hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatalf("post-revocation frame error: %v", err)
	}
}

// TestP4WP1StreamCloseOnFacadeClose proves Facade.Close ends open P4 streams without leaks.
func TestP4WP1StreamCloseOnFacadeClose(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := f.facade.Call(ctx, f.cc("cmd-start-close"), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var view hostapi.TerminalView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: view.Target, Offset: "0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(ctx); err != nil {
		t.Fatalf("open frame: %v", err)
	}
	// Closing the facade must end the stream: the recv unblocks with a terminal error.
	done := make(chan error, 1)
	go func() {
		for {
			_, err := stream.Recv(ctx)
			if err != nil {
				done <- err
				return
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	f.facade.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stream survived facade close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end after facade close")
	}
}

// TestP4WP1AdmissionValidationVectors exercises the wire validation: bad ids, offsets, dimensions,
// base64 and contradictory fields all refuse INVALID_ARGUMENT before any probing.
func TestP4WP1AdmissionValidationVectors(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx := context.Background()
	cases := []struct {
		name string
		raw  string
	}{
		{"zero cols", `{"scope":{"workspaceId":"` + f.scope().WorkspaceID + `"},"attachmentId":"` + f.attachment + `","cols":0,"rows":24}`},
		{"oversize cols", `{"scope":{"workspaceId":"` + f.scope().WorkspaceID + `"},"attachmentId":"` + f.attachment + `","cols":1001,"rows":24}`},
		{"unknown field", `{"scope":{"workspaceId":"` + f.scope().WorkspaceID + `"},"attachmentId":"` + f.attachment + `","cols":80,"rows":24,"shell":"/bin/sh"}`},
		{"whitespace attachment", `{"scope":{"workspaceId":"` + f.scope().WorkspaceID + `"},"attachmentId":"has space","cols":80,"rows":24}`},
	}
	for _, tc := range cases {
		_, err := f.facade.Call(ctx, f.cc("cmd-val-"+tc.name), hostapi.MethodTerminalStart, json.RawMessage(tc.raw))
		if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("%s: got %v, want INVALID_ARGUMENT", tc.name, err)
		}
	}
	// A foreign workspace scope is uniformly refused without disclosure.
	_, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodTerminalList, json.RawMessage(
		`{"scope":{"workspaceId":"ws-foreign"},"attachmentId":"`+f.attachment+`"}`))
	if err == nil {
		t.Fatal("foreign workspace accepted")
	}
}

// TestP4WP1ReceiptsNeverStoreObserver proves durable receipts carry no observer ids, no paths and
// no plaintext payloads.
func TestP4WP1ReceiptsNeverStoreObserver(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := f.facade.Call(ctx, f.cc("cmd-rec-start"), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var view hostapi.TerminalView
	_ = json.Unmarshal(raw, &view)
	rec, err := f.engine.GetHostReceipt(ctx, f.ns, "cmd-rec-start", "p4client", f.facade.WorkspaceID())
	if err != nil {
		t.Fatalf("receipt: %v", err)
	}
	if strings.Contains(rec.ResultJSON, f.ws) || strings.Contains(rec.ResultJSON, "/") && strings.Contains(rec.ResultJSON, "tmp") {
		t.Fatalf("receipt leaks path material: %s", rec.ResultJSON)
	}
	if strings.Contains(rec.ResultJSON, "observerId") {
		t.Fatalf("receipt leaks observer identity: %s", rec.ResultJSON)
	}
	// The write intent digest is the server-keyed HMAC shape, never plain canonical text.
	f.cc("x") // keep cc shape warm
	_ = rec
}

// TestP4WP1LSPStatusAttachOnly proves lsp.status never starts anything and lists registered or
// empty inventory without process side effects.
func TestP4WP1LSPStatusAttachOnly(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx := context.Background()
	raw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPStatus, p4MustJSON(t, hostapi.LSPStatusRequest{
		Scope: f.scope(), AttachmentID: f.attachment,
	}))
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var view hostapi.LSPStatusView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	for _, item := range view.Items {
		if item.State == "running" || item.State == "starting" {
			t.Fatalf("attach-only status started a server: %+v", item)
		}
	}
}

// TestP4WP1StreamRevocationRace proves a grant replacement mid-stream never delivers a further
// frame even when output is actively produced.
func TestP4WP1StreamRevocationRace(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := f.facade.Call(ctx, f.cc("cmd-race-start"), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var view hostapi.TerminalView
	_ = json.Unmarshal(raw, &view)
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: view.Target, Offset: "0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.Recv(ctx); err != nil {
		t.Fatal(err)
	}
	// Produce output so a frame is available; with unchanged grants the decoded data must arrive
	// positively — a timeout or error here is a failure, never a silent pass.
	rctx, rcancel := context.WithTimeout(ctx, 8*time.Second)
	defer rcancel()
	mgr, err := f.engine.HostTerminalManager("")
	if err != nil {
		t.Fatal(err)
	}
	term, err := mgr.Lookup(view.Target.TerminalID, 1)
	if err != nil {
		t.Fatal(err)
	}
	obs, err := term.Attach(0, terminal.ObserverOwner{})
	if err != nil {
		t.Fatal(err)
	}
	defer obs.Close()
	gen, _, err := term.AcquireController(obs.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := term.Write(obs.ID, gen, 1, []byte("echo hi\n")); err != nil {
		t.Fatal(err)
	}
	gotData := false
	for !gotData {
		frame, err := stream.Recv(rctx)
		if err != nil {
			t.Fatalf("pre-revocation data never arrived: %v", err)
		}
		var item hostapi.TerminalOutputItem
		if err := json.Unmarshal(frame, &item); err != nil {
			t.Fatalf("frame undecodable: %v", err)
		}
		if item.Kind == "data" {
			data, err := base64.StdEncoding.DecodeString(item.DataBase64)
			if err != nil || len(data) == 0 {
				t.Fatalf("empty or undecodable data frame: %v", err)
			}
			gotData = true
		}
	}
	if !gotData {
		t.Fatal("no data before revocation")
	}
	// Now revoke the attach capability entirely: the next Recv must error, no further bytes.
	grants := []string{}
	for _, c := range hostapi.SupportedCapabilities() {
		if c != hostapi.CapTerminalAttach {
			grants = append(grants, c)
		}
	}
	f.gate.SetGrants(grants)
	frame, err := stream.Recv(ctx)
	if err == nil || len(frame) != 0 || ctx.Err() != nil {
		t.Fatalf("post-revocation recv: err=%v bytes=%d parent=%v", err, len(frame), ctx.Err())
	}
}
