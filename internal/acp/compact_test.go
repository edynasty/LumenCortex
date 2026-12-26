package acp

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestCompactCommandIsLocalAndReportsNextWindow(t *testing.T) {
	var calls atomic.Int32
	var stale atomic.Bool
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if calls.Add(1) == 4 {
			for _, m := range req.Messages {
				if strings.Contains(m.Content, "large-old-message") {
					stale.Store(true)
				}
			}
		}
		return textAnswer("ok")
	})
	id := p.newSession(`[]`)
	compact := func() int {
		t.Helper()
		p.ask(id, `{"type":"text","text":"/compact"}`)
		update := p.read("usage_update")
		var out struct{ Update struct{ Size, Used int } }
		if json.Unmarshal(update.Params, &out) != nil || out.Update.Size != 64000 {
			t.Fatalf("progress: %s", update.Params)
		}
		p.read("Context window (estimated)")
		if result := p.read(`"stopReason":"end_turn"`); strings.Contains(string(result.Result), `"usage"`) {
			t.Fatal("billed local command")
		}
		return out.Update.Used
	}
	if compact() != 0 {
		t.Fatal("empty binding should not allocate a session")
	}
	p.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	p.read(`"sessions":[]`)
	for _, msg := range []string{"intro", "large-old-message " + strings.Repeat("xy ", 25000), "recent"} {
		commandTurn(p, id, msg)
	}
	if used := compact(); used <= 0 || used >= 25000 || calls.Load() != 3 {
		t.Fatalf("used=%d calls=%d", used, calls.Load())
	}
	commandTurn(p, id, "go")
	if calls.Load() != 4 || stale.Load() {
		t.Fatal("old turn returned after command")
	}
	p.ask(id, `{"type":"text","text":"/compact force"}`)
	p.read(`"code":-32602`)
}
