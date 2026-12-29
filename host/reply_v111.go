package host

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// replyStream serves session.reply.watch. Core keeps the reader's place, so the stream holds no queue:
// a slow client gets larger items. Like every scoped stream it is bound to the grant generation it was
// opened under and ends at once when that is replaced.
type replyStream struct {
	h          *WorkspaceFacade
	gate       *GrantGate
	capability string
	generation uint64
	watch      *runtime.LiveReplyWatch
	ctx        context.Context
	opened     bool
	once       sync.Once
	release    func()
}

func (h *callEnv) openReplyStream(ctx context.Context, request json.RawMessage) (hostapi.Stream, error) {
	m, err := h.admit(ctx, hostapi.MethodWatchReply, hostapi.KindStream)
	if err != nil {
		return nil, err
	}
	generation, changed, err := h.cc.Gate.CaptureWatch(m.Capability)
	if err != nil {
		return nil, err
	}
	if h.cc.ObservedGeneration != nil {
		h.cc.ObservedGeneration(generation)
	}
	var req hostapi.WatchReplyRequest
	if err := decode(request, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	watch, err := h.engine.WatchLiveReply(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.mapError(err)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	stream := &replyStream{
		h: h.WorkspaceFacade, gate: h.cc.Gate, capability: m.Capability, generation: generation, watch: watch, ctx: streamCtx,
		release: func() { stop(); cancel(); watch.Close() },
	}
	go func() {
		select {
		case <-changed:
		case <-streamCtx.Done():
		}
		// The client may never pull again: Core lets go of the reader without waiting for it.
		_ = stream.Close()
	}()
	return stream, nil
}

func (s *replyStream) Recv(ctx context.Context) (json.RawMessage, error) {
	item := hostapi.ReplyItem{Kind: hostapi.ReplyOpen}
	if s.opened {
		next, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(s.ctx, cancel)()
		live, err := s.watch.Next(next)
		if err != nil {
			return nil, s.ended(ctx, err)
		}
		item = hostapi.ReplyItem{Kind: hostapi.ReplyItemKind(live.Kind), Attempt: live.Attempt, Text: live.Text, Thought: live.Thought,
			Truncated: live.Truncated, Tool: live.Tool, ToolBytes: int64(live.ToolBytes), Seq: live.Seq}
	}
	release, err := s.gate.HoldGeneration(ctx, s.capability, s.generation)
	if err != nil {
		return nil, s.ended(ctx, err)
	}
	defer release()
	if err := s.ctx.Err(); err != nil {
		return nil, s.ended(ctx, err)
	}
	s.opened = true
	return json.Marshal(item)
}

// ended closes the stream and names why it ended.
func (s *replyStream) ended(ctx context.Context, err error) error {
	defer s.Close() // Close cancels s.ctx; classify the failure before that cancellation.
	switch {
	case s.h.closed.Load() || s.gate.Closed():
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	case s.gate.Generation() != s.generation:
		return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	case ctx.Err() != nil || s.ctx.Err() != nil:
		return hostapi.NewError(hostapi.CodeCancelled, "")
	}
	return s.h.mapError(err)
}

// HoldDelivery implements the daemon's guarded delivery: the grant generation and the facade drain
// cover the actual write of a frame.
func (s *replyStream) HoldDelivery(ctx context.Context) (func(), error) {
	release, err := s.gate.HoldGeneration(ctx, s.capability, s.generation)
	if err != nil {
		return nil, err
	}
	end, ok := s.h.beginP4Delivery()
	if !ok {
		release()
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	return func() { end(); release() }, nil
}

func (s *replyStream) Close() error {
	s.once.Do(s.release)
	return nil
}
