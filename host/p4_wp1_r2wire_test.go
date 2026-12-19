package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP1R2PinVisibility proves pin ordering: inside one checkout a bad generation is the exact
// staleness signal, but across checkouts the terminal is indistinguishable from absence — the
// checkout binding is enforced before any generation comparison.
func TestP4WP1R2PinVisibility(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-pin1")
	h := &callEnv{WorkspaceFacade: f.facade, cc: f.cc(""), p4: &p4Call{scope: f.scope()}}
	digest, err := h.p4Checkout(ctx, f.scope())
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	h.p4.checkoutDigest = digest
	if _, err := p4PinTerminal(h, v.Target); err != nil {
		t.Fatalf("valid pin: %v", err)
	}
	bad := v.Target
	bad.Generation = "999"
	if _, err := p4PinTerminal(h, bad); hostapi.CodeOf(err) != hostapi.CodeStaleEpoch {
		t.Fatalf("same-checkout bad generation: %v", err)
	}
	h.p4.checkoutDigest = "0000rotated-checkout"
	if _, err := p4PinTerminal(h, bad); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("cross-checkout bad generation must be absent, got: %v", err)
	}
}

// TestP4WP1R2ControlWire proves controller generation fields are strict positive positions on the
// effect verbs, idle release is a typed precondition refusal, and the legitimate acquire/release
// round trip returns monotonic positions.
func TestP4WP1R2ControlWire(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-cw1")
	obs := authObserver(t, f, ctx, v.Target)

	writeZero := hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obs, ControllerGeneration: "0", InputSequence: "1",
		DataBase64: base64.StdEncoding.EncodeToString([]byte("x")),
	}
	if _, err := f.facade.Call(ctx, f.cc("cmd-cw3"), hostapi.MethodTerminalWrite, p4MustJSON(t, writeZero)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Errorf("write generation zero: %v", err)
	}
	resizeZero := hostapi.TerminalResizeRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obs, ControllerGeneration: "0", Cols: 80, Rows: 24,
	}
	if _, err := f.facade.Call(ctx, f.cc("cmd-cw4"), hostapi.MethodTerminalResize, p4MustJSON(t, resizeZero)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Errorf("resize generation zero: %v", err)
	}
	closeZero := hostapi.TerminalCloseRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obs, ControllerGeneration: "0",
	}
	if _, err := f.facade.Call(ctx, f.cc("cmd-cw5"), hostapi.MethodTerminalClose, p4MustJSON(t, closeZero)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Errorf("close generation zero: %v", err)
	}

	// Idle release: nothing was ever held on this terminal, so even the exact zero expectation
	// is a precondition refusal — there is no controller to drop.
	idle := hostapi.TerminalControlRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		Action: "release", ObserverID: obs, ExpectedControllerGeneration: "0",
	}
	if _, err := f.facade.Call(ctx, f.cc("cmd-cw7"), hostapi.MethodTerminalControl, p4MustJSON(t, idle)); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("idle release: %v", err)
	}

	// First acquire from idle: zero is the exact pre-transition generation, both positions positive.
	raw, err := f.facade.Call(ctx, f.cc("cmd-cw8"), hostapi.MethodTerminalControl, p4MustJSON(t, hostapi.TerminalControlRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		Action: "acquire", ObserverID: obs, ExpectedControllerGeneration: "0",
	}))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	var acq hostapi.TerminalControlResult
	if err := json.Unmarshal(raw, &acq); err != nil {
		t.Fatal(err)
	}
	if !acq.Held || !hostapi.ValidP4Pos(acq.ControllerGeneration) || !hostapi.ValidP4Pos(acq.NextInputSequence) {
		t.Fatalf("acquire positions: %+v", acq)
	}
	// Exact-holder release: not held, both positions positive, generation increased.
	raw, err = f.facade.Call(ctx, f.cc("cmd-cw9"), hostapi.MethodTerminalControl, p4MustJSON(t, hostapi.TerminalControlRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		Action: "release", ObserverID: obs, ExpectedControllerGeneration: acq.ControllerGeneration,
	}))
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	var rel hostapi.TerminalControlResult
	if err := json.Unmarshal(raw, &rel); err != nil {
		t.Fatal(err)
	}
	if rel.Held || !hostapi.ValidP4Pos(rel.ControllerGeneration) || !hostapi.ValidP4Pos(rel.NextInputSequence) {
		t.Fatalf("release positions: %+v", rel)
	}
	if parseP4Pos(rel.ControllerGeneration) <= parseP4Pos(acq.ControllerGeneration) {
		t.Fatalf("generation not monotonic: acquire %s release %s", acq.ControllerGeneration, rel.ControllerGeneration)
	}
}

