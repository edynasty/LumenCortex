package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func watchLive(t *testing.T, e *Engine, id string) *LiveReplyWatch {
	t.Helper()
	w, err := e.WatchLiveReply(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w
}

func nextLive(t *testing.T, w *LiveReplyWatch) LiveReplyItem {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	item, err := w.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func wantLive(t *testing.T, w *LiveReplyWatch, want LiveReplyItem) {
	t.Helper()
	if got := nextLive(t, w); got != want {
		t.Fatalf("live item %+v, want %+v", got, want)
	}
}

func wantQuiet(t *testing.T, w *LiveReplyWatch) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*liveReplyPace)
	defer cancel()
	if item, err := w.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected live item %+v %v", item, err)
	}
}

// Every reader keeps its own place in one copy: an early one gets increments, a late one starts with
// everything written so far, and each learns which transcript row the answer it shows became.
func TestLiveReplyReadersKeepTheirOwnPlace(t *testing.T) {
	e := openTestEngine(t)
	id := newTestSession(t, e, "live").ID
	early := watchLive(t, e, id)
	wantQuiet(t, early)

	end := e.replies.begin(id)
	send := e.replies.observer(id, true, nil)
	send(protocol.StreamDelta{Thought: "weigh it", LiveOnly: true})
	send(protocol.StreamDelta{Text: "Hel"})
	wantLive(t, early, LiveReplyItem{Kind: LiveReplyAppend, Attempt: 1, Text: "Hel", Thought: "weigh it"})
	send(protocol.StreamDelta{Text: "lo"})
	wantLive(t, early, LiveReplyItem{Kind: LiveReplyAppend, Attempt: 1, Text: "lo"})
	late, slow := watchLive(t, e, id), watchLive(t, e, id)
	wantLive(t, late, LiveReplyItem{Kind: LiveReplyAppend, Attempt: 1, Text: "Hello", Thought: "weigh it"})
	wantLive(t, slow, LiveReplyItem{Kind: LiveReplyAppend, Attempt: 1, Text: "Hello", Thought: "weigh it"})

	// The tool call being written is a state, so skipped counts are never replayed.
	send(protocol.StreamDelta{Tool: "write", ToolBytes: 10})
	send(protocol.StreamDelta{Tool: "write", ToolBytes: 900})
	wantLive(t, early, LiveReplyItem{Kind: LiveReplyAppend, Attempt: 1, Tool: "write", ToolBytes: 900})
	send(protocol.StreamDelta{Committed: true, Seq: 4})
	wantLive(t, early, LiveReplyItem{Kind: LiveReplyStored, Attempt: 1, Seq: 4})
	wantQuiet(t, early)
	wantQuiet(t, watchLive(t, e, id)) // the transcript already has the answer

	// An answer without anything to show neither appears nor moves the stored row of another one.
	send(protocol.StreamDelta{Committed: true, Seq: 6})
	send(protocol.StreamDelta{Reset: true})
	wantQuiet(t, early)
	send(protocol.StreamDelta{Text: "second"})
	wantLive(t, late, LiveReplyItem{Kind: LiveReplyStored, Attempt: 1, Seq: 4})
	wantLive(t, late, LiveReplyItem{Kind: LiveReplyAppend, Attempt: 2, Text: "second"})

	// A reader that slept through a whole answer still learns the row of the one it shows, and
	// continues with the newest.
	send(protocol.StreamDelta{Committed: true, Seq: 8})
	send(protocol.StreamDelta{Text: "third"})
	wantLive(t, slow, LiveReplyItem{Kind: LiveReplyStored, Attempt: 1, Seq: 4})
	wantLive(t, slow, LiveReplyItem{Kind: LiveReplyAppend, Attempt: 3, Text: "third"})

	// A discarded attempt is withdrawn; the retry is a new answer, never a continuation.
	send(protocol.StreamDelta{Reset: true})
	wantLive(t, slow, LiveReplyItem{Kind: LiveReplyReset, Attempt: 3})
	send(protocol.StreamDelta{Text: "retry"})
	got := nextLive(t, slow)
	if got.Text != "retry" || got.Attempt == 3 {
		t.Fatalf("retry continued a discarded answer: %+v", got)
	}

	// The copy ends with the run, and nothing is kept for a session nobody watches.
	end()
	wantLive(t, slow, LiveReplyItem{Kind: LiveReplyReset, Attempt: got.Attempt})
	send(protocol.StreamDelta{Text: "after the run"})
	wantQuiet(t, slow)
	for _, w := range []*LiveReplyWatch{early, late, slow} {
		w.Close()
	}
	e.replies.mu.Lock()
	defer e.replies.mu.Unlock()
	for id, r := range e.replies.sessions {
		if r.running || len(r.watches) != 1 || len(r.text) != 0 {
			t.Fatalf("live copy of %s outlived its run: %+v", id, r)
		}
	}
}

