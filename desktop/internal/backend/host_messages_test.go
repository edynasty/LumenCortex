package backend

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestPageMessageKeepsDisplayThoughtSeparate(t *testing.T) {
	for _, kind := range []string{hostapi.MessageKindAssistant, hostapi.MessageKindToolCall} {
		view := hostapi.MessageViewEntry{Kind: kind, ContentState: hostapi.ContentVisible, Text: "reply", DisplayThought: "public detail"}
		got := pageMessage("s", view)
		view.DisplayThought = ""
		plain := pageMessage("s", view)
		if got.DisplayThought != "public detail" || string(got.JSON) != string(plain.JSON) || !strings.Contains(string(got.JSON), "reply") {
			t.Fatalf("display detail changed the answer: %+v", got)
		}
		view.DisplayThought = "withdrawn"
		for _, state := range []string{hostapi.ContentWithheld, hostapi.ContentOmitted, hostapi.ContentUnavailable, "unknown"} {
			view.ContentState = state
			if got := pageMessage("s", view); got.DisplayThought != "" || strings.Contains(string(got.JSON), "withdrawn") {
				t.Fatalf("%s entry exposed a thought", state)
			}
		}
	}
}

func TestPageMessageOnlyCarriesPublicParts(t *testing.T) {
	for _, tt := range []struct {
		kind, state, reason, origin string
		want                        string
	}{
		{hostapi.MessageKindToolResult, hostapi.ContentOmitted, "detail_required", "", `{"role":"tool","content":"","name":"read_file","tool_call_id":"c1"}`},
		{hostapi.MessageKindRuntimeNotice, hostapi.ContentOmitted, "not_public_text", "completion_blocked", `{"role":"system","content":"","kind":"runtime_notice","origin":"completion_blocked"}`},
		{hostapi.MessageKindRuntimeNotice, hostapi.ContentVisible, "", "", `{"role":"system","content":"","kind":"runtime_notice","origin":"runtime_notice"}`},
		{hostapi.MessageKindTaskResult, hostapi.ContentVisible, "", "runtime_notice", `{"role":"system","content":"","kind":"task_result","origin":"runtime_notice"}`},
		{hostapi.MessageKindToolCall, hostapi.ContentWithheld, "", "", `{"role":"assistant","content":""}`},
		{hostapi.MessageKindToolResult, hostapi.ContentWithheld, "detail_required", "", `{"role":"tool","content":""}`},
		{hostapi.MessageKindToolResult, hostapi.ContentUnavailable, "detail_required", "", "null"},
		{hostapi.MessageKindToolResult, hostapi.ContentOmitted, "size", "", "null"},
		{hostapi.MessageKindToolResult, hostapi.ContentOmitted, "not_public_text", "", "null"},
		{hostapi.MessageKindRuntimeNotice, "future", "not_public_text", "", "null"},
		{hostapi.MessageKindToolCall, hostapi.ContentOmitted, "size", "", "null"},
	} {
		view := hostapi.MessageViewEntry{Kind: tt.kind, ContentState: tt.state, Omitted: tt.reason, Origin: tt.origin,
			Text: "private", DisplayThought: "private", RowBytes: 20000, ToolName: "read_file", ToolCallID: "c1",
			ToolCalls: []hostapi.MessageToolCallView{{ID: "c1", Name: "private"}}}
		got := pageMessage("s", view)
		if string(got.JSON) != tt.want || got.DisplayThought != "" || got.Withheld != (tt.state == hostapi.ContentWithheld) || got.ContentOmitted != (tt.want == "null") || (got.ContentOmitted && got.ContentBytes != view.RowBytes) {
			t.Fatalf("%s/%s/%s projected as %+v, want %s", tt.kind, tt.state, tt.reason, got, tt.want)
		}
	}
}

func TestPageMessageToolPreambleIsSeparateFromCalls(t *testing.T) {
	view := hostapi.MessageViewEntry{Kind: hostapi.MessageKindToolCall, ContentState: hostapi.ContentVisible,
		Text: "Checking files", DisplayThought: "public detail", ToolCalls: []hostapi.MessageToolCallView{{ID: "c1", Name: "read_file", ArgsBytes: 22}, {ID: "c2", Name: "list_dir"}}}
	got := pageMessage("s", view)
	var row viewRow
	if err := json.Unmarshal(got.JSON, &row); err != nil {
		t.Fatal(err)
	}
	if got.Role != "assistant" || row.Role != got.Role || row.Content == nil || *row.Content != view.Text || got.DisplayThought != view.DisplayThought || strings.Contains(string(got.JSON), view.DisplayThought) || len(row.ToolCalls) != 2 {
		t.Fatalf("incorrect assistant turn: %+v", got)
	}
	for i, call := range row.ToolCalls {
		if call.ID != view.ToolCalls[i].ID || call.Function.Name != view.ToolCalls[i].Name || call.Type != "function" {
			t.Fatalf("call %d: %+v", i, call)
		}
	}
}

