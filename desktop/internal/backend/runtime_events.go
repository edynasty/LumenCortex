package backend

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type RuntimeEventQuery = lcx.RuntimeEventQuery

// RuntimeEventDetails is what the timeline's detail shows for one stored event: the arguments and the
// result Core resolves from the run's transcript, and how much of them it has. ContentStatus is
// metadata_only, bounded_transcript, withheld or unavailable (a status this Desktop does not know). An
// argument or result over hostapi.MaxEventDetailBytes is left out with its size (ContentOmitted).
type RuntimeEventDetails struct {
	ContentStatus  string          `json:"contentStatus"`
	Arguments      json.RawMessage `json:"arguments,omitempty"`
	Result         json.RawMessage `json:"result,omitempty"`
	ArgumentsBytes int             `json:"argumentsBytes,omitempty"`
	ResultBytes    int             `json:"resultBytes,omitempty"`
	ContentOmitted bool            `json:"contentOmitted,omitempty"`
}

// GetRuntimeEventDetails reads one event's detail through the Host (DT-04c, events.detail).
func (r *Runtime) GetRuntimeEventDetails(ctx context.Context, sessionID, eventID string) (RuntimeEventDetails, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return RuntimeEventDetails{}, err
	}
	if err := h.supported(hostapi.CapEventsDetail); err != nil {
		return RuntimeEventDetails{}, err
	}
	view, err := h.client.EventDetail(ctx, hostapi.EventDetailRequest{Scope: h.client.Session(sessionID), EventID: eventID})
	if err != nil {
		return RuntimeEventDetails{}, err
	}
	return RuntimeEventDetails{
		ContentStatus: view.ContentStatus, Arguments: view.Arguments, Result: view.Result,
		ArgumentsBytes: view.ArgumentsBytes, ResultBytes: view.ResultBytes, ContentOmitted: view.ContentOmitted,
	}, nil
}
