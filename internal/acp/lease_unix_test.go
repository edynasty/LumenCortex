//go:build !windows

package acp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestLeaseHintAfterInteractiveTurn(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if req.Messages[len(req.Messages)-1].Role == "tool" {
			return textAnswer("submitted")
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
			ID: "long", Name: "bash", Arguments: json.RawMessage(`{"mode":"background","command":"echo PRIVATE; sleep 60"}`),
		}}}}
	})
	setConfig(t, `{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"title":{"enabled":false},"execution":{"leaseSeconds":2,"watchdog":{"enabled":false}}}`)
	id := p.newSession("[]")
	p.ask(id, `{"type":"text","text":"submit a job"}`)
	turn := p.finish("end_turn")
	if !strings.Contains(turn, "submitted") || !strings.Contains(turn, "job_") {
		t.Fatalf("background job not submitted: %.900s", turn)
	}
	f := p.read("lumencortex/leaseExpiring")
	var out struct {
		SessionID string
		Update    struct {
			SessionUpdate string
			Meta          map[string]struct {
				JobID      string
				DecisionBy int64
			} `json:"_meta"`
		}
	}
	if json.Unmarshal(f.Params, &out) != nil || out.SessionID != id || out.Update.SessionUpdate != "session_info_update" || strings.Contains(string(f.Params), "PRIVATE") {
		t.Fatalf("invalid lease projection: %s", f.Params)
	}
	hint := out.Update.Meta["lumencortex/leaseExpiring"]
	if !strings.HasPrefix(hint.JobID, "job_") || !strings.Contains(turn, hint.JobID) || hint.DecisionBy <= time.Now().Unix() {
		t.Fatalf("wrong decision window: %+v", hint)
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/close","params":{"sessionId":%q}}`, id))
	p.read(`"id":2`)
}
