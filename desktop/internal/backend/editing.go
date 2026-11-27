package backend

import (
	"context"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Editing is Core's: the revision store, the diff and the write leases all live there. This adapter
// exposes the host-side view the Desktop inspector shows; the live edit.* events reach the page as the
// runtime events they are, and the page projects them.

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

// EditSnapshot reports what this host verified about editing: the live lease count Core answered.
//
// It carries no "diff available" flag. Core's diff needs a revision it still holds for one path, and
// Core exposes no workspace-wide capability query, so any such flag would be an assertion the adapter
// never checked (HB-03). A diff call reports its own refusal instead: Core's unknown_rev means the
// bounded history no longer holds that revision, and the panel shows it.
type EditSnapshot struct {
	// LeaseCount is the number of live write leases; the list itself is WriteLeases.
	LeaseCount int `json:"leaseCount"`
}

// EditSnapshot reads the live lease count from Core.
func (r *Runtime) EditSnapshot(ctx context.Context) (EditSnapshot, error) {
	leases, err := r.WriteLeases(ctx)
	if err != nil {
		return EditSnapshot{}, err
	}
	return EditSnapshot{LeaseCount: len(leases)}, nil
}
