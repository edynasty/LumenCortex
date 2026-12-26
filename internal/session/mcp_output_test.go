package session

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestMCPOutputAuthorizationRequiresVisibleIssuedReceipt(t *testing.T) {
	ctx := t.Context()
	store := provStore(t)
	for _, id := range []string{"source", "reader", "other"} {
		gapSession(t, store, id, "idle", "")
	}
	sourceThread(t, store, "source")
	const tool = "mcp__browser__snapshot"
	const handle = "out_0123456789abcdef0123456789abcdef"
	const receipt = `{"truncated":true,"total":95000,"kept":95000,"outputId":"` + handle + `","read_output":{"handle":"` + handle + `","offset":0}}`
	userRow(t, store, "reader", protocol.Message{Content: "read source"})
	calls := []protocol.ToolCall{{ID: "issued", Name: tool, Arguments: json.RawMessage(`{}`)}, {ID: "echo", Name: tool, Arguments: json.RawMessage(`{}`)}}
	if _, err := answer(t, store, "reader", "request", 0, protocol.Message{Role: "assistant", ToolCalls: calls}); err != nil {
		t.Fatal(err)
	}
	seq, _, err := store.CommitToolResult(ctx, ToolCommit{
		SessionID: "reader", RunID: "run1",
		Message: protocol.Message{Role: "tool", Name: tool, ToolCallID: "issued", Content: receipt + "\n\n[hook] advice"},
		Edges:   []DerivedEdge{{Kind: "message", TargetRef: "tool:request:issued", SourceKind: SourceSession, SourceRef: "source", OriginClass: OriginAgentGen, DerivedFrom: "session:source@" + strconv.FormatInt(newest(t, store, "source"), 10), LineageComplete: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Even a verbatim structured quotation in a real second call must not
	// replace the original issuer after revocation or removal.
	gapRow(t, store, "reader", "tool", protocol.Message{Name: tool, ToolCallID: "echo", Content: `{"structuredContent":` + receipt + `}`})
	check := func(id string, want bool) {
		t.Helper()
		if visible, err := store.VisibleMCPOutput(ctx, id, handle); err != nil || visible != want {
			t.Fatalf("%s: visible=%t, err=%v, want %t", id, visible, err, want)
		}
	}
	check("reader", true)
	userRow(t, store, "other", protocol.Message{Content: receipt})
	gapRow(t, store, "other", "tool", protocol.Message{Name: tool, ToolCallID: "orphan", Content: receipt})
	if _, err := answer(t, store, "other", "forgeries", 0, protocol.Message{Role: "assistant", ToolCalls: calls}); err != nil {
		t.Fatal(err)
	}
	gapRow(t, store, "other", "tool", protocol.Message{Name: tool, ToolCallID: "not-this-call", Content: receipt})
	gapRow(t, store, "other", "tool", protocol.Message{Name: tool, ToolCallID: "issued", Content: `{"content":[]}` + "\n[hook] " + receipt})
	gapRow(t, store, "other", "tool", protocol.Message{Name: protocol.ToolBash, ToolCallID: "echo", Content: receipt})
	check("other", false)
	rev, err := store.RevokeSession(ctx, "source", "user_revoked")
	if err != nil {
		t.Fatal(err)
	}
	check("reader", false)
	if err := store.AcknowledgeProjection(ctx, "reader", rev.Epoch); err != nil {
		t.Fatal(err)
	}
	p, err := store.Projection(ctx, "reader")
	if err != nil || p.Open || p.Isolated != "" || len(p.Withheld) != 1 || p.Withheld[0] != seq {
		t.Fatalf("expected just the issuer to be withheld: %+v, %v", p, err)
	}
	check("reader", false)
	if _, err := store.db.ExecContext(ctx, `UPDATE session_messages SET json=json_set(json,'$.content',?) WHERE session_id='reader' AND seq=?`, RemovedContent, seq); err != nil {
		t.Fatal(err)
	}
	check("reader", false)
}
