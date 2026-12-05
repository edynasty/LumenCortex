package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestIntentLimitsReachProviderAndStopFurtherRequests(t *testing.T) {
	ctx := context.Background()
	requests := make(chan protocol.ProviderRequest, 4)
	p := &scripted{fn: func(_ context.Context, _ int64, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		requests <- req
		return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "read", Name: "read_file", Arguments: json.RawMessage(`{"path":"README.md"}`)}}}, FinishReason: "tool_calls"}, nil
	}}
	h := newHarness(t, p, harnessOptions{})
	s := h.session("read the fixture")
	output, count := 73, 1
	r, err := h.client.StartIntent(ctx, hostapi.StartIntentRequest{
		Scope: h.client.Session(s.SessionID), CommandID: "bounded-intent", Mode: hostapi.ModeNonInteractive,
		Policy: hostapi.PolicyFull, Delegation: "isolated", DeniedToolIDs: []string{"write_file", "write_file"},
		Limits: &hostapi.ExecutionLimits{MaxTokens: &output, MaxModelRequests: &count},
	})
	if err != nil {
		t.Fatal(err)
	}
	r = h.settle(r)
	if r.EffectiveIntent == nil || r.EffectiveIntent.Policy != hostapi.PolicyReadOnly || r.EffectiveIntent.Delegation != "none" || r.EffectiveIntent.Mode != hostapi.ModeNonInteractive {
		t.Fatalf("admitted grant: %+v", r.EffectiveIntent)
	}
	if p.calls.Load() != 1 {
		t.Fatalf("provider got %d calls, want one", p.calls.Load())
	}
	wire := <-requests
	if wire.MaxTokens != output {
		t.Fatalf("provider output limit = %d, want %d", wire.MaxTokens, output)
	}
	for _, tool := range wire.Tools {
		if tool.Name == "write_file" {
			t.Fatal("write_file reached the provider")
		}
	}
	page, err := h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	var call, result bool
	for _, message := range page.Messages {
		if message.Kind == hostapi.MessageKindToolCall {
			for _, c := range message.ToolCalls {
				call = call || c.ID == "read"
			}
		}
		result = result || message.Kind == hostapi.MessageKindToolResult && message.ToolCallID == "read"
	}
	if !call || !result {
		t.Fatalf("real tool call and paired result not projected: %+v", page.Messages)
	}
}

func TestIntentRefusesInvalidLimitBeforeAdmission(t *testing.T) {
	h := newHarness(t, answer("unexpected"), harnessOptions{})
	s := h.session("invalid limit")
	ctx := context.Background()
	for i, limit := range []int{0, -1, hostapi.MaxIntentCount + 1} {
		_, err := h.client.StartIntent(ctx, hostapi.StartIntentRequest{Scope: h.client.Session(s.SessionID), CommandID: string(rune('a' + i)), Mode: hostapi.ModeInteractive, Limits: &hostapi.ExecutionLimits{MaxSteps: &limit}})
		if codeOf(t, err) != hostapi.CodeInvalidArgument {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	id, err := h.engine.RunIdentity(ctx, s.SessionID)
	if err != nil || id.Epoch != 0 || h.provider.calls.Load() != 0 {
		t.Fatalf("invalid intent reached run admission: %+v %v", id, err)
	}
}

func TestTypedMessagePageBoundsEscapedContentAndNeverSkips(t *testing.T) {
	text := strings.Repeat("<界", 1200)
	h := newHarness(t, nil, harnessOptions{})
	ctx := context.Background()
	s := h.session("small baseline")
	// Seed through the real SQLite Store; the projection needs no model or context budget.
	store, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for i := range 60 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if _, err := store.AppendMessage(ctx, s.SessionID, role, protocol.Message{Role: role, Content: text}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[int64]bool{}
	visible := 0
	var before int64
	for page := 0; ; page++ {
		out, err := h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(s.SessionID), Before: before, Limit: hostapi.MaxPageItems})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(out)
		if err != nil || len(encoded) > hostapi.MaxProjectionPageBytes {
			t.Fatalf("encoded page: %d, %v", len(encoded), err)
		}
		if page == 0 && !out.HasMore {
			t.Errorf("encoded byte bound did not shorten the page: %d bytes across %d rows", len(encoded), len(out.Messages))
		}
		for _, m := range out.Messages {
			if seen[m.Seq] {
				t.Fatalf("row %d repeated", m.Seq)
			}
			if m.Text == text {
				visible++
			}
			seen[m.Seq] = true
		}
		if !out.HasMore {
			break
		}
		if out.NextBefore <= 0 || before != 0 && out.NextBefore >= before || page > 4 {
			t.Fatalf("pagination did not progress: %+v", out.NextBefore)
		}
		before = out.NextBefore
	}
	if visible != 60 {
		t.Fatalf("fixture produced only %d large visible rows", visible)
	}
	core, err := h.engine.MessagePage(ctx, s.SessionID, -1, hostapi.MaxPageItems)
	if err != nil || core.HasMore || len(seen) != len(core.Messages) {
		t.Fatalf("typed=%d Core=%d more=%t err=%v", len(seen), len(core.Messages), core.HasMore, err)
	}
	for _, m := range core.Messages {
		if !seen[m.Seq] {
			t.Fatalf("row %d skipped", m.Seq)
		}
	}
}
