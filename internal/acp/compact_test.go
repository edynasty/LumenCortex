package acp

import (
	"encoding/json"
	"fmt"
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
	setConfig(t, `{"model":"local/m","providers":{"local":{"models":{"m":{"limit":{"context":64000,"output":2048}},"second":{"limit":{"context":96000,"output":2048}}}}}}`)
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
	for _, method := range []string{"shake", "remote"} {
		p.ask(id, fmt.Sprintf(`{"type":"text","text":"/compact %s"}`, method))
		var gauge struct{ Update struct{ Used int } }
		if json.Unmarshal(p.read("usage_update").Params, &gauge) != nil || gauge.Update.Used < 25000 {
			t.Fatalf("unavailable %s silently trimmed: %+v", method, gauge)
		}
		p.read("No changes made.")
		p.read(`"stopReason":"end_turn"`)
	}
	if used := compact(); used <= 0 || used >= 25000 || calls.Load() != 3 {
		t.Fatalf("used=%d calls=%d", used, calls.Load())
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"session/close","params":{"sessionId":%q}}`, id))
	p.read(`"id":7`)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":8,"method":"session/resume","params":{"cwd":%q,"sessionId":%q,"mcpServers":[]}}`, p.cwd, id))
	p.read(`"id":8`)
	p.read("available_commands_update")
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"session/set_model","params":{"sessionId":%q,"modelId":"local/second"}}`, id))
	p.read(`"currentValue":"local/second"`)
	var gauge struct{ Update struct{ Size, Used int } }
	if json.Unmarshal(p.read(`"sessionUpdate":"usage_update"`).Params, &gauge) != nil || gauge.Update.Size != 96000 || gauge.Update.Used <= 0 || gauge.Update.Used >= 25000 || calls.Load() != 3 {
		t.Fatalf("stale or missing cold gauge: %+v", gauge)
	}
	p.read(`"id":9`)
	commandTurn(p, id, "go")
	if calls.Load() != 4 || stale.Load() {
		t.Fatal("old turn returned after command")
	}
	p.ask(id, `{"type":"text","text":"/compact force"}`)
	p.read(`"code":-32602`)
}
