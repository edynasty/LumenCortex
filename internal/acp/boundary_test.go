package acp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestUnreadOutputDoesNotBlockShutdown(t *testing.T) {
	for _, signal := range []string{"eof", "signal"} {
		t.Run(signal, func(t *testing.T) {
			in, send := io.Pipe()
			recv, out := io.Pipe()
			defer recv.Close()
			defer send.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, in, out, io.Discard, nil) }()
			if _, err := fmt.Fprintln(send, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`); err != nil {
				t.Fatal(err)
			}
			// Leave the encoder in a partially written frame on a pipe that
			// does not implement SetWriteDeadline.
			var one [1]byte
			if _, err := recv.Read(one[:]); err != nil {
				t.Fatal(err)
			}
			if signal == "signal" {
				cancel()
			} else {
				send.Close()
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("blocked on stdout after disconnect")
			}
		})
	}
}

func TestToolCancelCompletesCallBeforeResponse(t *testing.T) {
	p := testPeer(t, func(protocol.ProviderRequest) protocol.ProviderResponse {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "running", Name: "bash", Arguments: json.RawMessage(`{"command":"sleep 20"}`)}}}}
	})
	id := p.newSession(`[]`)
	p.ask(id, `{"type":"text","text":"Wait for cancellation"}`)
	for {
		frame := p.read(`"session/update"`)
		if bytes.Contains(frame.Params, []byte(`"sessionUpdate":"tool_call"`)) {
			break
		}
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
	updates := p.finish("cancelled")
	if !strings.Contains(updates, `"toolCallId":"running"`) || !strings.Contains(updates, `"status":"failed"`) {
		t.Fatalf("call left in progress: %s", updates)
	}
}

func TestRequestBudgetStopReason(t *testing.T) {
	p := testPeer(t, func(protocol.ProviderRequest) protocol.ProviderResponse {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "check", Name: "list_dir", Arguments: json.RawMessage(`{"path":"."}`)}}}}
	})
	setConfig(t, `{"model":"local/m","execution":{"budget":{"maxModelRequests":1}},"providers":{"local":{"models":{"m":{}}}}}`)
	id := p.newSession(`[]`)
	p.ask(id, `{"type":"text","text":"Inspect the directory."}`)
	if updates := p.finish("max_turn_requests"); !strings.Contains(updates, `"toolCallId":"check"`) {
		t.Fatal(updates)
	}
}

func TestCatalogHonorsAgentAndWireEncoding(t *testing.T) {
	isolatedHome(t)
	setConfig(t, `{"model":"local/a","providers":{"local":{"models":{
		"a":{}, "b":{"reasoning":{"format":"deepseek","efforts":["low","medium","high"]}}
	}}}}`)
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eff := pickerCatalog(cfg)
	eff.Agents = []config.AgentInfo{{ID: config.AgentDefault, Models: []config.AgentModel{{Model: "local/b", Effort: config.EffortHigh}, {Model: "local/a"}}}}
	c, err := newSelection(eff, "full", "", "")
	if err != nil || c.model != "local/b" || c.effort != "high" || c.override != "" || !slices.Equal(c.lookup(c.model).efforts, []config.Effort{"low", "high"}) {
		t.Fatalf("bad agent default: %+v, %v", c, err)
	}
	if c.set("thought_level", "medium") == nil {
		t.Fatal("unencodable level accepted")
	}
	if err := c.set("thought_level", "high"); err != nil || c.override != "high" {
		t.Fatalf("override not locked: %+v, %v", c, err)
	}
	pinned, err := newSelection(eff, "full", "local/a", "")
	if err != nil || pinned.model != "local/a" {
		t.Fatal("agent default replaced saved pin")
	}
}

func TestReplayMasksNestedResultsAndUsesToolOutcome(t *testing.T) {
	var updates []map[string]any
	p := transcriptProjection([]lcx.Message{
		{Seq: 0, JSON: json.RawMessage(`{"role":"assistant","tool_calls":[{"id":"a","name":"mcp_x","arguments":{}},{"id":"b","name":"job_wait","arguments":{}},{"id":"c","name":"inspect","arguments":{}}]}`)},
		{Seq: 1, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"a","content":"{\"isError\":true,\"structuredContent\":{\"reasoning_content\":\"PRIVATE\",\"token\":\"PRIVATE\",\"evidence\":\"public\"}}"}`)},
		{Seq: 2, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"b","content":"{\"exitCode\":7}"}`)},
		{Seq: 3, JSON: json.RawMessage(`{"role":"tool","tool_call_id":"c","content":"Authorization: Bearer PRIVATE-credential-not-for-clients"}`)},
	}, &updates)
	p.history = true
	p.outcomes = map[string][]bool{"c": {false}}
	if err := p.advance(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(updates)
	if bytes.Contains(raw, []byte("PRIVATE")) || !bytes.Contains(raw, []byte("public")) || len(updates) != 6 || updates[3]["status"] != "failed" || updates[4]["status"] != "completed" || updates[5]["status"] != "failed" {
		t.Fatalf("unsafe or incorrect results: %s", raw)
	}
}

func TestReplayRechecksTailAfterEarlierPages(t *testing.T) {
	var updates []map[string]any
	rows := []lcx.Message{{Seq: 0, JSON: json.RawMessage(`{"role":"user","content":"first"}`)}, {Seq: 70, JSON: json.RawMessage(`{"role":"assistant","content":"withdrawn"}`)}}
	p := transcriptProjection(rows, &updates)
	p.history = true
	prev := p.emit
	p.emit = func(msg map[string]any) { prev(msg); rows[1].Withheld = true }
	if err := p.advance(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if got := projectedSequence(updates); !slices.Equal(got, []string{"user_message_chunk:first"}) {
		t.Fatal(got)
	}
}

func TestWithdrawnSessionHiddenFromLiveOutputAndListCursor(t *testing.T) {
	p := testPeer(t, nil)
	ctx := t.Context()
	e, err := lcx.OpenContext(ctx, lcx.Options{Workspace: p.cwd, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	var revoked string
	for i := range 52 {
		h, err := e.NewSession(ctx, lcx.SessionOptions{Goal: fmt.Sprintf("item %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			revoked = h.ID
		}
	}
	var updates []map[string]any
	view := newProjection(ctx, e, revoked, p.cwd, func(update map[string]any) { updates = append(updates, update) })
	view.emit(toolCall(p.cwd, "running", "bash", nil))
	if _, err := e.RevokeSource(ctx, lcx.SourceSession, revoked, "test"); err != nil {
		t.Fatal(err)
	}
	view.emit(toolUpdate("running", "in_progress", "withdrawn"))
	if view.denied == nil || len(updates) != 1 {
		t.Fatal("revoked output delivered")
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"session/list","params":{"cwd":%q}}`, p.cwd))
	page := p.read(`"sessions"`)
	var data struct {
		Sessions   []struct{ SessionID string }
		NextCursor string
	}
	if json.Unmarshal(page.Result, &data) != nil || len(data.Sessions) != 50 || bytes.Contains(page.Result, []byte(revoked)) {
		t.Fatalf("incorrect list: %s", page.Result)
	}
	raw, err := base64.RawURLEncoding.DecodeString(data.NextCursor)
	if err != nil || len(raw) == 0 || bytes.Contains(raw, []byte(revoked)) {
		t.Fatalf("withdrawn cursor: %q", raw)
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"session/list","params":{"cwd":%q,"cursor":%q}}`, p.cwd, data.NextCursor))
	last := p.read(`"sessions"`)
	if bytes.Count(last.Result, []byte(`"sessionId"`)) != 1 || bytes.Contains(last.Result, []byte(revoked)) {
		t.Fatal(string(last.Result))
	}
}

func TestObservedTurnHasExclusiveTranscriptBoundary(t *testing.T) {
	isolatedHome(t)
	ctx := t.Context()
	provider := testProvider(func(protocol.ProviderRequest) protocol.ProviderResponse {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "answer"}}
	})
	e, err := lcx.OpenContext(ctx, lcx.Options{Workspace: t.TempDir(), DeferScheduler: true, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	h, err := e.NewSession(ctx, lcx.SessionOptions{Goal: "first"})
	if err != nil {
		t.Fatal(err)
	}
	start, err := e.MessagePage(ctx, h.ID, -1, 1)
	if err != nil {
		t.Fatal(err)
	}
	opts := lcx.AgentOptions{Interactive: true, Input: "second"}
	_, err = e.RunAgentObserved(ctx, h.ID, opts, func(ctx context.Context, after int64, events <-chan lcx.Event) error {
		for range events {
		}
		if after != start.Messages[0].Seq {
			return fmt.Errorf("wrong cursor: %d", after)
		}
		_, overlap := e.RunAgentObserved(ctx, h.ID, opts, func(context.Context, int64, <-chan lcx.Event) error {
			t.Error("rejected prompt projected foreign rows")
			return nil
		})
		if !errors.Is(overlap, lcx.ErrRunHeld) {
			return fmt.Errorf("lock released before drain: %v", overlap)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
