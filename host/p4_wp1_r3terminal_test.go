package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/terminal"
)

func TestP4WP1R3TerminalOutputReconnect(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
	}{{"short", 41}, {"wrapped", 256<<10 + 37}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newP4Fixture(t, true)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			payload := bytes.Repeat([]byte("r3-0123456789"), tc.size/13+1)[:tc.size]
			if err := os.WriteFile(filepath.Join(f.ws, "r3-output"), payload, 0600); err != nil {
				t.Fatal(err)
			}
			target := authStartTerminal(t, f, ctx, "cmd-r3-start").Target
			live, id := openOutputStream(t, f, ctx, target)
			ctl := authAcquire(t, f, ctx, "cmd-r3-acquire", target, id)
			// exec leaves no subsequent shell prompt in the retained suffix.
			_, err := f.facade.Call(ctx, f.cc("cmd-r3-write"), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
				Scope: f.scope(), AttachmentID: f.attachment, Target: target, ObserverID: id,
				ControllerGeneration: ctl.ControllerGeneration,
				InputSequence:        ctl.NextInputSequence,
				DataBase64:           base64.StdEncoding.EncodeToString([]byte("exec /bin/cat r3-output\n")),
			}))
			if err != nil {
				t.Fatal(err)
			}
			if err := live.Close(); err != nil {
				t.Fatal(err)
			}
			mgr, err := f.engine.HostTerminalManager(f.serverInstance)
			if err != nil {
				t.Fatal(err)
			}
			if !awaitPoll(10*time.Second, func() bool {
				_, ok := mgr.ReapedSummary(target.TerminalID)
				return ok
			}) {
				t.Fatal("PTY never exited")
			}
			items := listTarget(t, f, ctx, target).Items
			if len(items) != 1 || items[0].Target != target || items[0].State != "exited" ||
				!items[0].ExitKnown || items[0].ExitCode == nil || *items[0].ExitCode != 0 ||
				items[0].Controlled {
				t.Fatal("missing retained natural exit")
			}
			v := items[0]
			first, next := parseP4Pos(v.FirstOffset), parseP4Pos(v.NextOffset)
			if next < uint64(tc.size) || first > next || next-first != min(next, 256<<10) ||
				(first > 0) != (tc.size > 256<<10) {
				t.Fatalf("unexpected retained range [%d,%d)", first, next)
			}
			dec := func(n uint64) string { return strconv.FormatUint(n, 10) }
			open := func(off uint64) (hostapi.Stream, error) {
				return f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
					Scope: f.scope(), AttachmentID: f.attachment, Target: target, Offset: dec(off),
				}))
			}
			if s, err := open(next + 1); s != nil || hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
				t.Fatalf("future offset: %v", err)
			}
			offsets := []uint64{0, next - 9}
			if first > 0 {
				offsets = append(offsets, first-1, first)
			}
			for range terminal.MaxObservers + 1 {
				offsets = append(offsets, next)
			}
			for i, off := range offsets {
				s, err := open(off)
				if err != nil {
					t.Fatalf("reconnect at %d: %v", off, err)
				}
				recv := func(kind string) hostapi.TerminalOutputItem {
					t.Helper()
					raw, err := s.Recv(ctx)
					if err != nil {
						t.Fatalf("%s at reconnect %d: %v", kind, off, err)
					}
					var item hostapi.TerminalOutputItem
					if err := json.Unmarshal(raw, &item); err != nil {
						t.Fatal(err)
					}
					if item.Kind != kind || item.Target != target ||
						(kind != "open" && item.ObserverID != "") || (kind != "data" && item.DataBase64 != "") {
						t.Fatalf("wrong %s frame, got %s", kind, item.Kind)
					}
					return item
				}
				o := recv("open")
				if o.Offset != dec(off) || o.NextOffset != dec(off) || o.ObserverID == "" ||
					o.ObserverID == id || !streamObserverLive(f, target.TerminalID, o.ObserverID) {
					t.Fatal("invalid reconnect open")
				}
				if i == 0 {
					r3DenyEffects(t, f, ctx, v, o.ObserverID, ctl.ControllerGeneration)
				}
				pos := off
				if pos < first {
					gap := recv("gap")
					if gap.Offset != dec(pos) || gap.NextOffset != dec(first) {
						t.Fatal("wrong gap range")
					}
					pos = first
				}
				var data []byte
				for pos < next {
					d := recv("data")
					chunk, err := base64.StdEncoding.DecodeString(d.DataBase64)
					if err != nil || len(chunk) == 0 || len(chunk) > 16384 ||
						d.Offset != dec(pos) || d.NextOffset != dec(pos+uint64(len(chunk))) {
						t.Fatalf("non-contiguous data at %d", pos)
					}
					data = append(data, chunk...)
					pos += uint64(len(chunk))
				}
				if pos != next || !bytes.HasSuffix(data, payload[len(payload)-min(len(data), len(payload)):]) {
					t.Fatalf("incorrect retained bytes at %d", off)
				}
				end := recv("end")
				if end.Offset != dec(next) || end.NextOffset != dec(next) || end.State != "exited" ||
					end.ExitKnown == nil || !*end.ExitKnown || end.ExitCode == nil || *end.ExitCode != 0 {
					t.Fatal("incorrect terminal end")
				}
				// The daemon checks delivery after Recv. Reclaim the slot without dropping that
				// last write.
				unlock, err := s.(*p4TerminalStream).HoldDelivery(ctx)
				if err != nil {
					t.Fatalf("end delivery: %v", err)
				}
				unlock()
				if streamObserverLive(f, target.TerminalID, o.ObserverID) {
					t.Fatal("end retained observer")
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if got := mgr.List(""); len(got) != 1 || got[0].TerminalID != target.TerminalID ||
				got[0].State != terminal.StateExited || got[0].NextOffset != next {
				t.Fatal("reconnect changed or replaced the terminal")
			}
		})
	}
}

func r3DenyEffects(t *testing.T, f *p4Fixture, ctx context.Context, v hostapi.TerminalView, id, oldGen string) {
	t.Helper()
	deny := func(method string, req any) {
		t.Helper()
		_, err := f.facade.Call(ctx, f.cc("r3-deny-"+method), method, p4MustJSON(t, req))
		if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
			t.Fatalf("%s after exit: %v", method, err)
		}
	}
	deny(hostapi.MethodTerminalControl, hostapi.TerminalControlRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: id, Action: "acquire", ExpectedControllerGeneration: v.ControllerGeneration,
	})
	deny(hostapi.MethodTerminalWrite, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: id, ControllerGeneration: oldGen, InputSequence: "1", DataBase64: "eA==",
	})
	deny(hostapi.MethodTerminalResize, hostapi.TerminalResizeRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: id, ControllerGeneration: oldGen, Cols: 99, Rows: 33,
	})
	deny(hostapi.MethodTerminalClose, hostapi.TerminalCloseRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: id, ControllerGeneration: oldGen,
	})
}

func TestP4WP1R3LostOutputRefused(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	target := authStartTerminal(t, f, ctx, "cmd-r3-lost").Target
	f.engine.Close()
	fresh := newP4FixtureWS(t, true, f.ws)
	if items := listTarget(t, fresh, ctx, target).Items; len(items) != 1 || items[0].State != "lost" {
		t.Fatal("missing lost proof")
	}
	s, err := fresh.facade.OpenStream(ctx, fresh.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
		Scope: fresh.scope(), AttachmentID: fresh.attachment, Target: target, Offset: "0",
	}))
	if s != nil || hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("lost attach: %v", err)
	}
}
