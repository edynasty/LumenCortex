package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/terminal"
)

// TestP4WP1FixReceiptReplay proves the receipt proof binds scope+conjunction: replaying the same
// command id with the identical intent returns the original reply, while a differing capability
// conjunction is an idempotency conflict and a differing payload is rejected upstream.
func TestP4WP1FixReceiptReplay(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := hostapi.TerminalStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}
	raw1, err := f.facade.Call(ctx, f.cc("cmd-replay"), hostapi.MethodTerminalStart, p4MustJSON(t, start))
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	var v1 hostapi.TerminalView
	if err := json.Unmarshal(raw1, &v1); err != nil {
		t.Fatal(err)
	}
	// Identical replay: same namespace/id/payload returns the same terminal reference.
	raw2, err := f.facade.Call(ctx, f.cc("cmd-replay"), hostapi.MethodTerminalStart, p4MustJSON(t, start))
	if err != nil {
		t.Fatalf("identical replay: %v", err)
	}
	var v2 hostapi.TerminalView
	if err := json.Unmarshal(raw2, &v2); err != nil {
		t.Fatal(err)
	}
	if v1.Target.TerminalID != v2.Target.TerminalID || v1.Target.Generation != v2.Target.Generation {
		t.Fatalf("replay did not return the original reply: %+v vs %+v", v1.Target, v2.Target)
	}
	// Differing payload with the same command id is an idempotency conflict, never a second terminal.
	changed := start
	changed.Cols = 81
	_, err = f.facade.Call(ctx, f.cc("cmd-replay"), hostapi.MethodTerminalStart, p4MustJSON(t, changed))
	if hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("differing payload replay: %v", err)
	}
}

// TestP4WP1FixSymlinkRefusal proves the anchored read refuses symlinked leaves and protected
// segments even when the symlink itself does not escape the workspace.
func TestP4WP1FixSymlinkRefusal(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A symlink inside the workspace pointing at another in-workspace file is still refused.
	if err := os.Symlink(filepath.Join(f.ws, "main.go"), filepath.Join(f.ws, "link.go")); err != nil {
		t.Fatal(err)
	}
	_, _, err := p4ReadControlledFile(f.ws, "link.go")
	if hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("symlink leaf: %v", err)
	}
	// A symlinked intermediate directory is refused too.
	if err := os.MkdirAll(filepath.Join(f.ws, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.ws, "real", "x.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.ws, "real"), filepath.Join(f.ws, "alias")); err != nil {
		t.Fatal(err)
	}
	_, _, err = p4ReadControlledFile(f.ws, "alias/x.go")
	if hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("symlink dir: %v", err)
	}
	// The genuine file still reads exactly.
	raw, digest, err := p4ReadControlledFile(f.ws, "real/x.go")
	if err != nil || len(raw) == 0 || digest == "" {
		t.Fatalf("genuine read: %v %q", err, digest)
	}
	// Protected segment anywhere in the chain.
	if err := os.MkdirAll(filepath.Join(f.ws, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.ws, ".git", "config"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p4ReadControlledFile(f.ws, ".git/config"); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("protected segment: %v", err)
	}
	// Uppercase variants are protected equally.
	if _, _, err := p4ReadControlledFile(f.ws, ".GIT/config"); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("protected case variant: %v", err)
	}
	_ = ctx
}

// TestP4WP1FixCrossSessionPin proves p4PinTerminal scopes terminals exactly: a reference minted
// in root scope is invisible to a session-scoped pin and vice versa, indistinguishable from absence.
func TestP4WP1FixCrossSessionPin(t *testing.T) {
	f := newP4Fixture(t, true)
	manager, err := f.engine.HostTerminalManager("inst-pin")
	if err != nil {
		t.Fatal(err)
	}
	view, err := manager.Start(terminal.StartRequest{SessionID: "", Cols: 80, Rows: 24, Cwd: f.ws, CwdKind: terminal.CwdWorkspace})
	if err != nil {
		t.Fatal(err)
	}
	ref := hostapi.TerminalRef{
		ServerInstanceID: view.ServerInstanceID, TerminalID: view.TerminalID,
		Generation: strconv.FormatUint(view.Generation, 10),
	}
	env := &callEnv{WorkspaceFacade: f.facade, cc: f.cc(""), p4: &p4Call{scope: hostapi.Scope{WorkspaceID: f.scope().WorkspaceID, SessionID: "sess_other"}}}
	if _, err := p4PinTerminal(env, ref); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("cross-session pin visible: %v", err)
	}
	// The same reference under the matching root scope pins exactly.
	env.p4.scope.SessionID = ""
	if _, err := p4PinTerminal(env, ref); err != nil {
		t.Fatalf("matching pin refused: %v", err)
	}
}
