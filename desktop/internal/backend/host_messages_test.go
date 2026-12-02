package backend

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DT-04c: the conversation's transcript page comes from the Host's session.messages. Every row the
// Host carries is Core's own stored row, byte for byte; a row over the Host's message bound arrives as
// its size without content; paging continues from the oldest row; a withheld read grant refuses
// the page and nothing reads the transcript another way.
func TestHostMessagePageIsCoresTranscript(t *testing.T) {
	huge := strings.Repeat("a", hostapi.MaxMessageContentBytes+1024)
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
	core, err := r.engine.MessagePage(ctx, session.ID, -1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != len(core.Messages) || len(page.Messages) < 2 {
		t.Fatalf("Host page has %d rows, Core's has %d", len(page.Messages), len(core.Messages))
	}
	omitted := 0
	for i, row := range page.Messages {
		want := core.Messages[i]
		if row.SessionID != session.ID || row.Seq != want.Seq || row.Role != want.Role || row.Withheld != want.Withheld {
			t.Fatalf("row %d = %+v, Core's %+v", i, row, want)
		}
		if row.ContentOmitted {
			omitted++
			if row.JSON != nil || row.ContentBytes <= hostapi.MaxMessageContentBytes || len(want.JSON) <= hostapi.MaxMessageContentBytes {
				t.Fatalf("omitted row %d: %d content bytes, size %d (Core's row %d bytes)", i, len(row.JSON), row.ContentBytes, len(want.JSON))
			}
			continue
		}
		if !bytes.Equal(row.JSON, want.JSON) || row.ContentBytes != 0 {
			t.Fatalf("row %d JSON differs from Core's stored row: %s vs %s", i, row.JSON, want.JSON)
		}
	}
	if omitted != 1 {
		t.Fatalf("%d rows omitted, want the one oversized answer", omitted)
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

	r.host.embedded.SetGrants([]string{hostapi.CapSessionsWrite})
	if refused, err := r.MessagePage(ctx, session.ID, -1, 100); hostCode(err) != hostapi.CodePermissionDenied || len(refused.Messages) != 0 {
		t.Fatalf("page without the read grant = %d rows, err %v; want PERMISSION_DENIED", len(refused.Messages), err)
	}
	r.host.embedded.SetGrants(nil)
	if _, err := r.MessagePage(ctx, "session_missing", -1, 100); hostCode(err) != hostapi.CodeNotFound {
		t.Fatalf("page of an unknown session: err %v, want NOT_FOUND", err)
	}
}

// A page the Host trims by bytes (hasMore with fewer rows than asked) continues from its oldest row:
// paging the way the conversation does (before = the oldest loaded seq) reads every row exactly once.
func TestHostMessagePageTrimmedByBytesPagesEveryRowOnce(t *testing.T) {
	reply := strings.Repeat("b", 900<<10)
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
	for range 5 {
		if _, err := r.ContinueAgent(ctx, session.ID, "again", AgentConfig{Policy: "read-only", MaxSteps: 1}); err != nil {
			t.Fatal(err)
		}
		waitSessionsIdle(t, r, session.ID)
	}
	core, err := r.engine.MessagePage(ctx, session.ID, -1, 200)
	if err != nil || core.HasMore {
		t.Fatalf("Core page: %d rows hasMore %v err %v", len(core.Messages), core.HasMore, err)
	}

	page, err := r.MessagePage(ctx, session.ID, -1, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !page.HasMore || len(page.Messages) >= len(core.Messages) || page.NextBefore != page.Messages[0].Seq {
		t.Fatalf("newest page: %d of %d rows, hasMore %v, nextBefore %d; want a byte-trimmed page", len(page.Messages), len(core.Messages), page.HasMore, page.NextBefore)
	}
	var seqs []int64
	for pages := 0; ; pages++ {
		if pages > len(core.Messages) {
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
	if want := seqsOf(core.Messages, func(m Message) int64 { return m.Seq }); !slices.Equal(seqs, want) {
		t.Fatalf("paged seqs %v, Core's %v", seqs, want)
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
