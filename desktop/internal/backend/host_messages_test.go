package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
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

// DT-08: the conversation's transcript page comes from the Host's typed session.messageViews (the raw
// session.messages page is embedded-only). The user's words and the reply arrive as the page's row
// shape; a text over the projection's bound arrives as its size without content; paging continues from
// the oldest row; an unknown session is NOT_FOUND.
func TestHostMessagePageIsCoresTranscript(t *testing.T) {
	huge := strings.Repeat("a", hostapi.MaxProjectionTextBytes+1024)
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
			if string(row.JSON) != "null" || row.ContentBytes <= hostapi.MaxProjectionTextBytes {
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