// The copy is bounded whatever the model writes: an item always fits a stream frame, characters stay
// whole, and a short delta after the bound never fills the gap a long one left.
func TestLiveReplyIsBounded(t *testing.T) {
	e := openTestEngine(t)
	id := newTestSession(t, e, "live").ID
	end := e.replies.begin(id)
	defer end()
	send := e.replies.observer(id, false, nil)
	send(protocol.StreamDelta{Thought: "features.reasoningStream is off"})
	w := watchLive(t, e, id)
	wantQuiet(t, w)

	chunk := strings.Repeat("<文>", 2000)
	for range 40 {
		send(protocol.StreamDelta{Text: chunk})
	}
	send(protocol.StreamDelta{Text: "!"})
	var text strings.Builder
	for {
		item := nextLive(t, w)
		if item.Kind != LiveReplyAppend || item.Thought != "" || !utf8.ValidString(item.Text) {
			t.Fatalf("bad item %+v", item)
		}
		if raw, err := json.Marshal(item); err != nil || len(raw) >= 64<<10 {
			t.Fatalf("an item needs %d bytes: %v", len(raw), err)
		}
		text.WriteString(item.Text)
		if item.Truncated {
			break
		}
	}
	if n := text.Len(); n > maxLiveReplyText || n < maxLiveReplyText-utf8.UTFMax || !strings.HasPrefix(strings.Repeat(chunk, 40), text.String()) {
		t.Fatalf("the live text is not a whole prefix of the answer: %d bytes", n)
	}
	wantQuiet(t, w)
}

// The provider names the tool, so the name counts too: with it and every byte of the text escaped, an
// item still fits a stream frame.
func TestLiveReplyItemFitsAFrameWhateverTheToolIsCalled(t *testing.T) {
	e := openTestEngine(t)
	id := newTestSession(t, e, "live").ID
	defer e.replies.begin(id)()
	w := watchLive(t, e, id)
	name := strings.Repeat("\x01界", 40<<10)
	e.replies.observer(id, true, nil)(protocol.StreamDelta{Text: strings.Repeat("\x01", maxLiveReplyItem), Tool: name, ToolBytes: 1 << 62})
	item := nextLive(t, w)
	raw, err := json.Marshal(item)
	if err != nil || len(raw) >= 64<<10 || len(item.Text) != maxLiveReplyItem {
		t.Fatalf("%d bytes of text need %d bytes: %v", len(item.Text), len(raw), err)
	}
	if n := len(item.Tool); n > maxLiveReplyTool || n < maxLiveReplyTool-utf8.UTFMax || !strings.HasPrefix(name, item.Tool) || !utf8.ValidString(item.Tool) {
		t.Fatalf("tool name of %d bytes", n)
	}
}

