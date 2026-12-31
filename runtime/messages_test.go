package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func BenchmarkHostMessageDisplayBudget(b *testing.B) {
	for _, size := range []int{session.MaxDisplayThoughtBytes, MaxHostDisplayThought} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			store, err := session.Open(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer store.Close()
			ctx := b.Context()
			if err := store.Create(ctx, session.Session{ID: "display", Status: "completed"}); err != nil {
				b.Fatal(err)
			}
			db, err := sql.Open("sqlite3", store.Path())
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			if _, err := db.ExecContext(ctx, `WITH RECURSIVE numbered(seq) AS (
				VALUES(0) UNION ALL SELECT seq+1 FROM numbered WHERE seq+1 < ?)
				INSERT INTO session_messages(session_id,seq,role,json,reasoning_text)
				SELECT 'display',seq,'assistant','{"role":"assistant","content":"answer"}',? FROM numbered`,
				MaxHostProjectionItems, strings.Repeat("x", size)); err != nil {
				b.Fatal(err)
			}
			e := Engine{store: store}
			q := HostMessageQuery{Before: -1, Limit: MaxHostProjectionItems, IncludeDisplayThoughts: true}
			b.ReportAllocs()
			for b.Loop() {
				page, err := e.HostMessagePage(ctx, "display", q)
				if err != nil || len(page.Messages) == 0 || page.HasMore != (size <= MaxHostDisplayThought) {
					b.Fatalf("page: %d messages, more=%t, %v", len(page.Messages), page.HasMore, err)
				}
			}
		})
	}
}

