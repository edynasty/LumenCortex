package hostclient

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// This file is the typed client of the additive 1.1 event surface (events.history,
// events.subscribeScoped, events.detail). Each method checks the negotiated capability before it sends
// anything: a client that did not negotiate the surface refuses locally instead of asking a server that
// predates it (HP1-F10). Responses stay notifications or bounded projections; none of them is
// permission, approval or a claim that an effect happened.

// EventsHistory reads scoped durable history. After must be a cursor this server issued for the same
// filter; a pointer of another filter, schema or instance is CURSOR_EXPIRED with its reset reason, and
// the caller rebuilds from authoritative reads instead of trusting a pointer it cannot bind.
func (c *Client) EventsHistory(ctx context.Context, req hostapi.EventsHistoryRequest) (hostapi.EventsHistoryPage, error) {
	if err := c.requireCapability(hostapi.CapEventsHistory); err != nil {
		return hostapi.EventsHistoryPage{}, err
	}
	return callAs[hostapi.EventsHistoryPage](ctx, c, hostapi.MethodEventsHistory, req)
}

// EventDetail reads the bounded detail of one durable event. It needs its own grant: reading history
// never implies reading tool arguments or results.
func (c *Client) EventDetail(ctx context.Context, req hostapi.EventDetailRequest) (hostapi.EventDetailView, error) {
	if err := c.requireCapability(hostapi.CapEventsDetail); err != nil {
		return hostapi.EventDetailView{}, err
	}
	return callAs[hostapi.EventDetailView](ctx, c, hostapi.MethodEventsDetail, req)
}

// ScopedSubscription is an open 1.1 event stream. Its first item binds the cursor space; a client feeds
// the binding and the events into one Tracker.
type ScopedSubscription struct {
	s      hostapi.Stream
	open   hostapi.ScopedStreamOpen
	opened bool
}

// SubscribeEventsScoped opens a scoped live stream. Subscribe before querying history, then feed both
// into one Tracker: the stream alone is never complete.
func (c *Client) SubscribeEventsScoped(ctx context.Context, req hostapi.SubscribeEventsScopedRequest) (*ScopedSubscription, error) {
	if err := c.requireCapability(hostapi.CapEventsSubscribeScoped); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "the request cannot be encoded")
	}
	s, err := c.t.Stream(ctx, hostapi.MethodSubscribeEventsScoped, raw)
	if err != nil {
		return nil, asHostError(err)
	}
	return &ScopedSubscription{s: s}, nil
}

// Open reads the stream's binding item (the first item the server sends) and returns it. It is safe to
// call repeatedly; Next after it delivers events.
func (s *ScopedSubscription) Open(ctx context.Context) (hostapi.ScopedStreamOpen, error) {
	if s.opened {
		return s.open, nil
	}
	item, err := s.Next(ctx)
	if err != nil {
		return hostapi.ScopedStreamOpen{}, err
	}
	if item.Kind != hostapi.StreamOpen || item.Open == nil {
		return hostapi.ScopedStreamOpen{}, hostapi.NewError(hostapi.CodeInternal, "the stream did not open with its binding")
	}
	s.open, s.opened = *item.Open, true
	return s.open, nil
}

// Next returns the next stream item.
func (s *ScopedSubscription) Next(ctx context.Context) (hostapi.ScopedStreamItem, error) {
	raw, err := s.s.Recv(ctx)
	if err != nil {
		return hostapi.ScopedStreamItem{}, asHostError(err)
	}
	var item hostapi.ScopedStreamItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return hostapi.ScopedStreamItem{}, hostapi.NewError(hostapi.CodeInternal, "the stream item cannot be decoded")
	}
	return item, nil
}

// Close ends the subscription.
func (s *ScopedSubscription) Close() error { return s.s.Close() }
