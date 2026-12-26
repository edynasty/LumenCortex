package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestExplicitCompactionHandoff(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/a","smol":"test/b"},"title":{"enabled":false},"compaction":{"keepRecentTokens":2000},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{"limit":{"context":64000,"output":2048}},"b":{}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "recover the contract")
	ctx := t.Context()
	compactHistory(t, e, h.ID, 28)
	count := rowCount(t, h)
	judge := &exitProvider{fn: func(_ context.Context, n int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n != 1 || len(r.Tools) != 0 || len(r.Echo) != 0 || len(r.Messages) != 2 || !strings.Contains(r.Messages[0].Content, "handoff") || !strings.Contains(r.Messages[1].Content, "review api") || strings.Contains(r.Messages[1].Content, "history-turn-27") {
			t.Errorf("invalid maintenance call %d", n)
		}
		return finalResponse(`{"goal":"G","decisions":"retain the published endpoint","changes":"api.go","pending":"probe legacy clients"}`), nil
	}}
	bindRef(e, "b", judge)
	before := taskStateOf(t, e, h.ID)
	report, err := e.CompactContextWith(ctx, h.ID, "test/a", "summary", "review api")
	if err != nil || report.Before <= report.After || report.Method != "summary" || judge.n != 1 || rowCount(t, h) != count || taskStateOf(t, e, h.ID).WindowStartSeq <= before.WindowStartSeq {
		t.Fatalf("manual summary %+v %v, calls %d", report, err, judge.n)
	}
	if n := countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='compaction' AND state='answered' AND last_seq>=first_seq`, h.ID); n != 1 {
		t.Fatalf("no bounded handoff admission: %d", n)
	}
	var requests []string
	main := &exitProvider{fn: func(_ context.Context, _ int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		raw, _ := json.Marshal(r.Messages)
		requests = append(requests, string(raw))
		return finalResponse("ok"), nil
	}}
	bindRef(e, "a", main)
	for _, input := range []string{"continue", "new subject"} {
		if r := run(t, e, h.ID, AgentOptions{Interactive: true, Input: input}); r.Status != "completed" {
			t.Fatal(r.Status)
		}
		if input == "continue" {
			if _, err := e.ResetContext(ctx, h.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(requests) != 2 || !strings.Contains(requests[0], "retain the published endpoint") || strings.Contains(requests[0], "history-turn-00") || !strings.Contains(requests[0], "history-turn-27") || strings.Contains(requests[1], "retain the published endpoint") {
		t.Fatal("handoff absent, original prefix replayed or reset resurrected summary")
	}
}
