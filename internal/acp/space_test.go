package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestSpaceCommandDraftAndIdle(t *testing.T) {
	var calls atomic.Int32
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		calls.Add(1)
		for _, msg := range req.Messages {
			if strings.Contains(msg.Content, "/space") || strings.Contains(msg.Content, "Space: ") {
				t.Error("local command or reply entered the transcript")
			}
		}
		return textAnswer("answer")
	})
	setConfig(t, `{}`) // A draft can be configured without any model.
	id := p.newSession(`[]`)
	for _, tc := range []struct{ arg, want string }{
		{"", "auto"}, {"8000", "8000 tokens"}, {"8K", "8000 tokens"},
		{"272k", "272000 tokens"}, {"320k", "320000 tokens"}, {"640k", "640000 tokens"},
		{"1m", "1000000 tokens"}, {"reset", "auto"}, {" 272001 ", "272001 tokens"},
	} {
		if got := commandTurn(p, id, "/space "+tc.arg); !strings.Contains(got, "Space: "+tc.want+" (draft") {
			t.Fatalf("arg %q: %s", tc.arg, got)
		}
	}
	for _, arg := range []string{"0", "7999", "7k", "-8000", "+8000", "1.5m", "1mk", "k", "8_000", "auto now", "status 8k", "bad", "99999999999999999999999", strconv.Itoa(math.MaxInt/1000+1) + "k"} {
		p.ask(id, fmt.Sprintf(`{"type":"text","text":%q}`, "/space "+arg))
		p.read(`"code":-32602`)
	}
	p.ask(id, `{"type":"text","text":"/space auto"},{"type":"text","text":"other input"}`)
	p.read(`"code":-32602`)
	p.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	p.read(`"sessions":[]`)
	setConfig(t, `{"model":"local/m","title":{"enabled":false},"providers":{"local":{"models":{"m":{}}}}}`)
	p.rebind("session/resume", id)
	if got := commandTurn(p, id, "/space status"); !strings.Contains(got, "Space: 272001 tokens (draft") {
		t.Fatal(got)
	}
	commandTurn(p, id, "first real prompt")
	if got := commandTurn(p, id, "/space"); !strings.Contains(got, "Space: 272001 tokens") || strings.Contains(got, "pending") || !strings.Contains(got, "windowStartSeq: 0; shakeBeforeSeq: 0") {
		t.Fatal(got)
	}
	if got := commandTurn(p, id, "/space auto"); !strings.Contains(got, "Space: auto (pending") {
		t.Fatal(got)
	}
	p.rebind("session/load", id)
	if got := commandTurn(p, id, "/space status"); !strings.Contains(got, "Space: auto (pending") {
		t.Fatal(got)
	}
	commandTurn(p, id, "second real prompt")
	if got := commandTurn(p, id, "/space"); !strings.Contains(got, "Space: auto") || strings.Contains(got, "pending") || calls.Load() != 2 {
		t.Fatalf("status %s, calls %d", got, calls.Load())
	}
}

func TestSpaceCommandPreservesActiveTurnAndCancel(t *testing.T) {
	var calls atomic.Int32
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if calls.Add(1) == 1 {
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "wait", Name: "bash", Arguments: json.RawMessage(`{"command":"echo approval"}`)}}}}
		}
		return textAnswer("continued")
	})
	t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
	id := p.newSession(`[]`)
	p.ask(id, `{"type":"text","text":"ask before executing"}`)
	for {
		f := p.read(`"jsonrpc":"2.0"`)
		if f.Method == "session/request_permission" {
			break
		}
		if f.Method != "session/update" {
			t.Fatalf("turn did not wait for permission: %+v", f)
		}
	}
	ask := func(text string) {
		t.Helper()
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":"control","method":"session/prompt","params":{"sessionId":%q,"prompt":[{"type":"text","text":%q}]}}`, id, text))
	}
	for _, text := range []string{"/space 272k", "/space 640k", "/space status", "/space bad", "ordinary prompt"} {
		ask(text)
		var updates strings.Builder
		for {
			f := p.read(`"jsonrpc":"2.0"`)
			if f.Method == "session/update" {
				updates.Write(f.Params)
				continue
			}
			if string(f.ID) != `"control"` {
				t.Fatalf("control replaced the active reply: %s", f.ID)
			}
			switch text {
			case "/space bad":
				if !bytes.Contains(f.Error, []byte(`"code":-32602`)) {
					t.Fatal(string(f.Error))
				}
			case "ordinary prompt":
				if !bytes.Contains(f.Error, []byte(`"code":-32010`)) {
					t.Fatal("original turn no longer busy")
				}
			default:
				want := "640000 tokens (pending"
				if text == "/space 272k" {
					want = "272000 tokens (pending"
				}
				if !strings.Contains(updates.String(), want) || !bytes.Contains(f.Result, []byte(`"stopReason":"end_turn"`)) || bytes.Contains(f.Result, []byte(`"usage"`)) {
					t.Fatalf("updates %s, reply %s, error %s", updates.String(), f.Result, f.Error)
				}
			}
			break
		}
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
	p.finish("cancelled")
	commandTurn(p, id, "continue")
	if got := commandTurn(p, id, "/space"); !strings.Contains(got, "Space: 640000 tokens") || strings.Contains(got, "pending") || calls.Load() != 2 {
		t.Fatalf("lost control on cancellation: %s, calls %d", got, calls.Load())
	}
}
