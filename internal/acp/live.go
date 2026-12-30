package acp

import (
	"context"
	"hash/maphash"
	"os"
	"strconv"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type liveUpdate struct {
	delta    protocol.StreamDelta
	activity *lcx.HarnessActivity
}

// This is a private synchronous channel, never the Engine event bus. Backpressure
// bounds memory; a failed/withdrawn observer releases its sender via stopped.
type liveFeed struct {
	updates      chan liveUpdate
	ack, stopped chan struct{}
	thought      bool
	cancelled    <-chan struct{}
}

func newLiveFeed(ctx context.Context, features config.Features) *liveFeed {
	thought := config.Enabled(features.ReasoningStream, true)
	switch os.Getenv("LCX_ACP_THOUGHT_STREAM") {
	case "0":
		thought = false
	case "1":
		thought = true
	}
	return &liveFeed{updates: make(chan liveUpdate), ack: make(chan struct{}), stopped: make(chan struct{}), thought: thought, cancelled: ctx.Done()}
}

func (f *liveFeed) send(d protocol.StreamDelta) {
	if !f.thought {
		d.Thought = ""
	}
	if d.Thought == "" && d.Text == "" && !d.Committed && !d.Reset {
		return
	}
	f.publish(liveUpdate{delta: d})
}

func (f *liveFeed) activity(a lcx.HarnessActivity) {
	f.publish(liveUpdate{activity: &a})
}

func (f *liveFeed) publish(update liveUpdate) {
	select {
	case <-f.stopped:
		return
	case <-f.cancelled:
		return
	case f.updates <- update:
	}
	select {
	case <-f.stopped:
	case <-f.cancelled:
	case <-f.ack:
	}
}

// Track a byte offset and a process-local fingerprint of visible bytes only.
// Neither thought text nor a duplicate of the response is needed for replay.
type partialMessage struct {
	id      string
	sent    int
	seq     int64
	visible maphash.Hash
}

func (p *projection) delta(ctx context.Context, d protocol.StreamDelta) error {
	if d.Reset {
		if p.live.id != "" {
			p.resetMessage()
		}
		return p.denied
	}
	if p.live.id == "" {
		// Invalid or truncated tool arguments can commit a not-started
		// receipt without an event. Settle it before the next live answer.
		if len(p.calls) > 0 && !d.Committed {
			if err := p.advance(ctx, nil); err != nil {
				return err
			}
		}
		p.live.id = d.RequestID
		if p.live.id == "" {
			p.live.id = p.id + "-" + strconv.Itoa(d.Step)
		}
	}
	if d.Thought != "" {
		p.emit(map[string]any{"sessionUpdate": "agent_thought_chunk", "messageId": p.live.id, "content": textBlock(d.Thought)})
	}
	if d.Text != "" {
		p.emit(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": p.live.id, "content": textBlock(d.Text)})
		p.live.sent += len(d.Text)
		p.live.visible.WriteString(d.Text)
	}
	if d.Committed {
		p.live.seq = d.Seq
		// The caller is still at AppendAnswered. No subsequent tool or assistant
		// row can exist on the far side of this high-water mark yet.
		err := p.advance(ctx, nil)
		p.live = partialMessage{}
		return err
	}
	return p.denied
}

func (p *projection) resetMessage() {
	// ACP v1 has no destructive rollback message. Mark the discarded attempt
	// using extension metadata and use a new identity on the replacement.
	p.emit(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": p.live.id, "content": textBlock(""), "_meta": map[string]any{"lumencortex/streamReset": true}})
	p.live = partialMessage{}
}

func (p *projection) assistant(seq int64, text string) {
	id := ""
	if p.live.id != "" && p.live.seq == seq {
		n := p.live.sent
		if n > len(text) || n < len(text) && !utf8.RuneStart(text[n]) || n > 0 && p.live.visible.Sum64() != maphash.String(p.live.visible.Seed(), text[:n]) {
			p.resetMessage()
		} else {
			id = p.live.id
			text = text[n:]
		}
	}
	if text == "" {
		return
	}
	u := map[string]any{"sessionUpdate": "agent_message_chunk", "content": textBlock(text)}
	if id != "" {
		u["messageId"] = id
	}
	p.emit(u)
}
