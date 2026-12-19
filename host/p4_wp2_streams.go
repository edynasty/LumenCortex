package host

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Sources only observe a run or adapter. Closing a stream cancels a pending
// read, never the resource it observes.
type p4FrameSource func(context.Context) (any, bool, error)

type p4DebugStream struct {
	env    *callEnv
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	recv   sync.Mutex
	next   p4FrameSource
	final  bool
}

func (h *callEnv) openP4DebugStream(ctx context.Context, method string, raw json.RawMessage, open func(context.Context, *callEnv, json.RawMessage) (p4FrameSource, error)) (hostapi.Stream, error) {
	m, err := h.admit(ctx, method, hostapi.KindStream)
	if err != nil {
		return nil, err
	}
	gen, wake, err := h.cc.Gate.CaptureWatch(m.Capability)
	if err != nil {
		return nil, err
	}
	if err := h.admitP4(ctx, m, raw, gen, nil); err != nil {
		return nil, err
	}
	if h.cc.ObservedGeneration != nil {
		h.cc.ObservedGeneration(gen)
	}
	next, err := open(ctx, h, raw)
	if err != nil {
		return nil, err
	}
	sub, cancel := context.WithCancel(ctx)
	s := &p4DebugStream{env: h, ctx: sub, cancel: cancel, next: next}
	if err := h.registerP4Stream(s); err != nil {
		cancel()
		return nil, err
	}
	go func() {
		defer h.finishP4Watcher()
		select {
		case <-sub.Done():
		case <-h.ctx.Done():
		case <-wake:
		case <-h.p4.release:
		}
		s.Close()
	}()
	return s, nil
}

func (s *p4DebugStream) Close() error {
	s.once.Do(func() {
		s.cancel()
		s.env.unregisterP4Stream(s)
	})
	return nil
}

func (s *p4DebugStream) HoldDelivery(ctx context.Context) (func(), error) {
	p := s.env.p4
	unlock, err := s.env.cc.Gate.HoldGeneration(ctx, p.method.Capability, p.generation, p.required...)
	if err != nil {
		return nil, wp8MapHoldError(err)
	}
	if err := s.env.recheckP4(ctx); err != nil {
		unlock()
		return nil, err
	}
	if s.ctx.Err() != nil {
		unlock()
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
	}
	end, ok := s.env.beginP4Delivery()
	if !ok {
		unlock()
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	return func() { end(); unlock() }, nil
}

func (s *p4DebugStream) Recv(ctx context.Context) (json.RawMessage, error) {
	s.recv.Lock()
	defer s.recv.Unlock()
	if s.final {
		s.Close()
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
	}
	hold, err := s.HoldDelivery(ctx)
	if err != nil {
		s.Close()
		return nil, err
	}
	hold()
	read, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	frame, final, err := s.next(read)
	stop()
	cancel()
	if err != nil {
		s.Close()
		return nil, s.env.mapError(err)
	}
	data, err := json.Marshal(frame)
	if err != nil || len(data)+1 > 64<<10 {
		s.Close()
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	hold, err = s.HoldDelivery(ctx)
	if err != nil {
		s.Close()
		return nil, err
	}
	defer hold()
	// The daemon still takes an independent write hold after Recv, including
	// on end. Do not invalidate that hold until the next read or Close.
	s.final = final
	return data, nil
}
