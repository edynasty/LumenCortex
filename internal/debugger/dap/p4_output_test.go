package dap

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// Leave the critical queue completely undrained during the burst. A stopped
// event behind the burst must be the first and only queued event.
func TestP4WP2ProgramDAPOutputDoesNotCrowdOutStops(t *testing.T) {
	local, peer := net.Pipe()
	client := New(local)
	defer client.Close()
	defer peer.Close()
	if err := peer.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for range 300 {
		if err := writeMessage(peer, Message{Type: "event", Event: "output", Body: json.RawMessage(`{"output":"line\n"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeMessage(peer, Message{Type: "event", Event: "stopped"}); err != nil {
		t.Fatal(err)
	}
	peer.Close()
	<-client.Done()
	var events []string
	for event := range client.Events() {
		events = append(events, event.Event)
	}
	if len(events) != 1 || events[0] != "stopped" {
		t.Fatalf("got %d queued events, want only stopped; transport: %v", len(events), client.Err())
	}
}

func TestP4WP2ProgramDAPRingTail(t *testing.T) {
	var out Output
	if _, _, err := out.Read(1); !errors.Is(err, ErrFutureOffset) {
		t.Fatalf("future offset: %v", err)
	}
	_, wake, err := out.Read(0)
	if err != nil || wake == nil {
		t.Fatalf("missing wait handle: %v", err)
	}
	parts := []string{"start", strings.Repeat("abcdefg", 48000), "finish"}
	for _, p := range parts {
		out.append(p)
	}
	select {
	case <-wake:
	default:
		t.Fatal("output did not wake pending reader")
	}
	out.End("lost")
	out.End("closed")
	out.append("after end")
	all := []byte(strings.Join(parts, ""))
	first := uint64(len(all) - (256 << 10))
	gap, _, err := out.Read(0)
	if err != nil || gap.Kind != "gap" || gap.NextOffset != first || len(gap.Data) != 0 {
		t.Fatalf("gap: %s %d %v", gap.Kind, gap.NextOffset, err)
	}
	var got []byte
	for pos := first; ; {
		frame, wait, err := out.Read(pos)
		if err != nil || wait != nil || frame.Offset != pos {
			t.Fatalf("read at %d: %v", pos, err)
		}
		if frame.Kind == "end" {
			if frame.State != "lost" || frame.NextOffset != uint64(len(all)) {
				t.Fatalf("final state %s at %d", frame.State, frame.NextOffset)
			}
			break
		}
		if frame.Kind != "data" || len(frame.Data) == 0 || len(frame.Data) > 32<<10 || frame.NextOffset != pos+uint64(len(frame.Data)) {
			t.Fatalf("invalid frame at %d", pos)
		}
		got = append(got, frame.Data...)
		pos = frame.NextOffset
	}
	if !bytes.Equal(got, all[first:]) {
		t.Fatal("ring wrap changed the retained bytes")
	}
}
