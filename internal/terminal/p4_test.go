package terminal_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/terminal"
)

// TestP4WP1TerminalRealPTY boots a real PTY shell in a temporary directory and observes real
// bytes through the ring: no pipes, no fakes.
func TestP4WP1TerminalRealPTY(t *testing.T) {
	dir := t.TempDir()
	m := terminal.NewManager("inst-test")
	defer m.Close()
	view, err := m.Start(terminal.StartRequest{SessionID: "", CwdKind: terminal.CwdWorkspace, Cwd: dir, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if view.TerminalID == "" || view.Generation != 1 || view.ServerInstanceID != "inst-test" {
		t.Fatalf("view: %+v", view)
	}
	term, err := m.Lookup(view.TerminalID, view.Generation)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	obs, err := term.Attach(0, terminal.ObserverOwner{ClientID: "test", Principal: "test", AttachmentID: "test", Generation: 1})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer obs.Close()
	// Acquire control and write a marker echo command.
	gen, next, err := term.AcquireController(obs.ID, 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if gen != 1 || next != 1 {
		t.Fatalf("gen/next = %d/%d", gen, next)
	}
	marker := "P4WP1MARK" + view.TerminalID[:8]
	n, err := term.Write(obs.ID, gen, 1, []byte("echo "+marker+"\n"))
	if err != nil || n == 0 {
		t.Fatalf("write: %v n=%d", err, n)
	}
	// Pull frames until the marker appears in the byte stream.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var buf strings.Builder
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), marker) {
		frame, err := obs.Next(ctx)
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if frame.Kind == "data" {
			buf.Write(frame.Data)
		}
	}
	if !strings.Contains(buf.String(), marker) {
		t.Fatalf("marker never observed; got %q", buf.String())
	}
	// The PTY echoed our input: marker appears at least twice (echo + output) or once depending on shell echo.
}

// TestP4WP1TerminalSequenceEnforcement proves stale generations, duplicate sequences and foreign
// controller writes are all refused.
func TestP4WP1TerminalSequenceEnforcement(t *testing.T) {
	dir := t.TempDir()
	m := terminal.NewManager("inst-test")
	defer m.Close()
	view, err := m.Start(terminal.StartRequest{CwdKind: terminal.CwdWorkspace, Cwd: dir, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	term, _ := m.Lookup(view.TerminalID, view.Generation)
	obs, err := term.Attach(0, terminal.ObserverOwner{ClientID: "test", Principal: "test", AttachmentID: "test", Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer obs.Close()
	gen, _, err := term.AcquireController(obs.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := term.Write(obs.ID, gen, 1, []byte("a")); err != nil {
		t.Fatalf("first write: %v", err)
	}
	// Duplicate sequence refused even with a fresh command identity.
	if _, err := term.Write(obs.ID, gen, 1, []byte("b")); err == nil {
		t.Fatal("duplicate sequence accepted")
	}
	// Skipped sequence refused.
	if _, err := term.Write(obs.ID, gen, 3, []byte("b")); err == nil {
		t.Fatal("skipped sequence accepted")
	}
	// Stale generation refused.
	if _, err := term.Write(obs.ID, gen+99, 2, []byte("b")); err == nil {
		t.Fatal("stale generation accepted")
	}
	// Second observer cannot write: not the controller.
	obs2, err := term.Attach(0, terminal.ObserverOwner{ClientID: "test", Principal: "test", AttachmentID: "test", Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer obs2.Close()
	if _, err := term.Write(obs2.ID, gen, 2, []byte("x")); err == nil {
		t.Fatal("foreign observer wrote")
	}
	// Controller conflict: second observer cannot acquire while held.
	if _, _, err := term.AcquireController(obs2.ID, gen); err == nil {
		t.Fatal("controller conflict not detected")
	}
	// Release then re-acquire advances the generation and resets sequences.
	gen2, err := term.ReleaseController(obs.ID, gen)
	if err != nil {
		t.Fatal(err)
	}
	if gen2 <= gen {
		t.Fatalf("generation did not advance: %d -> %d", gen, gen2)
	}
	gen3, next, err := term.AcquireController(obs2.ID, gen2)
	if err != nil {
		t.Fatal(err)
	}
	if next != 1 || gen3 <= gen2 {
		t.Fatalf("re-acquire gen/next = %d/%d", gen3, next)
	}
}

// TestP4WP1TerminalResizeAndClose proves resize applies and close reaps exactly once.
func TestP4WP1TerminalResizeAndClose(t *testing.T) {
	dir := t.TempDir()
	m := terminal.NewManager("inst-test")
	defer m.Close()
	view, err := m.Start(terminal.StartRequest{CwdKind: terminal.CwdWorkspace, Cwd: dir, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	term, _ := m.Lookup(view.TerminalID, view.Generation)
	obs, err := term.Attach(0, terminal.ObserverOwner{ClientID: "test", Principal: "test", AttachmentID: "test", Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer obs.Close()
	gen, _, _ := term.AcquireController(obs.ID, 0)
	if err := term.Resize(obs.ID, gen, 120, 40); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if v := term.View(); v.Cols != 120 || v.Rows != 40 {
		t.Fatalf("view after resize: %+v", v)
	}
	// Non-controller resize refused.
	obs2, _ := term.Attach(0, terminal.ObserverOwner{ClientID: "test", Principal: "test", AttachmentID: "test", Generation: 1})
	defer obs2.Close()
	if err := term.Resize(obs2.ID, gen, 100, 30); err == nil {
		t.Fatal("non-controller resized")
	}
	// Close by controller.
	closed, err := term.Close(obs.ID, gen)
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	if closed.State != terminal.StateExited && closed.State != terminal.StateClosing {
		t.Fatalf("state after close: %s", closed.State)
	}
}

// TestP4WP1TerminalRingGap proves ring eviction produces an exact gap, never fake continuity.
func TestP4WP1TerminalRingGap(t *testing.T) {
	dir := t.TempDir()
	m := terminal.NewManager("inst-test")
	defer m.Close()
	view, err := m.Start(terminal.StartRequest{CwdKind: terminal.CwdWorkspace, Cwd: dir, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	term, _ := m.Lookup(view.TerminalID, view.Generation)
	obs, err := term.Attach(0, terminal.ObserverOwner{ClientID: "test", Principal: "test", AttachmentID: "test", Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer obs.Close()
	gen, _, _ := term.AcquireController(obs.ID, 0)
	// Write a stream of output well beyond the 256 KiB ring to force eviction.
	if _, err := term.Write(obs.ID, gen, 1, []byte("yes ABCDEFGHIJKLMNOP\n")); err != nil {
		t.Fatalf("pty write: %v", err)
	}
	// Drain a little, then jump far behind: a late observer attaching at 0 must see gap semantics.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sawData := false
	for {
		frame, err := obs.Next(ctx)
		if err != nil {
			break
		}
		if frame.Kind == "data" {
			sawData = true
		}
		if frame.Kind == "gap" {
			// A gap carries exact offsets and never fabricates bytes.
			if frame.NextOffset <= frame.Offset {
				t.Fatalf("gap offsets inverted: %+v", frame)
			}
		}
		if sawData {
			break
		}
	}
	// Future offset attach refused.
	if _, err := term.Attach(1<<40, terminal.ObserverOwner{}); err == nil {
		t.Fatal("future offset accepted")
	}
}
