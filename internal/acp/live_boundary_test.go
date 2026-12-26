package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestBackpressureCannotStrandCancelledTurn(t *testing.T) {
	blocked := make(chan struct{})
	released := make(chan struct{})
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		// net.Pipe has no buffer. The encoder is waiting for the first read;
		// another synchronous send cannot complete until cancel or a read.
		req.OnDelta(protocol.StreamDelta{Text: "first"})
		close(blocked)
		req.OnDelta(protocol.StreamDelta{Text: "waiting"})
		close(released)
		return textAnswer("firstwaiting")
	})
	id := p.newSession(`[]`)
	p.ask(id, `{"type":"text","text":"stream"}`)
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("no first frame")
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
	select {
	case <-released:
	case <-time.After(3 * time.Second):
		t.Fatal("provider held by unread stdout after cancellation")
	}
	p.finish("cancelled")
}

func TestLiveReconciliationReplacesMismatchedPrefix(t *testing.T) {
	for _, text := range []string{"dog", "dog!", "文"} {
		var updates []map[string]any
		raw, _ := json.Marshal(protocol.Message{Role: "assistant", Content: text})
		p := transcriptProjection([]lcx.Message{{Seq: 1, JSON: raw}}, &updates)
		for _, d := range []protocol.StreamDelta{{RequestID: "a", Text: "cat"}, {RequestID: "a", Committed: true, Seq: 1}} {
			if err := p.delta(t.Context(), d); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(projectedSequence(updates), []string{"agent_message_chunk:cat", "agent_message_chunk:", "agent_message_chunk:" + text}) || updates[1]["_meta"].(map[string]any)["lumencortex/streamReset"] != true {
			t.Fatalf("divergent commit: %+v", updates)
		}
	}
}

func TestLiveReconcilesMissedToolEndBeforeNextChunk(t *testing.T) {
	var updates []map[string]any
	raw, _ := json.Marshal(protocol.Message{Role: "tool", ToolCallID: "bad", Name: "read_file", Origin: protocol.OriginToolNotStarted, Content: "invalid arguments"})
	p := transcriptProjection([]lcx.Message{{Seq: 1, JSON: raw}}, &updates)
	p.seq = 0
	p.calls = map[string]*pendingCall{"bad": {ToolCall: protocol.ToolCall{ID: "bad", Name: "read_file"}}}
	if err := p.delta(t.Context(), protocol.StreamDelta{Text: "next", RequestID: "b"}); err != nil {
		t.Fatal(err)
	}
	if got := projectedSequence(updates); !slices.Equal(got, []string{"tool_call:bad:in_progress", "tool_call_update:bad:failed", "agent_message_chunk:next"}) {
		t.Fatal(got)
	}
}

func TestDebugAlwaysHonorsExplicitOffAcrossModeChange(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		for _, s := range req.Tools {
			if s.Name == "debug_start" {
				return textAnswer("visible")
			}
		}
		return textAnswer("hidden")
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"dap":"always"},"trustedWorkspaces":[%q],"dap":{"discover":false,"adapters":[{"id":"test-local","command":%q,"launch":{"mode":"exec"}}]}}`, p.cwd, exe))
	id := p.newSession(`[]`)
	if got := commandTurn(p, id, "initial"); !strings.Contains(got, "visible") {
		t.Fatal(got)
	}
	if got := commandTurn(p, id, "/debug off"); !strings.Contains(got, "Debug: off") {
		t.Fatal(got)
	}
	for _, mode := range []string{"workspace", "full"} {
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/set_mode","params":{"sessionId":%q,"modeId":%q}}`, id, mode))
		p.read("current_mode_update")
		p.read("config_option_update")
		p.read(`"id":2`)
	}
	if got := commandTurn(p, id, "still disabled"); !strings.Contains(got, "hidden") {
		t.Fatal(got)
	}
}

func TestLiveProducerCanCancelWhileAwaitingAck(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &liveFeed{updates: make(chan protocol.StreamDelta), ack: make(chan struct{}), cancelled: ctx.Done()}
	done := make(chan struct{})
	go func() { defer close(done); f.send(protocol.StreamDelta{Text: "live"}) }()
	<-f.updates
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("callback is still waiting for the observer")
	}
}
