package runtime

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/protocol"
)

// Bounds of the live copy of an answer. The stored row is the whole answer; past a bound the live
// copy only stops growing.
const (
	maxLiveReplyText    = 256 << 10
	maxLiveReplyThought = 64 << 10
	// maxLiveReplyItem bounds the new text and thought of one item and maxLiveReplyTool the tool name,
	// so its JSON fits a 64 KiB stream frame even when every byte is escaped.
	maxLiveReplyItem = 10 << 10
	maxLiveReplyTool = 256
	// liveReplyPace is the shortest time between two items of one reader. A slower reader gets larger
	// items, never a queue.
	liveReplyPace = 40 * time.Millisecond
)

// Kinds of LiveReplyItem.
const (
	LiveReplyAppend = "append"
	LiveReplyReset  = "reset"
	LiveReplyStored = "stored"
)

// LiveReplyItem is one change of the answer a session's run is writing. Attempt names that answer: the
// next step and a retry are new attempts, and an append of another attempt replaces what is shown.
type LiveReplyItem struct {
	Kind    string
	Attempt int64
	// Text and Thought continue what earlier items of the attempt carried.
	Text    string
	Thought string
	// Truncated reports that the live text reached its bound. The stored row has the rest.
	Truncated bool
	// Tool is the tool call the model is writing and ToolBytes the arguments received so far. The
	// arguments themselves are never part of a live reply.
	Tool      string
	ToolBytes int
	// Seq is the transcript row a stored attempt became.
	Seq int64
}

// liveReplies keeps the answer each running session is writing. It is a display copy in memory that
// ends with the run: never a transcript row, an event or model input. Readers pull from the copy, so
// a slow or absent reader never delays the run.
type liveReplies struct {
	mu       sync.Mutex
	attempts int64 // numbers every attempt of the Engine, so no two answers share a number
	sessions map[string]*liveReply
}

type liveReply struct {
	running bool
	attempt int64
	// storedSeq is the transcript row the attempt became, 0 until then: row 0 is a session's first
	// input, never an answer.
	storedSeq     int64
	text, thought []byte
	// textFull and thoughtFull latch at the bound: a later, shorter delta must not fill the gap a
	// longer one left.
	textFull, thoughtFull bool
	tool                  string
	toolBytes             int
	watches               map[*LiveReplyWatch]struct{}
}

func (l *liveReplies) sessionLocked(id string) *liveReply {
	r := l.sessions[id]
	if r == nil {
		if l.sessions == nil {
			l.sessions = make(map[string]*liveReply)
		}
		r = &liveReply{watches: make(map[*LiveReplyWatch]struct{})}
		l.sessions[id] = r
	}
	return r
}

func (l *liveReplies) dropIdleLocked(id string) {
	if r := l.sessions[id]; r != nil && !r.running && len(r.watches) == 0 {
		delete(l.sessions, id)
	}
}

// nextLocked starts an empty attempt. A reader that shows the previous one keeps how that ended: more
// attempts may come and go before it looks again.
func (l *liveReplies) nextLocked(r *liveReply) {
	for w := range r.watches {
		if w.shown && w.attempt == r.attempt {
			w.storedSeq = r.storedSeq
		}
	}
	l.attempts++
	r.attempt, r.storedSeq = l.attempts, 0
	r.text, r.thought = r.text[:0], r.thought[:0]
	r.textFull, r.thoughtFull, r.tool, r.toolBytes = false, false, "", 0
}

// begin opens the copy for one run and returns the function that ends it with the run.
func (l *liveReplies) begin(sessionID string) (end func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sessionLocked(sessionID).running = true
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		r := l.sessions[sessionID]
		l.nextLocked(r)
		r.text, r.thought, r.running = nil, nil, false
		r.wakeLocked()
		l.dropIdleLocked(sessionID)
	}
}

// observer keeps the copy from a run's deltas and passes each delta on to next, which may be nil.
// thoughts is features.reasoningStream.
func (l *liveReplies) observer(sessionID string, thoughts bool, next func(protocol.StreamDelta)) func(protocol.StreamDelta) {
	return func(d protocol.StreamDelta) {
		live := d
		if !thoughts {
			live.Thought = ""
		}
		l.apply(sessionID, live)
		if next != nil {
			next(d)
		}
	}
}

func (l *liveReplies) apply(sessionID string, d protocol.StreamDelta) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.sessions[sessionID]
	if r == nil || !r.running {
		return
	}
	settled := r.attempt == 0 || r.storedSeq != 0
	switch {
	case d.Reset:
		if settled {
			return
		}
		l.nextLocked(r)
	case d.Committed:
		if settled {
			return // the answer had nothing to show
		}
		r.storedSeq = d.Seq
	case d.Text == "" && d.Thought == "" && d.Tool == "":
		return
	default:
		if settled {
			l.nextLocked(r)
		}
		r.text, r.textFull = appendLive(r.text, d.Text, maxLiveReplyText, r.textFull)
		r.thought, r.thoughtFull = appendLive(r.thought, d.Thought, maxLiveReplyThought, r.thoughtFull)
		r.tool, r.toolBytes = d.Tool, d.ToolBytes
		if cut := liveCut(d.Tool, maxLiveReplyTool); cut < len(d.Tool) {
			r.tool = strings.Clone(d.Tool[:cut])
		}
	}
	r.wakeLocked()
}

