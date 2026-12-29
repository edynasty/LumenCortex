package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/lsp"
	"github.com/edynasty/LumenCortex/internal/terminal"
)

// Host API 1.6 streams. terminal.output is a pull stream over the PTY byte ring; lsp.watch is a
// status/publication stream. Both capture their exact capability conjunction at one grant
// generation at establishment, revalidate it plus the live attachment before EVERY frame, wake on
// grant replacement and attachment release, never hold a lock across client I/O, and register for
// Facade.Close cancellation.

// ---- terminal.output ----

type p4TerminalStream struct {
	h          *WorkspaceFacade
	gate       *GrantGate
	capability string
	required   []string
	generation uint64
	observer   *terminal.Observer
	observerID string
	target     hostapi.TerminalRef
	release    func()
	ctx        context.Context
	cancel     context.CancelFunc
	wake       <-chan struct{}
	attRelease <-chan struct{}
	once       sync.Once
	pending    []json.RawMessage
	mu         sync.Mutex
	env        *callEnv
}

func (h *callEnv) openP4TerminalStream(ctx context.Context, request json.RawMessage) (hostapi.Stream, error) {
	var req hostapi.TerminalOutputRequest
	if err := decode(request, &req); err != nil {
		return nil, err
	}
	m, _ := hostapi.LookupMethod(hostapi.MethodTerminalOutput)
	if _, err := h.admit(ctx, m.Name, hostapi.KindStream); err != nil {
		return nil, err
	}
	grant, err := h.cc.Gate.Capture(m.Capability)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	if err := h.admitP4(ctx, m, request, grant, nil); err != nil {
		return nil, err
	}
	// Capture the exact generation covering the whole conjunction in one step: CaptureWatch fails
	// unless the primary capability is live, and the conjunction equality is verified immediately.
	generation, wake, err := h.cc.Gate.CaptureWatch(m.Capability)
	if err != nil {
		return nil, err
	}
	if pf, ok := ctx.Value(p4PreflightKey{}).(*p4Preflight); ok && pf.generation != generation {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	hold, err := h.cc.Gate.HoldGeneration(ctx, m.Capability, generation, h.p4.required...)
	if err != nil {
		return nil, err
	}
	hold()
	if h.cc.ObservedGeneration != nil {
		h.cc.ObservedGeneration(generation)
	}
	t, err := p4PinTerminal(h, req.Target)
	if err != nil {
		return nil, err
	}
	observer, err := t.Attach(parseP4Pos(req.Offset), p4ObserverOwner(h))
	if err != nil {
		return nil, h.p4Error(err)
	}
	subCtx, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(h.ctx, cancel)
	s := &p4TerminalStream{
		h: h.WorkspaceFacade, gate: h.cc.Gate, capability: m.Capability, required: h.p4.required,
		generation: generation, observer: observer, observerID: observer.ID, target: req.Target,
		ctx: subCtx, cancel: cancel, wake: wake, attRelease: h.p4.release, env: h,
	}
	s.release = func() { stop(); cancel() }
	if err := h.WorkspaceFacade.registerP4Stream(s); err != nil {
		stop()
		cancel()
		observer.Close()
		return nil, err
	}
	// One lifetime watcher covers attachment release, grant replacement, facade teardown and the
	// request context: it closes the stream ITSELF — no Recv is ever required for cleanup, and
	// unregistering from the facade drain happens exactly once inside Close.
	go func() {
		defer h.WorkspaceFacade.finishP4Watcher()
		select {
		case <-h.p4.release:
		case <-wake:
		case <-h.ctx.Done():
		case <-ctx.Done():
		case <-subCtx.Done():
			return
		}
		s.Close()
	}()
	// The open frame carries the server-generated observer id: it is the ONLY place that id is
	// ever disclosed, bound to this exact stream.
	openFrame, _ := json.Marshal(hostapi.TerminalOutputItem{
		Kind: "open", Target: req.Target, ObserverID: observer.ID,
		Offset: req.Offset, NextOffset: req.Offset,
	})
	s.pending = append(s.pending, openFrame)
	return s, nil
}

func (s *p4TerminalStream) Close() error {
	s.once.Do(func() {
		if s.release != nil {
			s.release()
		}
		if s.observer != nil {
			s.observer.Close()
		}
		s.h.unregisterP4Stream(s)
	})
	return nil
}

func (s *p4TerminalStream) revalidate(ctx context.Context) error {
	// Grant generation, full conjunction, live attachment, workspace trust — before every frame.
	release, err := s.gate.HoldGeneration(context.WithoutCancel(ctx), s.capability, s.generation, s.required...)
	if err != nil {
		s.Close()
		return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	release()
	select {
	case <-s.attRelease:
		s.Close()
		return hostapi.NewError(hostapi.CodeNotFound, "")
	default:
	}
	if s.h.closed.Load() {
		s.Close()
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if err := s.env.recheckP4(ctx); err != nil {
		s.Close()
		return err
	}
	return nil
}

func (s *p4TerminalStream) Recv(ctx context.Context) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, hostapi.NewError(hostapi.CodeCancelled, "")
	}
	s.mu.Lock()
	if len(s.pending) > 0 {
		item := s.pending[0]
		s.pending = s.pending[1:]
		s.mu.Unlock()
		if s.ctx.Err() != nil {
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state")
		}
		if err := s.revalidate(ctx); err != nil {
			return nil, err
		}
		return item, nil
	}
	s.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return nil, hostapi.NewError(hostapi.CodeCancelled, "")
		case <-s.wake:
			s.Close()
			if s.h.closed.Load() || s.gate.Closed() {
				return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
			}
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
		default:
		}
		pullCtx, pullCancel := context.WithCancel(ctx)
		stop := context.AfterFunc(s.ctx, pullCancel)
		frame, err := s.observer.Next(pullCtx)
		pullCancel()
		stop()
		select {
		case <-s.wake:
			s.Close()
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
		default:
		}
		if err != nil {
			s.Close()
			if s.h.closed.Load() || s.gate.Closed() {
				return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
			}
			if ctx.Err() != nil {
				return nil, hostapi.NewError(hostapi.CodeCancelled, "")
			}
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state")
		}
		if err := s.revalidate(ctx); err != nil {
			return nil, err
		}
		item := hostapi.TerminalOutputItem{
			Target:     s.target,
			Offset:     strconv.FormatUint(frame.Offset, 10),
			NextOffset: strconv.FormatUint(frame.NextOffset, 10),
		}
		switch frame.Kind {
		case "data":
			item.Kind = "data"
			item.DataBase64 = base64.StdEncoding.EncodeToString(frame.Data)
		case "gap":
			item.Kind = "gap"
		default:
			item.Kind = "end"
			item.State = string(frame.State)
			ek := frame.ExitKnown
			item.ExitKnown = &ek
			if frame.ExitKnown {
				code := int32(frame.ExitCode)
				item.ExitCode = &code
			}
		}
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		if len(raw) > 64<<10 {
			// A frame never exceeds the wire budget: the ring puller already caps at 16 KiB raw.
			return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
		}
		return raw, nil
	}
}

