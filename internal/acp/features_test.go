package acp

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestInteractiveSubagentsAndNoExitAudit(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		t.Run("disabled="+strconv.FormatBool(disabled), func(t *testing.T) {
			p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
				has := slices.ContainsFunc(req.Tools, func(tool protocol.ToolSpec) bool { return tool.Name == "spawn_subagent" })
				if has == disabled {
					t.Errorf("spawn available=%v, disabled=%v", has, disabled)
				}
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}}
			})
			t.Setenv("LCX_FIRST_EXIT_AUDIT", "1")
			if disabled {
				setConfig(t, `{"model":"local/m","features":{"subagents":false,"firstExitAudit":true},"providers":{"local":{"models":{"m":{}}}}}`)
			}
			id := p.newSession(`[]`)
			p.ask(id, `{"type":"text","text":"inspect"}`)
			if updates := p.finish("end_turn"); strings.Count(updates, "agent_message_chunk") != 1 {
				t.Fatalf("unexpected interactive audit: %s", updates)
			}
		})
	}
}
