package acp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestH13SpaceRepliesStaySeparateFromLiveMessage(t *testing.T) {
	resume := make(chan struct{})
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		req.OnDelta(protocol.StreamDelta{Text: "before"})
		select {
		case <-resume:
		case <-t.Context().Done():
			return textAnswer("cancelled")
		}
		req.OnDelta(protocol.StreamDelta{Text: "after"})
		return textAnswer("beforeafter")
	})
	setConfig(t, `{"model":"local/m","title":{"enabled":false},"providers":{"local":{"models":{"m":{}}}}}`)
	id := p.newSession(`[]`)
	readChunk := func(prefix string) string {
		t.Helper()
		for {
			f := p.read(`"method":"session/update"`)
			var params struct {
				SessionID string
				Update    struct {
					SessionUpdate, MessageID string
					Content                  struct{ Text string }
				}
			}
			if err := json.Unmarshal(f.Params, &params); err != nil {
				t.Fatal(err)
			}
			u := params.Update
			if u.SessionUpdate != "agent_message_chunk" {
				continue
			}
			if params.SessionID != id || u.MessageID == "" || !strings.HasPrefix(u.Content.Text, prefix) {
				t.Fatalf("want identified chunk %q in %s, got %s", prefix, id, f.Params)
			}
			return u.MessageID
		}
	}
	p.ask(id, `{"type":"text","text":"stream"}`)
	live := readChunk("before")
	control := func(rpcID int, text string) {
		t.Helper()
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"session/prompt","params":{"sessionId":%q,"prompt":[{"type":"text","text":%q}]}}`, rpcID, id, text))
	}
	seen := map[string]bool{live: true}
	readControl := func(rpcID string) {
		t.Helper()
		messageID := readChunk("Space: 272000 tokens")
		if seen[messageID] {
			t.Fatalf("control reused messageId %q", messageID)
		}
		seen[messageID] = true
		if reply := p.read(`"stopReason":"end_turn"`); string(reply.ID) != rpcID {
			t.Fatalf("want control reply %s, got %s", rpcID, reply.ID)
		}
	}
	// Pipeline two controls, then reuse a completed request ID for the same status.
	control(2, "/space 272k")
	control(3, "/space status")
	readControl("2")
	readControl("3")
	control(3, "/space status")
	readControl("3")
	close(resume)
	if got := readChunk("after"); got != live {
		t.Fatalf("live message changed from %q to %q", live, got)
	}
	if rest := p.finish("end_turn"); strings.Contains(rest, "agent_message_chunk") {
		t.Fatalf("unexpected trailing message: %s", rest)
	}
}
