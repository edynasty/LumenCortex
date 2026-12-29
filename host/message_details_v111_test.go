package host_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// A 1.11 client that may read call details sees what each call acted on and how it ended, also for rows
// whose arguments or output are too large to carry, and an answer past the old text bound. An older
// client and one without the detail grant see neither.
func TestMessageViewsNameWhatCallsDid(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := t.Context()
	id := h.session("details").SessionID
	store := must[*session.Store](t)(session.Open(h.engine.StateInfo().Path))
	defer store.Close()
	add := func(m protocol.Message) {
		t.Helper()
		if _, err := store.AppendMessage(ctx, id, m.Role, m); err != nil {
			t.Fatal(err)
		}
	}
	large := strings.Repeat("x", 200<<10)
	write := must[[]byte](t)(json.Marshal(map[string]string{"path": "big.txt", "content": large}))
	add(protocol.Message{Role: "assistant", Content: "Writing.", ToolCalls: []protocol.ToolCall{
		{ID: "w", Name: "write_file", Arguments: write},
		{ID: "b", Name: "bash", Arguments: json.RawMessage(`{"command":"go test ./..."}`)},
	}})
	add(protocol.Message{Role: "tool", ToolCallID: "w", Name: "write_file", Content: `{"path":"big.txt","bytes":204800}`})
	add(protocol.Message{Role: "tool", ToolCallID: "b", Name: "bash", Content: `{"exitCode":1,"durationNanos":2000000000,"stdout":"` + large + `"}`})
	answer := strings.Repeat("界", 10<<10)
	add(protocol.Message{Role: "assistant", Content: answer})

	page := must[hostapi.MessageViewsPage](t)(h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(id), Limit: 4}))
	if len(page.Messages) != 4 {
		t.Fatalf("page %+v", page)
	}
	calls, written, ran, reply := page.Messages[0], page.Messages[1], page.Messages[2], page.Messages[3]
	if calls.Kind != hostapi.MessageKindToolCall || calls.Text != "Writing." || len(calls.ToolCalls) != 2 ||
		calls.ToolCalls[0].Target != "big.txt" || calls.ToolCalls[0].ArgsBytes < len(large) || calls.ToolCalls[1].Target != "go test ./..." {
		t.Errorf("calls %+v", calls)
	}
	if written.ToolCallID != "w" || written.ToolOutcome != hostapi.ToolOutcomeOK || written.ToolExitCode != nil {
		t.Errorf("write result %+v", written)
	}
	if ran.ToolCallID != "b" || ran.ToolOutcome != hostapi.ToolOutcomeFailed || ran.ToolExitCode == nil || *ran.ToolExitCode != 1 || ran.ToolDurationMS != 2000 || ran.Text != "" {
		t.Errorf("command result %+v", ran)
	}
	if reply.Text != answer {
		t.Errorf("answer of %d bytes: state=%s text=%d", len(answer), reply.ContentState, len(reply.Text))
	}

	request := must[[]byte](t)(json.Marshal(hostapi.MessageViewsRequest{Scope: h.client.Session(id), Limit: 4}))
	old := h.newTransport(t)
	must[json.RawMessage](t)(old.Call(ctx, hostapi.MethodHandshake, json.RawMessage(`{"hostApi":"1.9","clientName":"old"}`)))
	raw := must[json.RawMessage](t)(old.Call(ctx, hostapi.MethodMessageViews, request))
	h.server.SetGrants([]string{hostapi.CapMessageViews})
	ungranted := must[json.RawMessage](t)(h.server.Call(ctx, hostapi.MethodMessageViews, request))
	for name, raw := range map[string]json.RawMessage{"1.9": raw, "no detail grant": ungranted} {
		for _, detail := range []string{"big.txt", "go test", "target", "toolOutcome", "toolExitCode", "toolDurationMs"} {
			if strings.Contains(string(raw), `"`+detail) || strings.Contains(string(raw), detail+`"`) {
				t.Errorf("%s carries %s", name, detail)
			}
		}
	}
	if strings.Contains(string(raw), "界") || !strings.Contains(string(ungranted), "界") {
		t.Error("the text bound did not follow the negotiated version")
	}
}

// Escaping can grow one text past a whole page: the row is named, and paging goes on.
func TestMessageViewsNameARowPastThePage(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := t.Context()
	id := h.session("escaped").SessionID
	store := must[*session.Store](t)(session.Open(h.engine.StateInfo().Path))
	defer store.Close()
	for _, m := range []protocol.Message{
		{Role: "assistant", Content: "older"},
		{Role: "assistant", Content: strings.Repeat("\x01", 9<<10) + strings.Repeat("<", 50<<10), ToolCalls: manyCalls(400)},
	} {
		if _, err := store.AppendMessage(ctx, id, m.Role, m); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	for before := int64(0); ; {
		page := must[hostapi.MessageViewsPage](t)(h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(id), Before: before}))
		for i := len(page.Messages) - 1; i >= 0; i-- {
			seen = append(seen, page.Messages[i].ContentState+":"+page.Messages[i].Omitted)
		}
		if before = page.NextBefore; !page.HasMore {
			break
		}
	}
	if len(seen) < 2 || seen[0] != "omitted:size" || seen[1] != "visible:" {
		t.Fatalf("rows newest first: %v", seen)
	}
}

func manyCalls(n int) []protocol.ToolCall {
	calls := make([]protocol.ToolCall, n)
	for i := range calls {
		calls[i] = protocol.ToolCall{ID: "c", Name: "read_file", Arguments: json.RawMessage(`{"path":"` + strings.Repeat("&", 230) + `"}`)}
	}
	return calls
}