func appendLive(have []byte, more string, bound int, full bool) ([]byte, bool) {
	if full {
		return have, true
	}
	cut := liveCut(more, bound-len(have))
	return append(have, more[:cut]...), cut < len(more)
}

// liveCut is the longest prefix of text within room that does not split a character.
func liveCut[T string | []byte](text T, room int) int {
	if len(text) <= room {
		return len(text)
	}
	for room > 0 && !utf8.RuneStart(text[room]) {
		room--
	}
	return room
}

func (r *liveReply) wakeLocked() {
	for w := range r.watches {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

// LiveReplyWatch is one reader's place in a session's live reply. It serves one goroutine.
type LiveReplyWatch struct {
	engine    *Engine
	sessionID string
	wake      chan struct{}
	after     time.Time
	// The place is guarded by the mutex of liveReplies.
	attempt       int64
	text, thought int
	truncated     bool
	tool          string
	toolBytes     int
	shown         bool  // the reader shows content of attempt
	storedSeq     int64 // the row that attempt became, once a later one replaced it
}

// WatchLiveReply follows the answer the session's run is writing, from what it has written so far. A
// session without a run in this process has nothing to show until one starts.
func (e *Engine) WatchLiveReply(ctx context.Context, sessionID string) (*LiveReplyWatch, error) {
	if err := e.runtimeEventAccess(ctx, sessionID); err != nil {
		return nil, err
	}
	w := &LiveReplyWatch{engine: e, sessionID: sessionID, wake: make(chan struct{}, 1)}
	l := &e.replies
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.sessionLocked(sessionID)
	r.watches[w] = struct{}{}
	if r.storedSeq != 0 {
		// The newest answer is already a transcript row; the reader has it from there.
		w.attempt, w.text, w.thought = r.attempt, len(r.text), len(r.thought)
		w.truncated, w.tool, w.toolBytes = r.textFull, r.tool, r.toolBytes
	}
	return w, nil
}

// Next waits for the next change. Changes that arrive together are one item. Every item is admitted
// again, so a session fenced or deleted meanwhile delivers nothing more.
func (w *LiveReplyWatch) Next(ctx context.Context) (LiveReplyItem, error) {
	if wait := time.Until(w.after); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return LiveReplyItem{}, ctx.Err()
		case <-timer.C:
		}
	}
	for {
		item, more, ok := w.take()
		if ok {
			if err := w.engine.runtimeEventAccess(ctx, w.sessionID); err != nil {
				return LiveReplyItem{}, err
			}
			if !more {
				w.after = time.Now().Add(liveReplyPace)
			}
			return item, nil
		}
		select {
		case <-ctx.Done():
			return LiveReplyItem{}, ctx.Err()
		case <-w.wake:
		}
	}
}

// Close ends the watch. A Next in progress ends with its context, not with Close.
func (w *LiveReplyWatch) Close() {
	l := &w.engine.replies
	l.mu.Lock()
	defer l.mu.Unlock()
	if r := l.sessions[w.sessionID]; r != nil {
		delete(r.watches, w)
		l.dropIdleLocked(w.sessionID)
	}
}

// take moves the reader forward by one item; more reports that another one is ready now.
func (w *LiveReplyWatch) take() (item LiveReplyItem, more, ok bool) {
	l := &w.engine.replies
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.sessions[w.sessionID]
	if r == nil {
		return LiveReplyItem{}, false, false
	}
	if w.attempt != r.attempt {
		item, shown := LiveReplyItem{Kind: LiveReplyReset, Attempt: w.attempt}, w.shown
		if w.storedSeq != 0 {
			item.Kind, item.Seq = LiveReplyStored, w.storedSeq
		}
		w.attempt, w.text, w.thought, w.storedSeq = r.attempt, 0, 0, 0
		w.truncated, w.tool, w.toolBytes, w.shown = false, "", 0, false
		if shown {
			return item, w.pending(r), true
		}
	}
	if w.pending(r) {
		thought := r.thought[w.thought:]
		thought = thought[:liveCut(thought, maxLiveReplyItem)]
		text := r.text[w.text:]
		text = text[:liveCut(text, maxLiveReplyItem-len(thought))]
		w.text, w.thought = w.text+len(text), w.thought+len(thought)
		w.truncated = r.textFull && w.text == len(r.text)
		w.tool, w.toolBytes, w.shown = r.tool, r.toolBytes, true
		return LiveReplyItem{Kind: LiveReplyAppend, Attempt: r.attempt, Text: string(text), Thought: string(thought),
			Truncated: w.truncated, Tool: r.tool, ToolBytes: r.toolBytes}, w.pending(r) || r.storedSeq != 0, true
	}
	if w.shown && r.storedSeq != 0 {
		w.shown = false
		return LiveReplyItem{Kind: LiveReplyStored, Attempt: r.attempt, Seq: r.storedSeq}, false, true
	}
	return LiveReplyItem{}, false, false
}

func (w *LiveReplyWatch) pending(r *liveReply) bool {
	return w.text < len(r.text) || w.thought < len(r.thought) || w.truncated != r.textFull ||
		w.tool != r.tool || w.toolBytes != r.toolBytes
}