// r2RequiredCaps recomputes the exact sorted unique conjunction admission would enforce.
func r2RequiredCaps(method string) []string {
	caps := hostapi.V16RequiredCapabilities(method, false)
	slices.Sort(caps)
	return slices.Compact(caps)
}

// TestP4WP1R2SensitiveReceipts proves every input-sensitive method is bound by the keyed HMAC
// authority: a missing or empty authority fails closed before any receipt is reserved, and the
// stored receipt intent digest is exactly the keyed digest of the canonical preimage — never the
// unkeyed enumerable digest.
func TestP4WP1R2SensitiveReceipts(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-sr-start")
	obs := authObserver(t, f, ctx, v.Target)
	lspTarget := diagSyncStart(t, f, ctx, "cmd-sr-lsp")
	_, lspDigest, err := p4ReadControlledFile(f.ws, "main.go")
	if err != nil {
		t.Fatal(err)
	}

	// runStep performs the refusal-then-success ritual for one sensitive method with a genuine
	// command id: nil and empty digest authorities fail closed without reserving a receipt, the
	// valid authority then succeeds and the stored intent digest is exactly the keyed HMAC of the
	// canonical preimage — never the unkeyed digest.
	runStep := func(id, method string, req any) json.RawMessage {
		t.Helper()
		raw := p4MustJSON(t, req)
		nilCC := f.cc(id)
		nilCC.SensitiveDigest = nil
		if _, err := f.facade.Call(ctx, nilCC, method, raw); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("%s nil authority: %v", method, err)
		}
		emptyCC := f.cc(id)
		emptyCC.SensitiveDigest = func(string, []byte) string { return "" }
		if _, err := f.facade.Call(ctx, emptyCC, method, raw); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("%s empty authority: %v", method, err)
		}
		validCC := f.cc(id)
		out, err := f.facade.Call(ctx, validCC, method, raw)
		if err != nil {
			t.Fatalf("%s valid authority after refusals (receipt leaked on refusal?): %v", method, err)
		}
		rec, err := f.engine.GetHostReceipt(ctx, f.ns, id, "p4client", f.facade.WorkspaceID())
		if err != nil {
			t.Fatalf("%s receipt: %v", method, err)
		}
		want := validCC.SensitiveDigest(method, canonicalIntentPreimage(method, raw, r2RequiredCaps(method)))
		if rec.IntentDigest != want {
			t.Fatalf("%s receipt intent digest is not the keyed HMAC", method)
		}
		if rec.IntentDigest == canonicalIntentDigest(method, raw, r2RequiredCaps(method)) {
			t.Fatalf("%s receipt stored the unkeyed digest", method)
		}
		if len(rec.IntentDigest) == 0 {
			t.Fatalf("%s empty intent digest stored", method)
		}
		return out
	}

	// acquire first: its resulting generation feeds the write/resize/close DTOs.
	acqRaw := runStep("cmd-sr-acquire", hostapi.MethodTerminalControl, hostapi.TerminalControlRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		Action: "acquire", ObserverID: obs, ExpectedControllerGeneration: "0",
	})
	var acq hostapi.TerminalControlResult
	if err := json.Unmarshal(acqRaw, &acq); err != nil {
		t.Fatal(err)
	}
	gen := acq.ControllerGeneration
	runStep("cmd-sr-write", hostapi.MethodTerminalWrite, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obs, ControllerGeneration: gen, InputSequence: acq.NextInputSequence,
		DataBase64: base64.StdEncoding.EncodeToString([]byte("echo hi\n")),
	})
	runStep("cmd-sr-resize", hostapi.MethodTerminalResize, hostapi.TerminalResizeRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obs, ControllerGeneration: gen, Cols: 100, Rows: 30,
	})
	runStep("cmd-sr-close", hostapi.MethodTerminalClose, hostapi.TerminalCloseRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obs, ControllerGeneration: gen,
	})
	runStep("cmd-sr-sync", hostapi.MethodLSPSyncDisk, hostapi.LSPSyncDiskRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: lspTarget, Path: "main.go",
		ExpectedRevision: lspDigest,
	})
}