func TestHostDisplayUTF8PageBoundary(t *testing.T) {
	ctx := t.Context()
	e := openTestEngine(t)
	h := newTestSession(t, e, "display")
	db, err := sql.Open("sqlite3", e.store.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const answer = `{"role":"assistant","content":"ok"}`
	thought := strings.Repeat("界", MaxHostDisplayThought/3) + "a"
	for i, text := range []string{thought, thought + "é", thought} {
		if _, err := db.ExecContext(ctx, `INSERT INTO session_messages(session_id,seq,role,json,reasoning_text)
			VALUES(?,?,'assistant',?,?)`, h.ID, i+1, answer, text); err != nil {
			t.Fatal(err)
		}
	}
	const cost = maxHostProjectionOverhead + len(answer)
	read := func(before int64, budget int) HostMessagePage {
		t.Helper()
		p, err := e.HostMessagePage(ctx, h.ID, HostMessageQuery{Before: before, Limit: 3, MaxPageBytes: budget, IncludeDisplayThoughts: true})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := read(-1, 3*cost+2*len(thought)-1)
	if !p.HasMore || p.NextBefore != 2 || len(p.Messages) != 2 || p.Messages[0].DisplayThought != "" ||
		p.Messages[0].Text != "ok" || p.Messages[1].DisplayThought != thought {
		t.Fatal("over-limit detail truncated, or first non-fitting record not deferred intact")
	}
	older := read(p.NextBefore, cost+len(thought))
	if len(older.Messages) != 1 || older.Messages[0].Seq != 1 || older.Messages[0].DisplayThought != thought {
		t.Fatal("continuation lost a complete detail at the exact UTF-8 byte limit")
	}
	small := read(-1, cost+len(thought)-1)
	if len(small.Messages) != 1 || small.NextBefore != 3 || !small.HasMore || small.Messages[0].Text != "ok" || small.Messages[0].DisplayThought != "" {
		t.Fatal("newest answer must progress without its detail if even one byte over budget")
	}
}

func TestHostToolPreambleHasAnExplicitSizeBoundary(t *testing.T) {
	content := strings.Repeat("a", MaxHostMessageText-2) + "界"
	msg := protocol.Message{Role: "assistant", Content: content, ToolCalls: []protocol.ToolCall{tc("c", "read_file", `{"path":"private"}`)}}
	body, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	row := session.Message{Role: msg.Role, JSON: body}
	if m := projectHostRow(row, MaxHostMessageText, true); m.Kind != HostMessageToolCall || m.ContentState != HostContentOmitted || m.Omitted != "size" || m.TextBytes != len(content) || m.Text != "" {
		t.Fatalf("oversized preamble: kind=%q state=%q reason=%q bytes=%d text=%d", m.Kind, m.ContentState, m.Omitted, m.TextBytes, len(m.Text))
	}
	if m := projectHostRow(row, len(content), true); m.ContentState != HostContentVisible || m.Text != content || len(m.ToolCalls) != 1 || m.ToolCalls[0].ID != "c" {
		t.Fatal("preamble at the byte limit lost its text or call")
	}

	// The paged reader skips oversized stored JSON entirely: it can only report the role and row size.
	e := openTestEngine(t)
	h := newTestSession(t, e, "read")
	if _, err := e.store.AppendMessage(t.Context(), h.ID, msg.Role, msg); err != nil {
		t.Fatal(err)
	}
	page, err := e.HostMessagePage(t.Context(), h.ID, HostMessageQuery{Before: -1, Limit: 1, IncludeDisplayThoughts: true})
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("oversized page: %d rows, %v", len(page.Messages), err)
	}
	if m := page.Messages[0]; m.ContentState != HostContentOmitted || m.Omitted != "size" || m.RowBytes != len(body) || m.Text != "" || m.DisplayThought != "" || len(m.ToolCalls) != 0 {
		t.Fatal("oversized stored row lost its omission marker or carried content")
	}
}

func TestDisplayHistoryIsOptInBoundedAndFenced(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/a"},"title":{"enabled":false},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "inspect files")
	ctx := t.Context()
	const detail = "display-"
	long := detail + strings.Repeat("z", MaxHostDisplayThought)
	bindRef(e, "a", &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			req.OnDelta(protocol.StreamDelta{Thought: detail + "tool"})
			return toolCalls(tc("call", "list_dir", `{"path":"."}`)), nil
		}
		req.OnDelta(protocol.StreamDelta{Thought: long})
		return finalResponse("reply"), nil
	}})
	if result := run(t, e, h.ID, AgentOptions{Interactive: true, MaxSteps: 3}); result.Final != "reply" {
		t.Fatalf("run: %s", result.Status)
	}
	last, err := e.DisplayMessagePage(ctx, h.ID, -1, 1)
	if err != nil || len(last.DisplayThoughts) != 1 || last.DisplayThoughts[last.NextBefore] != long {
		t.Fatalf("wrong tail detail: %d rows, %v", len(last.DisplayThoughts), err)
	}
	older, err := e.DisplayMessagePage(ctx, h.ID, last.NextBefore, 100)
	if err != nil || len(older.DisplayThoughts) != 1 {
		t.Fatalf("older details: %v %v", older.DisplayThoughts, err)
	}
	plain, err := e.MessagePage(ctx, h.ID, -1, 100)
	if err != nil || len(plain.DisplayThoughts) != 0 {
		t.Fatalf("ordinary transcript read display details: %v", err)
	}
	q := HostMessageQuery{Before: -1}
	read := func() HostMessagePage {
		t.Helper()
		page, err := e.HostMessagePage(ctx, h.ID, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	baseline := read()
	q.IncludeDisplayThoughts = true
	shown := read()
	toolIndex := -1
	for i, m := range shown.Messages {
		if baseline.Messages[i].DisplayThought != "" || baseline.Messages[i].Text != m.Text {
			t.Fatal("display detail crossed into ordinary host projection or changed the answer")
		}
		switch m.Kind {
		case HostMessageToolCall:
			toolIndex = i
			if m.DisplayThought != detail+"tool" || older.DisplayThoughts[m.Seq] != m.DisplayThought {
				t.Fatal("tool step lost its own display detail")
			}
		case HostMessageAssistant:
			if m.Text != "reply" || m.DisplayThought != "" {
				t.Fatal("oversized detail truncated or displaced the answer")
			}
		default:
			if m.DisplayThought != "" {
				t.Fatal("detail attached to a non-assistant row")
			}
		}
	}
	if toolIndex < 0 || toolIndex+1 >= len(shown.Messages) {
		t.Fatal("tool step or result missing")
	}
	// The rows alone fit exactly, but the tool step's detail moves it to the next page.
	for _, m := range shown.Messages[toolIndex:] {
		q.MaxPageBytes += maxHostProjectionOverhead + m.RowBytes
	}
	newest := read()
	if !newest.HasMore || newest.NextBefore != shown.Messages[toolIndex+1].Seq {
		t.Fatalf("unexpected display cursor %d", newest.NextBefore)
	}
	q.Before = newest.NextBefore
	previous := read()
	if len(previous.Messages) == 0 || previous.Messages[len(previous.Messages)-1].DisplayThought != detail+"tool" {
		t.Fatal("display budget skipped the tool step")
	}
	q.Before, q.MaxPageBytes = -1, 0
	for _, page := range []any{last, older, plain, shown} {
		raw, err := json.Marshal(page)
		if err != nil || strings.Contains(string(raw), detail) {
			t.Fatalf("display text leaked into JSON export: %v", err)
		}
	}
	if _, err := e.RevokeSource(ctx, SourceSession, h.ID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	fenced, err := e.DisplayMessagePage(ctx, h.ID, -1, 100)
	if err != nil || len(fenced.DisplayThoughts) != 0 {
		t.Fatalf("revoked display history: %v", err)
	}
	for _, m := range read().Messages {
		if m.DisplayThought != "" || m.ContentState != HostContentUnavailable {
			t.Fatalf("revoked row %d exposed content", m.Seq)
		}
	}
}

func TestMessagePageLoadsNewestThenOlderWithoutOverlap(t *testing.T) {
	engine, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	handle, err := engine.NewSession(context.Background(), SessionOptions{Goal: "paging"})
	if err != nil {
		t.Fatal(err)
	}
	// NewSession wrote seq 0; add rows 1..249 straight to the store.
	for i := 1; i < 250; i++ {
		if _, err := engine.store.AppendMessage(context.Background(), handle.ID, "user", map[string]string{
			"content": fmt.Sprintf("message-%03d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	first, err := engine.MessagePage(context.Background(), handle.ID, -1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != 100 || !first.HasMore {
		t.Fatalf("first=%#v", first)
	}
	if first.Messages[0].Seq != 150 || first.Messages[99].Seq != 249 {
		t.Fatalf("first seq range=%d..%d", first.Messages[0].Seq, first.Messages[99].Seq)
	}

	second, err := engine.MessagePage(context.Background(), handle.ID, first.NextBefore, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 100 || !second.HasMore {
		t.Fatalf("second=%#v", second)
	}
	if second.Messages[0].Seq != 50 || second.Messages[99].Seq != 149 {
		t.Fatalf("second seq range=%d..%d", second.Messages[0].Seq, second.Messages[99].Seq)
	}

	third, err := engine.MessagePage(context.Background(), handle.ID, second.NextBefore, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Messages) != 50 || third.HasMore {
		t.Fatalf("third=%#v", third)
	}
	if third.Messages[0].Seq != 0 || third.Messages[49].Seq != 49 {
		t.Fatalf("third seq range=%d..%d", third.Messages[0].Seq, third.Messages[49].Seq)
	}
}
