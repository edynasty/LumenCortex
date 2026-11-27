package backend

import (
	"context"
	"encoding/json"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Editing is Core's: the revision store, the diff and the write leases all live there. This adapter
// exposes the host-side view the Desktop inspector shows and projects the live edit.* events into a
// typed shape.

type WriteLease = lcx.WriteLease
type WriteLeaseRequest = lcx.WriteLeaseRequest

// WriteLeases lists the active leases of the workspace, expired ones already dropped.
func (r *Runtime) WriteLeases(ctx context.Context) ([]WriteLease, error) {
	e, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	leases, err := e.WriteLeases(ctx)
	if err != nil {
		return nil, err
	}
	if leases == nil {
		leases = []WriteLease{}
	}
	return leases, nil
}

// AcquireWriteLease takes or renews a lease for a holder; another holder's overlapping lease is a
// conflict naming that holder.
func (r *Runtime) AcquireWriteLease(ctx context.Context, req WriteLeaseRequest) (WriteLease, error) {
	e, err := r.currentEngine()
	if err != nil {
		return WriteLease{}, err
	}
	return e.AcquireWriteLease(ctx, req)
}

// ReleaseWriteLease drops a lease the holder has; releasing one nobody holds is not an error.
func (r *Runtime) ReleaseWriteLease(ctx context.Context, req WriteLeaseRequest) error {
	e, err := r.currentEngine()
	if err != nil {
		return err
	}
	return e.ReleaseWriteLease(ctx, req)
}

// EditEvent is one live edit.committed or edit.conflict event, projected from Core's payload. The
// revision pair is what Core reported; this adapter never recomputes it.
type EditEvent struct {
	Kind       string `json:"kind"`
	SessionID  string `json:"sessionId"`
	Path       string `json:"path,omitempty"`
	OldRev     string `json:"oldRev,omitempty"`
	NewRev     string `json:"newRev,omitempty"`
	Rev        string `json:"rev,omitempty"`
	CurrentRev string `json:"currentRev,omitempty"`
	Actor      string `json:"actor,omitempty"`
	Tool       string `json:"tool,omitempty"`
	RunID      string `json:"runId,omitempty"`
	Code       string `json:"code,omitempty"`
	Error      string `json:"error,omitempty"`
	Hint       string `json:"hint,omitempty"`
	Holder     string `json:"holder,omitempty"`
	Created    bool   `json:"created,omitempty"`
	Deleted    bool   `json:"deleted,omitempty"`
	At         string `json:"at"`
}

// EditEventOf projects one runtime event into an EditEvent. ok is false for every other event type,
// so a subscriber can forward its stream without guessing from strings at the call site.
func EditEventOf(event Event) (EditEvent, bool) {
	if event.Type != "edit.committed" && event.Type != "edit.conflict" {
		return EditEvent{}, false
	}
	out := EditEvent{Kind: event.Type, SessionID: event.SessionID, At: rfc3339(event.At)}
	if len(event.Data) == 0 {
		return out, true
	}
	var body struct {
		Path       string `json:"path"`
		OldRev     string `json:"oldRev"`
		NewRev     string `json:"newRev"`
		Rev        string `json:"rev"`
		CurrentRev string `json:"currentRev"`
		Actor      string `json:"actor"`
		Tool       string `json:"tool"`
		RunID      string `json:"runId"`
		Code       string `json:"code"`
		Error      string `json:"error"`
		Hint       string `json:"hint"`
		Holder     string `json:"holder"`
		Created    bool   `json:"created"`
		Deleted    bool   `json:"deleted"`
	}
	if err := json.Unmarshal(event.Data, &body); err != nil {
		return out, true
	}
	out.Path, out.OldRev, out.NewRev = body.Path, body.OldRev, body.NewRev
	out.Rev, out.CurrentRev = body.Rev, body.CurrentRev
	out.Actor, out.Tool, out.RunID = body.Actor, body.Tool, body.RunID
	out.Code, out.Error, out.Hint, out.Holder = body.Code, body.Error, body.Hint, body.Holder
	out.Created, out.Deleted = body.Created, body.Deleted
	return out, true
}

// WatchEditEvents forwards this session's live edit events until stop is called. It reads the
// Engine's event stream (the same stream the Desktop forwarder drains), so a panel sees the revision
// as it is committed; Core does not persist edit events, and this adapter does not invent history.
func (r *Runtime) WatchEditEvents(ctx context.Context, sessionID string, buffer int) (<-chan EditEvent, func(), error) {
	events, stop, ok := r.Events(buffer)
	if !ok {
		return nil, func() {}, ErrNoWorkspace
	}
	out := make(chan EditEvent, buffer)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case event, open := <-events:
				if !open {
					return
				}
				if sessionID != "" && event.SessionID != sessionID {
					continue
				}
				edit, isEdit := EditEventOf(event)
				if !isEdit {
					continue
				}
				select {
				case out <- edit:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	var once bool
	stopOnce := func() {
		if once {
			return
		}
		once = true
		stop()
	}
	return out, stopOnce, nil
}

// FileRevision reads the editing revision of one workspace file. Core returns "" for a file that
// does not exist and refuses a path outside the workspace; the UI shows the revision an
// edit.committed event reported next to this value.
func (r *Runtime) FileRevision(ctx context.Context, path string) (string, error) {
	e, err := r.currentEngine()
	if err != nil {
		return "", err
	}
	return e.FileRevision(ctx, path)
}

// EditDiff renders the unified diff of a committed change between the revisions an event reported.
// An empty afterRev means the current content, an empty beforeRev a file that did not exist. Core
// holds a bounded recent history; an evicted revision is refused (`unknown_rev`), never approximated.
func (r *Runtime) EditDiff(ctx context.Context, path, beforeRev, afterRev string) (string, error) {
	e, err := r.currentEngine()
	if err != nil {
		return "", err
	}
	return e.EditDiff(ctx, path, beforeRev, afterRev)
}

// EditSnapshot reports the editing capabilities this host exposes and the live lease count.
type EditSnapshot struct {
	// LeaseCount is the number of live write leases; the list itself is WriteLeases.
	LeaseCount int `json:"leaseCount"`
	// DiffAvailable reports whether Core can render a revision read and the diff of a committed
	// change on this host.
	DiffAvailable bool `json:"diffAvailable"`
}

// EditSnapshot reports the editing capabilities this Core build exposes.
func (r *Runtime) EditSnapshot(ctx context.Context) (EditSnapshot, error) {
	leases, err := r.WriteLeases(ctx)
	if err != nil {
		return EditSnapshot{}, err
	}
	return EditSnapshot{LeaseCount: len(leases), DiffAvailable: true}, nil
}
