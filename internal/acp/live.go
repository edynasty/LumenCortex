package acp

import (
	"context"
	"os"
	"strconv"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// This is a private synchronous channel, never the Engine event bus. Backpressure
// bounds memory; a failed/withdrawn observer releases its sender via stopped.
type liveFeed struct {
	updates      chan protocol.StreamDelta
	ack, stopped chan struct{}
	thought      bool
}

func newLiveFeed(features config.Features) *liveFeed {
	thought := config.Enabled(features.ReasoningStream, true)
	switch os.Getenv("LCX_ACP_THOUGHT_STREAM") {
	case "0":
		thought = false
	case "1":
		thought = true
	}
	return &liveFeed{updates: make(chan protocol.StreamDelta), ack: make(chan struct{}), stopped: make(chan struct{}), thought: thought}
}

func (f *liveFeed) send(d protocol.StreamDelta) {
	if !f.thought {
		d.Thought = ""
	}
	if d.Thought == "" && d.Text == "" && !d.Committed && !d.Reset {
		return
	}
	select {
	case <-f.stopped:
		return
	case f.updates <- d:
	}
	select {
	case <-f.stopped:
	case <-f.ack:
	}
}

// Only a byte offset survives between chunks. In particular no reasoning text
// is retained for reconciliation or replay.
type partialMessage struct {
	id   string
	sent int
	seq  int64
}

func (p *projection) delta(ctx context.Context, d protocol.StreamDelta) error {
	if d.Reset {
		if p.live.id != "" {
			p.resetMessage()
		}
		return p.denied
	}
	if p.live.id == "" {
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
		if n > len(text) || n < len(text) && !utf8.RuneStart(text[n]) {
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