// HoldDelivery implements the daemon guardedDelivery seam: the actual guarded write (not just
// enqueueing) revalidates the generation, the full admission (attachment, session fencing,
// trust, incarnation) and is refused for a stream that has already ended.
func (s *p4TerminalStream) HoldDelivery(ctx context.Context) (func(), error) {
	if s.ctx.Err() != nil {
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
	}
	release, err := s.gate.HoldGeneration(ctx, s.capability, s.generation, s.required...)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	if err := s.env.recheckP4(ctx); err != nil {
		release()
		return nil, err
	}
	// The facade drain covers the ACTUAL write: Close waits for this hold to finish, and once
	// the facade is sealed no write ever begins — zero frames after revocation or teardown.
	end, ok := s.h.beginP4Delivery()
	if !ok {
		release()
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	return func() {
		end()
		release()
	}, nil
}

// ---- lsp.watch ----

type p4LSPWatchStream struct {
	h             *WorkspaceFacade
	gate          *GrantGate
	capability    string
	required      []string
	generation    uint64
	target        hostapi.LSPRef
	language      string
	gen           uint64
	ctx           context.Context
	cancel        context.CancelFunc
	wake          <-chan struct{}
	attRelease    <-chan struct{}
	once          sync.Once
	seq           uint64
	pending       []json.RawMessage
	mu            sync.Mutex
	env           *callEnv
	release       func()
	releaseRef    func()
	svc           *lsp.HostService
	notify        <-chan struct{}
	done          bool
	lastSignal    uint64
	resyncPending bool
}

func (h *callEnv) openP4LSPWatchStream(ctx context.Context, request json.RawMessage) (hostapi.Stream, error) {
	var req hostapi.LSPWatchRequest
	if err := decode(request, &req); err != nil {
		return nil, err
	}
	m, _ := hostapi.LookupMethod(hostapi.MethodLSPWatch)
	if _, err := h.admit(ctx, m.Name, hostapi.KindStream); err != nil {
		return nil, err
	}
	grant, err := h.cc.Gate.Capture(m.Capability)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	if err := h.admitP4(ctx, m, request, grant, nil); err != nil {
		return nil, err
	}
	// Capture the exact generation covering the whole conjunction in one step: CaptureWatch fails
	// unless the primary capability is live, and the conjunction equality is verified immediately.
	generation, wake, err := h.cc.Gate.CaptureWatch(m.Capability)
	if err != nil {
		return nil, err
	}
	if pf, ok := ctx.Value(p4PreflightKey{}).(*p4Preflight); ok && pf.generation != generation {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	hold, err := h.cc.Gate.HoldGeneration(ctx, m.Capability, generation, h.p4.required...)
	if err != nil {
		return nil, err
	}
	hold()
	if h.cc.ObservedGeneration != nil {
		h.cc.ObservedGeneration(generation)
	}
	svc, _, err := h.engine.HostLSPService(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	instID := h.engine.HostServerInstanceID(h.cc.ServerInstanceID)
	if req.Target.ServerInstanceID != instID {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	// A watch holds a long counted reference so the generation it watches is never reaped beneath it.
	releaseRef, err := svc.AcquireReference(req.Target.Language, parseP4Pos(req.Target.Generation))
	if err != nil {
		return nil, h.p4Error(err)
	}
	notify := svc.WatchNotify(req.Target.Language, parseP4Pos(req.Target.Generation))
	subCtx, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(h.ctx, cancel)
	s := &p4LSPWatchStream{
		h: h.WorkspaceFacade, gate: h.cc.Gate, capability: m.Capability, required: h.p4.required,
		generation: generation, target: req.Target, language: req.Target.Language,
		gen: parseP4Pos(req.Target.Generation), ctx: subCtx, cancel: cancel, wake: wake,
		attRelease: h.p4.release, env: h, releaseRef: releaseRef, svc: svc, notify: notify,
	}
	s.release = func() { stop(); cancel() }
	if err := h.WorkspaceFacade.registerP4Stream(s); err != nil {
		stop()
		cancel()
		svc.Unwatch(req.Target.Language, notify)
		releaseRef()
		return nil, err
	}
	// The lifetime watcher closes the stream itself: attachment release, grant replacement,
	// facade teardown or request cancellation all clean up without any Recv.
	go func() {
		defer h.WorkspaceFacade.finishP4Watcher()
		select {
		case <-h.p4.release:
		case <-wake:
		case <-h.ctx.Done():
		case <-ctx.Done():
		case <-subCtx.Done():
			return
		}
		s.Close()
	}()
	// The open snapshot captures view and watch signal atomically: the sequence baseline the
	// gap arithmetic uses is exactly the state this frame publishes.
	view, signal, ok := svc.WatchSnapshot(req.Target.Language, parseP4Pos(req.Target.Generation))
	if !ok {
		s.Close()
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	s.lastSignal = signal
	openItem := hostapi.LSPWatchItem{Kind: "open", Target: req.Target, Sequence: "0"}
	server := p4LSPServerView(instID, view)
	openItem.Server = &server
	openFrame, _ := json.Marshal(openItem)
	s.mu.Lock()
	s.seq = 1
	s.pending = append(s.pending, openFrame)
	s.mu.Unlock()
	return s, nil
}

func (s *p4LSPWatchStream) Close() error {
	s.once.Do(func() {
		if s.release != nil {
			s.release()
		}
		// The watcher registration in the service is always detached, otherwise a closed stream
		// leaks a coalescing signal entry for the lifetime of the server.
		if s.svc != nil && s.notify != nil {
			s.svc.Unwatch(s.language, s.notify)
		}
		if s.releaseRef != nil {
			s.releaseRef()
		}
		s.h.unregisterP4Stream(s)
	})
	return nil
}

func (s *p4LSPWatchStream) revalidate(ctx context.Context) error {
	release, err := s.gate.HoldGeneration(context.WithoutCancel(ctx), s.capability, s.generation, s.required...)
	if err != nil {
		s.Close()
		return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	release()
	select {
	case <-s.attRelease:
		s.Close()
		return hostapi.NewError(hostapi.CodeNotFound, "")
	default:
	}
	if s.h.closed.Load() {
		s.Close()
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if err := s.env.recheckP4(ctx); err != nil {
		s.Close()
		return err
	}
	return nil
}

func (s *p4LSPWatchStream) HoldDelivery(ctx context.Context) (func(), error) {
	if s.ctx.Err() != nil {
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
	}
	release, err := s.gate.HoldGeneration(ctx, s.capability, s.generation, s.required...)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	if err := s.env.recheckP4(ctx); err != nil {
		release()
		return nil, err
	}
	end, ok := s.h.beginP4Delivery()
	if !ok {
		release()
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	return func() {
		end()
		release()
	}, nil
}

func (s *p4LSPWatchStream) Recv(ctx context.Context) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, hostapi.NewError(hostapi.CodeCancelled, "")
	}
	s.mu.Lock()
	if len(s.pending) > 0 {
		item := s.pending[0]
		s.pending = s.pending[1:]
		s.mu.Unlock()
		if s.ctx.Err() != nil {
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state")
		}
		if err := s.revalidate(ctx); err != nil {
			return nil, err
		}
		return item, nil
	}
	if s.done {
		s.mu.Unlock()
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state")
	}
	resync := s.resyncPending
	s.mu.Unlock()
	for {
		if !resync {
			s.mu.Lock()
			done := s.done
			s.mu.Unlock()
			if done {
				return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state")
			}
			select {
			case <-ctx.Done():
				return nil, hostapi.NewError(hostapi.CodeCancelled, "")
			case <-s.ctx.Done():
				s.Close()
				if s.h.closed.Load() || s.gate.Closed() {
					return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
				}
				return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
			case <-s.wake:
				s.Close()
				return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
			case <-s.notify:
			}
		}
		inResync := resync
		resync = false
		if err := s.revalidate(ctx); err != nil {
			return nil, err
		}
		// A resync never crosses stream cancellation: closing between the gap and its status ends
		// delivery rather than serving state on a dead stream.
		if s.ctx.Err() != nil {
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state")
		}
		// View and signal atomically: the frame below is never a view of one change paired with
		// the signal of another.
		view, cur, live := s.svc.WatchSnapshot(s.language, s.gen)
		s.mu.Lock()
		gap := !inResync && live && cur > s.lastSignal+1
		unchanged := cur == s.lastSignal
		s.lastSignal = cur
		s.resyncPending = gap
		s.done = !live
		emit := gap || !live || !unchanged || inResync
		var seq uint64
		if emit {
			seq = s.seq
			s.seq++
		}
		s.mu.Unlock()
		if !emit {
			// The buffered initial notification or a no-change wake: nothing new since the last
			continue
		}
		if gap {
			gapItem := hostapi.LSPWatchItem{Kind: "gap", Target: s.target, Sequence: strconv.FormatUint(seq, 10)}
			raw, err := json.Marshal(gapItem)
			if err != nil {
				return nil, err
			}
			return raw, nil
		}
		if !live {
			endItem := hostapi.LSPWatchItem{
				Kind: "end", Target: s.target, Sequence: strconv.FormatUint(seq, 10),
				Server: &hostapi.LSPServerView{Language: s.language, State: lsp.HostStateStopped},
			}
			raw, err := json.Marshal(endItem)
			if err != nil {
				return nil, err
			}
			return raw, nil
		}
		server := p4LSPServerView(s.env.engine.HostServerInstanceID(s.env.cc.ServerInstanceID), view)
		item := hostapi.LSPWatchItem{Kind: "status", Target: s.target, Sequence: strconv.FormatUint(seq, 10), Server: &server}
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		return raw, nil
	}
}
