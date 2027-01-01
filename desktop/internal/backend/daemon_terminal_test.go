package backend

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDaemonManagedTerminalSurvivesDesktopRelease(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// Include a session-scoped terminal: the Runtime has no Engine or SessionCheckoutRoot path.
	session, err := f.r.CreateSession(ctx, "terminal fixture")
	if err != nil {
		t.Fatal(err)
	}
	gen := f.r.Generation()
	term, err := f.r.StartManagedTerminal(ctx, gen, session.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if term.CwdKind != "session-local" || term.SessionID != session.ID {
		t.Fatalf("wrong terminal scope: %+v", term)
	}
	old, err := f.r.ObserveManagedTerminal(ctx, gen, term.ID, "0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(old.Release)
	if err := old.Resize(ctx, 100, 30); err != nil {
		t.Fatal(err)
	}
	if err := old.Write(ctx, "echo w3-marker\r"); err != nil {
		t.Fatal(err)
	}
	offset := readTerminalMarker(t, ctx, old, "0", "\r\nw3-marker\r\n")
	old.Release()
	if err := f.r.Close(); err != nil {
		t.Fatal(err)
	}

	f.r = New()
	f.open(t)
	gen = f.r.Generation()
	inventory, err := f.r.ListWorkspaceManagedTerminals(ctx, gen)
	if err != nil || len(inventory) != 1 || inventory[0].ID != term.ID || inventory[0].Cols != 100 || inventory[0].Rows != 30 {
		t.Fatalf("inventory after Desktop release: %+v, %v", inventory, err)
	}
	live, err := f.r.ObserveManagedTerminal(ctx, gen, term.ID, offset)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(live.Release)
	if err := live.Write(ctx, "printf '\\nw3-%s\\n' resumed\r"); err != nil {
		t.Fatal(err)
	}
	readTerminalMarker(t, ctx, live, offset, "\r\nw3-resumed\r\n")
	if err := live.Close(ctx); err != nil {
		t.Fatal(err)
	}
	inventory, err = f.r.ListManagedTerminals(ctx, gen, []string{session.ID})
	if err != nil || len(inventory) != 0 {
		t.Fatalf("live inventory after explicit close: %+v, %v", inventory, err)
	}
	// Core keeps an exited summary in the raw list, but there is no live process behind it.
	page, err := live.host.client.TerminalList(ctx, hostapi.TerminalListRequest{
		Scope: live.request.Scope, AttachmentID: live.request.AttachmentID, Target: &live.request.Target,
	})
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "exited" {
		t.Fatalf("raw terminal state after explicit close: %+v, %v", page, err)
	}
}

// The terminal pane recognizes Core's refusal by its code, offers the trust in place and starts again.
func TestDaemonManagedTerminalStartsOnceTheProjectIsTrusted(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	gen := f.r.Generation()
	if live, err := f.r.ListWorkspaceManagedTerminals(ctx, gen); err != nil || len(live) != 0 {
		t.Fatalf("an untrusted project must still list its terminals: %+v, %v", live, err)
	}
	if _, err := f.r.StartManagedTerminal(ctx, gen, "", 80, 24); err == nil || !strings.Contains(err.Error(), "WORKSPACE_UNTRUSTED") {
		t.Fatalf("start in an untrusted project: %v", err)
	}
	state, err := f.r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state, err = f.r.TrustWorkspace(state.GlobalDigest, gen); err != nil || !state.Trusted {
		t.Fatalf("trust: %+v, %v", state, err)
	}
	term, err := f.r.StartManagedTerminal(ctx, gen, "", 80, 24)
	if err != nil {
		t.Fatalf("start after the trust, same generation: %v", err)
	}
	observer, err := f.r.ObserveManagedTerminal(ctx, gen, term.ID, "0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Release)
	if err := observer.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func readTerminalMarker(t *testing.T, ctx context.Context, observer *ManagedTerminalObserver, offset, marker string) string {
	t.Helper()
	var output strings.Builder
	for {
		item, err := observer.Next(ctx)
		if err != nil {
			t.Fatalf("terminal output: %v; read %q", err, output.String())
		}
		if item.Kind != "data" || item.Offset != offset {
			t.Fatalf("expected data at offset %s, got %+v", offset, item)
		}
		data, err := base64.StdEncoding.DecodeString(item.DataBase64)
		if err != nil {
			t.Fatal(err)
		}
		output.Write(data)
		offset = item.NextOffset
		if strings.Contains(output.String(), marker) {
			return offset
		}
	}
}

type failedTerminalWriter struct {
	failure *hostapi.Error
	calls   []hostapi.TerminalWriteRequest
	ids     []hostapi.IPCCommandMeta
}

func (w *failedTerminalWriter) TerminalWrite(_ context.Context, id hostapi.IPCCommandMeta, req hostapi.TerminalWriteRequest) (hostapi.TerminalWriteResult, *hostapi.CommandReceipt, error) {
	w.calls = append(w.calls, req)
	w.ids = append(w.ids, id)
	return hostapi.TerminalWriteResult{}, nil, w.failure
}

func TestDaemonManagedTerminalWriteDoesNotReplayUnknownOutcome(t *testing.T) {
	failure := hostapi.NewError(hostapi.CodeOutcomeUnknown, "write response lost")
	fake := &failedTerminalWriter{failure: failure}
	input := terminalInput{sequence: 7}
	first, next := hostapi.IPCCommandMeta{CommandID: "one"}, hostapi.IPCCommandMeta{CommandID: "two"}
	if err := input.write(t.Context(), fake, first, hostapi.TerminalWriteRequest{DataBase64: "YQ=="}); err != failure {
		t.Fatalf("first write failure = %v, want unchanged host error", err)
	}
	if err := input.write(t.Context(), fake, next, hostapi.TerminalWriteRequest{DataBase64: "Yg=="}); err != failure {
		t.Fatalf("fenced input failure = %v, want unchanged host error", err)
	}
	if len(fake.calls) != 1 || fake.calls[0].InputSequence != "7" || fake.calls[0].DataBase64 != "YQ==" || fake.ids[0].CommandID != first.CommandID || fake.ids[0].CommandNamespace != first.CommandNamespace {
		t.Fatalf("expected one write for the first user intent; calls=%+v ids=%+v", fake.calls, fake.ids)
	}
}
