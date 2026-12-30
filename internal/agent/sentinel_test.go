package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

type privateTestTools struct{ *scriptTools }

func (privateTestTools) SentinelSpecs() []protocol.ToolSpec { return toolset.SentinelSpecs(true, true) }

func TestSentinelRejectsBatchBeforeClippingAndPersistence(t *testing.T) {
	card := call("ask", "show_card", `{"kind":"confirm","title":"PRIVATE-TITLE"}`)
	other := call("command", "bash", `{"command":"PRIVATE-COMMAND"}`)
	proposal := call("suggest", "propose_routine", `{"title":"PRIVATE-ROUTINE"}`)
	for _, tc := range []struct {
		name               string
		calls              []protocol.ToolCall
		limit, budget      int
		cut, unbound, deny bool
	}{
		{name: "card first", calls: []protocol.ToolCall{card, other}, limit: 1},
		{name: "card last", calls: []protocol.ToolCall{other, card}, limit: 1},
		{name: "disabled tail", calls: []protocol.ToolCall{other, card}, deny: true, limit: 1},
		{name: "unbound", calls: []protocol.ToolCall{card}, unbound: true},
		{name: "proposal tail", calls: []protocol.ToolCall{other, proposal}, budget: 1},
		{name: "all pairs", calls: []protocol.ToolCall{other, card, proposal}},
		{name: "cut", calls: []protocol.ToolCall{card}, cut: true},
		{name: "malformed", calls: []protocol.ToolCall{call("ask", "show_card", `{"title":"PRIVATE-X"`)}},
		{name: "sensitive", calls: []protocol.ToolCall{call("ask", "show_card", `{"kind":"confirm","title":"password: PRIVATE-X"}`)}},
		{name: "duplicate", calls: []protocol.ToolCall{call("ask", "show_card", `{"kind":"confirm","title":"PRIVATE-X","title":"OK"}`)}},
		{name: "invalid proposal", calls: []protocol.ToolCall{proposal}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newState("bad")
			response := protocol.ProviderResponse{Message: protocol.Message{Content: "PRIVATE-PROSE", ToolCalls: tc.calls}}
			if tc.cut {
				response.FinishReason = protocol.FinishLength
			}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{response, {Message: protocol.Message{Content: "done"}}}}
			ordinary := &scriptTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
				return protocol.ToolResult{OK: true}, nil
			}}
			loop := Loop{Store: store, Models: testModels(p), Tools: privateTestTools{ordinary}}
			if tc.unbound {
				loop.Tools = ordinary
			}
			opts := Options{Session: testRef, RunID: "run", Interactive: true, MaxSteps: 2, MaxToolCallsPerStep: tc.limit, Budget: config.Budget{MaxToolCalls: tc.budget}}
			if tc.deny {
				opts.ToolDenylist = []string{"show_card"}
			}
			result, err := loop.Run(t.Context(), "bad", opts)
			if err != nil || result.Final != "done" || result.Spend.ToolCalls != 0 || result.Spend.ModelRequests != 2 || ordinary.executed != 0 || len(store.executions) != 0 {
				t.Fatalf("batch executed or charged: %+v, err=%v", result, err)
			}
			count := len(tc.calls)
			if tc.limit > 0 {
				count = min(count, tc.limit)
			}
			if tc.budget > 0 {
				count = min(count, tc.budget)
			}
			if len(store.messages) < 2+count || len(store.messages[1].ToolCalls) != count {
				t.Fatalf("missing assistant group: %+v", store.messages)
			}
			for i, c := range store.messages[1].ToolCalls {
				receipt := store.messages[2+i]
				if receipt.Role != "tool" || receipt.Origin != protocol.OriginToolNotStarted || receipt.ToolCallID != c.ID || receipt.Name != c.Name || string(c.Arguments) != "{}" {
					t.Fatalf("unpaired refusal: %+v %+v", c, receipt)
				}
			}
			data, err := json.Marshal([]any{store.messages, store.steps, p.seen[1].Messages})
			if err != nil || strings.Contains(string(data), "PRIVATE-") {
				t.Fatalf("unsafe replay: %v", err)
			}
		})
	}
}

