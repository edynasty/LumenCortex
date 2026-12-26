package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestWorkspaceApprovalLifetimeAndCancellation(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "tool" {
			if strings.Contains(last.Content, `"error"`) {
				return textAnswer("rejected; continued")
			}
			return textAnswer("ran successfully")
		}
		if !slices.ContainsFunc(req.Tools, func(spec protocol.ToolSpec) bool { return spec.Name == "bash" }) {
			t.Error("command approval is inaccessible")
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "invoke", Name: "bash", Arguments: json.RawMessage(`{"command":"printf x >> executed"}`)}}}}
	})
	t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
	id := p.newSession(`[]`)
	prompt := `{"type":"text","text":"write marker"}`
	ask := func(id string) frame {
		t.Helper()
		p.ask(id, prompt)
		for {
			f := p.read(`"jsonrpc":"2.0"`)
			if f.Method == "session/update" {
				continue
			}
			if f.Method != "session/request_permission" || !bytes.Contains(f.Params, []byte(`"toolCallId":"invoke"`)) || !bytes.Contains(f.Params, []byte(`printf x`)) || !bytes.Contains(f.Params, []byte(`"allow_always"`)) {
				t.Fatalf("bad permission request: %s %s %s", f.Params, f.Error, f.Result)
			}
			return f
		}
	}
	reply := func(f frame, choice string) {
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":%q}}}`, f.ID, choice))
	}
	for _, tc := range [][2]string{{"reject-once", "rejected; continued"}, {"allow-once", "ran successfully"}, {"allow-always", "ran successfully"}, {"", "ran successfully"}} {
		if tc[0] == "" {
			p.ask(id, prompt)
		} else {
			reply(ask(id), tc[0])
		}
		if got := p.finish("end_turn"); !strings.Contains(got, tc[1]) {
			t.Fatalf("%v: %s", tc, got)
		}
	}
	second := p.newSession(`[]`)
	held := ask(second)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, second))
	p.finish("cancelled")
	reply(held, "allow-always")
	reply(ask(second), "reject-once")
	p.finish("end_turn")
	if raw, err := os.ReadFile(filepath.Join(p.cwd, "executed")); err != nil || string(raw) != "xxx" {
		t.Fatalf("unauthorized or lost effect: %q %v", raw, err)
	}
}

func TestPromptLiveDeltaAndSerialSuffix(t *testing.T) {
	for _, tc := range []struct {
		env           string
		setting, show bool
	}{{"", false, false}, {"1", false, true}, {"0", true, false}, {"", true, true}} {
		t.Run(fmt.Sprintf("env=%s;feature=%t", tc.env, tc.setting), func(t *testing.T) {
			// Withhold the response until the first visible part is actually on the wire.
			received := make(chan struct{})
			p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
				if req.OnDelta == nil {
					t.Error("missing live callback")
					return textAnswer("missing")
				}
				req.OnDelta(protocol.StreamDelta{Thought: "IN_MEMORY_ONLY"})
				req.OnDelta(protocol.StreamDelta{Text: "看"})
				select {
				case <-received:
				case <-t.Context().Done():
					return textAnswer("cancelled")
				}
				req.OnDelta(protocol.StreamDelta{Text: "到"})
				return textAnswer("看到了。")
			})
			t.Setenv("LCX_ACP_THOUGHT_STREAM", tc.env)
			setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"reasoningStream":%t}}`, tc.setting))
			id := p.newSession(`[]`)
			p.ask(id, `{"type":"text","text":"look"}`)
			var messageID string
			var visible, thought strings.Builder
			for {
				f := p.read(`"jsonrpc":"2.0"`)
				if f.Method != "session/update" {
					if !bytes.Contains(f.Result, []byte(`"end_turn"`)) {
						t.Fatalf("turn: %s", f.Error)
					}
					break
				}
				var u struct {
					Update struct {
						SessionUpdate, MessageID string
						Content                  struct{ Text string }
					}
				}
				if err := json.Unmarshal(f.Params, &u); err != nil {
					t.Fatal(err)
				}
				switch u.Update.SessionUpdate {
				case "agent_thought_chunk":
					thought.WriteString(u.Update.Content.Text)
				case "agent_message_chunk":
					if visible.Len() == 0 {
						close(received)
					}
					visible.WriteString(u.Update.Content.Text)
				default:
					continue
				}
				if messageID == "" {
					messageID = u.Update.MessageID
				}
				if messageID == "" || messageID != u.Update.MessageID {
					t.Fatal("unstable message ID")
				}
			}
			if visible.String() != "看到了。" || tc.show != (thought.String() == "IN_MEMORY_ONLY") || !tc.show && thought.Len() != 0 {
				t.Fatalf("visible=%q thought bytes=%d", visible.String(), thought.Len())
			}
			p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":6,"method":"session/load","params":{"cwd":%q,"sessionId":%q,"mcpServers":[]}}`, p.cwd, id))
			for {
				f := p.read(`"jsonrpc":"2.0"`)
				if bytes.Contains(f.Params, []byte("IN_MEMORY_ONLY")) || bytes.Contains(f.Params, []byte("agent_thought_chunk")) {
					t.Error("thought replayed")
				}
				if f.Method != "session/update" {
					break
				}
			}
			p.read("available_commands_update")
		})
	}
}

func TestResetMarksDiscardedAttempt(t *testing.T) {
	var updates []map[string]any
	p := transcriptProjection(nil, &updates)
	for _, d := range []protocol.StreamDelta{{Text: "partial", RequestID: "one"}, {Reset: true, RequestID: "one"}, {Text: "replacement", RequestID: "two"}} {
		if err := p.delta(t.Context(), d); err != nil {
			t.Fatal(err)
		}
	}
	if len(updates) != 3 || updates[1]["messageId"] != "one" || updates[1]["_meta"].(map[string]any)["lumencortex/streamReset"] != true || updates[2]["messageId"] != "two" {
		t.Fatalf("no stream boundary: %v", updates)
	}
}