// Through a real run: the text is readable while the model still writes, the stored item names the
// assistant row that completes it, a cancelled answer is withdrawn, and private reasoning stays out of
// the database.
func TestLiveReplyOfARun(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/a"},"title":{"enabled":false},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "stream it")
	seen := make(chan struct{})
	blocked := make(chan struct{})
	bindRef(e, "a", &exitProvider{fn: func(ctx context.Context, n int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		r.OnDelta(protocol.StreamDelta{Thought: "raw-private", LiveOnly: true})
		r.OnDelta(protocol.StreamDelta{Text: "partial"})
		if n == 1 {
			select {
			case <-seen:
			case <-ctx.Done():
				return protocol.ProviderResponse{}, ctx.Err()
			}
			r.OnDelta(protocol.StreamDelta{Text: " answer"})
			return finalResponse("partial answer"), nil
		}
		close(blocked)
		<-ctx.Done()
		return protocol.ProviderResponse{}, ctx.Err()
	}})
	w := watchLive(t, e, h.ID)
	ran := make(chan AgentResult, 1)
	go func() {
		result, _ := e.RunAgent(t.Context(), h.ID, AgentOptions{Interactive: true})
		ran <- result
	}()
	var text, thought string
	first := nextLive(t, w)
	text, thought = first.Text, first.Thought
	for text != "partial" {
		item := nextLive(t, w)
		text, thought = text+item.Text, thought+item.Thought
	}
	close(seen)
	item := nextLive(t, w)
	for ; item.Kind == LiveReplyAppend; item = nextLive(t, w) {
		text += item.Text
	}
	if !strings.HasPrefix("partial answer", text) || thought != "raw-private" {
		t.Fatalf("live text %q thought %q", text, thought)
	}
	if result := <-ran; result.Final != "partial answer" {
		t.Fatalf("run ended %s", result.Status)
	}
	seq, err := e.store.NewestMessageSeq(t.Context(), h.ID)
	if err != nil || item != (LiveReplyItem{Kind: LiveReplyStored, Attempt: first.Attempt, Seq: seq}) {
		t.Fatalf("ended with %+v, newest row %d %v", item, seq, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		result, _ := e.RunAgent(ctx, h.ID, AgentOptions{Interactive: true, Input: "again"})
		ran <- result
	}()
	<-blocked
	shown := nextLive(t, w)
	cancel()
	for item = nextLive(t, w); item.Kind == LiveReplyAppend; item = nextLive(t, w) {
	}
	if item != (LiveReplyItem{Kind: LiveReplyReset, Attempt: shown.Attempt}) {
		t.Fatalf("a cancelled answer ended with %+v", item)
	}
	<-ran
	if n := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND (instr(json, 'raw-private') OR instr(coalesce(reasoning_text, ''), 'raw-private'))`, h.ID); n != 0 {
		t.Fatal("live-only reasoning reached SQLite")
	}
}

// A fence ends an open watch and refuses a new one, so a revoked session shows nothing more.
func TestLiveReplyStopsAtAFence(t *testing.T) {
	e := openTestEngine(t)
	id := newTestSession(t, e, "live").ID
	end := e.replies.begin(id)
	defer end()
	w := watchLive(t, e, id)
	fenceSession(t, e, id)
	e.replies.observer(id, true, nil)(protocol.StreamDelta{Text: "revoked"})
	if item, err := w.Next(t.Context()); !errors.Is(err, session.ErrFenced) || item != (LiveReplyItem{}) {
		t.Fatalf("a fenced session delivered %+v %v", item, err)
	}
	if _, err := e.WatchLiveReply(t.Context(), id); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("watch of a fenced session: %v", err)
	}
}

// Readers of several sessions pull while their runs write. A run never waits for them: one that is
// behind when the answer is stored holds a prefix of it and learns the row. Run with -race.
func TestLiveReplyConcurrentReaders(t *testing.T) {
	e := openTestEngine(t)
	var wg sync.WaitGroup
	for i := range 4 {
		id := newTestSession(t, e, "live").ID
		end := e.replies.begin(id)
		seq := int64(i + 1)
		var reading sync.WaitGroup
		for range 3 {
			w := watchLive(t, e, id)
			reading.Add(1)
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer w.Close()
				item, err := w.Next(t.Context())
				reading.Done()
				var text strings.Builder
				for ; err == nil && item.Kind == LiveReplyAppend; item, err = w.Next(t.Context()) {
					text.WriteString(item.Text)
				}
				if err != nil || item.Kind != LiveReplyStored || item.Seq != seq || text.Len() == 0 || !strings.HasPrefix(strings.Repeat("ab", 500), text.String()) {
					t.Errorf("a reader of row %d with %d bytes ended with %+v %v", seq, text.Len(), item, err)
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			send := e.replies.observer(id, true, nil)
			send(protocol.StreamDelta{Text: "ab"})
			reading.Wait()
			for range 499 {
				send(protocol.StreamDelta{Text: "ab"})
			}
			send(protocol.StreamDelta{Committed: true, Seq: seq})
			end()
		}()
	}
	wg.Wait()
}