func TestSentinelWaitOnlyAfterSuccessfulCommit(t *testing.T) {
	for _, mode := range []string{"accepted", "replaced", "denied", "failed"} {
		t.Run(mode, func(t *testing.T) {
			store := newState("private")
			if mode == "failed" {
				store.commitErr = errors.New("write failed")
			}
			registry, err := verify.NewRegistry(verify.Version)
			if err != nil {
				t.Fatal(err)
			}
			var exits []verify.Event
			err = registry.Register(&lifecycleTestHook{id: "observe", version: 1, mutable: true,
				events: []verify.Event{verify.EventBeforeToolCall, verify.EventAfterToolCall, verifyEventOnClose, verifyEventOnFailure, verifyEventOnCancel},
				run: func(_ context.Context, req verify.Request) (verify.Result, error) {
					if req.ToolArgs != nil {
						if _, ok := req.ToolArgs["title"]; ok {
							t.Error("private body sent to hook")
						}
					}
					switch req.Event {
					case verify.EventBeforeToolCall:
						if mode == "replaced" || mode == "denied" {
							ref := "action:pause"
							if mode == "denied" {
								ref = "action:execute"
							}
							return verify.Result{Decision: verify.DecisionModifyAllowedFields, Args: map[string]any{"actionRef": ref}}, nil
						}
					case verifyEventOnClose, verifyEventOnFailure, verifyEventOnCancel:
						exits = append(exits, req.Event)
					}
					return verify.Result{}, nil
				}})
			if err != nil {
				t.Fatal(err)
			}
			const raw = `{"kind":"confirm","title":"Private question"}`
			p := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("ask", "show_card", raw)}}}, {Message: protocol.Message{Content: "done"}}}}
			var events []Event
			loop := Loop{Store: store, Models: testModels(p), Tools: privateTestTools{&scriptTools{}}, Hooks: registry, Emit: func(event Event) { events = append(events, event) }}
			result, err := loop.Run(t.Context(), "private", Options{Session: testRef, RunID: "run", Interactive: true, MaxSteps: 2})
			switch mode {
			case "denied":
				if err != nil || result.Final != "done" || result.Spend.ToolCalls != 0 || len(store.executions) != 0 || len(store.messages) < 3 || store.messages[2].Origin != protocol.OriginToolNotStarted {
					t.Fatalf("invalid hook accepted: %+v (%v)", result, err)
				}
			case "failed":
				if !errors.Is(err, store.commitErr) || result.Status != StatusFailed || result.ExitKind == kindCardPending || len(p.seen) != 1 {
					t.Fatalf("failed stage reported waiting: %+v (%v)", result, err)
				}
			default:
				if err != nil || result.Status != StatusInterrupted || result.ExitKind != kindCardPending || store.cause["kind"] != kindCardPending || len(p.seen) != 1 || result.Spend.ToolCalls != 1 || !slices.Equal(exits, []verify.Event{verifyEventOnClose}) {
					t.Fatalf("unexpected wait: %+v, hooks=%v err=%v", result, exits, err)
				}
				if len(store.executions) != 1 || store.executions[0].post == nil || store.executions[0].post.Outcome != session.OutcomeComplete {
					t.Fatal("missing completed execution")
				}
				admission := store.executions[0].admission
				if admission.ToolCallID != "ask" || admission.ToolName != "show_card" || (admission.ArgsDigest == digestOf([]byte(raw))) != (mode == "accepted") {
					t.Fatalf("wrong operation digest: %+v", admission)
				}
				if len(store.messages) != 3 || store.messages[2].ToolCallID != "ask" || !strings.Contains(store.messages[2].Content, `"status":"staged"`) {
					t.Fatalf("invalid pair: %+v", store.messages)
				}
				data, err := json.Marshal([]any{events, store.steps})
				if err != nil || strings.Contains(string(data), "Private question") {
					t.Fatalf("card body copied to journal or step: %v", err)
				}
			}
		})
	}
}