// WorkGroup.test.tsx renders this same wire fixture. The daemon test checks the complete
// pair, not a hand-picked subset of fields: beyond what the call acts on and how it ended,
// no output, arguments or other detail may leak.
func assertProjectedToolTurn(t *testing.T, r *Runtime, sessionID string) {
	t.Helper()
	page, err := r.MessagePage(t.Context(), sessionID, -1, 100)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(page.Messages, func(m PageMessage) bool { return m.Role == "tool" })
	if i < 1 {
		t.Fatal("missing paired tool turn from session.messageViews")
	}
	pair := page.Messages[i-1 : i+1]
	for j := range pair {
		if pair[j].SessionID != sessionID || pair[j].Seq != int64(j+1) {
			t.Fatalf("unexpected tool turn at seq %d", pair[j].Seq)
		}
		pair[j].SessionID = "s"
	}
	wire, err := json.Marshal(pair)
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(wire, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(readFile(t, "testdata/tool-turn.json")), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("session.messageViews does not match the WorkGroup transcript: %s", wire)
	}
}

// DT-08: the conversation's transcript page comes from the Host's typed session.messageViews (the raw
// session.messages page is embedded-only). The user's words and the reply arrive as the page's row
// shape; a text over the projection's bound arrives as its size without content; paging continues from
// the oldest row; an unknown session is NOT_FOUND.
func TestHostMessagePageIsCoresTranscript(t *testing.T) {
	huge := strings.Repeat("a", hostapi.MaxProjectionTextBytesV111+1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		replyText(w, huge)
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "write a long answer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, session.ID)

	page, err := r.MessagePage(ctx, session.ID, -1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) < 2 {
		t.Fatalf("Host page has %d rows, want at least 2", len(page.Messages))
	}
	omitted := 0
	for i, row := range page.Messages {
		// MessageViewEntry.Seq is 0-based on the Host API 1.7 daemon projection.
		if row.SessionID != session.ID || row.Seq < 0 {
			t.Fatalf("row %d = %+v", i, row)
		}
		if row.ContentOmitted {
			omitted++
			if string(row.JSON) != "null" || row.ContentBytes <= hostapi.MaxProjectionTextBytesV111 {
				t.Fatalf("omitted row %d: %d content bytes, size %d", i, len(row.JSON), row.ContentBytes)
			}
			continue
		}
		if row.ContentBytes != 0 {
			t.Fatalf("row %d reports ContentBytes=%d without omission", i, row.ContentBytes)
		}
	}
	if omitted != 1 {
		t.Fatalf("%d rows omitted, want the one oversized answer", omitted)
	}
	if first := page.Messages[0]; first.Role != "user" || string(first.JSON) != `{"role":"user","content":"write a long answer"}` {
		t.Fatalf("the user's row = %s %s", first.Role, first.JSON)
	}

	// Paging: the page before the newest row holds the older rows and nothing newer.
	newest := page.Messages[len(page.Messages)-1].Seq
	older, err := r.MessagePage(ctx, session.ID, newest, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(older.Messages) != len(page.Messages)-1 || older.HasMore {
		t.Fatalf("the page before seq %d = %d rows (hasMore %v), want %d", newest, len(older.Messages), older.HasMore, len(page.Messages)-1)
	}
	for _, row := range older.Messages {
		if row.Seq >= newest {
			t.Fatalf("the page before seq %d holds seq %d", newest, row.Seq)
		}
	}
	if _, err := r.MessagePage(ctx, "session_missing", -1, 100); hostCode(err) != hostapi.CodeNotFound {
		t.Fatalf("page of an unknown session: err %v, want NOT_FOUND", err)
	}
}

// A page the Host trims by bytes (hasMore with fewer rows than asked) continues from its oldest row:
// paging the way the conversation does (before = the oldest loaded seq) reads every row strictly once.
func TestHostMessagePageTrimmedByBytesPagesEveryRowOnce(t *testing.T) {
	// Every reply stays under the projection's text bound, so enough turns exceed one page's bytes
	// (hostapi.MaxProjectionPageBytes = 512 KiB).
	reply := strings.Repeat("b", hostapi.MaxProjectionTextBytes-1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		replyText(w, reply)
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "long answers")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, session.ID)
	for range 40 {
		if _, err := r.ContinueAgent(ctx, session.ID, "again", AgentConfig{Policy: "read-only", MaxSteps: 1}); err != nil {
			t.Fatal(err)
		}
		waitSessionsIdle(t, r, session.ID)
	}
	page, err := r.MessagePage(ctx, session.ID, -1, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !page.HasMore || len(page.Messages) == 0 || page.NextBefore != page.Messages[0].Seq {
		t.Fatalf("newest page: %d rows, hasMore %v, nextBefore %d; want a byte-trimmed page", len(page.Messages), page.HasMore, page.NextBefore)
	}
	var seqs []int64
	for pages := 0; ; pages++ {
		if pages > 200 {
			t.Fatal("paging does not end")
		}
		seqs = append(seqsOf(page.Messages, func(m PageMessage) int64 { return m.Seq }), seqs...)
		if !page.HasMore {
			break
		}
		if page, err = r.MessagePage(ctx, session.ID, page.Messages[0].Seq, 200); err != nil {
			t.Fatal(err)
		}
	}
	// Strictly increasing seqs with no duplicates or gaps across the full transcript.
	if !slices.IsSorted(seqs) {
		t.Fatalf("paged seqs are not sorted: %v", seqs)
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			t.Fatalf("paged seqs have duplicate or gap at %d: %v", i, seqs)
		}
	}
	if seqs[0] != 0 {
		t.Fatalf("paged seqs do not start at 0: %v", seqs)
	}
}

// seqsOf lists the rows' seqs in order.
func seqsOf[T any](rows []T, seq func(T) int64) []int64 {
	out := make([]int64, len(rows))
	for i, row := range rows {
		out[i] = seq(row)
	}
	return out
}
