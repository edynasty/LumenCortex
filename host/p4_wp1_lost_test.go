package host

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

func listTarget(t *testing.T, f *p4Fixture, ctx context.Context, target hostapi.TerminalRef) hostapi.TerminalListView {
	t.Helper()
	raw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodTerminalList, p4MustJSON(t, hostapi.TerminalListRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: &target,
	}))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var out hostapi.TerminalListView
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestP4WP1LostProofAcrossRestart proves the durable-proof lost listing: a terminal started
// through an authorized settled command is listed as lost — never re-spawned, never fabricated —
// after a genuine engine restart over the same SQLite store, and a foreign or spoofed instance
// stays hidden.
func TestP4WP1LostProofAcrossRestart(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-lost-1")
	target := v.Target

	// Genuine restart: close the entire engine stack, reopen a fresh engine over the SAME
	// workspace and SQLite store. The terminal manager of the new instance is empty; the durable
	// receipt rows survive.
	facade1 := f.facade
	_ = facade1
	f.engine.Close()
	f2 := newP4FixtureWS(t, true, f.ws)
	if f2.ws != f.ws {
		t.Fatalf("fixture restart diverged: %s vs %s", f2.ws, f.ws)
	}
	out := listTarget(t, f2, ctx, target)
	if len(out.Items) != 1 {
		t.Fatalf("lost target not listed exactly once: %+v", out.Items)
	}
	item := out.Items[0]
	if item.State != "lost" {
		t.Fatalf("state = %q, want lost: %+v", item.State, item)
	}
	if item.ExitKnown || item.ExitCode != nil {
		t.Fatalf("lost fabricates exit knowledge: %+v", item)
	}
	if item.Controlled {
		t.Fatalf("lost fabricates control: %+v", item)
	}
	if item.Target.ServerInstanceID != target.ServerInstanceID || item.Target.Generation != target.Generation {
		t.Fatalf("lost target mutated: %+v vs %+v", item.Target, target)
	}
	// No new shell: the fresh manager must still be empty of live terminals.
	mgr, err := f2.engine.HostTerminalManager("")
	if err != nil {
		t.Fatal(err)
	}
	if live := len(mgr.List("")); live != 0 {
		t.Fatalf("lost listing spawned shells: %d live", live)
	}

	// Spoof: a foreign server instance id is indistinguishable from absence — no proof matches it.
	spoofed := target
	spoofed.ServerInstanceID = "daemon-foreign"
	out2 := listTarget(t, f2, ctx, spoofed)
	if len(out2.Items) != 0 {
		t.Fatalf("spoofed instance listed: %+v", out2.Items)
	}
	// Wrong generation: no exact proof, hidden.
	spoofed2 := target
	spoofed2.Generation = "999"
	out3 := listTarget(t, f2, ctx, spoofed2)
	if len(out3.Items) != 0 {
		t.Fatalf("wrong generation listed: %+v", out3.Items)
	}
}

// TestP4WP1LostReplyNoSecondTerminal proves the lost-reply path: when the response write fails
// once after the command committed, the identical retry returns the original receipt reply and
// never spawns a second terminal.
func TestP4WP1LostReplyNoSecondTerminal(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	start := hostapi.TerminalStartRequest{Scope: f.scope(), AttachmentID: f.attachment, Cols: 80, Rows: 24}
	// First attempt: the reply write is forced to fail once at the transport seam. The command
	// commits in Core; the caller sees an error.
	facade := f.facade
	failOnce := true
	writeFail := func(out json.RawMessage, rec *hostapi.CommandReceipt) error {
		if failOnce {
			failOnce = false
			return errors.New("reply lost")
		}
		return nil
	}
	err := facade.CallWithReceiptWriter(ctx, f.cc("cmd-lostreply"), hostapi.MethodTerminalStart, p4MustJSON(t, start), writeFail)
	if err == nil {
		t.Fatal("first attempt unexpectedly succeeded despite the lost reply")
	}
	mgr, err := f.engine.HostTerminalManager("")
	if err != nil {
		t.Fatal(err)
	}
	before := len(mgr.List(""))
	// Identical retry: same namespace/id/payload returns the original reply — no second terminal.
	var got json.RawMessage
	err = facade.CallWithReceiptWriter(ctx, f.cc("cmd-lostreply"), hostapi.MethodTerminalStart, p4MustJSON(t, start), func(out json.RawMessage, rec *hostapi.CommandReceipt) error {
		got = append(json.RawMessage(nil), out...)
		return nil
	})
	if err != nil {
		t.Fatalf("identical retry after lost reply: %v", err)
	}
	after := len(mgr.List(""))
	if after != before || before != 1 {
		t.Fatalf("retry spawned terminals: before=%d after=%d", before, after)
	}
	var view hostapi.TerminalView
	if err := json.Unmarshal(got, &view); err != nil {
		t.Fatal(err)
	}
	if view.Target.TerminalID == "" {
		t.Fatalf("retry did not return the original reply: %s", got)
	}
}
